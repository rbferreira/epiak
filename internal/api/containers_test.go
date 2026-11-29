// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"encoding/json"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
	"github.com/rbferreira/epiak/internal/containers"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/incident"
	"github.com/rbferreira/epiak/internal/inventory"
)

// storeContainers puts a list in agent_containers as the agent server does, and applies it.
func storeContainers(e *env, host string, cs ...agentproto.Container) {
	e.t.Helper()
	raw, _ := json.Marshal(agentproto.ContainerReport{Version: 1, Engine: "docker", EngineVersion: "27.1", CgroupV2: true, Containers: cs})
	e.clock.Advance(time.Second)
	sqlExec(e, `INSERT INTO agent_containers (host_id, report, received_at) SELECT id, ?, ? FROM hosts WHERE name = ?
		ON CONFLICT (host_id) DO UPDATE SET report = excluded.report, received_at = excluded.received_at`,
		string(raw), db.FormatTime(e.clock.Now()), host)
	if _, err := e.api.Containers.Sync(e.t.Context(), host); err != nil {
		e.t.Fatal(err)
	}
}

// Spec 081, part 2: a host's containers and its engine, every host's in views with a search,
// the views' counts, and the timeline entries. A container's rule incident is on its row.
func TestContainersAPI(t *testing.T) {
	e, admin, eng := liveEnv(t)
	for _, h := range []string{"web1", "db1"} {
		e.expect(admin.do("POST", "/hosts", map[string]any{"name": h, "address": map[string]string{"web1": "192.0.2.10", "db1": "192.0.2.11"}[h]}), 201, "")
	}
	r := admin.do("GET", "/hosts/web1/containers", nil)
	e.expect(r, 200, "")
	if r.body["engine"].(map[string]any)["state"] != containers.EngineNone || len(r.body["containers"].([]any)) != 0 {
		t.Fatalf("before any list: %v", r.body)
	}
	e.expect(admin.do("GET", "/hosts/nobody/containers", nil), 404, "not_found")

	exit := 1
	no := false
	storeContainers(e, "web1",
		agentproto.Container{Name: "web", Image: "nginx:1", ImageID: "a", State: "running", Labels: map[string]string{"com.docker.compose.project": "shop"}},
		agentproto.Container{Name: "worker", Image: "app:2", ImageID: "b", State: "running"})
	storeContainers(e, "db1", agentproto.Container{Name: "pg", Image: "postgres:16", ImageID: "c", State: "running"})
	storeContainers(e, "web1",
		agentproto.Container{Name: "web", Image: "nginx:1", ImageID: "a2", State: "running", Labels: map[string]string{"com.docker.compose.project": "shop"}},
		agentproto.Container{Name: "worker", Image: "app:2", ImageID: "b", State: "exited", ExitCode: &exit, ExitRequested: &no})

	// A rule of worker's opened an incident: it is the row's.
	key := "threshold:99/abc"
	eng.Ensure(inventory.Node{Key: key, Name: "worker", Parents: []string{"container:web1/worker", "host:web1"}, Severity: inventory.High, Host: "web1", Quiet: true})
	eng.Report(key, true, "@x", e.clock.Now())

	r = admin.do("GET", "/hosts/web1/containers", nil)
	e.expect(r, 200, "")
	en := r.body["engine"].(map[string]any)
	if en["state"] != containers.EngineOK || en["kind"] != "docker" || en["version"] != "27.1" || en["cgroup_v2"] != true {
		t.Errorf("engine: %v", en)
	}
	list := r.body["containers"].([]any)
	if len(list) != 2 || list[0].(map[string]any)["name"] != "web" || list[1].(map[string]any)["incident"] == nil {
		t.Fatalf("containers: %v", list)
	}
	if web := list[0].(map[string]any); web["compose_project"] != "shop" || web["labels"] != nil || web["id"] != nil {
		t.Errorf("web: %v", web)
	}

	for view, want := range map[string]int{"all": 3, "running": 2, "stopped": 1, "attention": 1} {
		r := admin.do("GET", "/containers?view="+view, nil)
		e.expect(r, 200, "")
		if len(r.list) != want {
			t.Errorf("%s: %d containers, want %d", view, len(r.list), want)
		}
	}
	if r := admin.do("GET", "/containers?q=POSTGRES", nil); len(r.list) != 1 {
		t.Errorf("search: %v", r.list)
	}
	e.expect(admin.do("GET", "/containers?view=sideways", nil), 400, "invalid_input")
	r = admin.do("GET", "/containers/counts?q=web1", nil)
	e.expect(r, 200, "")
	if r.body["all"] != float64(2) || r.body["attention"] != float64(1) || r.body["omitted"] != float64(0) {
		t.Errorf("counts: %v", r.body)
	}

	r = admin.do("GET", "/containers/events", nil)
	e.expect(r, 200, "")
	evs := r.body["events"].([]any)
	kinds := map[string]bool{}
	for _, x := range evs {
		kinds[x.(map[string]any)["kind"].(string)+"/"+x.(map[string]any)["container"].(string)] = true
	}
	if len(evs) != 2 || !kinds[containers.EventImageChanged+"/web"] || !kinds[containers.EventExited+"/worker"] {
		t.Errorf("events: %v", evs)
	}
	e.expect(admin.do("GET", "/containers/events?since=yesterday", nil), 400, "invalid_input")
}

