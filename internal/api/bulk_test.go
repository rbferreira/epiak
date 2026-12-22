// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/incident"
)

func bulkItems(r resp) map[string]map[string]any {
	out := map[string]map[string]any{}
	for _, i := range r.body["items"].([]any) {
		m := i.(map[string]any)
		out[m["object"].(string)] = m
	}
	return out
}

func strs(v any) []string {
	var out []string
	for _, x := range v.([]any) {
		out = append(out, fmt.Sprint(x))
	}
	return out
}

// bulkFixture is router <- web1 (with a check) and db1, a standalone check, an agent on router, an
// open incident on web1's check.
func bulkFixture(t *testing.T) (*env, *client, map[string]int64) {
	t.Helper()
	e := newEnv(t, newPassword)
	a := adminClient(e)
	e.expect(a.do("POST", "/hosts", map[string]any{"name": "router", "address": "192.0.2.1"}), 201, "")
	e.expect(a.do("POST", "/hosts", map[string]any{"name": "web1", "address": "192.0.2.10", "depends_on": []string{"router"}}), 201, "")
	e.expect(a.do("POST", "/hosts", map[string]any{"name": "db1", "address": "192.0.2.11", "depends_on": []string{"router"}}), 201, "")
	ids := map[string]int64{}
	r := a.do("POST", "/checks", map[string]any{"host": "web1", "name": "site", "type": "http", "params": map[string]any{"url": "https://web1.example.com/"}})
	e.expect(r, 201, "")
	ids["site"] = int64(r.body["id"].(float64))
	r = a.do("POST", "/checks", map[string]any{"name": "ext", "type": "ping", "params": map[string]any{"address": "192.0.2.50"}, "depends_on": []string{"router"}})
	e.expect(r, 201, "")
	ids["ext"] = int64(r.body["id"].(float64))
	return e, a, ids
}

func TestBulkPreviewEqualsApply(t *testing.T) {
	e, a, ids := bulkFixture(t)
	// An agent on router, and an open incident on web1's check.
	ctxErr := e.api.DB.Write(t.Context(), func(tx *sql.Tx) error {
		_, err := tx.ExecContext(t.Context(), `INSERT INTO agents (host_id, cert_serial, cert_not_after, arch, enrolled_at)
			SELECT id, 'abc', '2030-01-01T00:00:00Z', 'amd64', '2026-01-01T00:00:00Z' FROM hosts WHERE name = 'router'`)
		return err
	})
	if ctxErr != nil {
		t.Fatal(ctxErr)
	}
	eng := e.api.Engine.(interface {
		Report(string, bool, string, time.Time)
	})
	siteKey := fmt.Sprintf("check:%d", ids["site"])
	for range 8 {
		e.clock.Advance(10 * time.Second)
		eng.Report(siteKey, true, "bad status", e.clock.Now())
	}
	if r := a.do("GET", "/incidents", nil); len(r.list) != 1 {
		t.Fatalf("incidents: %v", r.list)
	}

	req := func(dry bool) map[string]any {
		return map[string]any{"action": "remove", "dry_run": dry, "objects": []string{
			"host:router", "host:web1", siteKey, fmt.Sprintf("check:%d", ids["ext"]), "target:epiak", "host:nope", "bogus", "host:router"}}
	}
	preview := a.do("POST", "/bulk", req(true))
	e.expect(preview, 200, "")
	items := bulkItems(preview)
	if preview.body["dry_run"] != true || preview.body["apply"] != float64(3) || preview.body["skip"] != float64(4) {
		t.Fatalf("preview counts: %v", preview.body)
	}
	for obj, reason := range map[string]string{siteKey: "with_host", "target:epiak": "builtin_target", "host:nope": "not_found", "bogus": "bad_key"} {
		if items[obj]["status"] != "skip" || items[obj]["reason"] != reason {
			t.Errorf("%s: %v, want skip %s", obj, items[obj], reason)
		}
	}
	router := items["host:router"]["takes"].(map[string]any)
	if router["agent"] != true || !reflect.DeepEqual(strs(router["checks"]), []string{"ping"}) {
		t.Errorf("router takes: %v", router)
	}
	// web1 goes too, so only db1 and the standalone check (also going) are left: db1 alone is listed.
	if got := strs(router["dependents"]); !reflect.DeepEqual(got, []string{"db1"}) {
		t.Errorf("router dependents: %v", got)
	}
	web := items["host:web1"]["takes"].(map[string]any)
	if inc := web["incidents"].([]any); len(inc) != 1 {
		t.Errorf("web1 incidents: %v", web)
	}
	// Nothing changed.
	e.expect(a.do("GET", "/hosts/router", nil), 200, "")
	if r := a.do("GET", "/audit?action=host.delete", nil); len(r.list) != 0 {
		t.Fatalf("preview wrote audit: %v", r.list)
	}

	applied := a.do("POST", "/bulk", req(false))
	e.expect(applied, 200, "")
	if applied.body["applied"] != true || applied.body["dry_run"] != false {
		t.Fatalf("applied: %v", applied.body)
	}
	if !reflect.DeepEqual(applied.body["items"], preview.body["items"]) {
		t.Errorf("the change did not do what the preview listed:\n%v\n%v", preview.body["items"], applied.body["items"])
	}
	e.expect(a.do("GET", "/hosts/router", nil), 404, "not_found")
	e.expect(a.do("GET", "/hosts/web1", nil), 404, "not_found")
	e.expect(a.do("GET", fmt.Sprintf("/checks/%d", ids["ext"]), nil), 404, "not_found")
	r := a.do("GET", "/hosts/db1", nil)
	if deps := r.body["depends_on"].([]any); len(deps) != 0 {
		t.Errorf("db1 still depends: %v", deps)
	}
	if r := a.do("GET", "/audit?action=host.delete", nil); len(r.list) != 2 {
		t.Errorf("host.delete entries: %d, want one per host", len(r.list))
	}
	if r := a.do("GET", "/audit?action=check.delete", nil); len(r.list) != 1 {
		t.Errorf("check.delete entries: %d", len(r.list))
	}
	if r := a.do("GET", "/incidents?state=open", nil); len(r.list) != 0 {
		t.Errorf("incident left open: %v", r.list)
	}
}

