// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentsrv

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
)

// report posts the agent's scan report, as the agent does on its results route.
func (e *env) report(a *agent, rep agentproto.ScanReport) {
	e.t.Helper()
	body, _ := json.Marshal(agentproto.Results{Scan: &rep})
	if code, msg := a.post(e.t, e.srv.URL, agentproto.PathResults, body); code != http.StatusNoContent {
		e.t.Fatalf("results: %d %s", code, msg)
	}
}

func (e *env) canScanStored(host string) bool {
	e.t.Helper()
	var can bool
	if err := e.db.Read().QueryRow(`SELECT can_scan FROM agents WHERE host_id = (SELECT id FROM hosts WHERE name = ?)`, host).Scan(&can); err != nil {
		e.t.Fatal(err)
	}
	return can
}

type scanOut struct {
	rep agentproto.ScanReport
	err error
}

func TestScanIsSentOverTheStreamAndTheReportComesBack(t *testing.T) {
	e := newEnv(t)
	e.addHost("edge")
	a := e.enrolledAgent("edge")
	lines := e.openStream(a, agentproto.FeatureUninstall+","+agentproto.FeatureScan)
	e.waitConnected("edge")
	if !e.svc.CanScan("edge") || !e.canScanStored("edge") {
		t.Fatal("an agent announcing the feature cannot be asked, or is not remembered as able")
	}
	job := agentproto.ScanJob{ID: 42, CIDR: "192.0.2.0/24", Ports: []int{22, 80}, Rate: 50, WaitMS: 1000}
	done := make(chan scanOut, 1)
	var progress []int
	go func() {
		rep, err := e.svc.RunScan(ctx, "edge", job, func(d, _ int) { progress = append(progress, d) })
		done <- scanOut{rep, err}
	}()
	req := e.nextRequest(lines)
	if req.Type != agentproto.TypeScan || req.Scan == nil || req.Scan.ID != 42 || req.Scan.CIDR != "192.0.2.0/24" || req.Scan.Rate != 50 ||
		len(req.Scan.Ports) != 2 || req.Action != "" || req.Package != nil {
		t.Fatalf("request = %+v", req)
	}
	e.report(a, agentproto.ScanReport{ID: 42, State: agentproto.ScanRunning, Done: 10, Total: 254})
	e.report(a, agentproto.ScanReport{ID: 41, State: agentproto.ScanDone}) // another scan's: ignored
	e.report(a, agentproto.ScanReport{ID: 42, State: agentproto.ScanDone, Done: 254, Total: 254,
		Devices: []agentproto.ScanDevice{{Address: "192.0.2.1", MAC: "aa:bb:cc:00:00:01", Ports: []int{22}}}})
	out := <-done
	if out.err != nil || out.rep.State != agentproto.ScanDone || len(out.rep.Devices) != 1 || out.rep.Devices[0].MAC != "aa:bb:cc:00:00:01" {
		t.Fatalf("report = %+v, %v", out.rep, out.err)
	}
	if len(progress) != 1 || progress[0] != 10 {
		t.Errorf("progress = %v", progress)
	}
	e.svc.mu.Lock()
	_, waiting := e.svc.scans["edge"]
	e.svc.mu.Unlock()
	if waiting {
		t.Error("the finished scan is still waited for")
	}
}

func TestOldAgentIsNotAskedToScan(t *testing.T) {
	e := newEnv(t)
	e.addHost("old")
	a := e.enrolledAgent("old")
	lines := e.openStream(a, agentproto.FeatureUninstall) // an agent from before spec 070
	e.waitConnected("old")
	if e.svc.CanScan("old") || e.canScanStored("old") {
		t.Fatal("an agent that did not announce the feature is offered scans")
	}
	rep, err := e.svc.RunScan(ctx, "old", agentproto.ScanJob{ID: 1}, nil)
	if err != nil || rep.State != agentproto.ScanFailed || rep.Error != scanOffline {
		t.Fatalf("report = %+v, %v", rep, err)
	}
	select {
	case l := <-lines:
		t.Fatalf("the old agent was sent %s", l)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestScanOfAnOfflineAgentFailsAtOnceAndTheCapabilityIsRemembered(t *testing.T) {
	e := newEnv(t)
	e.addHost("edge")
	a := e.enrolledAgent("edge")
	e.openStream(a, agentproto.FeatureScan)
	e.waitConnected("edge")
	e.svc.closeStream("edge")
	for i := 0; i < 200 && e.svc.Connected("edge"); i++ {
		time.Sleep(5 * time.Millisecond)
	}
	if rep, _ := e.svc.RunScan(ctx, "edge", agentproto.ScanJob{ID: 1}, nil); rep.Error != scanOffline {
		t.Errorf("report = %+v", rep)
	}
	if !e.canScanStored("edge") {
		t.Error("an agent that is away forgot it can scan")
	}
}

func TestScanEndsWhenTheAgentDisconnectsOrStopsReporting(t *testing.T) {
	e := newEnv(t)
	e.addHost("edge")
	a := e.enrolledAgent("edge")
	lines := e.openStream(a, agentproto.FeatureScan)
	e.waitConnected("edge")
	old := scanStall
	scanStall = 100 * time.Millisecond
	t.Cleanup(func() { scanStall = old })

	done := make(chan scanOut, 1)
	go func() {
		rep, err := e.svc.RunScan(ctx, "edge", agentproto.ScanJob{ID: 5}, nil)
		done <- scanOut{rep, err}
	}()
	e.nextRequest(lines)
	if out := <-done; out.rep.State != agentproto.ScanFailed || out.rep.Error != scanNoProgress {
		t.Fatalf("a silent agent: %+v %v", out.rep, out.err)
	}

	scanStall = time.Minute
	go func() {
		rep, err := e.svc.RunScan(ctx, "edge", agentproto.ScanJob{ID: 6}, nil)
		done <- scanOut{rep, err}
	}()
	e.nextRequest(lines)
	e.svc.closeStream("edge")
	if out := <-done; out.rep.State != agentproto.ScanFailed || out.rep.Error != scanDisconnected {
		t.Fatalf("a disconnected agent: %+v %v", out.rep, out.err)
	}
}

// Spec 106: only an agent that announced it reads the list of addresses never scanned is given a scan
// that has one; an older agent that can scan is not.
func TestOnlyAnAgentThatAnnouncedItIsGivenTheExclusions(t *testing.T) {
	e := newEnv(t)
	e.addHost("new")
	e.addHost("old")
	e.openStream(e.enrolledAgent("new"), agentproto.FeatureScan+","+agentproto.FeatureScanExclude)
	e.openStream(e.enrolledAgent("old"), agentproto.FeatureScan)
	e.waitConnected("new")
	e.waitConnected("old")
	if !e.svc.CanExclude("new") || e.svc.CanExclude("old") || e.svc.CanExclude("nobody") {
		t.Errorf("new %v, old %v, nobody %v", e.svc.CanExclude("new"), e.svc.CanExclude("old"), e.svc.CanExclude("nobody"))
	}
}
