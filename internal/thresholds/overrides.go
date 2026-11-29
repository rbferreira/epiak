// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package thresholds

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
)

// Override is a host's own values for a package threshold (spec 005, FR-005): every field left
// nil keeps the threshold's. An override survives an update of its package (FR-004).
type Override struct {
	ThresholdID int64    `json:"threshold_id"`
	Host        string   `json:"host"`
	Value       *float64 `json:"value"`
	ForS        *int64   `json:"for_s"`
	Margin      *float64 `json:"margin"`
	Severity    *string  `json:"severity"`
	Enabled     bool     `json:"enabled"`
	Version     int64    `json:"version"`
}

// ErrNoHost means the host named by an override does not exist.
var ErrNoHost = errors.New("thresholds: no such host")

// Apply returns t with o's values over the threshold's.
func (o Override) Apply(t Threshold) Threshold {
	if o.Value != nil {
		t.Value = *o.Value
	}
	if o.ForS != nil {
		t.ForS = *o.ForS
	}
	if o.Margin != nil {
		t.Margin = o.Margin
	}
	if o.Severity != nil {
		t.Severity = *o.Severity
	}
	t.Enabled = t.Enabled && o.Enabled
	return t
}

func (o Override) valid() error {
	switch {
	case o.ForS != nil && *o.ForS < 0:
		return fmt.Errorf("%w: for_s below 0", ErrInvalid)
	case o.Severity != nil && !slices.Contains([]string{"critical", "high", "medium", "info"}, *o.Severity):
		return fmt.Errorf("%w: severity %q", ErrInvalid, *o.Severity)
	case o.Margin != nil && *o.Margin < 0:
		return fmt.Errorf("%w: margin below 0", ErrInvalid)
	}
	return nil
}

const overrideColumns = `o.threshold_id, h.name, o.value, o.for_s, o.margin, o.severity, o.enabled, o.version`

func scanOverride(row interface{ Scan(...any) error }) (Override, error) {
	var o Override
	var value, margin sql.NullFloat64
	var forS sql.NullInt64
	var sev sql.NullString
	if err := row.Scan(&o.ThresholdID, &o.Host, &value, &forS, &margin, &sev, &o.Enabled, &o.Version); err != nil {
		return o, err
	}
	if value.Valid {
		o.Value = &value.Float64
	}
	if forS.Valid {
		o.ForS = &forS.Int64
	}
	if margin.Valid {
		o.Margin = &margin.Float64
	}
	if sev.Valid {
		o.Severity = &sev.String
	}
	return o, nil
}

// Override returns a host's values for a threshold; ok is false when the host has none.
func (s *Store) Override(ctx context.Context, id int64, host string) (o Override, ok bool, err error) {
	o, err = scanOverride(s.db.Read().QueryRowContext(ctx, `SELECT `+overrideColumns+`
		FROM threshold_overrides o JOIN hosts h ON h.id = o.host_id WHERE o.threshold_id = ? AND h.name = ?`, id, host))
	if errors.Is(err, sql.ErrNoRows) {
		return Override{}, false, nil
	}
	return o, err == nil, err
}