// Spec 081, part 3: the two writes of the host page's Containers section, expected and forget,
// with their role, their audit entry, and the engine told of each change.
func TestContainerWrites(t *testing.T) {
	e, admin, eng := liveEnv(t)
	e.expect(admin.do("POST", "/hosts", map[string]any{"name": "web1", "address": "192.0.2.10"}), 201, "")
	// A change applies the containers to the engine as cmd/epiak wires it.
	e.api.Changed = func(ctx context.Context) {
		ns, err := e.api.Inventory.Nodes(ctx)
		if err != nil {
			t.Error(err)
			return
		}
		cs, err := e.api.Containers.Nodes(ctx)
		if err != nil {
			t.Error(err)
			return
		}
		if err := eng.Reload(ctx, append(ns, cs...), incident.DefaultSettings); err != nil {
			t.Error(err)
		}
	}
	inGraph := func(key string) bool {
		for _, n := range eng.Graph() {
			if n.Key == key {
				return true
			}
		}
		return false
	}
	storeContainers(e, "web1",
		agentproto.Container{Name: "web", Image: "nginx:1", ImageID: "a", State: "running"},
		agentproto.Container{Name: "worker", Image: "app:2", ImageID: "b", State: "running"})

	for _, role := range []string{"viewer", "operator"} {
		e.expect(admin.do("POST", "/users", map[string]any{"username": role, "password": newPassword, "role": role}), 201, "")
	}
	viewer := e.client()
	e.expect(viewer.login("viewer", newPassword), 200, "")
	e.expect(viewer.do("PATCH", "/hosts/web1/containers/web", map[string]any{"expected": true}), 403, "forbidden")
	e.expect(viewer.do("DELETE", "/hosts/web1/containers/web", nil), 403, "forbidden")

	op := e.client()
	e.expect(op.login("operator", newPassword), 200, "")
	r := op.do("PATCH", "/hosts/web1/containers/web", map[string]any{"expected": true})
	e.expect(r, 200, "")
	if r.body["name"] != "web" || r.body["expected"] != true {
		t.Fatalf("expected: %v", r.body)
	}
	e.expect(op.do("PATCH", "/hosts/web1/containers/web", map[string]any{}), 400, "invalid_input")
	e.expect(op.do("PATCH", "/hosts/web1/containers/nobody", map[string]any{"expected": true}), 404, "not_found")
	e.expect(op.do("PATCH", "/hosts/nobody/containers/web", map[string]any{"expected": true}), 404, "not_found")
	e.expect(op.do("DELETE", "/hosts/web1/containers/nobody", nil), 404, "not_found")
	e.expect(op.do("DELETE", "/hosts/nobody/containers/web", nil), 404, "not_found")
	// The answer is the container as the list serves it.
	if r := op.do("PATCH", "/hosts/web1/containers/web", map[string]any{"expected": false}); r.body["expected"] != false || r.body["image"] != "nginx:1" {
		t.Fatalf("expected off: %v", r.body)
	}
	e.expect(op.do("PATCH", "/hosts/web1/containers/web", map[string]any{"expected": true}), 200, "")
	// The agent still lists web: it cannot be forgotten.
	e.expect(op.do("DELETE", "/hosts/web1/containers/web", nil), 409, "container_present")

	// The agent stops listing worker; expected, it stays an engine object, and the PATCH's
	// Changed adds it. Forgetting it drops the object again.
	storeContainers(e, "web1", agentproto.Container{Name: "web", Image: "nginx:1", ImageID: "a", State: "running"})
	e.expect(op.do("PATCH", "/hosts/web1/containers/worker", map[string]any{"expected": true}), 200, "")
	if !inGraph("container:web1/worker") {
		t.Errorf("an expected, gone container is no engine object")
	}
	e.expect(op.do("DELETE", "/hosts/web1/containers/worker", nil), 204, "")
	if inGraph("container:web1/worker") {
		t.Errorf("a forgotten container is still an engine object")
	}
	list := admin.do("GET", "/hosts/web1/containers", nil)
	for _, x := range list.body["containers"].([]any) {
		if x.(map[string]any)["name"] == "worker" {
			t.Errorf("a forgotten container is still listed: %v", x)
		}
	}

	// Every write left its audit entry, with the host, the container and the new value.
	au := admin.do("GET", "/audit?action=container.update", nil)
	var update map[string]any
	for _, x := range au.list {
		if m := x.(map[string]any); m["object"] == "container:web1/worker" {
			update = m
		}
	}
	det, _ := update["detail"].(map[string]any)
	if update == nil || update["actor_name"] != "operator" || det["host"] != "web1" || det["container"] != "worker" || det["expected"] != true {
		t.Errorf("audit container.update: %v (%v)", update, det)
	}
	au = admin.do("GET", "/audit?action=container.forget", nil)
	var forget map[string]any
	for _, x := range au.list {
		if m := x.(map[string]any); m["object"] == "container:web1/worker" {
			forget = m
		}
	}
	if forget == nil || forget["actor_name"] != "operator" {
		t.Errorf("audit container.forget: %v", forget)
	}

	// Both writes are the section's, listed in screens.json.
	raw, err := os.ReadFile(screensFile)
	if err != nil {
		t.Fatal(err)
	}
	var screens map[string]string
	if err := json.Unmarshal(raw, &screens); err != nil {
		t.Fatal(err)
	}
	for _, route := range []string{"PATCH /hosts/{name}/containers/{container}", "DELETE /hosts/{name}/containers/{container}"} {
		if screens[route] != "routes/ContainerRow.tsx" {
			t.Errorf("%s: screens.json says %q, want routes/ContainerRow.tsx", route, screens[route])
		}
	}
}