func TestBulkDisableEnable(t *testing.T) {
	e, a, ids := bulkFixture(t)
	site := fmt.Sprintf("check:%d", ids["site"])
	// A host is disabled by its own flag (spec 020); a check selected with it is covered by it.
	r := a.do("POST", "/bulk", map[string]any{"action": "disable", "objects": []string{"host:web1", site, "host:db1"}})
	e.expect(r, 200, "")
	items := bulkItems(r)
	if items["host:web1"]["status"] != "apply" || items[site]["reason"] != "with_host" || items["host:db1"]["status"] != "apply" {
		t.Fatalf("items: %v", items)
	}
	for _, h := range []string{"web1", "db1"} {
		if g := a.do("GET", "/hosts/"+h, nil); g.body["disabled"] != true {
			t.Errorf("%s not disabled: %v", h, g.body)
		}
	}
	// A check on its own is switched off as before.
	r = a.do("POST", "/bulk", map[string]any{"action": "disable", "objects": []string{"host:web1", site}})
	if i := bulkItems(r); i["host:web1"]["reason"] != "unchanged" || i[site]["status"] != "apply" {
		t.Errorf("second disable: %v", i)
	}
	if g := a.do("GET", fmt.Sprintf("/checks/%d", ids["site"]), nil); g.body["enabled"] != false {
		t.Errorf("site still enabled: %v", g.body)
	}
	// Enabling a host does not switch on a check that was off on its own; the check does.
	r = a.do("POST", "/bulk", map[string]any{"action": "enable", "objects": []string{"host:web1", site, "host:db1"}})
	e.expect(r, 200, "")
	if i := bulkItems(r); i[site]["status"] != "apply" || i["host:web1"]["status"] != "apply" {
		t.Errorf("enable: %v", i)
	}
	if g := a.do("GET", fmt.Sprintf("/checks/%d", ids["site"]), nil); g.body["enabled"] != true {
		t.Errorf("site not enabled: %v", g.body)
	}
	if g := a.do("GET", "/hosts/web1", nil); g.body["disabled"] != false {
		t.Errorf("web1 still disabled: %v", g.body)
	}
	if n := len(a.do("GET", "/audit?action=check.update", nil).list); n != 2 {
		t.Errorf("check.update entries: %d", n)
	}
	if n := len(a.do("GET", "/audit?action=host.update", nil).list); n != 4 {
		t.Errorf("host.update entries: %d", n)
	}
}

func TestBulkPermissionAndBounds(t *testing.T) {
	e, a, _ := bulkFixture(t)
	for _, role := range []string{"viewer", "operator"} {
		e.expect(a.do("POST", "/users", map[string]any{"username": role, "password": newPassword, "role": role}), 201, "")
		c := e.client()
		e.expect(c.login(role, newPassword), 200, "")
		e.expect(c.do("POST", "/bulk", map[string]any{"action": "remove", "objects": []string{"host:db1"}}), 403, "forbidden")
	}
	e.expect(a.do("GET", "/hosts/db1", nil), 200, "")
	e.expect(a.do("POST", "/bulk", map[string]any{"action": "remove", "objects": []string{}}), 400, "bulk_empty")
	e.expect(a.do("POST", "/bulk", map[string]any{"action": "explode", "objects": []string{"host:db1"}}), 400, "bulk_bad_action")
	many := make([]string, BulkMax+1)
	for i := range many {
		many[i] = fmt.Sprintf("host:h%d", i)
	}
	r := a.do("POST", "/bulk", map[string]any{"action": "remove", "objects": many})
	e.expect(r, 400, "bulk_too_many")
	if msg, _ := r.body["message"].(string); !strings.Contains(msg, "200") {
		t.Errorf("message: %q", msg)
	}
	e.expect(a.do("POST", "/bulk", map[string]any{"action": "remove", "objects": many[:BulkMax]}), 200, "")
}

