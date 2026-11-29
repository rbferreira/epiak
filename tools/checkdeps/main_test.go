// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os/exec"
	"strings"
	"testing"
)

func TestCheckFindsEachCrossing(t *testing.T) {
	m := module
	pkgs := []pkg{
		{ImportPath: m + "/cmd/epiak", Deps: []string{"fmt", m + "/internal/api", m + "/internal/agent/conn"}},
		{ImportPath: m + "/internal/agent/conn", Deps: []string{"net/http", m + "/internal/agentproto", m + "/internal/db"}},
		{ImportPath: m + "/cmd/epiak-agent", Deps: []string{"modernc.org/sqlite"}},
		{ImportPath: m + "/internal/agentproto", Deps: []string{"encoding/json", "golang.org/x/net/http2"}},
		{ImportPath: m + "/internal/agent/runner", Imports: []string{"github.com/prometheus/node_exporter/collector"}},
		{ImportPath: m + "/internal/notify", Deps: []string{"github.com/prometheus/node_exporter/collector"}},
		// Allowed.
		{ImportPath: m + "/internal/agent/collect", Imports: []string{"github.com/prometheus/node_exporter/collector"},
			Deps: []string{"github.com/prometheus/node_exporter/collector"}},
		{ImportPath: m + "/internal/agentsrv", Deps: []string{m + "/internal/agentproto", m + "/internal/store"}},
		{ImportPath: m + "/bench/agentsim", Deps: []string{m + "/internal/agent/conn", m + "/internal/api"}},
		{ImportPath: m + "/internal/agentca", Deps: []string{m + "/internal/agentcafoo"}},
	}
	got := check(pkgs)
	want := []string{
		m + "/cmd/epiak-agent: depends on modernc.org/sqlite",
		m + "/cmd/epiak: depends on " + m + "/internal/agent/conn",
		m + "/internal/agent/conn: depends on " + m + "/internal/db",
		m + "/internal/agent/runner: imports github.com/prometheus/node_exporter/collector",
		m + "/internal/agentproto: imports golang.org/x/net/http2",
		m + "/internal/notify: depends on github.com/prometheus/node_exporter/collector",
	}
	if len(got) != len(want) {
		t.Fatalf("got %d violations, want %d:\n%s", len(got), len(want), strings.Join(got, "\n"))
	}
	for i := range want {
		if !strings.HasPrefix(got[i], want[i]) {
			t.Errorf("violation %d = %q, want prefix %q", i, got[i], want[i])
		}
	}
}

// TestModule runs the check over the real module, so a crossing fails the tests in CI.
func TestModule(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not in PATH")
	}
	pkgs, err := list("../..")
	if err != nil {
		t.Fatal(err)
	}
	if len(pkgs) < 20 {
		t.Fatalf("only %d packages listed", len(pkgs))
	}
	if v := check(pkgs); len(v) > 0 {
		t.Errorf("boundaries crossed:\n%s", strings.Join(v, "\n"))
	}
}
