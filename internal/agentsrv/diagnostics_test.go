// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentsrv

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
)

func (e *env) addIncident() int64 {
	e.t.Helper()
	var id int64
	err := e.db.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.Exec(`INSERT INTO incidents (root, root_name, severity, state, opened_at) VALUES ('host:web1', 'web1', 'high', 'open', 'x')`)
		if err != nil {
			return err
		}
		id, err = res.LastInsertId()
		return err
	})
	if err != nil {
		e.t.Fatal(err)
	}
	return id
}

func (e *env) diagnosticEvents(incident int64) []map[string]any {
	e.t.Helper()
	rows, err := e.db.Read().Query(`SELECT actor, detail FROM incident_events WHERE incident_id = ? AND kind = 'diagnostic' ORDER BY id`, incident)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []map[string]any
	for rows.Next() {
		var actor, detail string
		if err := rows.Scan(&actor, &detail); err != nil {
			e.t.Fatal(err)
		}
		d := map[string]any{}
		_ = json.Unmarshal([]byte(detail), &d)
		d["actor"] = actor
		out = append(out, d)
	}
	return out
}

// TestDiagnostics: a diagnostic is checked against the catalog, sent only to an agent that lists
// it, and its output joins the incident's timeline once it ends.
func TestDiagnostics(t *testing.T) {
	e := newEnv(t)
	a, _, _ := e.enroll(e.token("web1"))
	incident := e.addIncident()

	for _, tc := range []struct{ name, param string }{{"logs", "nginx.service"}, {"service", ""}, {"service", "-f"}, {"service", "a b"}, {"disk", "x"}, {"reboot", ""}} {
		if _, err := e.svc.RunDiagnostic(ctx, "web1", tc.name, tc.param, "ops", 0); !errors.Is(err, ErrBadDiagnostic) {
			t.Errorf("%q %q: %v", tc.name, tc.param, err)
		}
	}
	if _, err := e.svc.RunDiagnostic(ctx, "nope", "disk", "", "ops", 0); !errors.Is(err, ErrNoHost) {
		t.Errorf("unknown host: %v", err)
	}
	if _, err := e.svc.RunDiagnostic(ctx, "web1", "disk", "", "ops", 999); !errors.Is(err, ErrNoIncident) {
		t.Errorf("unknown incident: %v", err)
	}
	// Not connected: a run that ends at once as agent_offline, and the timeline says so.
	off, err := e.svc.RunDiagnostic(ctx, "web1", "disk", "", "ops", incident)
	if err != nil || off.State != RunAgentOffline || off.IncidentID == nil || *off.IncidentID != incident {
		t.Fatalf("offline: %+v %v", off, err)
	}
	if ev := e.diagnosticEvents(incident); len(ev) != 1 || ev[0]["state"] != RunAgentOffline || ev[0]["action"] != "disk" {
		t.Fatalf("offline event: %v", ev)
	}

	_, sc, closeStream := openStream(t, e, a, "0.3.0")
	defer closeStream()
	waitFor(t, "connected", func() bool { return e.svc.Connected("web1") })
	// An agent that predates diagnostics said nothing about them: nothing is sent, no run is made.
	hb, _ := json.Marshal(agentproto.Heartbeat{Version: "0.2.0", Services: []string{"sshd"}})
	a.post(t, e.srv.URL, agentproto.PathHeartbeat, hb)
	before, _ := e.svc.Runs(ctx, "web1", 10)
	if _, err := e.svc.RunDiagnostic(ctx, "web1", "disk", "", "ops", incident); !errors.Is(err, ErrDiagnosticsUnsupported) {
		t.Fatalf("old agent: %v", err)
	}
	if after, _ := e.svc.Runs(ctx, "web1", 10); len(after) != len(before) {
		t.Errorf("a run was made for an agent that cannot diagnose")
	}
	if ag, _ := e.svc.Get(ctx, "web1"); len(ag.Diagnostics) != 0 {
		t.Errorf("diagnostics of an old agent: %v", ag.Diagnostics)
	}

	hb, _ = json.Marshal(agentproto.Heartbeat{Version: "0.3.0", Services: []string{"sshd"}, Diagnostics: agentproto.DiagnosticNames()})
	a.post(t, e.srv.URL, agentproto.PathHeartbeat, hb)
	run, err := e.svc.RunDiagnostic(ctx, "web1", "service", "nginx.service", "ops", incident)
	if err != nil || run.State != RunSent || run.Action != "diagnose:service:nginx.service" {
		t.Fatalf("run %+v %v", run, err)
	}
	if !sc.Scan() {
		t.Fatal("no request on the stream")
	}
	var req map[string]any
	_ = json.Unmarshal(sc.Bytes(), &req)
	if len(req) != 4 || req["type"] != "diagnose" || req["diagnostic"] != "service" || req["param"] != "nginx.service" || req["run_id"] != float64(run.ID) {
		t.Errorf("the request carries more than the catalog's name, its unit and a run id: %s", sc.Bytes())
	}
	code := 0
	for _, r := range []agentproto.ActionResult{{RunID: run.ID, State: agentproto.ActionRunning},
		{RunID: run.ID, State: agentproto.ActionDone, ExitCode: &code, Output: "line one"}} {
		body, _ := json.Marshal(agentproto.Results{Actions: []agentproto.ActionResult{r}})
		a.post(t, e.srv.URL, agentproto.PathResults, body)
	}
	ev := e.diagnosticEvents(incident)
	if len(ev) != 2 {
		t.Fatalf("events: %v", ev)
	}
	got := ev[1]
	if got["action"] != "service" || got["param"] != "nginx.service" || got["output"] != "line one" || got["state"] != "done" || got["actor"] != "ops" {
		t.Errorf("event: %v", got)
	}
	// A late repeat of the result does not write the entry twice.
	body, _ := json.Marshal(agentproto.Results{Actions: []agentproto.ActionResult{{RunID: run.ID, State: agentproto.ActionDone, ExitCode: &code, Output: "again"}}})
	a.post(t, e.srv.URL, agentproto.PathResults, body)
	if n := len(e.diagnosticEvents(incident)); n != 2 {
		t.Errorf("events after a repeat: %d", n)
	}
	// A diagnostic asked without an incident leaves no entry, and no after-action check.
	if r, err := e.svc.RunDiagnostic(ctx, "web1", "disk", "", "ops", 0); err != nil || r.IncidentID != nil {
		t.Errorf("without incident: %+v %v", r, err)
	}
}

