// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package chartevents

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/db"
)

var ctx = context.Background()

func open(t *testing.T) *db.DB {
	t.Helper()
	d, err := db.Open(ctx, filepath.Join(t.TempDir(), "epiak.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return d
}

// When more rows than the limit fit, the chart keeps the newest ones, not the oldest.
func TestALimitKeepsTheNewestIncidents(t *testing.T) {
	d := open(t)
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	var last time.Time
	err := d.Write(ctx, func(tx *sql.Tx) error {
		for i := range 600 {
			opened := start.Add(time.Duration(i) * time.Hour)
			last = opened.Add(time.Minute)
			if _, err := tx.Exec(`INSERT INTO incidents (root, root_name, severity, state, notified, opened_at, resolved_at, resolution)
				VALUES ('host:web1', 'web1', 'high', 'resolved', 1, ?, ?, 'recovered')`, db.FormatTime(opened), db.FormatTime(last)); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	c := &Collector{DB: d}
	es, err := c.Collect(ctx, "host:web1", start.Add(-time.Hour), start.Add(1000*time.Hour), false)
	if err != nil {
		t.Fatal(err)
	}
	if len(es) != Most || !es[len(es)-1].At.Equal(last) {
		t.Errorf("%d events, the last at %v, want %d ending at %v", len(es), es[len(es)-1].At, Most, last)
	}
}

// One host's threshold overrides do not vanish behind the overrides of other hosts.
func TestAuditLimitIsAppliedToTheHostsOwnOverrides(t *testing.T) {
	d := open(t)
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	err := d.Write(ctx, func(tx *sql.Tx) error {
		for i := range Most*2 + 50 {
			host := "web2"
			if i == Most*2+49 {
				host = "web1"
			}
			if _, err := tx.Exec(`INSERT INTO audit_log (at, actor_kind, actor_name, action, object, detail)
				VALUES (?, 'user', 'alex', 'threshold.override', 'threshold:1', ?)`,
				db.FormatTime(at.Add(time.Duration(i)*time.Minute)), `{"host":"`+host+`","fields":{}}`); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	es, err := (&Collector{DB: d}).Collect(ctx, "host:web1", at.Add(-time.Hour), at.Add(48*time.Hour), true)
	if err != nil {
		t.Fatal(err)
	}
	if len(es) != 1 || es[0].Kind != ConfigChange {
		t.Errorf("events: %+v", es)
	}
}
