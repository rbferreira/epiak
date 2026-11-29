// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package thresholds

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/incident"
	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/query"
)

func TestRuleValidation(t *testing.T) {
	base := Rule{Name: "Load", Expr: "node_load1 > 8", ForS: 60, Severity: inventory.High}
	cases := map[string]func(*Rule){
		"empty name":     func(r *Rule) { r.Name = "  " },
		"pipe in name":   func(r *Rule) { r.Name = "a|b" },
		"empty expr":     func(r *Rule) { r.Expr = "" },
		"negative for":   func(r *Rule) { r.ForS = -1 },
		"long for":       func(r *Rule) { r.ForS = 86401 },
		"bad severity":   func(r *Rule) { r.Severity = "urgent" },
		"bad label name": func(r *Rule) { r.Labels = map[string]string{"1x": "y"} },
		"too many labels": func(r *Rule) {
			r.Labels = map[string]string{"a": "", "b": "", "c": "", "d": "", "e": "", "f": "", "g": "", "h": "", "i": "", "j": "", "k": ""}
		},
	}
	for name, mutate := range cases {
		r := base
		mutate(&r)
		if err := r.Validate(); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", name, err)
		}
	}
	r := base
	r.Name = "  Load  "
	if err := r.Validate(); err != nil || r.Name != "Load" || r.Labels == nil {
		t.Errorf("valid rule: err = %v, rule = %+v", err, r)
	}
}

func TestRuleStore(t *testing.T) {
	ev, _, _, _ := newEnv(t)
	st := ev.Store
	r, err := st.CreateRule(ctx, Rule{Name: "Load", Expr: "node_load1 > 8", Severity: inventory.High, Enabled: true,
		Labels: map[string]string{"team": "infra"}})
	if err != nil || r.ID == 0 || r.Version != 1 || r.Labels["team"] != "infra" {
		t.Fatalf("create: %+v, %v", r, err)
	}
	if _, err := st.CreateRule(ctx, Rule{Name: "Load", Expr: "up == 0", Severity: inventory.High}); !errors.Is(err, ErrNameTaken) {
		t.Errorf("same name: %v", err)
	}
	stale := r
	r.Expr, r.Enabled = "node_load1 > 9", false
	up, err := st.UpdateRule(ctx, r)
	if err != nil || up.Expr != "node_load1 > 9" || up.Enabled || up.Version != 2 {
		t.Fatalf("update: %+v, %v", up, err)
	}
	if _, err := st.UpdateRule(ctx, stale); !errors.Is(err, ErrVersionConflict) {
		t.Errorf("stale update: %v", err)
	}
	other, _ := st.CreateRule(ctx, Rule{Name: "Other", Expr: "up == 0", Severity: inventory.Medium, Enabled: true})
	other.Name = "Load"
	if _, err := st.UpdateRule(ctx, other); !errors.Is(err, ErrNameTaken) {
		t.Errorf("rename onto a name: %v", err)
	}
	if err := st.DeleteRule(ctx, r.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Rule(ctx, r.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleted: %v", err)
	}
	if err := st.DeleteRule(ctx, r.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("delete twice: %v", err)
	}
	if rules, _ := st.Rules(ctx); len(rules) != 1 || rules[0].Name != "Other" {
		t.Errorf("rules = %+v", rules)
	}
}

func TestRuleEvaluation(t *testing.T) {
	ev, q, eng, clk := newEnv(t)
	r, err := ev.Store.CreateRule(ctx, Rule{Name: "Load", Expr: "node_load1 > 8", ForS: 60, Severity: inventory.High, Enabled: true,
		Labels: map[string]string{"team": "infra"}})
	if err != nil {
		t.Fatal(err)
	}
	onHost := map[string]string{"host": "web1", "job": "agent", "mountpoint": "/"}
	key := ruleKey(r.ID, onHost)
	if !strings.HasPrefix(key, "threshold:r") || !strings.HasPrefix(key, incident.SelfAppearing) {
		t.Fatalf("key = %s", key)
	}
	q.set(r.Expr, query.Sample{Labels: onHost, Value: 9.5})

	step(ev, clk, 30*time.Second)
	if eng.state(key) != "" && eng.state(key) != "ok" {
		t.Fatalf("before the duration: %s", eng.state(key))
	}
	n := eng.nodes[key]
	if n.Host != "web1" || len(n.Parents) != 1 || n.Parents[0] != "host:web1" || n.Severity != inventory.High {
		t.Errorf("node = %+v", n)
	}
	if n.Name != "Load · web1 · mountpoint=/ · team=infra" {
		t.Errorf("name = %q", n.Name)
	}
	step(ev, clk, 60*time.Second)
	if eng.state(key) != "failing" {
		t.Fatalf("after the duration: %s", eng.state(key))
	}
	if last := eng.reports[len(eng.reports)-1]; last.reason != "@rule_match|9.50" {
		t.Errorf("reason = %q", last.reason)
	}

	// The expression stops returning the series: recovered at once, no margin, no "no data".
	q.set(r.Expr)
	step(ev, clk, 30*time.Second)
	if got := eng.forgot[key]; got != incident.Recovered {
		t.Errorf("forgot = %q, want recovered", got)
	}
}

func TestRuleStandaloneAndDisabled(t *testing.T) {
	ev, q, eng, clk := newEnv(t)
	r, _ := ev.Store.CreateRule(ctx, Rule{Name: "Probe", Expr: "probe_failed", Severity: inventory.Medium, Enabled: true})
	lbl := map[string]string{"instance": "192.0.2.50:9100"}
	key := ruleKey(r.ID, lbl)
	q.set(r.Expr, query.Sample{Labels: lbl, Value: 1})
	step(ev, clk, 30*time.Second)
	if eng.state(key) != "failing" {
		t.Fatalf("a rule with no duration opens at once: %q", eng.state(key))
	}
	if n := eng.nodes[key]; n.Host != "" || len(n.Parents) != 0 || n.Name != "Probe · 192.0.2.50:9100" {
		t.Errorf("standalone node = %+v", n)
	}
	r.Enabled = false
	if _, err := ev.Store.UpdateRule(ctx, r); err != nil {
		t.Fatal(err)
	}
	step(ev, clk, 30*time.Second)
	if eng.forgot[key] != incident.Removed {
		t.Errorf("disabled: forgot = %q", eng.forgot[key])
	}
}

func TestRuleKeepsIncidentWhenTheQueryFails(t *testing.T) {
	ev, q, eng, clk := newEnv(t)
	r, _ := ev.Store.CreateRule(ctx, Rule{Name: "Probe", Expr: "probe_failed", Severity: inventory.Medium, Enabled: true})
	lbl := map[string]string{"host": "web1"}
	key := ruleKey(r.ID, lbl)
	q.set(r.Expr, query.Sample{Labels: lbl, Value: 1})
	step(ev, clk, 30*time.Second)
	ev.Query = failing{}
	step(ev, clk, 120*time.Second)
	if _, gone := eng.forgot[key]; gone || eng.state(key) != "failing" {
		t.Errorf("a failed query changed the incident: forgot=%v state=%s", eng.forgot, eng.state(key))
	}
}

type failing struct{}

func (failing) Vector(_ context.Context, _ string, _ time.Time) ([]query.Sample, error) {
	return nil, errors.New("timeout")
}