// TestAfterAction: a finished action calls the hook, off the request; a diagnostic, a refusal and
// an agent that went away do not.
func TestAfterAction(t *testing.T) {
	e := newEnv(t)
	got := make(chan Run, 4)
	e.svc.cfg.AfterAction = func(_ context.Context, _ string, r Run) { got <- r }
	a, _, _ := e.enroll(e.token("web1"))
	files, _ := json.Marshal(agentproto.Results{Files: []agentproto.File{{Path: "/etc/epiak/actions.d/web.yaml",
		State: agentproto.FileLoaded, Actions: []agentproto.LocalAction{{Name: "restart", TimeoutS: 5}}}}})
	a.post(t, e.srv.URL, agentproto.PathResults, files)
	_, _, closeStream := openStream(t, e, a, "0.3.0")
	defer closeStream()
	waitFor(t, "connected", func() bool { return e.svc.Connected("web1") })
	run, err := e.svc.RunAction(ctx, "web1", "restart", "ops")
	if err != nil {
		t.Fatal(err)
	}
	send := func(r agentproto.ActionResult) {
		body, _ := json.Marshal(agentproto.Results{Actions: []agentproto.ActionResult{r}})
		a.post(t, e.srv.URL, agentproto.PathResults, body)
	}
	send(agentproto.ActionResult{RunID: run.ID, State: agentproto.ActionRunning})
	select {
	case <-got:
		t.Fatal("called before the action finished")
	case <-time.After(50 * time.Millisecond):
	}
	send(agentproto.ActionResult{RunID: run.ID, State: agentproto.ActionDone})
	select {
	case r := <-got:
		if r.ID != run.ID || r.RequestedBy != "ops" || r.Action != "restart" {
			t.Errorf("run %+v", r)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the hook was not called")
	}
	refused, _ := e.svc.RunAction(ctx, "web1", "restart", "ops")
	send(agentproto.ActionResult{RunID: refused.ID, State: agentproto.ActionRefused})
	select {
	case r := <-got:
		t.Errorf("called for a refused action: %+v", r)
	case <-time.After(100 * time.Millisecond):
	}
}

// TestDiagnosticsOfAHostWithNoKnownService: a host that runs none of the services the agent knows
// (no Docker, no web server) sends no services at all, and its diagnostics still count.
func TestDiagnosticsOfAHostWithNoKnownService(t *testing.T) {
	e := newEnv(t)
	a, _, _ := e.enroll(e.token("web1"))
	_, _, closeStream := openStream(t, e, a, "0.3.0")
	defer closeStream()
	waitFor(t, "connected", func() bool { return e.svc.Connected("web1") })
	hb, _ := json.Marshal(agentproto.Heartbeat{Version: "0.3.0", Diagnostics: agentproto.DiagnosticNames()})
	a.post(t, e.srv.URL, agentproto.PathHeartbeat, hb)
	ag, err := e.svc.Get(ctx, "web1")
	if err != nil || len(ag.Diagnostics) != len(agentproto.DiagnosticNames()) {
		t.Fatalf("diagnostics = %v, %v", ag.Diagnostics, err)
	}
	if _, err := e.svc.RunDiagnostic(ctx, "web1", "disk", "", "ops", 0); errors.Is(err, ErrDiagnosticsUnsupported) {
		t.Fatalf("a host with no services was refused its diagnostics: %v", err)
	}
}
