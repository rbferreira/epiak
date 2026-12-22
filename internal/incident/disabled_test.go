// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package incident

import (
	"sync"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/inventory"
)

// Spec 020: a disabled host is not monitored. Objects belong to a host through Node.Host; the
// engine, not each producer, ignores them.

func ownedBy(n inventory.Node, host string) inventory.Node {
	n.Host = host
	return n
}

// diskHost is a host with a check, its agent's silence and a threshold's series, all its own.
func diskHost(disabled bool) []inventory.Node {
	h := ownedBy(host("web1"), "web1")
	h.Disabled = disabled
	agent := inventory.Node{Key: "agent:web1", Name: "web1", Parents: []string{"host:web1"}, Host: "web1", Severity: inventory.High}
	return []inventory.Node{h, ownedBy(svc(1, "web1"), "web1"), agent}
}

func (e *env) reload(nodes ...inventory.Node) {
	e.t.Helper()
	e.nodes = nodes
	if err := e.eng.Reload(ctx, nodes, DefaultSettings); err != nil {
		e.t.Fatal(err)
	}
}

func TestDisabledHostRaisesNothing(t *testing.T) {
	e := newEnv(t, diskHost(true)...)
	e.eng.Ensure(inventory.Node{Key: "threshold:1/abc", Name: "disk web1", Parents: []string{"host:web1"}, Host: "web1", Severity: inventory.High, Quiet: true})
	e.reload(diskHost(true)...) // a reload keeps what Ensure added, and the host stays disabled
	keys := []string{"host:web1", "check:1", "agent:web1", "threshold:1/abc"}
	e.report(false, keys...)
	e.advance(5*time.Minute, 10*time.Second, true, keys...)
	if open := e.eng.Open(); len(open) != 0 {
		t.Fatalf("open: %+v", open)
	}
	e.expect()
	for _, k := range keys {
		if got := e.eng.State(k, e.clk.Now()); got != "disabled" {
			t.Errorf("%s: state %q, want disabled", k, got)
		}
	}
	if st := e.eng.Objects(e.clk.Now())["host:web1"]; st.State != "disabled" || st.Since != nil {
		t.Errorf("object: %+v", st)
	}
}

func TestDisablingClosesOpenIncidentsAndNamesWho(t *testing.T) {
	e := newEnv(t, diskHost(false)...)
	e.eng.Ensure(inventory.Node{Key: "threshold:1/abc", Name: "disk web1", Parents: []string{"host:web1"}, Host: "web1", Severity: inventory.High, Quiet: true})
	e.report(false, "host:web1", "check:1", "agent:web1")
	// The check fails on its own and so does a threshold series: two incidents.
	e.advance(90*time.Second, 10*time.Second, true, "check:1", "threshold:1/abc")
	if open := e.eng.Open(); len(open) != 2 {
		t.Fatalf("open before: %+v", open)
	}
	if got := e.eng.OpenOfHost("web1"); len(got) != 2 {
		t.Errorf("OpenOfHost: %+v", got)
	}
	e.sent.reset()
	e.eng.DisabledBy("web1", "alexander")
	e.reload(diskHost(true)...)
	if open := e.eng.Open(); len(open) != 0 {
		t.Fatalf("open after: %+v", open)
	}
	var n int
	rows, err := e.db.Read().Query(`SELECT resolution FROM incidents WHERE resolution = 'disabled'`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		n++
	}
	_ = rows.Close()
	if n != 2 {
		t.Errorf("incidents closed as disabled: %d, want 2", n)
	}
	var detail, actor string
	if err := e.db.Read().QueryRow(`SELECT detail, actor FROM incident_events WHERE kind = 'resolved' ORDER BY id DESC LIMIT 1`).Scan(&detail, &actor); err != nil {
		t.Fatal(err)
	}
	if detail != `{"by":"alexander","resolution":"disabled"}` || actor != "alexander" {
		t.Errorf("closing line: %s by %q", detail, actor)
	}
	// What failed is not a failure now: nothing opens, and the name is not kept for later.
	e.advance(2*time.Minute, 10*time.Second, true, "check:1", "threshold:1/abc")
	if open := e.eng.Open(); len(open) != 0 {
		t.Errorf("opened while disabled: %+v", open)
	}
	e.eng.mu.Lock()
	left := len(e.eng.disabledBy)
	e.eng.mu.Unlock()
	if left != 0 {
		t.Errorf("disabledBy kept %d entries", left)
	}
}

func TestEnablingMonitorsAgain(t *testing.T) {
	e := newEnv(t, diskHost(true)...)
	e.report(false, "check:1")
	e.reload(diskHost(false)...)
	if got := e.eng.State("check:1", e.clk.Now()); got != "unknown" {
		t.Errorf("after enabling: %q, want unknown", got)
	}
	e.advance(90*time.Second, 10*time.Second, true, "check:1")
	e.expect("opened:web1/svc1")
}

