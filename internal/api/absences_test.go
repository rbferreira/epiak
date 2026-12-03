// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"net/url"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/absence"
	"github.com/rbferreira/epiak/internal/inventory"
)

// TestEpiaksOwnHost (spec 111): the host whose agent runs on the server's machine is Epiak's own;
// its page says so, and its report counts an unclean absence as down. Another host's report counts
// the same absence as not measured.
func TestEpiaksOwnHost(t *testing.T) {
	e, admin, _ := liveEnv(t)
	ctx := context.Background()
	e.api.MachineID = "0f1e2d3c4b5a69788796a5b4c3d2e1f0"
	e.expect(admin.do("POST", "/hosts", map[string]any{"name": "web1", "address": "192.0.2.10"}), 201, "")
	e.expect(admin.do("POST", "/hosts", map[string]any{"name": "pve1", "address": "192.0.2.11"}), 201, "")
	if _, err := e.api.Inventory.SetAgentIdentity(ctx, "pve1", inventory.AgentIdentity{MachineID: e.api.MachineID}); err != nil {
		t.Fatal(err)
	}
	now := e.clock.Now()
	if err := absence.Record(ctx, e.api.DB, absence.Absence{Start: now.Add(time.Minute), End: now.Add(time.Hour), How: absence.Unclean}); err != nil {
		t.Fatal(err)
	}
	q := url.Values{"from": {now.Add(-time.Hour).Format(time.RFC3339)}, "to": {now.Add(2 * time.Hour).Format(time.RFC3339)}}
	report := func(host string) map[string]any {
		t.Helper()
		q.Set("host", host)
		r := admin.do("GET", "/availability?"+q.Encode(), nil)
		e.expect(r, 200, "")
		return r.body
	}
	own := report("pve1")
	if own["epiak_host"] != true || own["down_s"] != float64(59*60) || own["away_s"] != float64(0) {
		t.Errorf("Epiak's own host: %v", own)
	}
	if abs := own["absences"].([]any); len(abs) != 1 || abs[0].(map[string]any)["down"] != true || abs[0].(map[string]any)["how"] != "unclean" {
		t.Errorf("Epiak's own host's absences: %v", own["absences"])
	}
	other := report("web1")
	if other["epiak_host"] != false || other["down_s"] != float64(0) || other["away_s"] != float64(59*60) {
		t.Errorf("another host: %v", other)
	}
	page := func(host string) any {
		t.Helper()
		r := admin.do("GET", "/hosts/"+host, nil)
		e.expect(r, 200, "")
		return r.body["epiak_runs_here"]
	}
	if page("pve1") != true || page("web1") != nil {
		t.Errorf("epiak_runs_here: pve1 %v, web1 %v", page("pve1"), page("web1"))
	}
	e.api.MachineID = "" // a server with no machine-id has no own host
	if page("pve1") != nil || report("pve1")["epiak_host"] != false {
		t.Error("an own host with no machine-id on the server")
	}
}
