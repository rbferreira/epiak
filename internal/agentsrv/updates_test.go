// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentsrv

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
)

type fakeBinaries struct{}

func (fakeBinaries) Checksum(arch string) (string, error) { return "sum-" + arch, nil }

// connectAs opens host's stream announcing version, as an agent of that version would.
func connectAs(t *testing.T, e *env, a *agent, host, version string) (*bufio.Scanner, func()) {
	t.Helper()
	_, sc, closeStream := openStream(t, e, a, version)
	waitFor(t, host+" connected", func() bool { return e.svc.Connected(host) })
	return sc, closeStream
}

func nextRequest(t *testing.T, sc *bufio.Scanner) agentproto.Request {
	t.Helper()
	if !sc.Scan() {
		t.Fatalf("no request on the stream: %v", sc.Err())
	}
	var r agentproto.Request
	if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestManualUpdate(t *testing.T) {
	e := newEnv(t)
	e.svc.cfg.Binaries = fakeBinaries{}
	a, _, _ := e.enroll(e.token("web1"))
	if _, err := e.svc.UpdateHost(ctx, "web1"); !errors.Is(err, ErrUpToDate) {
		t.Errorf("an agent of the server's version: %v", err)
	}
	_, closeOld := connectAs(t, e, a, "web1", "0.2.9")
	closeOld()
	waitFor(t, "disconnected", func() bool { return !e.svc.Connected("web1") })
	if _, err := e.svc.UpdateHost(ctx, "web1"); !errors.Is(err, ErrOffline) {
		t.Errorf("an agent not connected: %v", err)
	}
	sc, closeOld := connectAs(t, e, a, "web1", "0.2.9")
	u, err := e.svc.UpdateHost(ctx, "web1")
	if err != nil || u.State != UpdatePending || u.FromVersion != "0.2.9" || u.ToVersion != "0.3.0" || u.Wave != 0 || u.StartedAt == nil {
		t.Fatalf("update %+v %v", u, err)
	}
	req := nextRequest(t, sc)
	if req.Type != agentproto.TypeUpdate || req.UpdateID != u.ID || req.Version != "0.3.0" || req.SHA256 != "sum-amd64" {
		t.Errorf("request %+v", req)
	}
	if _, err := e.svc.UpdateHost(ctx, "web1"); !errors.Is(err, ErrUpdateRunning) {
		t.Errorf("a second update while one runs: %v", err)
	}
	body, _ := json.Marshal(agentproto.Results{Update: &agentproto.UpdateResult{UpdateID: u.ID, State: agentproto.UpdateTrial}})
	a.post(t, e.srv.URL, agentproto.PathResults, body)
	if ag, _ := e.svc.Get(ctx, "web1"); ag.Update == nil || *ag.Update != "trial" {
		t.Errorf("update state %v", ag.Update)
	}
	// The new binary connects with the new version: that is the success.
	closeOld()
	_, closeNew := connectAs(t, e, a, "web1", "0.3.0")
	defer closeNew()
	us, _ := e.svc.Updates(ctx, "web1", 10)
	if len(us) != 1 || us[0].State != UpdateDone || us[0].FinishedAt == nil {
		t.Errorf("updates %+v", us)
	}
	if ag, _ := e.svc.Get(ctx, "web1"); ag.Update != nil {
		t.Errorf("update state left: %v", *ag.Update)
	}
}

func TestFailedUpdateIsShown(t *testing.T) {
	e := newEnv(t)
	e.svc.cfg.Binaries = fakeBinaries{}
	a, _, _ := e.enroll(e.token("web1"))
	other, _, _ := func() (*agent, int, string) { e.addHost("db1"); return e.enroll(e.token("db1")) }()
	sc, closeStream := connectAs(t, e, a, "web1", "0.2.9")
	defer closeStream()
	u, err := e.svc.UpdateHost(ctx, "web1")
	if err != nil {
		t.Fatal(err)
	}
	nextRequest(t, sc)
	// Another host's agent cannot settle it.
	forged, _ := json.Marshal(agentproto.Results{Update: &agentproto.UpdateResult{UpdateID: u.ID, State: agentproto.UpdateFailed, Error: "x"}})
	other.post(t, e.srv.URL, agentproto.PathResults, forged)
	if got, _ := e.svc.getUpdate(ctx, u.ID); got.State != UpdatePending {
		t.Fatalf("another agent changed the update: %+v", got)
	}
	body, _ := json.Marshal(agentproto.Results{Update: &agentproto.UpdateResult{UpdateID: u.ID, State: agentproto.UpdateFailed,
		Error: "the new agent did not connect within 1m0s"}})
	a.post(t, e.srv.URL, agentproto.PathResults, body)
	got, _ := e.svc.getUpdate(ctx, u.ID)
	if got.State != UpdateFailed || got.Error != "the new agent did not connect within 1m0s" {
		t.Errorf("update %+v", got)
	}
	if ag, _ := e.svc.Get(ctx, "web1"); ag.Update == nil || *ag.Update != "failed: the new agent did not connect within 1m0s" {
		t.Errorf("agent view %v", ag.Update)
	}
}

// waveRig enrolls n hosts whose agents run an older version and are connected.
func waveRig(t *testing.T, n int) (*env, []*bufio.Scanner) {
	t.Helper()
	e := newEnv(t)
	e.svc.cfg.Binaries = fakeBinaries{}
	var scs []*bufio.Scanner
	for i := range n {
		host := fmt.Sprintf("h%02d", i)
		if i > 0 {
			e.addHost(host)
		} else {
			host = "web1"
		}
		a, _, _ := e.enroll(e.token(host))
		sc, closeStream := connectAs(t, e, a, host, "0.2.9")
		t.Cleanup(closeStream)
		scs = append(scs, sc)
	}
	return e, scs
}

// TestWaves: the second wave goes only after the first came back on the new version (FR-019).
func TestWaves(t *testing.T) {
	e, scs := waveRig(t, 3)
	us, err := e.svc.UpdateBehind(ctx)
	if err != nil || len(us) != 3 {
		t.Fatalf("plan %+v %v", us, err)
	}
	var first []AgentUpdate
	for _, u := range us {
		if u.Wave == 1 {
			first = append(first, u)
			if u.StartedAt == nil {
				t.Error("a first-wave update not started")
			}
		} else if u.StartedAt != nil {
			t.Error("a second-wave update started with the first")
		}
	}
	if len(first) != 1 || first[0].Host != "h01" {
		t.Fatalf("first wave %+v: want one host, the first by name", first)
	}
	nextRequest(t, scs[1]) // h01 got its request
	e.svc.advanceWaves(ctx)
	if us, _ := e.svc.Updates(ctx, "h02", 1); us[0].StartedAt != nil {
		t.Fatal("the second wave went before the first came back")
	}
	e.svc.connectedAs(ctx, "h01", "0.3.0") // h01 is back on the new version
	e.svc.advanceWaves(ctx)
	for _, i := range []int{0, 2} {
		if r := nextRequest(t, scs[i]); r.Type != agentproto.TypeUpdate {
			t.Errorf("host %d: %+v", i, r)
		}
	}
}

// TestFirstWaveFailureStopsTheSecond: a first-wave agent that does not come back within 5 minutes
// fails, and the second wave never starts.
func TestFirstWaveFailureStopsTheSecond(t *testing.T) {
	e, _ := waveRig(t, 3)
	if _, err := e.svc.UpdateBehind(ctx); err != nil {
		t.Fatal(err)
	}
	e.clock.Advance(6 * time.Minute)
	e.svc.advanceWaves(ctx)
	us, _ := e.svc.Updates(ctx, "", 10)
	states := map[string]string{}
	for _, u := range us {
		states[u.Host] = u.State + "/" + u.Error
	}
	if states["h01"] != "failed/@update_late|5" ||
		states["web1"] != "failed/@update_not_started" ||
		states["h02"] != "failed/@update_not_started" {
		t.Errorf("states %v", states)
	}
}

// amd64Only has a binary for amd64 alone.
type amd64Only struct{}

func (amd64Only) Checksum(arch string) (string, error) {
	if arch != "amd64" {
		return "", errors.New("no binary")
	}
	return "sum-" + arch, nil
}

// TestPlanLeavesOutAHostWithoutABinary: a host whose architecture has no binary is reported with
// that reason and not planned; the amd64 host is planned as usual.
func TestPlanLeavesOutAHostWithoutABinary(t *testing.T) {
	e, _ := waveRig(t, 2) // web1 and h01, both amd64
	e.svc.cfg.Binaries = amd64Only{}
	if err := e.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE agents SET arch = 'arm64' WHERE host_id = (SELECT id FROM hosts WHERE name = 'h01')`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	us, err := e.svc.UpdateBehind(ctx)
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	got := map[string]AgentUpdate{}
	for _, u := range us {
		got[u.Host] = u
	}
	if u := got["web1"]; u.State != UpdatePending || u.Wave != 1 || u.StartedAt == nil {
		t.Errorf("the amd64 host: %+v", u)
	}
	if u := got["h01"]; u.State != UpdateFailed || u.Error != "@update_no_binary|arm64" {
		t.Errorf("the arm64 host: %+v", u)
	}
	if ag, _ := e.svc.Get(ctx, "h01"); ag.Update == nil || *ag.Update != "failed: @update_no_binary|arm64" {
		t.Errorf("agent view: %v", ag.Update)
	}
}

// TestTrialDoesNotFinishTheUpdate: the trial child of an update opens a stream with the new
// version before the binary swap. That must neither mark the update done (the swap may still
// fail) nor replace the stream of the running agent. A trial from an agent of the previous
// release, which sends no marker, behaves as it always did.
func TestTrialDoesNotFinishTheUpdate(t *testing.T) {
	e := newEnv(t)
	e.svc.cfg.Binaries = fakeBinaries{}
	a, _, _ := e.enroll(e.token("web1"))
	sc, closeOld := connectAs(t, e, a, "web1", "0.2.9")
	defer closeOld()
	u, err := e.svc.UpdateHost(ctx, "web1")
	if err != nil {
		t.Fatal(err)
	}
	nextRequest(t, sc)
	e.svc.mu.Lock()
	running := e.svc.streams["web1"]
	e.svc.mu.Unlock()

	hello, _, closeTrial := openStream(t, e, a, "0.3.0", agentproto.HeaderTrial, "1")
	defer closeTrial()
	if !hello.Accepted {
		t.Fatalf("the trial was not accepted: %+v", hello)
	}
	if got, _ := e.svc.getUpdate(ctx, u.ID); got.State != UpdatePending {
		t.Errorf("a trial settled the update: %+v", got)
	}
	e.svc.mu.Lock()
	still := e.svc.streams["web1"]
	e.svc.mu.Unlock()
	if still != running {
		t.Error("the trial replaced the running agent's stream")
	}
	select {
	case <-running.done:
		t.Error("the trial closed the running agent's stream")
	default:
	}

	// An agent of the previous release sends no marker: its trial is the success, as before.
	_, _, closeLegacy := openStream(t, e, a, "0.3.0")
	defer closeLegacy()
	if got, _ := e.svc.getUpdate(ctx, u.ID); got.State != UpdateDone {
		t.Errorf("a trial without the marker: %+v", got)
	}
}

// TestPlanOfAPreviousServerVersion: a plan made before the server was upgraded does not send its
// second wave with the new binary under rows that expect the old version, which would report a
// good update as late; it is settled as superseded. Automatic updates do not plan again a host
// whose update is still pending (#705).
func TestPlanOfAPreviousServerVersion(t *testing.T) {
	e, scs := waveRig(t, 3)
	if _, err := e.svc.UpdateBehind(ctx); err != nil {
		t.Fatal(err)
	}
	nextRequest(t, scs[1]) // h01, the first wave
	e.svc.cfg.Version = "0.3.1"
	e.svc.cfg.AutoUpdate = func(context.Context) bool { return true }
	e.svc.advanceWaves(ctx)
	if n := e.count(t, `SELECT COUNT(*) FROM agent_updates WHERE host = 'h01'`); n != 1 {
		t.Errorf("h01, still updating, was planned again: %d rows", n)
	}
	e.svc.connectedAs(ctx, "h01", "0.3.0")
	e.svc.advanceWaves(ctx)
	for _, h := range []string{"web1", "h02"} {
		var state string
		var reason sql.NullString
		if err := e.db.Read().QueryRow(`SELECT state, error FROM agent_updates WHERE host = ? AND to_version = '0.3.0'`, h).Scan(&state, &reason); err != nil {
			t.Fatal(err)
		}
		if state != UpdateFailed || reason.String != "@update_superseded|0.3.1" {
			t.Errorf("%s: %s %q, want failed as superseded", h, state, reason.String)
		}
	}
}