// What depends on a disabled host keeps its parent: the host stays in the graph, and it never
// fails, so it holds nothing.
func TestDisabledHostStaysAParent(t *testing.T) {
	disabled := ownedBy(host("router"), "router")
	disabled.Disabled = true
	child := host("web1", "router")
	e := newEnv(t, disabled, child)
	e.report(false, "host:web1")
	e.advance(90*time.Second, 10*time.Second, true, "host:web1", "host:router")
	e.expect("opened:web1")
	if got := e.eng.State("host:router", e.clk.Now()); got != "disabled" {
		t.Errorf("router: %q", got)
	}
}

// A host that was impacted by a disabled host's incident... closes with it; and an object of a
// disabled host that another incident held is released, not left listed.
func TestDisabledObjectsLeaveOtherIncidents(t *testing.T) {
	router := host("router")
	web := ownedBy(host("web1", "router"), "web1")
	check := ownedBy(svc(1, "web1"), "web1")
	e := newEnv(t, router, web, check)
	e.report(false, "host:router", "host:web1", "check:1")
	e.advance(90*time.Second, 10*time.Second, true, "host:router", "host:web1", "check:1")
	open := e.eng.Open()
	if len(open) != 1 || open[0].Root != "host:router" || open[0].ImpactedCount != 2 {
		t.Fatalf("open: %+v", open)
	}
	web.Disabled = true
	e.reload(router, web, check)
	open = e.eng.Open()
	if len(open) != 1 || open[0].ImpactedCount != 0 {
		t.Errorf("after disabling web1: %+v", open)
	}
}

type fakeMuter struct {
	mu      sync.Mutex
	muted   map[string]bool
	running map[string]bool
}

func (m *fakeMuter) Running(key string, _ time.Time) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.running[key]
}

func (m *fakeMuter) Muted(key string, _ time.Time) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.muted[key]
}

// "Stopped is normal": while the host is muted its failures, and those of what depends on it, read
// as passing; unmuted, everything is monitored as usual.
func TestMutedHostAndItsChecks(t *testing.T) {
	e := newEnv(t, host("guest1"), svc(1, "guest1"))
	m := &fakeMuter{muted: map[string]bool{"host:guest1": true}}
	e.eng.SetMuter(m)
	e.report(false, "host:guest1", "check:1")
	e.advance(5*time.Minute, 10*time.Second, true, "host:guest1", "check:1")
	if open := e.eng.Open(); len(open) != 0 {
		t.Fatalf("opened while stopped: %+v", open)
	}
	e.expect()
	if got := e.eng.State("check:1", e.clk.Now()); got != "up" {
		t.Errorf("check: %q", got)
	}
	// Running again, the service fails: a real incident.
	m.mu.Lock()
	m.muted["host:guest1"] = false
	m.mu.Unlock()
	e.report(false, "host:guest1")
	e.advance(90*time.Second, 10*time.Second, true, "check:1")
	e.expect("opened:guest1/svc1")
}

// A guest that went down before the option was set: the next report, muted, ends the incident.
func TestMutingEndsAnOpenIncident(t *testing.T) {
	e := newEnv(t, host("guest1"))
	e.report(false, "host:guest1")
	e.advance(90*time.Second, 10*time.Second, true, "host:guest1")
	e.expect("opened:guest1")
	m := &fakeMuter{muted: map[string]bool{"host:guest1": true}}
	e.eng.SetMuter(m)
	e.advance(10*time.Second, 10*time.Second, true, "host:guest1")
	e.expect("opened:guest1", "resolved:guest1")
}

func onDemand(n inventory.Node) inventory.Node {
	n.Host, n.OnDemand = n.Name, true
	return n
}

// #259: an on-demand host that does not answer is off, and off raises nothing, neither for it nor
// for its checks, even with no reader able to say "stopped". On again, it is monitored.
func TestOnDemandHostOffIsSilentWithoutAReader(t *testing.T) {
	e := newEnv(t, onDemand(host("win11")), svc(1, "win11"))
	e.report(false, "host:win11", "check:1")
	e.advance(5*time.Minute, 10*time.Second, true, "host:win11", "check:1")
	if open := e.eng.Open(); len(open) != 0 {
		t.Fatalf("opened while off: %+v", open)
	}
	e.expect()
	if got := e.eng.State("host:win11", e.clk.Now()); got != "maintenance" {
		t.Errorf("host: %q", got)
	}
	// On again, the service fails past its return time: a real incident.
	e.report(false, "host:win11")
	e.advance(ReturnTime+30*time.Second, 10*time.Second, true, "check:1")
	e.expect("opened:win11/svc1")
}

