// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package verify answers "did that fix it?" after someone runs an action on a host (spec 045):
// it runs the host's failing checks again at once and writes the answer on the timeline of each
// incident those checks belong to. It changes nothing on the host and never closes an incident:
// the engine does that, by its own rules, when the checks pass.
package verify

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/checks"
	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
)

// Timeout bounds the re-run of a verification: every check has its own timeout inside it. Writing
// what it found has a time of its own, so a re-run that used all of Timeout does not lose it.
const Timeout = 2 * time.Minute

const recordTimeout = 30 * time.Second

// Rechecker runs a host's failing checks again; *checks.Scheduler is one.
type Rechecker interface {
	Recheck(ctx context.Context, host string) []checks.Recheck
}

// Verifier writes verification entries.
type Verifier struct {
	DB     *db.DB
	Checks Rechecker
	Clock  clock.Clock
	Log    *slog.Logger
}

// AfterAction re-runs the failing checks of host and records, on every incident they belong to,
// whether they pass now. action and runID name the run that came first and by is who asked for it.
// A host with no failing check Epiak runs gets nothing written.
func (v *Verifier) AfterAction(ctx context.Context, host string, runID int64, action, by string) {
	rctx, stop := context.WithTimeout(ctx, Timeout)
	start := v.Clock.Now()
	results := v.Checks.Recheck(rctx, host)
	stop()
	if len(results) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, recordTimeout)
	defer cancel()
	if err := v.record(ctx, results, start, runID, action, by); err != nil {
		v.Log.ErrorContext(ctx, "recording the check after an action failed", "host", host, "run", runID, "err", err)
	}
}

// record writes one verification event per incident involving a re-run check. An incident
// involves a check when its root or one of its impacted objects is the check's key; one the re-run
// itself resolved (since start) still counts.
func (v *Verifier) record(ctx context.Context, results []checks.Recheck, start time.Time, runID int64, action, by string) error {
	return v.DB.Write(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT id, root FROM incidents WHERE merged_into IS NULL
			AND (state != 'resolved' OR resolved_at >= ?) ORDER BY id`, db.FormatTime(start))
		if err != nil {
			return err
		}
		type candidate struct {
			id   int64
			root string
		}
		var cands []candidate
		for rows.Next() {
			var c candidate
			if err := rows.Scan(&c.id, &c.root); err != nil {
				_ = rows.Close()
				return err
			}
			cands = append(cands, c)
		}
		if err := rows.Close(); err != nil {
			return err
		}
		for _, c := range cands {
			keys := map[string]bool{c.root: true}
			objs, err := tx.QueryContext(ctx, `SELECT object FROM incident_impacts WHERE incident_id = ?`, c.id)
			if err != nil {
				return err
			}
			for objs.Next() {
				var o string
				if err := objs.Scan(&o); err != nil {
					_ = objs.Close()
					return err
				}
				keys[o] = true
			}
			if err := objs.Close(); err != nil {
				return err
			}
			var mine []checks.Recheck
			for _, r := range results {
				if keys[r.Key] {
					mine = append(mine, r)
				}
			}
			if len(mine) == 0 {
				continue
			}
			if err := v.event(ctx, tx, c.id, mine, runID, action, by); err != nil {
				return err
			}
		}
		return nil
	})
}

func (v *Verifier) event(ctx context.Context, tx *sql.Tx, incident int64, rs []checks.Recheck, runID int64, action, by string) error {
	var failing []string
	for _, r := range rs {
		if !r.Up {
			failing = append(failing, r.Name)
		}
	}
	detail, err := json.Marshal(map[string]any{"action": action, "run_id": runID, "fixed": len(failing) == 0,
		"rechecked": len(rs), "failing": strings.Join(failing, ", ")})
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO incident_events (incident_id, at, kind, actor, detail) VALUES (?, ?, 'verification', ?, ?)`,
		incident, db.FormatTime(v.Clock.Now()), by, string(detail)); err != nil {
		return fmt.Errorf("verify: event: %w", err)
	}
	return nil
}
