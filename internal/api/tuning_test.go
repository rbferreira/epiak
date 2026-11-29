// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/db"
)

// TestTuning covers the route of spec 057: it answers every role with the rule constants and the
// list (empty when nothing needs tuning), and it writes nothing. The rules are tested in
// internal/tuning.
func TestTuning(t *testing.T) {
	e, admin, _ := liveEnv(t)
	now := e.clock.Now()

	// Three short failures of a threshold on one series: a suggestion of a longer duration.
	if err := e.api.DB.Write(context.Background(), func(tx *sql.Tx) error {
		if _, err := tx.Exec(`INSERT INTO thresholds (id, package, name, expr, op, value, for_s, severity, default_value, default_for_s, default_severity)
			VALUES (9, 'host', 'memory', 'm', '>', 90, 300, 'high', 90, 300, 'high')`); err != nil {
			return err
		}
		for i := 0; i < 3; i++ {
			opened := now.Add(-time.Duration(i+1) * time.Hour)
			if _, err := tx.Exec(`INSERT INTO incidents (root, root_name, severity, state, opened_at, resolved_at, resolution)
				VALUES ('threshold:9/abc', 'memory', 'high', 'resolved', ?, ?, 'recovered')`,
				db.FormatTime(opened), db.FormatTime(opened.Add(time.Minute))); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	r := admin.do("GET", "/insights/tuning", nil)
	e.expect(r, 200, "")
	rules := r.body["rules"].(map[string]any)
	if rules["window_s"] != float64(30*24*3600) || rules["short_s"] != float64(600) {
		t.Errorf("rules = %v", rules)
	}
	list := r.body["suggestions"].([]any)
	if len(list) != 1 {
		t.Fatalf("suggestions = %v", list)
	}
	s := list[0].(map[string]any)
	if s["kind"] != "threshold_duration" || s["proposed"] != float64(600) || s["avoided"] != float64(3) {
		t.Errorf("suggestion = %v", s)
	}
}