// A reader that has just seen the machine running vouches for it: on, it is monitored.
func TestOnDemandHostSeenRunningIsMonitored(t *testing.T) {
	e := newEnv(t, onDemand(host("win11")))
	e.eng.SetMuter(&fakeMuter{running: map[string]bool{"host:win11": true}})
	e.report(false, "host:win11")
	e.advance(90*time.Second, 10*time.Second, true, "host:win11")
	e.expect("opened:win11")
}

// Set on demand while its incident is open, the next result closes it at once: there is no
// recovery to wait out for a machine that is off on purpose.
func TestOnDemandEndsAnOpenIncidentAtOnce(t *testing.T) {
	h := host("win11")
	h.RecoverS = 300
	e := newEnv(t, h)
	e.report(false, "host:win11")
	e.advance(90*time.Second, 10*time.Second, true, "host:win11")
	e.expect("opened:win11")
	e.reload(onDemand(h))
	e.advance(10*time.Second, 10*time.Second, true, "host:win11")
	e.expect("opened:win11", "resolved:win11")
}

// #259: what an on-demand host does while it is off is not counted against it, so the check loop
// writes that time as maintenance and availability leaves it out. On again, it counts; its checks
// follow it.
func TestExcusedWhileAnOnDemandHostIsOff(t *testing.T) {
	e := newEnv(t, onDemand(host("win11")), svc(1, "win11"), host("lab"))
	excused := func(key string) bool { return e.eng.Excused(key, e.clk.Now()) }
	e.report(false, "host:win11", "check:1")
	e.advance(5*time.Minute, 10*time.Second, true, "host:win11", "check:1")
	if !excused("host:win11") || !excused("check:1") {
		t.Fatal("an on-demand host that is off, and its check, are not excused")
	}
	e.report(false, "host:lab")
	e.advance(5*time.Minute, 10*time.Second, true, "host:lab")
	if excused("host:lab") {
		t.Error("an ordinary host that is down is excused")
	}
	e.report(false, "host:win11") // answers again
	e.report(false, "check:1")
	if excused("host:win11") || excused("check:1") {
		t.Error("an on-demand host that answers again is still excused")
	}
}

// A reader vouches for an on-demand machine for minutes after it last saw it running, so a normal
// shutdown looks "on" while its checks already fail. Those first failing runs, and a service check
// that runs before its host's check has, are the machine going off: excused until the failure is
// confirmed. A failure that lasts is monitored, and is not.
func TestExcusedWhileAReaderVouchesForAShuttingDownHost(t *testing.T) {
	e := newEnv(t, onDemand(host("win11")), svc(1, "win11"))
	e.eng.SetMuter(&fakeMuter{running: map[string]bool{"host:win11": true, "check:1": true}})
	excused := func(key string) bool { return e.eng.Excused(key, e.clk.Now()) }
	e.report(false, "host:win11", "check:1") // running
	if excused("host:win11") || excused("check:1") {
		t.Fatal("a running host is excused")
	}
	e.clk.Advance(10 * time.Second)
	e.report(true, "check:1") // the service fails first: its host's check has not run again
	if !excused("check:1") {
		t.Error("a service failing before its host's check reran is not excused")
	}
	e.report(true, "host:win11")
	if !excused("host:win11") {
		t.Error("the first failing run of a vouched host is not excused")
	}
	e.advance(90*time.Second, 10*time.Second, true, "host:win11", "check:1")
	if excused("host:win11") {
		t.Error("a failure past its confirmation is still excused")
	}
}

// #651: who disabled a host is kept until the reload that applies it: one that came first for
// another reason (a check's landing, a change elsewhere) does not lose the name.
func TestDisabledByOutlivesAnotherReload(t *testing.T) {
	e := newEnv(t, diskHost(false)...)
	e.report(false, "host:web1", "agent:web1")
	e.advance(90*time.Second, 10*time.Second, true, "check:1")
	e.eng.DisabledBy("web1", "alexander")
	e.reload(diskHost(false)...) // another change, applied before the host's
	e.reload(diskHost(true)...)
	var detail string
	if err := e.db.Read().QueryRow(`SELECT detail FROM incident_events WHERE kind = 'resolved' ORDER BY id DESC LIMIT 1`).Scan(&detail); err != nil {
		t.Fatal(err)
	}
	if detail != `{"by":"alexander","resolution":"disabled"}` {
		t.Errorf("closing line: %s", detail)
	}
	e.eng.mu.Lock()
	left := len(e.eng.disabledBy)
	e.eng.mu.Unlock()
	if left != 0 {
		t.Errorf("disabledBy kept %d entries", left)
	}
}
