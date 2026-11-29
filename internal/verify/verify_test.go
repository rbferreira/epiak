// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package verify

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/checks"
	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
)

type fakeChecks struct {
	res  []checks.Recheck
	host string
}

func (f *fakeChecks) Recheck(_ context.Context, host string) []checks.Recheck {
	f.host = host
	return f.res
}

func setup(t *testing.T, res ...checks.Recheck) (*Verifier, *fakeChecks, *clock.Fake) {
	t.Helper()
	ctx := context.Background()
	d, err := db.Open(ctx, filepath.Join(t.TempDir(), "epiak.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	clk := clock.NewFake(time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC))
	f := &fakeChecks{res: res}
	return &Verifier{DB: d, Checks: f, Clock: clk, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}, f, clk
}

func (v *Verifier) incident(t *testing.T, root, state, resolvedAt string, impacts ...string) int64 {
	t.Helper()
	var id int64
	err := v.DB.Write(context.Background(), func(tx *sql.Tx) error {
		var ra any
		if resolvedAt != "" {
			ra = resolvedAt
		}
		res, err := tx.Exec(`INSERT INTO incidents (root, root_name, severity, state, opened_at, resolved_at) VALUES (?, ?, 'high', ?, 'x', ?)`, root, root, state, ra)
		if err != nil {
			return err
		}
		id, _ = res.LastInsertId()
		for _, o := range impacts {
			if _, err := tx.Exec(`INSERT INTO incident_impacts (incident_id, object, name, since) VALUES (?, ?, ?, 'x')`, id, o, o); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func (v *Verifier) events(t *testing.T, id int64) []map[string]any {
	t.Helper()
	rows, err := v.DB.Read().Query(`SELECT actor, detail FROM incident_events WHERE incident_id = ? AND kind = 'verification' ORDER BY id`, id)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []map[string]any
	for rows.Next() {
		var actor, detail string
		if err := rows.Scan(&actor, &detail); err != nil {
			t.Fatal(err)
		}
		d := map[string]any{}
		_ = json.Unmarshal([]byte(detail), &d)
		d["actor"] = actor
		out = append(out, d)
	}
	return out
}

func TestAfterActionWritesOnTheIncidentsOfTheRecheckedChecks(t *testing.T) {
	v, f, _ := setup(t,
		checks.Recheck{Key: "host:web1", Name: "web1", Up: true},
		checks.Recheck{Key: "check:2", Name: "shop", Up: false, Reason: "no reply"})
	rooted := v.incident(t, "host:web1", "open", "")
	viaImpact := v.incident(t, "check:9", "unstable", "", "check:2")
	other := v.incident(t, "host:db1", "open", "")
	old := v.incident(t, "host:web1", "resolved", "2026-11-15T08:00:00Z")

	v.AfterAction(context.Background(), "web1", 7, "restart-shop", "ops")
	if f.host != "web1" {
		t.Errorf("host = %q", f.host)
	}
	ev := v.events(t, rooted)
	if len(ev) != 1 || ev[0]["fixed"] != true || ev[0]["rechecked"] != float64(1) || ev[0]["action"] != "restart-shop" || ev[0]["actor"] != "ops" || ev[0]["run_id"] != float64(7) {
		t.Errorf("rooted: %v", ev)
	}
	ev = v.events(t, viaImpact)
	if len(ev) != 1 || ev[0]["fixed"] != false || ev[0]["failing"] != "shop" || ev[0]["rechecked"] != float64(1) {
		t.Errorf("via impact: %v", ev)
	}
	for _, id := range []int64{other, old} {
		if ev := v.events(t, id); len(ev) != 0 {
			t.Errorf("incident %d should have none: %v", id, ev)
		}
	}
}

func TestAfterActionCountsAnIncidentTheRecheckResolved(t *testing.T) {
	v, _, clk := setup(t, checks.Recheck{Key: "host:web1", Name: "web1", Up: true})
	// Resolved a moment after the re-run began: the fixed time is later than the clock's start.
	id := v.incident(t, "host:web1", "resolved", db.FormatTime(clk.Now().Add(time.Second)))
	v.AfterAction(context.Background(), "web1", 1, "restart", "ops")
	if ev := v.events(t, id); len(ev) != 1 || ev[0]["fixed"] != true {
		t.Errorf("events: %v", ev)
	}
}

func TestAfterActionWithNothingFailingWritesNothing(t *testing.T) {
	v, _, _ := setup(t)
	id := v.incident(t, "host:web1", "open", "")
	v.AfterAction(context.Background(), "web1", 1, "restart", "ops")
	if ev := v.events(t, id); len(ev) != 0 {
		t.Errorf("events: %v", ev)
	}
}
