// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package configio

import (
	"errors"
	"strings"
	"testing"

	"github.com/rbferreira/epiak/internal/thresholds"
)

func TestRulesRoundTrip(t *testing.T) {
	s := newMonitoringService(t)
	if _, err := s.Thresholds.CreateRule(ctx, thresholds.Rule{Name: "High load", Expr: `node_load1 > 8`, ForS: 120, Severity: "high",
		Labels: map[string]string{"team": "infra"}, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Thresholds.CreateRule(ctx, thresholds.Rule{Name: "Paused", Expr: `up == 0`, Severity: "info"}); err != nil {
		t.Fatal(err)
	}
	raw, err := s.Export(ctx)
	if err != nil {
		t.Fatal(err)
	}
	out := string(raw)
	for _, want := range []string{"rules:", "High load:", "expr: node_load1 > 8", "for_s: 120", "team: infra", "Paused:", "enabled: false"} {
		if !strings.Contains(out, want) {
			t.Errorf("export lacks %q:\n%s", want, out)
		}
	}
	if d, err := s.Preview(ctx, raw, true); err != nil || !empty(d) {
		t.Fatalf("round trip: %+v %v", d, err)
	}

	fresh := newMonitoringService(t)
	d, err := fresh.Preview(ctx, raw, false)
	if err != nil || len(d.Added) < 2 {
		t.Fatalf("into a fresh server: %+v %v", d, err)
	}
	if _, err := fresh.Apply(ctx, raw, false, d.Hash); err != nil {
		t.Fatal(err)
	}
	rules, _ := fresh.Thresholds.Rules(ctx)
	if len(rules) != 2 || rules[0].Name != "High load" || rules[0].Labels["team"] != "infra" || rules[1].Enabled {
		t.Fatalf("imported rules: %+v", rules)
	}

	// An edit is shown as a change, then applied; a rule left out goes only when asked.
	edited := []byte(strings.Replace(out, "for_s: 120", "for_s: 300", 1))
	d, err = fresh.Preview(ctx, edited, false)
	if err != nil || len(d.Changed) != 1 || d.Changed[0].Kind != "rule" || d.Changed[0].Name != "High load" {
		t.Fatalf("edit: %+v %v", d, err)
	}
	if _, err := fresh.Apply(ctx, edited, false, d.Hash); err != nil {
		t.Fatal(err)
	}
	if r, _ := fresh.Thresholds.Rules(ctx); r[0].ForS != 300 {
		t.Errorf("for_s = %d", r[0].ForS)
	}
}

func TestRuleInFileIsValidated(t *testing.T) {
	s := newMonitoringService(t)
	raw, _ := s.Export(ctx)
	bad := append(raw, []byte("rules:\n  Broken:\n    expr: up == 0\n    severity: loud\n")...)
	if _, err := s.Preview(ctx, bad, false); !errors.Is(err, ErrValidation) {
		t.Errorf("bad severity: %v", err)
	}
}
