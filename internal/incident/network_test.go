// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package incident

import (
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/inventory"
)

// Spec 019 (issue #37): a blip of the gateway and the internet made every server-side probe fail
// at once and each opened and announced an incident of its own.

// pathHost is a host of Epiak's own path to the network: a ping that confirms at once.
func pathHost(name string) inventory.Node {
	return inventory.Node{Key: "host:" + name, Name: name, Severity: inventory.Critical, Flapping: true,
		Reminders: true, Probe: true}
}

// probeCheck is a service probed from the server, as the issue's HTTP and TLS checks were.
func probeCheck(i int, confirmS int64) inventory.Node {
	return inventory.Node{Key: fmt.Sprintf("check:%d", i), Name: fmt.Sprintf("svc%02d", i), Severity: inventory.High,
		ConfirmS: confirmS, Flapping: true, Reminders: true, Probe: true}
}

// result is one report at second at after the start of the replay.
type result struct {
	at   int
	key  string
	fail bool
}

// every is a result of key every 5 s from..to (exclusive).
func every(key string, from, to int, fail bool) []result {
	var out []result
	for at := from; at < to; at += 5 {
		out = append(out, result{at, key, fail})
	}
	return out
}

// replay feeds results at their second, ticking the engine every second, up to second until.
func (e *env) replay(rs []result, until int) {
	e.t.Helper()
	sort.SliceStable(rs, func(i, j int) bool { return rs[i].at < rs[j].at })
	next := 0
	for sec := 0; sec <= until; sec++ {
		for next < len(rs) && rs[next].at <= sec {
			r := rs[next]
			e.eng.Report(r.key, r.fail, "test reason", e.clk.Now())
			next++
		}
		e.eng.Tick(ctx)
		e.clk.Advance(time.Second)
	}
}

// opened counts the "opened" notifications; all counts every notification.
func (e *env) opened() (opened, all int) {
	for _, k := range e.sent.kinds() {
		all++
		if strings.HasPrefix(k, EventOpened+":") || strings.HasPrefix(k, EventUnstable+":") {
			opened++
		}
	}
	return opened, all
}

// stormNodes is the issue's installation: the internet and the gateway are pinged, twenty checks
// are probed from the server. vantage names the hosts Epiak's path goes through.
func stormNodes(vantage ...string) []inventory.Node {
	nodes := []inventory.Node{pathHost("internet"), pathHost("gateway")}
	for i := 1; i <= 20; i++ {
		nodes = append(nodes, probeCheck(i, 0))
	}
	return inventory.WithVantage(nodes, vantage)
}

// stormTimeline is the 2026-11-12 night: internet fails at +0 and recovers at +20, the gateway
// fails at +7 and recovers at +22; twenty checks fail between +2 and +30, each until its next run
// after the path is back, and all pass again by +60. Everything passed before.
func stormTimeline() []result {
	rs := every("host:internet", 0, 20, true)
	rs = append(rs, every("host:internet", 20, 100, false)...)
	rs = append(rs, every("host:gateway", 7, 22, true)...)
	rs = append(rs, every("host:gateway", 22, 100, false)...)
	for i := 1; i <= 20; i++ {
		key := fmt.Sprintf("check:%d", i)
		fail := int(1.5 * float64(i)) // +1 .. +30
		recover := 42 + 3*(i%7)       // +42 .. +60
		rs = append(rs, every(key, fail, recover, true)...)
		rs = append(rs, every(key, recover, 100, false)...)
	}
	return rs
}

// primed reports every key passing, so the engine has seen the path healthy before the storm.
func (e *env) primed(keys ...string) {
	for _, k := range keys {
		e.eng.Report(k, false, "", e.clk.Now())
	}
	e.clk.Advance(time.Second)
}

func stormKeys() []string {
	keys := []string{"host:internet", "host:gateway"}
	for i := 1; i <= 20; i++ {
		keys = append(keys, fmt.Sprintf("check:%d", i))
	}
	return keys
}

func TestStormWithoutVantageAnnouncesEveryProbe(t *testing.T) {
	e := newEnv(t, stormNodes()...)
	e.primed(stormKeys()...)
	e.replay(stormTimeline(), 120)
	opened, all := e.opened()
	t.Logf("without a vantage point: %d openings, %d notifications", opened, all)
	if opened != 22 {
		t.Fatalf("openings = %d, want 22: the replay no longer reproduces the issue", opened)
	}
}

