// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package inventory

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"

	"github.com/rbferreira/epiak/internal/db"
)

// LocalCheck is a local check as the host's agent reports it (spec 003, research R12).
type LocalCheck struct {
	Name     string
	Run      string
	File     string
	EveryS   int64
	TimeoutS int64
}

// localReadOnly refuses a change to what the host's file decides: everything but the
// server-side settings (severity, confirmation, flapping, micro-outages, reminders, enabled).
func localReadOnly(cur, next Check) error {
	if cur.Type != TypeLocal {
		if next.Type == TypeLocal {
			return &FieldError{Field: "type", Code: "field_read_only"}
		}
		return nil
	}
	for _, f := range []struct {
		name string
		a, b any
	}{
		{"name", cur.Name, next.Name}, {"type", cur.Type, next.Type}, {"params", cur.Params, next.Params},
		{"interval_s", cur.IntervalS, next.IntervalS}, {"timeout_s", cur.TimeoutS, next.TimeoutS},
		{"depends_on", cur.DependsOn, next.DependsOn},
	} {
		if !reflect.DeepEqual(f.a, f.b) {
			return &FieldError{Field: f.name, Code: "field_read_only"}
		}
	}
	return nil
}

// SyncLocalChecksTx makes the host's local checks those its agent reported: new ones get the
// server-side defaults, changed ones keep their server-side settings, and the ones gone are
// deleted, which closes their incidents as removed. A name already used by a check of the server
// is skipped and returned. A file the agent reported but did not load (ignored for the moment, because
// of a typo or its permissions) is in unloaded: its checks stay, with their settings, until the file
// loads again or is gone. changed says whether anything changed.
func (s *Store) SyncLocalChecksTx(ctx context.Context, tx *sql.Tx, host string, want []LocalCheck, unloaded []string) (changed bool, skipped []string, err error) {
	hostID, _, err := hostOf(ctx, tx, host)
	if err != nil {
		return false, nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT `+checkColumns+checkFrom+` WHERE c.host_id = ? AND c.type = ?`, hostID, TypeLocal)
	if err != nil {
		return false, nil, fmt.Errorf("inventory: local checks: %w", err)
	}
	have := map[string]Check{}
	for rows.Next() {
		c, _, err := scanCheck(rows)
		if err != nil {
			_ = rows.Close()
			return false, nil, err
		}
		have[c.Name] = c
	}
	_ = rows.Close()
	now := db.FormatTime(s.clock.Now())
	seen := map[string]bool{}
	for _, w := range want {
		seen[w.Name] = true
		params := Params{Run: w.Run, File: w.File}
		if cur, ok := have[w.Name]; ok {
			if cur.Params.Run == w.Run && cur.Params.File == w.File && cur.IntervalS == w.EveryS && cur.TimeoutS == w.TimeoutS {
				continue
			}
			raw, _ := json.Marshal(params)
			if _, err := tx.ExecContext(ctx, `UPDATE checks SET params = ?, interval_s = ?, timeout_s = ?,
				version = version + 1, updated_at = ? WHERE id = ?`, string(raw), w.EveryS, w.TimeoutS, now, cur.ID); err != nil {
				return false, nil, fmt.Errorf("inventory: local check %s: %w", w.Name, err)
			}
			changed = true
			continue
		}
		c := Check{Host: host, Name: w.Name, Type: TypeLocal, Params: params, IntervalS: w.EveryS, TimeoutS: w.TimeoutS,
			Severity: High, ConfirmS: DefaultConfirmS, Flapping: true, MicroOutages: true, Reminders: true, Enabled: true}
		if _, err := s.insertCheck(ctx, tx, &c, hostID, "", ""); err != nil {
			if errors.Is(err, ErrNameTaken) {
				skipped = append(skipped, w.Name)
				continue
			}
			return false, nil, fmt.Errorf("inventory: local check %s: %w", w.Name, err)
		}
		changed = true
	}
	for name, c := range have {
		if seen[name] || slices.Contains(unloaded, c.Params.File) {
			continue
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM checks WHERE id = ?`, c.ID); err != nil {
			return false, nil, fmt.Errorf("inventory: local check %s: %w", name, err)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM maintenance WHERE object = ?`, c.Key()); err != nil {
			return false, nil, err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE hosts SET host_check_id = NULL WHERE host_check_id = ?`, c.ID); err != nil {
			return false, nil, err
		}
		if _, err := s.dropRef(ctx, tx, CheckDepRef(c.ID), now); err != nil { // what depended on it, as DeleteCheckTx does
			return false, nil, err
		}
		changed = true
	}
	return changed, skipped, nil
}

// LocalCheckByName returns the host's local check of that name.
func (s *Store) LocalCheckByName(ctx context.Context, host, name string) (Check, error) {
	c, _, err := scanCheck(s.db.Read().QueryRowContext(ctx, `SELECT `+checkColumns+checkFrom+`
		WHERE h.name = ? AND c.name = ? AND c.type = ?`, host, name, TypeLocal))
	if errors.Is(err, sql.ErrNoRows) {
		return Check{}, ErrNotFound
	}
	return c, err
}