// Overrides returns every override, by threshold id and host name: what the evaluator applies.
func (s *Store) Overrides(ctx context.Context) (map[int64]map[string]Override, error) {
	rows, err := s.db.Read().QueryContext(ctx, `SELECT `+overrideColumns+`
		FROM threshold_overrides o JOIN hosts h ON h.id = o.host_id`)
	if err != nil {
		return nil, fmt.Errorf("thresholds: overrides: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[int64]map[string]Override{}
	for rows.Next() {
		o, err := scanOverride(rows)
		if err != nil {
			return nil, err
		}
		if out[o.ThresholdID] == nil {
			out[o.ThresholdID] = map[string]Override{}
		}
		out[o.ThresholdID][o.Host] = o
	}
	return out, rows.Err()
}

// SetOverride stores a host's values for a threshold. A new override has version 0 to create it;
// an existing one must be given with the version it has.
func (s *Store) SetOverride(ctx context.Context, o Override) (Override, error) {
	if err := o.valid(); err != nil {
		return Override{}, err
	}
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		var hostID int64
		if err := tx.QueryRowContext(ctx, `SELECT id FROM hosts WHERE name = ?`, o.Host).Scan(&hostID); errors.Is(err, sql.ErrNoRows) {
			return ErrNoHost
		} else if err != nil {
			return fmt.Errorf("thresholds: override host: %w", err)
		}
		if _, err := s.get(ctx, tx, o.ThresholdID); err != nil {
			return err
		}
		var res sql.Result
		var err error
		if o.Version == 0 {
			res, err = tx.ExecContext(ctx, `INSERT INTO threshold_overrides (threshold_id, host_id, value, for_s, margin, severity, enabled)
				VALUES (?, ?, ?, ?, ?, ?, ?) ON CONFLICT DO NOTHING`, o.ThresholdID, hostID, o.Value, o.ForS, o.Margin, o.Severity, o.Enabled)
		} else {
			res, err = tx.ExecContext(ctx, `UPDATE threshold_overrides SET value = ?, for_s = ?, margin = ?, severity = ?, enabled = ?,
				version = version + 1 WHERE threshold_id = ? AND host_id = ? AND version = ?`,
				o.Value, o.ForS, o.Margin, o.Severity, o.Enabled, o.ThresholdID, hostID, o.Version)
		}
		if err != nil {
			return fmt.Errorf("thresholds: set override: %w", err)
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrVersionConflict
		}
		return nil
	})
	if err != nil {
		return Override{}, err
	}
	out, _, err := s.Override(ctx, o.ThresholdID, o.Host)
	return out, err
}

// DeleteOverride gives a host the threshold's values back.
func (s *Store) DeleteOverride(ctx context.Context, id int64, host string, version int64) error {
	if _, ok, err := s.Override(ctx, id, host); err != nil {
		return err
	} else if !ok {
		return ErrNotFound
	}
	return s.db.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `DELETE FROM threshold_overrides WHERE threshold_id = ? AND version = ?
			AND host_id = (SELECT id FROM hosts WHERE name = ?)`, id, version, host)
		if err != nil {
			return fmt.Errorf("thresholds: delete override: %w", err)
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrVersionConflict
		}
		return nil
	})
}

// PutOverrideTx makes a host's values for a threshold o's, whatever it had, inside the caller's
// transaction: an import, whose whole difference was already checked (spec 005, research R13).
func (s *Store) PutOverrideTx(ctx context.Context, tx *sql.Tx, o Override) error {
	if err := o.valid(); err != nil {
		return err
	}
	var hostID int64
	if err := tx.QueryRowContext(ctx, `SELECT id FROM hosts WHERE name = ?`, o.Host).Scan(&hostID); errors.Is(err, sql.ErrNoRows) {
		return ErrNoHost
	} else if err != nil {
		return fmt.Errorf("thresholds: override host: %w", err)
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO threshold_overrides (threshold_id, host_id, value, for_s, margin, severity, enabled)
		VALUES (?, ?, ?, ?, ?, ?, ?) ON CONFLICT (threshold_id, host_id) DO UPDATE SET value = excluded.value,
		for_s = excluded.for_s, margin = excluded.margin, severity = excluded.severity, enabled = excluded.enabled,
		version = version + 1`, o.ThresholdID, hostID, o.Value, o.ForS, o.Margin, o.Severity, o.Enabled)
	if err != nil {
		return fmt.Errorf("thresholds: put override: %w", err)
	}
	return nil
}

// DropOverrideTx removes a host's values for a threshold inside the caller's transaction.
func (s *Store) DropOverrideTx(ctx context.Context, tx *sql.Tx, id int64, host string) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM threshold_overrides WHERE threshold_id = ?
		AND host_id = (SELECT id FROM hosts WHERE name = ?)`, id, host)
	if err != nil {
		return fmt.Errorf("thresholds: drop override: %w", err)
	}
	return nil
}
