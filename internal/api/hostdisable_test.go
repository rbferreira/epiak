// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"fmt"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/auth"
)

// Spec 020: disabling a host from its page, and bulk agreeing with it.

type reporter interface {
	Report(string, bool, string, time.Time)
}

// openSiteIncident opens an incident on web1's check.
func openSiteIncident(e *env, ids map[string]int64) string {
	eng := e.api.Engine.(reporter)
	key := fmt.Sprintf("check:%d", ids["site"])
	for range 8 {
		e.clock.Advance(10 * time.Second)
		eng.Report(key, true, "bad status", e.clock.Now())
	}
	return key
}

func TestDisableAHostFromItsPage(t *testing.T) {
	e, a, ids := bulkFixture(t)
	key := openSiteIncident(e, ids)
	if r := a.do("GET", "/incidents?state=open", nil); len(r.list) != 1 {
		t.Fatalf("open incidents: %v", r.list)
	}
	web := a.do("GET", "/hosts/web1", nil)
	if web.body["disabled"] != false || web.body["stopped_normal"] != false {
		t.Fatalf("defaults: %v", web.body)
	}

	// The same permission as editing the host: administrators only.
	for _, role := range []string{"viewer", "operator"} {
		e.expect(a.do("POST", "/users", map[string]any{"username": role, "password": newPassword, "role": role}), 201, "")
		c := e.client()
		e.expect(c.login(role, newPassword), 200, "")
		e.expect(c.do("PATCH", "/hosts/web1", map[string]any{"disabled": true}, "If-Match", versionOf(web)), 403, "forbidden")
	}

	r := a.do("PATCH", "/hosts/web1", map[string]any{"disabled": true}, "If-Match", versionOf(web))
	e.expect(r, 200, "")
	if r.body["disabled"] != true || r.body["state"] != "disabled" {
		t.Fatalf("after disabling: %v", r.body)
	}
	if g := a.do("GET", "/hosts/web1", nil); g.body["disabled"] != true || g.body["state"] != "disabled" {
		t.Errorf("get: %v", g.body)
	}

	// The open incident closed, with a closing line that names who did it; history stays.
	if r := a.do("GET", "/incidents?state=open", nil); len(r.list) != 0 {
		t.Fatalf("still open: %v", r.list)
	}
	closed := a.do("GET", "/incidents?state=resolved", nil)
	if len(closed.list) != 1 || closed.list[0].(map[string]any)["resolution"] != "disabled" {
		t.Fatalf("resolved: %v", closed.list)
	}
	id := int64(closed.list[0].(map[string]any)["id"].(float64))
	inc := a.do("GET", fmt.Sprintf("/incidents/%d", id), nil)
	var line map[string]any
	for _, ev := range inc.body["timeline"].([]any) {
		if m := ev.(map[string]any); m["kind"] == "resolved" {
			line = m
		}
	}
	d, _ := line["detail"].(map[string]any)
	if line == nil || d["resolution"] != "disabled" || d["by"] != auth.DefaultAdminName {
		t.Errorf("closing line: %v", line)
	}

	// Nothing raises while it is disabled, and the checks are still there, enabled in themselves.
	eng := e.api.Engine.(reporter)
	for range 8 {
		e.clock.Advance(10 * time.Second)
		eng.Report(key, true, "bad status", e.clock.Now())
	}
	if r := a.do("GET", "/incidents?state=open", nil); len(r.list) != 0 {
		t.Errorf("an incident opened on a disabled host: %v", r.list)
	}
	if c := a.do("GET", fmt.Sprintf("/checks/%d", ids["site"]), nil); c.body["enabled"] != true || c.body["state"] != "disabled" {
		t.Errorf("check: %v", c.body)
	}

	// The overview lists it and counts it apart: neither up nor down.
	ov := a.do("GET", "/overview", nil)
	counts := ov.body["counts"].(map[string]any)
	if counts["disabled"] != float64(1) || counts["down"] != float64(0) {
		t.Errorf("counts: %v", counts)
	}
	found := false
	for _, o := range ov.body["objects"].([]any) {
		if m := o.(map[string]any); m["name"] == "web1" {
			found = m["state"] == "disabled"
		}
	}
	if !found {
		t.Errorf("web1 not listed as disabled: %v", ov.body["objects"])
	}

	// Audit: an ordinary host.update that says what changed and by whom.
	au := a.do("GET", "/audit?action=host.update", nil)
	var entry map[string]any
	for _, x := range au.list {
		if m := x.(map[string]any); m["object"] == "host:web1" {
			entry = m
		}
	}
	det, _ := entry["detail"].(map[string]any)
	if entry == nil || entry["actor_name"] != auth.DefaultAdminName || det["disabled"] != true {
		t.Errorf("audit: %v", entry)
	}

	// Enabling goes the same way.
	r = a.do("PATCH", "/hosts/web1", map[string]any{"disabled": false}, "If-Match", versionOf(r))
	e.expect(r, 200, "")
	if r.body["disabled"] != false || r.body["state"] != "unknown" {
		t.Errorf("after enabling: %v", r.body)
	}
}