func TestBulkIsAtomic(t *testing.T) {
	e, a, _ := bulkFixture(t)
	e.api.bulkStep = func(done int) error {
		if done == 2 {
			return errors.New("disk on fire")
		}
		return nil
	}
	r := a.do("POST", "/bulk", map[string]any{"action": "remove", "objects": []string{"host:db1", "host:web1", "host:router"}})
	if r.status < 500 {
		t.Fatalf("a failing step answered %d %v", r.status, r.body)
	}
	for _, h := range []string{"db1", "web1", "router"} {
		e.expect(a.do("GET", "/hosts/"+h, nil), 200, "")
	}
	if n := len(a.do("GET", "/audit?action=host.delete", nil).list); n != 0 {
		t.Errorf("audit entries after a rolled back change: %d", n)
	}
	e.api.bulkStep = nil
	e.expect(a.do("POST", "/bulk", map[string]any{"action": "remove", "objects": []string{"host:db1", "host:web1"}}), 200, "")
	e.expect(a.do("GET", "/hosts/db1", nil), 404, "not_found")
}

// engineWriteProbe is an engine that, when asked for a host's open incidents, tries to write the way the
// real one does: it needs the one write connection.
type engineWriteProbe struct {
	Incidents
	write func(context.Context, func(*sql.Tx) error) error
	err   error
}

func (p *engineWriteProbe) OpenOfHost(host string) []incident.Snapshot {
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	if err := p.write(ctx, func(*sql.Tx) error { return nil }); err != nil {
		p.err = err
	}
	return p.Incidents.OpenOfHost(host)
}

// A bulk change must not ask the engine anything while it holds the write connection: the engine
// holds its own lock when it waits for that connection.
func TestBulkDoesNotCallTheEngineInsideTheTransaction(t *testing.T) {
	e, a, _ := bulkFixture(t)
	probe := &engineWriteProbe{Incidents: e.api.Engine, write: e.api.DB.Write}
	e.api.Engine = probe
	for _, dry := range []bool{true, false} {
		e.expect(a.do("POST", "/bulk", map[string]any{"action": "disable", "objects": []string{"host:web1", "host:db1"}, "dry_run": dry}), 200, "")
		if probe.err != nil {
			t.Fatalf("dry_run=%v: the engine was called while the transaction held the connection: %v", dry, probe.err)
		}
	}
}

// Removing hosts from the list names who removed them on their incidents' closing, as removing
// one from its page does (spec 099, FR-024).
func TestBulkRemovalNamesWhoRemoved(t *testing.T) {
	e, a, _ := bulkFixture(t)
	eng := e.api.Engine.(interface {
		Report(string, bool, string, time.Time)
	})
	for range 8 {
		e.clock.Advance(10 * time.Second)
		eng.Report("host:db1", true, "no reply to ping", e.clock.Now())
	}
	if n := len(a.do("GET", "/incidents", nil).list); n != 1 {
		t.Fatalf("open incidents: %d", n)
	}
	e.expect(a.do("POST", "/bulk", map[string]any{"action": "remove", "objects": []string{"host:db1", "host:nothere"}}), 200, "")
	var detail, actor string
	if err := e.api.DB.Read().QueryRow(`SELECT detail, actor FROM incident_events WHERE kind = 'resolved' ORDER BY id DESC LIMIT 1`).Scan(&detail, &actor); err != nil {
		t.Fatal(err)
	}
	if actor != "admin" || !strings.Contains(detail, `"by":"admin"`) || !strings.Contains(detail, `"resolution":"removed"`) {
		t.Errorf("the closing does not name who removed it: %s by %q", detail, actor)
	}
}

// What depends on a host's checks, or on a check removed alone, loses that dependency too, so the
// confirmation lists it (spec 017, FR-004).
func TestBulkRemovalListsWhatDependsOnTheChecks(t *testing.T) {
	e, a, _ := bulkFixture(t)
	r := a.do("POST", "/checks", map[string]any{"host": "db1", "name": "postgres", "type": "tcp",
		"params": map[string]any{"address": "192.0.2.11", "port": 5432}})
	e.expect(r, 201, "")
	pg := fmt.Sprintf("check:%d", int64(r.body["id"].(float64)))
	e.expect(a.do("POST", "/hosts", map[string]any{"name": "app1", "address": "192.0.2.12", "depends_on": []string{pg}}), 201, "")
	for _, objects := range [][]string{{"host:db1"}, {pg}} {
		r := a.do("POST", "/bulk", map[string]any{"action": "remove", "dry_run": true, "objects": objects})
		e.expect(r, 200, "")
		takes := bulkItems(r)[objects[0]]["takes"].(map[string]any)
		if got, _ := takes["dependents"].([]any); !strings.Contains(fmt.Sprint(got), "app1") {
			t.Errorf("removing %v: dependents %v do not list app1", objects, got)
		}
	}
}
