// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package tuning

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/db"
)

var ctx = context.Background()

// at parses a UTC instant of 2026, "MM-DD HH:MM" or "MM-DD HH:MM:SS".
func at(s string) time.Time {
	t, err := time.Parse("2006-01-02 15:04:05", "2026-"+s)
	if err != nil {
		t, err = time.Parse("2006-01-02 15:04", "2026-"+s)
	}
	if err != nil {
		panic(err)
	}
	return t.UTC()
}

// fixture opens an empty database with the configuration the rules read.
func fixture(t *testing.T) *db.DB {
	t.Helper()
	d, err := db.Open(ctx, filepath.Join(t.TempDir(), "epiak.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	now := db.FormatTime(at("01-01 00:00"))
	err = d.Write(ctx, func(tx *sql.Tx) error {
		stmts := []string{
			`INSERT INTO hosts (id, name, address, created_at, updated_at) VALUES (1, 'web', '192.0.2.1', '` + now + `', '` + now + `')`,
			`INSERT INTO hosts (id, name, address, created_at, updated_at) VALUES (2, 'db', '192.0.2.2', '` + now + `', '` + now + `')`,
			// check 1: http on web, 60 s confirmation; check 2: dns on web; check 3: the ping of db.
			`INSERT INTO checks (id, host_id, name, type, confirm_s, severity, created_at, updated_at) VALUES (1, 1, 'http', 'http', 60, 'high', '` + now + `', '` + now + `')`,
			`INSERT INTO checks (id, host_id, name, type, confirm_s, severity, created_at, updated_at) VALUES (2, 1, 'dns', 'dns', 60, 'high', '` + now + `', '` + now + `')`,
			`INSERT INTO checks (id, host_id, name, type, confirm_s, severity, created_at, updated_at) VALUES (3, 2, 'ping', 'ping', 60, 'critical', '` + now + `', '` + now + `')`,
			`UPDATE hosts SET host_check_id = 3 WHERE id = 2`,
			// thresholds: 5 for 300 s (memory-like, ">"), 6 for 1200 s, 7 disabled.
			`INSERT INTO thresholds (id, package, name, expr, op, value, for_s, severity, default_value, default_for_s, default_severity, enabled)
				VALUES (5, 'host', 'memory', 'm', '>', 90, 300, 'high', 90, 300, 'high', 1)`,
			`INSERT INTO thresholds (id, package, name, expr, op, value, for_s, severity, default_value, default_for_s, default_severity, enabled)
				VALUES (6, 'host', 'disk', 'd', '>', 80, 1200, 'high', 80, 1200, 'high', 1)`,
			`INSERT INTO thresholds (id, package, name, expr, op, value, for_s, severity, default_value, default_for_s, default_severity, enabled)
				VALUES (7, 'host', 'load', 'l', '>', 4, 300, 'high', 4, 300, 'high', 0)`,
		}
		for _, s := range stmts {
			if _, err := tx.Exec(s); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

type fixInc struct {
	root, resolution string
	opened, resolved string // resolved empty: still open
	changes          int
	maintenance      bool
}

func insert(t *testing.T, d *db.DB, incs []fixInc) {
	t.Helper()
	err := d.Write(ctx, func(tx *sql.Tx) error {
		for _, i := range incs {
			var resolved any
			if i.resolved != "" {
				resolved = db.FormatTime(at(i.resolved))
			}
			var res any
			if i.resolution != "" {
				res = i.resolution
			}
			state := "open"
			if i.resolved != "" {
				state = "resolved"
			}
			if _, err := tx.Exec(`INSERT INTO incidents (root, root_name, severity, state, maintenance, opened_at, resolved_at, resolution, changes)
				VALUES (?, ?, 'high', ?, ?, ?, ?, ?, ?)`, i.root, i.root, state,
				i.maintenance, db.FormatTime(at(i.opened)), resolved, res, i.changes); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestComputeHandCount is the fixture of spec 057 and its figures, counted by hand from R1 to R8.
func TestComputeHandCount(t *testing.T) {
	d := fixture(t)
	insert(t, d, []fixInc{
		// check:1 (60 s confirmation, so proposed 120 s, avoided when the failure lasted under 60 s)
		{root: "check:1", opened: "11-01 10:00", resolved: "11-01 10:00:30", resolution: "recovered"}, // avoided
		{root: "check:1", opened: "11-02 10:00", resolved: "11-02 10:00:40", resolution: "recovered"}, // avoided
		{root: "check:1", opened: "11-03 10:00", resolved: "11-03 10:03", resolution: "recovered", changes: 2},
		{root: "check:1", opened: "11-04 10:00", resolved: "11-04 10:15", resolution: "recovered"}, // 15 min: not short
		{root: "check:1", opened: "11-05 10:00", resolution: ""},                                   // still open
		{root: "check:1", opened: "11-06 10:00", resolved: "11-06 10:01", resolution: "recovered", changes: 4, maintenance: true},
		{root: "check:1", opened: "11-07 10:00", resolved: "11-07 10:01", resolution: "merged", changes: 9},
		{root: "check:1", opened: "09-01 10:00", resolved: "09-01 10:00:20", resolution: "recovered"}, // before the window
		// host:db, its ping check 3: three short failures, 20 s each, avoided under 120 s proposed
		{root: "host:db", opened: "11-08 10:00", resolved: "11-08 10:00:20", resolution: "recovered"},
		{root: "host:db", opened: "11-09 10:00", resolved: "11-09 10:00:20", resolution: "recovered"},
		{root: "host:db", opened: "11-10 10:00", resolved: "11-10 10:00:20", resolution: "recovered"},
		// check:2 quiet: nothing
		// threshold 5 (for 300 s): three short incidents of 60 s
		{root: "threshold:5/aa", opened: "11-11 10:00", resolved: "11-11 10:01", resolution: "recovered"},
		{root: "threshold:5/aa", opened: "11-12 10:00", resolved: "11-12 10:01", resolution: "recovered"},
		{root: "threshold:5/bb", opened: "11-13 10:00", resolved: "11-13 10:01", resolution: "recovered"},
		// threshold 6 (for 1200 s): three short incidents, a value suggestion with no avoided count
		{root: "threshold:6/cc", opened: "11-11 12:00", resolved: "11-11 12:01", resolution: "recovered"},
		{root: "threshold:6/cc", opened: "11-12 12:00", resolved: "11-12 12:01", resolution: "recovered"},
		{root: "threshold:6/cc", opened: "11-13 12:00", resolved: "11-13 12:01", resolution: "recovered"},
		// threshold 7 is disabled: nothing
		{root: "threshold:7/dd", opened: "11-11 14:00", resolved: "11-11 14:01", resolution: "recovered"},
		{root: "threshold:7/dd", opened: "11-12 14:00", resolved: "11-12 14:01", resolution: "recovered"},
		{root: "threshold:7/dd", opened: "11-13 14:00", resolved: "11-13 14:01", resolution: "recovered"},
	})
	rep, err := Compute(ctx, d, at("11-15 12:00"))
	if err != nil {
		t.Fatal(err)
	}
	if rep.Rules.WindowS != 30*86400 || rep.Rules.ShortS != 600 || rep.Rules.MinIncidents != 3 {
		t.Errorf("rules = %+v", rep.Rules)
	}
	want := []struct {
		key, link, kind, unit string
		current, proposed     float64
		avoided               *int
		incidents, flapping   int
		short                 int
	}{
		{key: "host:db", link: "/checks/3", kind: KindConfirmation, unit: "s", current: 60, proposed: 120, avoided: ptr(3), incidents: 3, short: 3},
		{key: "threshold:5", link: "/settings/thresholds", kind: KindDuration, unit: "s", current: 300, proposed: 600, avoided: ptr(3), incidents: 3, short: 3},
		{key: "check:1", link: "/checks/1", kind: KindConfirmation, unit: "s", current: 60, proposed: 120, avoided: ptr(2), incidents: 5, flapping: 1, short: 3},
		{key: "threshold:6", link: "/settings/thresholds", kind: KindValue, unit: "value", current: 80, proposed: 88, avoided: nil, incidents: 3, short: 3},
	}
	if len(rep.Suggestions) != len(want) {
		t.Fatalf("got %d suggestions, want %d: %+v", len(rep.Suggestions), len(want), rep.Suggestions)
	}
	for i, w := range want {
		g := rep.Suggestions[i]
		if g.Object.Key != w.key || g.Link != w.link || g.Kind != w.kind || g.Unit != w.unit || g.Current != w.current ||
			g.Proposed != w.proposed || g.Incidents != w.incidents || g.Flapping != w.flapping || g.Short != w.short {
			t.Errorf("suggestion %d = %+v, want %+v", i, g, w)
		}
		if (g.Avoided == nil) != (w.avoided == nil) || (g.Avoided != nil && *g.Avoided != *w.avoided) {
			t.Errorf("suggestion %d avoided = %v, want %v", i, g.Avoided, w.avoided)
		}
	}
}

// TestQuietHasNoSuggestions: an object with no incidents, or too few short ones, gets nothing; the
// list is empty, not absent.
func TestQuietHasNoSuggestions(t *testing.T) {
	d := fixture(t)
	insert(t, d, []fixInc{
		{root: "check:1", opened: "11-01 10:00", resolved: "11-01 10:00:30", resolution: "recovered"},
		{root: "check:1", opened: "11-02 10:00", resolved: "11-02 10:30", resolution: "recovered"},
	})
	rep, err := Compute(ctx, d, at("11-15 12:00"))
	if err != nil {
		t.Fatal(err)
	}
	if rep.Suggestions == nil || len(rep.Suggestions) != 0 {
		t.Errorf("suggestions = %+v, want an empty list", rep.Suggestions)
	}
}

func TestConfirmationBounds(t *testing.T) {
	short := inc{opened: at("11-01 10:00"), resolved: ptrT(at("11-01 10:00:30")), recovered: true}
	three := []inc{short, short, short}
	tiny := inc{opened: at("11-01 10:00"), resolved: ptrT(at("11-01 10:00:05")), recovered: true}
	tests := []struct {
		name     string
		current  float64
		own      []inc
		proposed float64
		ok       bool
	}{
		{"doubles up to the cap", 300, three, 600, true},
		{"caps at 600", 590, []inc{tiny, tiny, tiny}, 600, true},
		{"already at the cap: nothing", 600, three, 0, false},
		{"floor of 120", 30, three, 120, true},
		{"two short incidents are not enough", 60, []inc{short, short}, 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, ok := suggestConfirmation(&target{key: "check:9", current: tt.current, own: tt.own})
			if ok != tt.ok || (ok && s.Proposed != tt.proposed) {
				t.Errorf("got (%v, %v), want proposed %v ok %v", s.Proposed, ok, tt.proposed, tt.ok)
			}
		})
	}
}

func TestThresholdValueDirection(t *testing.T) {
	own := []inc{
		{opened: at("11-01 10:00"), resolved: ptrT(at("11-01 10:01")), recovered: true},
		{opened: at("11-02 10:00"), resolved: ptrT(at("11-02 10:01")), recovered: true},
		{opened: at("11-03 10:00"), resolved: ptrT(at("11-03 10:01")), recovered: true},
	}
	up, ok := suggestThreshold(&target{threshold: true, key: "threshold:1", current: 1200, op: ">", value: 80, own: own})
	if !ok || up.Proposed != 88 {
		t.Errorf("> : got %v %v, want 88", up.Proposed, ok)
	}
	down, ok := suggestThreshold(&target{threshold: true, key: "threshold:1", current: 1200, op: "<", value: 20, own: own})
	if !ok || down.Proposed != 18 {
		t.Errorf("< : got %v %v, want 18", down.Proposed, ok)
	}
}

func TestKeyOf(t *testing.T) {
	for root, want := range map[string]struct {
		key   string
		blips bool
	}{
		"check:3":          {"check:3", false},
		"check:3/blips":    {"check:3", true},
		"host:web":         {"host:web", false},
		"host:web/blips":   {"host:web", true},
		"threshold:7/ab12": {"threshold:7", false},
	} {
		if k, b := keyOf(root); k != want.key || b != want.blips {
			t.Errorf("keyOf(%q) = %q, %v", root, k, b)
		}
	}
}

func ptr(n int) *int              { return &n }
func ptrT(t time.Time) *time.Time { return &t }

// A percentage cannot pass 100: 95 raised by a tenth would be a limit that never fires.
func TestPercentThresholdIsNeverProposedAbove100(t *testing.T) {
	own := []inc{
		{opened: at("11-01 10:00"), resolved: ptrT(at("11-01 10:01")), recovered: true},
		{opened: at("11-02 10:00"), resolved: ptrT(at("11-02 10:01")), recovered: true},
		{opened: at("11-03 10:00"), resolved: ptrT(at("11-03 10:01")), recovered: true},
	}
	if s, ok := suggestThreshold(&target{threshold: true, key: "threshold:1", current: 900, op: ">", value: 95, percent: true, own: own}); ok {
		t.Errorf("95 percent: proposed %v", s.Proposed)
	}
	if s, ok := suggestThreshold(&target{threshold: true, key: "threshold:1", current: 900, op: ">", value: 85, percent: true, own: own}); !ok || s.Proposed != 93.5 {
		t.Errorf("85 percent: %v %v, want 93.5", s.Proposed, ok)
	}
}
