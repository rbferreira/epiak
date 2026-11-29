// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentsrv

import (
	"bufio"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
)

// waitWaiting waits until n timers are set on the service's clock: an Uninstall holds its request
// and waits for the answer. The test environment runs nothing else on that clock.
func (e *env) waitWaiting(n int) {
	e.t.Helper()
	for i := 0; i < 1000; i++ {
		if e.clock.Waiters() >= n {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	e.t.Fatalf("%d uninstall requests waiting, want %d", e.clock.Waiters(), n)
}

// openStream connects a's stream, announcing features, and returns the lines the server sends after
// the hello, one per request. The stream is closed when the test ends.
func (e *env) openStream(a *agent, features string) <-chan string {
	e.t.Helper()
	req, _ := http.NewRequest("GET", e.srv.URL+agentproto.PathStream, nil)
	req.Header.Set(agentproto.HeaderVersion, "0.3.0")
	if features != "" {
		req.Header.Set(agentproto.HeaderFeatures, features)
	}
	resp, err := a.http.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { _ = resp.Body.Close() })
	lines := make(chan string, 16)
	go func() {
		defer close(lines)
		sc := bufio.NewScanner(resp.Body)
		first := true
		for sc.Scan() {
			if first { // the hello
				first = false
				continue
			}
			lines <- sc.Text()
		}
	}()
	return lines
}

// nextRequest waits for the next request the server sent on the stream.
func (e *env) nextRequest(lines <-chan string) agentproto.Request {
	e.t.Helper()
	select {
	case l, ok := <-lines:
		if !ok {
			e.t.Fatal("the stream closed before a request")
		}
		var r agentproto.Request
		if err := json.Unmarshal([]byte(l), &r); err != nil {
			e.t.Fatal(err)
		}
		return r
	case <-time.After(5 * time.Second):
		e.t.Fatal("no request on the stream")
	}
	return agentproto.Request{}
}

// answer posts the agent's uninstall result, as the agent does on its results route.
func (e *env) answer(a *agent, res agentproto.UninstallResult) {
	e.t.Helper()
	body, _ := json.Marshal(agentproto.Results{Uninstall: &res})
	if code, msg := a.post(e.t, e.srv.URL, agentproto.PathResults, body); code != http.StatusNoContent {
		e.t.Fatalf("results: %d %s", code, msg)
	}
}

// waitConnected waits until the server counts the host's stream as open.
func (e *env) waitConnected(host string) {
	e.t.Helper()
	for i := 0; i < 500; i++ {
		if e.svc.Connected(host) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	e.t.Fatal("the stream did not open")
}

func (e *env) enrolledAgent(host string) *agent {
	e.t.Helper()
	a, code, body := e.enroll(e.token(host))
	if code != http.StatusOK {
		e.t.Fatalf("enrollment: %d %s", code, body)
	}
	return a
}

func (e *env) hasAgent(host string) bool {
	e.t.Helper()
	_, err := e.svc.Get(ctx, host)
	return err == nil
}

func TestUninstallIsAskedOverTheStreamAndRevokedOnDone(t *testing.T) {
	e := newEnv(t)
	a := e.enrolledAgent("web1")
	lines := e.openStream(a, agentproto.FeatureUninstall)
	e.waitConnected("web1")
	if !e.svc.CanUninstall("web1") {
		t.Fatal("an agent announcing the feature cannot be asked")
	}
	done := make(chan error, 1)
	go func() { done <- e.svc.Uninstall(ctx, "web1") }()
	req := e.nextRequest(lines)
	if req.Type != agentproto.TypeUninstall || req.UninstallID == 0 || req.Action != "" || req.Package != nil {
		t.Fatalf("request = %+v, want an uninstall with an id and nothing else", req)
	}
	e.answer(a, agentproto.UninstallResult{UninstallID: req.UninstallID, State: agentproto.UninstallDone})
	if err := <-done; err != nil {
		t.Fatalf("uninstall: %v", err)
	}
	if e.hasAgent("web1") {
		t.Error("the agent is still enrolled after its uninstall")
	}
	if e.svc.Connected("web1") {
		t.Error("the stream is still open after the revocation")
	}
	if _, msg := a.post(t, e.srv.URL, agentproto.PathHeartbeat, []byte(`{}`)); !strings.Contains(msg, agentproto.CodeCertificateRefused) {
		t.Errorf("a revoked agent is accepted: %s", msg)
	}
}

func TestOldAgentIsNotAsked(t *testing.T) {
	e := newEnv(t)
	a := e.enrolledAgent("web1")
	lines := e.openStream(a, "")
	e.waitConnected("web1")
	if e.svc.CanUninstall("web1") {
		t.Fatal("an agent without the feature is offered the uninstall")
	}
	if err := e.svc.Uninstall(ctx, "web1"); !errors.Is(err, ErrTooOld) {
		t.Fatalf("uninstall = %v, want ErrTooOld", err)
	}
	select {
	case l := <-lines:
		t.Fatalf("an old agent received %q", l)
	case <-time.After(50 * time.Millisecond):
	}
	if !e.hasAgent("web1") {
		t.Error("the agent was revoked without being asked")
	}
}

func TestOfflineAgentIsNotAsked(t *testing.T) {
	e := newEnv(t)
	e.enrolledAgent("web1")
	if err := e.svc.Uninstall(ctx, "web1"); !errors.Is(err, ErrOffline) {
		t.Fatalf("uninstall = %v, want ErrOffline", err)
	}
	if !e.hasAgent("web1") {
		t.Error("an offline agent was revoked by the request")
	}
}

func TestNoAgentAndNoHost(t *testing.T) {
	e := newEnv(t)
	if err := e.svc.Uninstall(ctx, "web1"); !errors.Is(err, ErrNoAgent) {
		t.Errorf("host without agent: %v, want ErrNoAgent", err)
	}
	if err := e.svc.Uninstall(ctx, "nope"); !errors.Is(err, ErrNoHost) {
		t.Errorf("unknown host: %v, want ErrNoHost", err)
	}
	if err := e.svc.RevokeOnly(ctx, "web1"); !errors.Is(err, ErrNoAgent) {
		t.Errorf("revoke only without agent: %v, want ErrNoAgent", err)
	}
}

func TestFailedAnswerKeepsTheAgent(t *testing.T) {
	e := newEnv(t)
	a := e.enrolledAgent("web1")
	lines := e.openStream(a, agentproto.FeatureUninstall)
	e.waitConnected("web1")
	done := make(chan error, 1)
	go func() { done <- e.svc.Uninstall(ctx, "web1") }()
	req := e.nextRequest(lines)
	e.answer(a, agentproto.UninstallResult{UninstallID: req.UninstallID, State: agentproto.UninstallFailed, Error: "no systemd-run"})
	err := <-done
	if err == nil || !strings.Contains(err.Error(), "no systemd-run") {
		t.Fatalf("uninstall = %v, want the agent's reason", err)
	}
	if !e.hasAgent("web1") {
		t.Error("a failed uninstall revoked the agent")
	}
}

func TestNoAnswerThenLateDoneStillRevokes(t *testing.T) {
	e := newEnv(t)
	a := e.enrolledAgent("web1")
	lines := e.openStream(a, agentproto.FeatureUninstall)
	e.waitConnected("web1")
	first := make(chan error, 1)
	go func() { first <- e.svc.Uninstall(ctx, "web1") }()
	req := e.nextRequest(lines)
	e.waitWaiting(1)
	e.clock.Advance(uninstallWait)
	if err := <-first; !errors.Is(err, ErrNoAnswer) {
		t.Fatalf("uninstall = %v, want ErrNoAnswer", err)
	}
	if !e.hasAgent("web1") {
		t.Fatal("nothing was answered, yet the agent is gone")
	}
	// A second request while the first is open waits for the same answer instead of asking again.
	done := make(chan error, 1)
	go func() { done <- e.svc.Uninstall(ctx, "web1") }()
	e.waitWaiting(1) // the first one's timer fired: this is the second caller, waiting
	e.answer(a, agentproto.UninstallResult{UninstallID: req.UninstallID, State: agentproto.UninstallDone})
	if err := <-done; err != nil {
		t.Fatalf("second uninstall: %v", err)
	}
	if e.hasAgent("web1") {
		t.Error("the late done did not revoke the agent")
	}
	select {
	case l, ok := <-lines:
		if ok {
			t.Errorf("the second uninstall asked again: %s", l)
		}
	default:
	}
}

func TestAnswerForAnotherRequestIsIgnored(t *testing.T) {
	e := newEnv(t)
	a := e.enrolledAgent("web1")
	lines := e.openStream(a, agentproto.FeatureUninstall)
	e.waitConnected("web1")
	done := make(chan error, 1)
	go func() { done <- e.svc.Uninstall(ctx, "web1") }()
	req := e.nextRequest(lines)
	// The results handler weighs the answer before it answers, so it is settled when this returns.
	e.answer(a, agentproto.UninstallResult{UninstallID: req.UninstallID + 1, State: agentproto.UninstallDone})
	if !e.hasAgent("web1") {
		t.Error("an answer to no open request revoked the agent")
	}
	e.waitWaiting(1)
	e.clock.Advance(uninstallWait)
	if err := <-done; !errors.Is(err, ErrNoAnswer) {
		t.Errorf("uninstall = %v, want ErrNoAnswer: the other request's answer settled it", err)
	}
}

func TestRevokeOnlyNeedsNoAgentAnswer(t *testing.T) {
	e := newEnv(t)
	a := e.enrolledAgent("web1")
	e.openStream(a, agentproto.FeatureUninstall)
	e.waitConnected("web1")
	if err := e.svc.RevokeOnly(ctx, "web1"); err != nil {
		t.Fatalf("revoke only: %v", err)
	}
	if e.hasAgent("web1") || e.svc.Connected("web1") {
		t.Error("revoke only left the agent enrolled or connected")
	}
}

func TestFeatureHeaderIsReadAsAList(t *testing.T) {
	h := http.Header{}
	h.Set(agentproto.HeaderFeatures, "other, uninstall ,more")
	if !hasFeature(h, agentproto.FeatureUninstall) {
		t.Error("the feature in a list is not found")
	}
	h.Set(agentproto.HeaderFeatures, "uninstalled")
	if hasFeature(h, agentproto.FeatureUninstall) {
		t.Error("a feature that only starts with the name is found")
	}
	if hasFeature(http.Header{}, agentproto.FeatureUninstall) {
		t.Error("an agent without the header announces the feature")
	}
}
