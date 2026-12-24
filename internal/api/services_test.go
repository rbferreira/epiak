// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"testing"

	"github.com/rbferreira/epiak/internal/agentproto"
	"github.com/rbferreira/epiak/internal/inventory"
)

// Spec 118: a host's services with the open incident of a failed one, leaving one out and bringing
// it back (an operator's write, audited, a token's too), and what a viewer may not do.
func TestHostServicesAndLeavingOneOut(t *testing.T) {
	e, admin, eng := liveEnv(t)
	e.expect(admin.do("POST", "/hosts", map[string]any{"name": "nas1", "address": "192.0.2.10"}), 201, "")
	e.expect(admin.do("GET", "/hosts/nobody/services", nil), 404, "")
	r := admin.do("GET", "/hosts/nas1/services", nil)
	e.expect(r, 200, "")
	if r.body["has_report"] != false || len(r.body["services"].([]any)) != 0 {
		t.Fatalf("a host whose agent sent no list: %v", r.body)
	}

	// FR-010: the choice can be made before any list, from the incident's page.
	operator := e.as("operator")
	path := "/hosts/nas1/services/backup.service/watched"
	e.expect(operator.do("PUT", path, map[string]any{"watched": false}), 204, "")
	e.expect(operator.do("PUT", path, map[string]any{"watched": false}), 204, "") // already so: no second entry
	if err := e.api.Services.Save(t.Context(), "nas1", &agentproto.ServiceReport{Version: agentproto.ServiceReportVersion, Services: []agentproto.Service{
		{Unit: "backup.service", State: "failed"}, {Unit: "nginx.service", State: "failed"}, {Unit: "sshd.service", State: "active"},
		{Unit: "certbot.service", State: "inactive", Scheduled: true}}}); err != nil {
		t.Fatal(err)
	}
	key := "threshold:99/abc"
	eng.Ensure(inventory.Node{Key: key, Name: "@linux_unit_failed|nas1|nginx.service", Parents: []string{"host:nas1"}, Severity: inventory.High, Host: "nas1", Quiet: true})
	eng.Report(key, true, "@x", e.clock.Now())

	r = admin.do("GET", "/hosts/nas1/services", nil)
	e.expect(r, 200, "")
	list := r.body["services"].([]any)
	if r.body["has_report"] != true || len(list) != 4 {
		t.Fatalf("services: %v", r.body)
	}
	backup, nginx, certbot := list[0].(map[string]any), list[1].(map[string]any), list[3].(map[string]any)
	if backup["unit"] != "backup.service" || backup["watched"] != false || backup["unwatched_by"] == nil || backup["incident"] != nil {
		t.Errorf("backup: %v", backup)
	}
	if nginx["watched"] != true || nginx["incident"] == nil || certbot["scheduled"] != true {
		t.Errorf("nginx %v, certbot %v", nginx, certbot)
	}

	viewer := e.as("viewer")
	e.expect(viewer.do("GET", "/hosts/nas1/services", nil), 200, "")
	e.expect(viewer.do("PUT", path, map[string]any{"watched": true}), 403, "")
	e.expect(operator.do("PUT", path, map[string]any{}), 400, "")
	e.expect(operator.do("PUT", "/hosts/nas1/services/a%20sentence/watched", map[string]any{"watched": false}), 400, "")
	e.expect(operator.do("PUT", "/hosts/nobody/services/backup.service/watched", map[string]any{"watched": false}), 404, "")
	e.expect(operator.do("PUT", path, map[string]any{"watched": true}), 204, "")
	if b := admin.do("GET", "/hosts/nas1/services", nil).body["services"].([]any)[0].(map[string]any); b["watched"] != true {
		t.Errorf("brought back: %v", b)
	}
	for action, want := range map[string]int{"service.unwatch": 1, "service.watch": 1} {
		au := admin.do("GET", "/audit?action="+action, nil)
		e.expect(au, 200, "")
		if len(au.list) != want {
			t.Errorf("%s: %v", action, au.list)
			continue
		}
		if d := au.list[0].(map[string]any); d["object"] != "host:nas1" {
			t.Errorf("%s: %v", action, d)
		}
	}
}