func TestStormWithVantageAnnouncesTheRootCauseOnly(t *testing.T) {
	e := newEnv(t, stormNodes("internet", "gateway")...)
	e.primed(stormKeys()...)
	e.replay(stormTimeline(), 130)
	opened, all := e.opened()
	t.Logf("with a vantage point: %d openings, %d notifications", opened, all)
	if opened != 2 {
		t.Errorf("openings = %d, want 2 (internet, gateway): %v", opened, e.sent.kinds())
	}
	if all > 4 {
		t.Errorf("%d notifications, want the 2 openings and 2 recoveries of the path: %v", all, e.sent.kinds())
	}
	if n := len(e.eng.Open()); n != 0 {
		t.Errorf("%d incidents still open after everything recovered", n)
	}
	// The checks that failed while the path was down are in the history, impacted by it (FR-002).
	var recorded int
	if err := e.db.Read().QueryRow(`SELECT COUNT(DISTINCT object) FROM incident_impacts WHERE object LIKE 'check:%'`).Scan(&recorded); err != nil {
		t.Fatal(err)
	}
	if recorded < 14 {
		t.Errorf("%d checks recorded as impacted, want the 14 that failed while the path was down", recorded)
	}
}

// While the path is down every failing check is listed under it and none has an incident.
func TestStormListsTheChecksUnderTheirRoot(t *testing.T) {
	e := newEnv(t, stormNodes("internet", "gateway")...)
	e.primed(stormKeys()...)
	e.replay(stormTimeline(), 15)
	impacted := 0
	for _, s := range e.eng.Open() {
		if s.Root != "host:internet" && s.Root != "host:gateway" {
			t.Errorf("incident of %s open: only the path may be", s.Root)
		}
		impacted += s.ImpactedCount
	}
	if impacted < 9 {
		t.Errorf("%d objects impacted while the path is down, want the 10 failing checks", impacted)
	}
}

// The first checks fail before the gateway's own ping does (+0 against +7 in the issue): with only
// the gateway named, they wait for its verdict instead of announcing themselves.
func TestProbeFailingBeforeThePathIsSeenWaitsForIt(t *testing.T) {
	e := newEnv(t, stormNodes("gateway")...)
	e.primed(stormKeys()...)
	rs := []result{{0, "check:1", true}, {1, "check:2", true}, {3, "check:3", true}}
	rs = append(rs, every("host:gateway", 7, 22, true)...)
	rs = append(rs, every("host:gateway", 22, 100, false)...)
	for i := 1; i <= 3; i++ {
		rs = append(rs, every(fmt.Sprintf("check:%d", i), 5, 20, true)...)
		rs = append(rs, every(fmt.Sprintf("check:%d", i), 25, 100, false)...)
	}
	e.replay(rs, 100)
	if opened, _ := e.opened(); opened != 1 {
		t.Errorf("openings = %d, want 1 (the gateway): %v", opened, e.sent.kinds())
	}
}

// A check that is still failing long after the path is back is its own problem and notifies.
func TestProbeStillFailingAfterThePathIsBackNotifies(t *testing.T) {
	e := newEnv(t, stormNodes("internet", "gateway")...)
	e.primed(stormKeys()...)
	rs := every("host:internet", 0, 20, true)
	rs = append(rs, every("host:internet", 20, 400, false)...)
	rs = append(rs, every("host:gateway", 0, 400, false)...)
	rs = append(rs, every("check:1", 2, 300, true)...) // never recovers
	e.replay(rs, 200)
	got := e.sent.kinds()
	want := []string{"opened:internet", "resolved:internet", "opened:svc01"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("notifications:\n got  %v\n want %v", got, want)
	}
}

// With the network fine, a lone service failing is announced as soon as the path has been heard
// from again after the failure, which the scheduler makes happen within seconds.
func TestLoneProbeFailureNotifiesAtOnce(t *testing.T) {
	e := newEnv(t, stormNodes("internet", "gateway")...)
	e.primed(stormKeys()...)
	e.clk.Advance(30 * time.Second)
	e.eng.Report("check:5", true, "timeout", e.clk.Now())
	e.expect() // the path has not been heard from since: wait for it
	e.clk.Advance(2 * time.Second)
	e.eng.Report("host:internet", false, "", e.clk.Now())
	e.expect()
	e.eng.Report("host:gateway", false, "", e.clk.Now())
	e.expect("opened:svc05")
}

