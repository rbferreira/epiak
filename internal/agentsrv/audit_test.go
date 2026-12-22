// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentsrv

import (
	"context"
	"database/sql"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/rbferreira/epiak/internal/agentproto"
)

func (e *env) count(t *testing.T, query string, args ...any) int {
	t.Helper()
	var n int
	if err := e.db.Read().QueryRow(query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// An action's result that did not change a run (already ended, or another host's) is not acted on:
// no hook, no audit entry (issue 385).
func TestActionResultThatChangedNothingIsNotActedOn(t *testing.T) {
	e := newEnv(t)
	e.addHost("db1")
	a, _, _ := e.enroll(e.token("web1"))
	other, _, _ := e.enroll(e.token("db1"))
	var after atomic.Int32
	e.svc.cfg.AfterAction = func(context.Context, string, Run) { after.Add(1) }
	files, _ := json.Marshal(agentproto.Results{Files: []agentproto.File{{Path: "/etc/epiak/actions.d/web.yaml",
		State: agentproto.FileLoaded, Actions: []agentproto.LocalAction{{Name: "hello", TimeoutS: 5}}}}})
	a.post(t, e.srv.URL, agentproto.PathResults, files)
	_, _, closeStream := openStream(t, e, a, "0.3.0")
	defer closeStream()
	waitFor(t, "connected", func() bool { return e.svc.Connected("web1") })
	run, err := e.svc.RunAction(ctx, "web1", "hello", "ops")
	if err != nil {
		t.Fatal(err)
	}
	code := 0
	done, _ := json.Marshal(agentproto.Results{Actions: []agentproto.ActionResult{{RunID: run.ID, State: agentproto.ActionDone, ExitCode: &code}}})
	other.post(t, e.srv.URL, agentproto.PathResults, done) // another host's agent
	a.post(t, e.srv.URL, agentproto.PathResults, done)
	a.post(t, e.srv.URL, agentproto.PathResults, done) // again: the run has ended
	waitFor(t, "the hook", func() bool { return after.Load() >= 1 })
	time.Sleep(100 * time.Millisecond)
	if n := after.Load(); n != 1 {
		t.Errorf("AfterAction ran %d times", n)
	}
	if n := e.count(t, `SELECT COUNT(*) FROM audit_log WHERE action = 'action.finished'`); n != 1 {
		t.Errorf("%d audit entries for one run that ended once", n)
	}
}

// The agent may not write the server's own events_dropped row or its keys (issue 385).
func TestAgentCannotSendTheDroppedCounter(t *testing.T) {
	e := newEnv(t)
	a, _, _ := e.enroll(e.token("web1"))
	e.sendEvents(t, a,
		agentproto.HostEvent{Key: "dropped:2026120410", Kind: EventsDropped, Detail: map[string]string{"count": "9"}},
		agentproto.HostEvent{Key: "dropped:2026120411", Kind: agentproto.EventOOM},
		agentproto.HostEvent{Key: "oom:x:1", Kind: agentproto.EventOOM})
	got := e.events(t)
	if len(got) != 1 || got[0].dedupe != "oom:x:1" {
		t.Errorf("stored %+v", got)
	}
}

// One report cannot carry an unbounded number of gaps (issue 385).
func TestResultsCapTheGaps(t *testing.T) {
	e := newEnv(t)
	a, _, _ := e.enroll(e.token("web1"))
	var gs []agentproto.Gap
	for i := range 5 * maxResultGaps {
		from := e.clock.Now().Add(time.Duration(i) * time.Minute)
		gs = append(gs, agentproto.Gap{From: from, To: from.Add(time.Second), Samples: 1})
	}
	b, _ := json.Marshal(agentproto.Results{Gaps: gs})
	if code, body := a.post(t, e.srv.URL, agentproto.PathResults, b); code != 204 {
		t.Fatalf("results: %d %s", code, body)
	}
	if n := e.count(t, `SELECT COUNT(*) FROM agent_gaps`); n != maxResultGaps {
		t.Errorf("%d gaps stored, want %d", n, maxResultGaps)
	}
}

// An action's output is cut on a character boundary (issue 385).
func TestActionOutputIsCutOnACharacter(t *testing.T) {
	e := newEnv(t)
	a, _, _ := e.enroll(e.token("web1"))
	files, _ := json.Marshal(agentproto.Results{Files: []agentproto.File{{Path: "/etc/epiak/actions.d/web.yaml",
		State: agentproto.FileLoaded, Actions: []agentproto.LocalAction{{Name: "hello", TimeoutS: 5}}}}})
	a.post(t, e.srv.URL, agentproto.PathResults, files)
	_, _, closeStream := openStream(t, e, a, "0.3.0")
	defer closeStream()
	waitFor(t, "connected", func() bool { return e.svc.Connected("web1") })
	run, err := e.svc.RunAction(ctx, "web1", "hello", "ops")
	if err != nil {
		t.Fatal(err)
	}
	out := "x" + strings.Repeat("é", 4<<10) // the 4096th byte is the middle of a character
	code := 0
	done, _ := json.Marshal(agentproto.Results{Actions: []agentproto.ActionResult{{RunID: run.ID, State: agentproto.ActionDone, ExitCode: &code, Output: out}}})
	a.post(t, e.srv.URL, agentproto.PathResults, done)
	r, err := e.svc.GetRun(ctx, run.ID)
	if err != nil || !utf8.ValidString(r.Output) || len(r.Output) > 4<<10 || len(r.Output) < 4<<10-2 || !strings.HasPrefix(out, r.Output) {
		t.Errorf("output valid=%v len=%d err=%v", utf8.ValidString(r.Output), len(r.Output), err)
	}
}

// A database error while writing the timeline entry of a diagnostic is returned, not swallowed.
func TestDiagnosticEndedReturnsRealErrors(t *testing.T) {
	e := newEnv(t)
	dead, cancel := context.WithCancel(ctx)
	cancel()
	err := e.db.Write(ctx, func(tx *sql.Tx) error {
		return e.svc.diagnosticEnded(dead, tx, 1, agentproto.ActionDone, nil, "")
	})
	if err == nil {
		t.Error("a failed read was taken for an action that is not a diagnostic")
	}
}

// A failure that arrives after the update settled does not overwrite the agent's update state.
func TestFailUpdateAfterTheUpdateSettled(t *testing.T) {
	e := newEnv(t)
	e.enroll(e.token("web1"))
	id, err := e.svc.insertUpdate(ctx, "web1", "0.2.9", 1, 0, true)
	if err != nil {
		t.Fatal(err)
	}
	err = e.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE agent_updates SET state = ? WHERE id = ?`, UpdateDone, id)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	e.svc.failUpdate(ctx, id, "web1", "late")
	var state sql.NullString
	if err := e.db.Read().QueryRow(`SELECT update_state FROM agents`).Scan(&state); err != nil {
		t.Fatal(err)
	}
	if state.Valid {
		t.Errorf("update_state = %q after a failure for a settled update", state.String)
	}
}

// Asking again for the update of the agents behind does not plan the hosts waiting in the second
// wave a second time.
func TestUpdateBehindDoesNotReplanTheSecondWave(t *testing.T) {
	e, _ := waveRig(t, 3)
	if _, err := e.svc.UpdateBehind(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.UpdateBehind(ctx); err != nil {
		t.Fatal(err)
	}
	if n := e.count(t, `SELECT COUNT(*) FROM agent_updates`); n != 3 {
		t.Errorf("%d update rows for 3 hosts", n)
	}
}

// Contacts whose write failed are written at the next flush.
func TestFlushKeepsWhatItCouldNotWrite(t *testing.T) {
	e := newEnv(t)
	e.enroll(e.token("web1"))
	e.svc.touch("web1", func(*liveness) {})
	dead, cancel := context.WithCancel(ctx)
	cancel()
	e.svc.flush(dead)
	e.svc.mu.Lock()
	dirty := e.svc.contact["web1"].dirty
	e.svc.mu.Unlock()
	if !dirty {
		t.Error("the contact was forgotten though its write failed")
	}
}

// An open uninstall request follows a rename like the rest of what is known of the agent.
func TestRenameMovesTheUninstallRequest(t *testing.T) {
	e := newEnv(t)
	e.svc.mu.Lock()
	e.svc.uninstalls["web1"] = &uninstallRequest{id: 1, sent: e.clock.Now(), settled: make(chan struct{})}
	e.svc.mu.Unlock()
	if err := e.svc.HostRenamed(ctx, "web1", "web2"); err != nil {
		t.Fatal(err)
	}
	e.svc.mu.Lock()
	defer e.svc.mu.Unlock()
	if e.svc.uninstalls["web2"] == nil || e.svc.uninstalls["web1"] != nil {
		t.Errorf("uninstalls %v", e.svc.uninstalls)
	}
}

// TestTheAgentsOwnConnectionIsNoDependency: the connection an agent made to send its report is
// left out of the traffic it reports (#409); the same address on another port, or another host
// on the same port, stays.
func TestTheAgentsOwnConnectionIsNoDependency(t *testing.T) {
	r := httptest.NewRequest("POST", "/agent/v1/results", nil)
	r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, &net.TCPAddr{IP: net.ParseIP("192.0.2.10"), Port: 8443}))
	got := withoutServer([]agentproto.Connection{
		{Remote: "192.0.2.10", Port: 8443, Max: 1},
		{Remote: "::ffff:192.0.2.10", Port: 8443, Max: 1},
		{Remote: "192.0.2.10", Port: 22, Max: 1},
		{Remote: "192.0.2.20", Port: 8443, Max: 1},
	}, r)
	if len(got) != 2 || got[0].Port != 22 || got[1].Remote != "192.0.2.20" {
		t.Errorf("kept %+v", got)
	}
}

// An agent refused for its version reconnects every minute: its refusal is audited once per
// version, and again only after it was accepted in between (#706).
func TestVersionRefusalIsAuditedOncePerVersion(t *testing.T) {
	e := newEnv(t)
	a, _, _ := e.enroll(e.token("web1"))
	for _, v := range []string{"0.1.0", "0.1.0", "0.1.0", "0.1.5", "0.3.0", "0.1.5"} {
		_, _, closeStream := openStream(t, e, a, v)
		closeStream()
	}
	if n := e.count(t, `SELECT COUNT(*) FROM audit_log WHERE action = 'agent.version_refused'`); n != 3 {
		t.Errorf("%d audit entries for refused versions, want 3", n)
	}
}