func TestStoppedNormalIsAFlagOnTheHost(t *testing.T) {
	e, a, _ := bulkFixture(t)
	web := a.do("GET", "/hosts/db1", nil)
	r := a.do("PATCH", "/hosts/db1", map[string]any{"stopped_normal": true}, "If-Match", versionOf(web))
	e.expect(r, 200, "")
	if r.body["stopped_normal"] != true || r.body["disabled"] != false || r.body["state"] == "disabled" {
		t.Errorf("host: %v", r.body)
	}
	// Changing something else does not undo it.
	r = a.do("PATCH", "/hosts/db1", map[string]any{"labels": map[string]string{"a": "b"}}, "If-Match", versionOf(r))
	if r.body["stopped_normal"] != true {
		t.Errorf("after a label change: %v", r.body)
	}
}

// Bulk and the page set the same flag with the same effects.
func TestBulkAndTheHostPageAgree(t *testing.T) {
	e, a, ids := bulkFixture(t)
	key := openSiteIncident(e, ids)

	preview := a.do("POST", "/bulk", map[string]any{"action": "disable", "dry_run": true, "objects": []string{"host:web1", key, "host:db1"}})
	e.expect(preview, 200, "")
	items := bulkItems(preview)
	if items[key]["reason"] != "with_host" {
		t.Errorf("the check selected with its host: %v", items[key])
	}
	web := items["host:web1"]["takes"].(map[string]any)
	if inc, _ := web["incidents"].([]any); len(inc) != 1 {
		t.Errorf("the preview lists what closes: %v", web)
	}
	if _, has := web["checks"]; has {
		t.Errorf("a host's checks are not switched off any more: %v", web)
	}
	if g := a.do("GET", "/hosts/web1", nil); g.body["disabled"] != false {
		t.Fatal("the preview changed something")
	}

	e.expect(a.do("POST", "/bulk", map[string]any{"action": "disable", "objects": []string{"host:web1", key, "host:db1"}}), 200, "")
	for _, h := range []string{"web1", "db1"} {
		g := a.do("GET", "/hosts/"+h, nil)
		if g.body["disabled"] != true || g.body["state"] != "disabled" {
			t.Errorf("%s after bulk: %v", h, g.body)
		}
		for _, c := range a.do("GET", "/checks?host="+h, nil).list {
			if c.(map[string]any)["enabled"] != true {
				t.Errorf("bulk switched a check off: %v", c)
			}
		}
	}
	closed := a.do("GET", "/incidents?state=resolved", nil)
	if len(closed.list) != 1 || closed.list[0].(map[string]any)["resolution"] != "disabled" {
		t.Errorf("resolved: %v", closed.list)
	}
	// The audit entry is the single action's, marked bulk.
	n := 0
	for _, x := range a.do("GET", "/audit?action=host.update", nil).list {
		m := x.(map[string]any)
		if d, _ := m["detail"].(map[string]any); d["bulk"] == true && d["disabled"] == true {
			n++
		}
	}
	if n != 2 {
		t.Errorf("bulk host.update entries: %d, want 2", n)
	}
	// Again: nothing to change. Enabling brings both back, and checks off on their own stay off.
	r := a.do("POST", "/bulk", map[string]any{"action": "disable", "objects": []string{"host:web1"}})
	if i := bulkItems(r); i["host:web1"]["reason"] != "unchanged" {
		t.Errorf("second disable: %v", i)
	}
	r = a.do("POST", "/bulk", map[string]any{"action": "enable", "objects": []string{"host:web1", "host:db1", "host:router"}})
	i := bulkItems(r)
	if i["host:router"]["reason"] != "unchanged" || i["host:web1"]["status"] != "apply" {
		t.Errorf("enable: %v", i)
	}
	for _, h := range []string{"web1", "db1"} {
		if g := a.do("GET", "/hosts/"+h, nil); g.body["disabled"] != false {
			t.Errorf("%s still disabled: %v", h, g.body)
		}
	}

	// A single disable gives the same host as bulk did.
	g := a.do("GET", "/hosts/router", nil)
	e.expect(a.do("PATCH", "/hosts/router", map[string]any{"disabled": true}, "If-Match", versionOf(g)), 200, "")
	if g := a.do("GET", "/hosts/router", nil); g.body["disabled"] != true || g.body["state"] != "disabled" {
		t.Errorf("router: %v", g.body)
	}
}