// A path that never answers does not hold a failure for ever.
func TestProbeFailureWaitsAtMostVantageWait(t *testing.T) {
	e := newEnv(t, stormNodes("gateway")...)
	e.primed("check:5") // the gateway has not reported since the start
	e.eng.Report("check:5", true, "timeout", e.clk.Now())
	e.advance(VantageWait-time.Second, time.Second, true, "check:5")
	e.expect()
	e.advance(10*time.Second, time.Second, true, "check:5")
	e.expect("opened:svc05")
}

// A check that confirms after longer than the wait does not wait for the path at all.
func TestSlowConfirmingProbeDoesNotWait(t *testing.T) {
	nodes := inventory.WithVantage([]inventory.Node{pathHost("gateway"), probeCheck(1, 60)}, []string{"gateway"})
	e := newEnv(t, nodes...)
	e.primed("host:gateway", "check:1")
	e.advance(61*time.Second, time.Second, true, "check:1")
	e.expect("opened:svc01")
}

// Objects the server does not probe (agents, thresholds) are not held by the path.
func TestAgentHostIsNotUnderTheVantagePoint(t *testing.T) {
	nodes := inventory.WithVantage([]inventory.Node{pathHost("gateway"),
		{Key: "host:box", Name: "box", Severity: inventory.Critical, ConfirmS: 0, Flapping: true}}, []string{"gateway"})
	e := newEnv(t, nodes...)
	e.primed("host:gateway", "host:box")
	e.eng.Report("host:box", true, "agent gone", e.clk.Now())
	e.expect("opened:box")
}

// Spec 038 (issue #106): the reader of a Proxmox cluster or a Coolify instance reaches its API over
// Epiak's own path, so its failure is held under the path's incident like a probe's.

// readerNode is a cluster's reader as the monitoring wiring builds it: a High object that confirms
// after the default minute, probed from the server.
func readerNode(key string) inventory.Node {
	return inventory.Node{Key: key, Name: "lab", Severity: inventory.High, ConfirmS: inventory.DefaultConfirmS,
		Flapping: true, Reminders: true, Probe: true}
}

// readerBlip is a path outage longer than the reader's confirmation time: the gateway fails from +0
// to +65, the reader from +1 to +70, as a blip that outlasts the reader's minute would.
func readerBlip() []result {
	rs := every("host:gateway", 0, 65, true)
	rs = append(rs, every("host:gateway", 65, 200, false)...)
	rs = append(rs, every("proxmox:lab", 1, 70, true)...)
	rs = append(rs, every("proxmox:lab", 70, 200, false)...)
	return rs
}

func TestReaderOutsideThePathOpensItsOwnIncident(t *testing.T) {
	e := newEnv(t, pathHost("gateway"), readerNode("proxmox:lab"))
	e.primed("host:gateway", "proxmox:lab")
	e.replay(readerBlip(), 130)
	if opened, _ := e.opened(); opened != 2 {
		t.Fatalf("openings = %d, want 2 (gateway, and the reader on top of it): %v", opened, e.sent.kinds())
	}
}

func TestReaderInsideThePathIsHeldUnderIt(t *testing.T) {
	nodes := inventory.WithVantage([]inventory.Node{pathHost("gateway"), readerNode("proxmox:lab")}, []string{"gateway"})
	e := newEnv(t, nodes...)
	e.primed("host:gateway", "proxmox:lab")
	e.replay(readerBlip(), 130)
	if opened, _ := e.opened(); opened != 1 {
		t.Errorf("openings = %d, want 1 (the gateway): %v", opened, e.sent.kinds())
	}
	var impacted int
	if err := e.db.Read().QueryRow(`SELECT COUNT(*) FROM incident_impacts WHERE object = 'proxmox:lab'`).Scan(&impacted); err != nil {
		t.Fatal(err)
	}
	if impacted != 1 {
		t.Errorf("the reader is recorded as impacted %d times, want 1", impacted)
	}
}

// With the path healthy a reader that cannot reach its API still alerts, after its own minute.
func TestReaderFailingAloneStillAlerts(t *testing.T) {
	nodes := inventory.WithVantage([]inventory.Node{pathHost("gateway"), readerNode("proxmox:lab")}, []string{"gateway"})
	e := newEnv(t, nodes...)
	e.primed("host:gateway", "proxmox:lab")
	e.advance(90*time.Second, 5*time.Second, true, "proxmox:lab")
	e.expect("opened:lab")
}
