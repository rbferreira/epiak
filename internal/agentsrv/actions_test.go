// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentsrv

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/rbferreira/epiak/internal/agentproto"
)

// TestActionRuns: Story 5 on the server. A declared action is sent by name on the stream, its
// result comes back and is kept; an unknown name is refused; an offline agent gets agent_offline;
// one agent cannot write another host's run.
func TestActionRuns(t *testing.T) {
	e := newEnv(t)
	e.addHost("db1")
	a, _, _ := e.enroll(e.token("web1"))
	other, _, _ := e.enroll(e.token("db1"))
	files, _ := json.Marshal(agentproto.Results{Files: []agentproto.File{{Path: "/etc/epiak/actions.d/web.yaml",
		State: agentproto.FileLoaded, Actions: []agentproto.LocalAction{{Name: "hello", TimeoutS: 5}}}}})
	if code, _ := a.post(t, e.srv.URL, agentproto.PathResults, files); code != 204 {
		t.Fatal("files refused")
	}
	as, err := e.svc.Actions(ctx, "web1")
	if err != nil || len(as) != 1 || as[0].Name != "hello" || as[0].TimeoutS != 5 || as[0].File != "/etc/epiak/actions.d/web.yaml" {
		t.Fatalf("actions %+v %v", as, err)
	}

	if _, err := e.svc.RunAction(ctx, "web1", "nope", "ops"); !errors.Is(err, ErrUnknownAction) {
		t.Errorf("unknown action: %v", err)
	}
	offline, err := e.svc.RunAction(ctx, "web1", "hello", "ops")
	if err != nil || offline.State != RunAgentOffline || offline.FinishedAt == nil {
		t.Errorf("without a stream: %+v %v", offline, err)
	}

	_, sc, closeStream := openStream(t, e, a, "0.3.0")
	defer closeStream()
	waitFor(t, "connected", func() bool { return e.svc.Connected("web1") })
	run, err := e.svc.RunAction(ctx, "web1", "hello", "ops")
	if err != nil || run.State != RunSent || run.RequestedBy != "ops" {
		t.Fatalf("run %+v %v", run, err)
	}
	if !sc.Scan() {
		t.Fatal("no request on the stream")
	}
	var req map[string]any
	_ = json.Unmarshal(sc.Bytes(), &req)
	if len(req) != 3 || req["type"] != "run_action" || req["action"] != "hello" || req["run_id"] != float64(run.ID) {
		t.Errorf("the request carries more than a name and a run id: %s", sc.Bytes())
	}

	code := 0
	forged, _ := json.Marshal(agentproto.Results{Actions: []agentproto.ActionResult{{RunID: run.ID, State: agentproto.ActionDone, ExitCode: &code, Output: "forged"}}})
	other.post(t, e.srv.URL, agentproto.PathResults, forged)
	if r, _ := e.svc.GetRun(ctx, run.ID); r.State != RunSent {
		t.Errorf("another host's agent changed the run: %+v", r)
	}
	done, _ := json.Marshal(agentproto.Results{Actions: []agentproto.ActionResult{{RunID: run.ID, State: agentproto.ActionDone, ExitCode: &code, Output: "hello"}}})
	a.post(t, e.srv.URL, agentproto.PathResults, done)
	r, err := e.svc.GetRun(ctx, run.ID)
	if err != nil || r.State != agentproto.ActionDone || r.ExitCode == nil || *r.ExitCode != 0 || r.Output != "hello" || r.FinishedAt == nil {
		t.Errorf("finished run %+v %v", r, err)
	}
	runs, _ := e.svc.Runs(ctx, "web1", 10)
	if len(runs) != 2 || runs[0].ID != run.ID {
		t.Errorf("runs %+v", runs)
	}
	if _, err := e.svc.GetRun(ctx, 999); !errors.Is(err, ErrNoRun) {
		t.Errorf("missing run: %v", err)
	}
}
