// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package incident

import (
	"fmt"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/inventory"
)

// Spec 042: the Nth incident of one object inside the window opens one level higher.

func escalationEnv(t *testing.T, sev string, count int, window time.Duration) *env {
	t.Helper()
	n := recSvc(0)
	n.Severity = sev
	e := newEnv(t, n)
	s := DefaultSettings
	s.EscalationCount, s.EscalationWindow = count, window
	if err := e.eng.Reload(ctx, e.nodes, s); err != nil {
		t.Fatal(err)
	}
	return e
}

// cycle opens an incident of check:1 and closes it, gap later.
func (e *env) cycle(gap time.Duration) {
	e.clk.Advance(gap)
	e.report(true, "check:1")
	e.clk.Advance(10 * time.Second)
	e.report(false, "check:1")
}

func (e *env) severities() string {
	e.t.Helper()
	rows, err := e.db.Read().Query(`SELECT severity FROM incidents ORDER BY id`)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var s string
		_ = rows.Scan(&s)
		out = append(out, s)
	}
	return fmt.Sprint(out)
}

func (e *env) escalatedEvents() []string {
	e.t.Helper()
	rows, err := e.db.Read().Query(`SELECT detail FROM incident_events WHERE kind = 'escalated' ORDER BY id`)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var s string
		_ = rows.Scan(&s)
		out = append(out, s)
	}
	return out
}

func TestEscalationRaisesTheThirdIncidentOneLevel(t *testing.T) {
	cases := []struct {
		name, sev, want string
	}{
		{"high to critical", inventory.High, "[high high critical]"},
		{"medium to high", inventory.Medium, "[medium medium high]"},
		{"info stays info (panel only)", inventory.Info, "[info info info]"},
		{"critical stays", inventory.Critical, "[critical critical critical]"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := escalationEnv(t, c.sev, 3, 24*time.Hour)
			for i := 0; i < 3; i++ {
				e.cycle(time.Hour)
			}
			if got := e.severities(); got != c.want {
				t.Errorf("severities %s, want %s", got, c.want)
			}
		})
	}
}

func TestEscalationLeavesATimelineEntry(t *testing.T) {
	e := escalationEnv(t, inventory.High, 3, 24*time.Hour)
	for i := 0; i < 3; i++ {
		e.cycle(time.Hour)
	}
	got := e.escalatedEvents()
	want := `{"count":3,"from":"high","to":"critical","window_s":86400}`
	if len(got) != 1 || got[0] != want {
		t.Errorf("escalated events %v, want [%s]", got, want)
	}
	// the notification of the raised incident carries the raised severity
	if k := e.sent.kinds(); len(k) < 3 {
		t.Errorf("notifications %v", k)
	}
}

func TestEscalationIsOffByDefault(t *testing.T) {
	e := newEnv(t, recSvc(0)) // DefaultSettings
	for i := 0; i < 4; i++ {
		e.cycle(time.Hour)
	}
	if got := e.severities(); got != "[high high high high]" {
		t.Errorf("severities %s", got)
	}
	if ev := e.escalatedEvents(); len(ev) != 0 {
		t.Errorf("escalated events %v", ev)
	}
}

func TestEscalationCountsOnlyInsideTheWindow(t *testing.T) {
	e := escalationEnv(t, inventory.Medium, 3, 2*time.Hour)
	e.cycle(time.Hour)
	e.cycle(90 * time.Minute) // the first is 90 min back: inside; this is the 2nd
	e.cycle(90 * time.Minute) // the first is 3 h back, outside: only two count
	e.cycle(10 * time.Hour)   // alone in the window
	if got := e.severities(); got != "[medium medium medium medium]" {
		t.Errorf("severities %s", got)
	}
	e.cycle(30 * time.Minute)
	e.cycle(30 * time.Minute)
	if got := e.severities(); got != "[medium medium medium medium medium high]" {
		t.Errorf("severities %s", got)
	}
}

func TestEscalationCountsIncidentsOfThatObjectOnly(t *testing.T) {
	a, b := recSvc(0), recSvc(0)
	b.Key, b.Name = "check:2", "web2/svc2"
	e := newEnv(t, a, b)
	s := DefaultSettings
	s.EscalationCount = 2
	if err := e.eng.Reload(ctx, e.nodes, s); err != nil {
		t.Fatal(err)
	}
	e.cycle(time.Hour) // check:1
	e.clk.Advance(time.Hour)
	e.report(true, "check:2")
	e.clk.Advance(10 * time.Second)
	e.report(false, "check:2")
	if got := e.severities(); got != "[high high]" {
		t.Errorf("severities %s", got)
	}
	e.cycle(time.Hour) // second of check:1
	if got := e.severities(); got != "[high high critical]" {
		t.Errorf("severities %s", got)
	}
}