// Spec 081, T030: a container's charts are its host package's charts for a container, with the host
// and the container filled in; the host's own charts leave them out.
func TestContainerCharts(t *testing.T) {
	e, admin, _ := liveEnv(t)
	e.expect(admin.do("POST", "/hosts", map[string]any{"name": "web1", "address": "192.0.2.10"}), 201, "")
	web := admin.do("GET", "/hosts/web1", nil)
	e.expect(admin.do("PATCH", "/hosts/web1", map[string]any{"package": "linux"}, "If-Match", versionOf(web)), 200, "")
	storeContainers(e, "web1", agentproto.Container{Name: `we"b`, Image: "nginx:1", ImageID: "a", State: "running"})
	r := admin.do("GET", "/hosts/web1/containers/"+url.PathEscape(`we"b`)+"/charts", nil)
	e.expect(r, 200, "")
	if len(r.list) == 0 {
		t.Fatalf("no container charts: %v", r.body)
	}
	for _, x := range r.list {
		for _, sr := range x.(map[string]any)["series"].([]any) {
			q := sr.(map[string]any)["expr"].(string)
			if !strings.Contains(q, `host="web1"`) || !strings.Contains(q, `container="we\"b"`) || strings.Contains(q, "$host") || strings.Contains(q, "$container") {
				t.Errorf("series not filled: %s", q)
			}
		}
	}
	host := admin.do("GET", "/hosts/web1", nil)
	for _, c := range host.body["charts"].([]any) {
		if id := c.(map[string]any)["id"].(string); strings.HasPrefix(id, "container_") {
			t.Errorf("the host page has the container chart %s", id)
		}
	}
	e.expect(admin.do("GET", "/hosts/web1/containers/nobody/charts", nil), 404, "not_found")
	e.expect(admin.do("GET", "/hosts/nobody/containers/web/charts", nil), 404, "not_found")
}
