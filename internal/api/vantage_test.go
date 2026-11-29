// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"slices"
	"testing"
)

// TestVantageHostsSetting: the hosts that are Epiak's path to the network are saved through the
// settings, listed back, cleared with an empty list, and refused when they are not host names
// (spec 019, FR-005).
func TestVantageHostsSetting(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	patch := func(body map[string]any) resp {
		t.Helper()
		return a.do("PATCH", "/settings", body, "If-Match", versionOf(a.do("GET", "/settings", nil)))
	}
	if s, _ := e.api.Settings.Get(context.Background()); len(s.VantageHosts) != 0 {
		t.Fatalf("default vantage_hosts %v", s.VantageHosts)
	}
	e.expect(patch(map[string]any{"vantage_hosts": []string{"gateway", "internet"}}), 200, "")
	if s, _ := e.api.Settings.Get(context.Background()); !slices.Equal(s.VantageHosts, []string{"gateway", "internet"}) {
		t.Errorf("saved vantage_hosts %v", s.VantageHosts)
	}
	e.expect(patch(map[string]any{"vantage_hosts": []string{"Not A Host"}}), 400, "")
	e.expect(patch(map[string]any{"vantage_hosts": []string{"gateway", "gateway"}}), 400, "")
	if s, _ := e.api.Settings.Get(context.Background()); !slices.Equal(s.VantageHosts, []string{"gateway", "internet"}) {
		t.Errorf("a refused value changed vantage_hosts: %v", s.VantageHosts)
	}
	e.expect(patch(map[string]any{"vantage_hosts": []string{}}), 200, "")
	if s, _ := e.api.Settings.Get(context.Background()); len(s.VantageHosts) != 0 {
		t.Errorf("cleared vantage_hosts %v", s.VantageHosts)
	}
}
