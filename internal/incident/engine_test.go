// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package incident

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/inventory"
)

var ctx = context.Background()

type sent struct {
	kind string
	snap Snapshot
}

type recNotifier struct {
	mu   sync.Mutex
	sent []sent
}

func (r *recNotifier) Enqueue(_ context.Context, _ *sql.Tx, kind string, s Snapshot) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sent = append(r.sent, sent{kind, s})
	return nil
}

func (r *recNotifier) Committed() {}

func (r *recNotifier) kinds() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for _, s := range r.sent {
		out = append(out, s.kind+":"+s.snap.RootName)
	}
	return out
}

func (r *recNotifier) reset() {
	r.mu.Lock()
	r.sent = nil
	r.mu.Unlock()
}

type fakeMaint struct {
	mu     sync.Mutex
	active map[string]bool
}

func (m *fakeMaint) Active(key string, _ time.Time) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.active[key]
}

func (m *fakeMaint) set(key string, on bool) {
	m.mu.Lock()
	m.active[key] = on
	m.mu.Unlock()
}

type env struct {
	t     *testing.T
	db    *db.DB
	clk   *clock.Fake
	eng   *Engine
	sent  *recNotifier
	maint *fakeMaint
	nodes []inventory.Node
}

func newEnv(t *testing.T, nodes ...inventory.Node) *env {
	t.Helper()
	d, err := db.Open(ctx, filepath.Join(t.TempDir(), "epiak.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	e := &env{t: t, db: d, clk: clock.NewFake(time.Date(2026, 10, 14, 12, 0, 0, 0, time.UTC)), sent: &recNotifier{},
		maint: &fakeMaint{active: map[string]bool{}}, nodes: nodes}
	e.start()
	return e
}

// start builds an engine over the same database, as a restart would.
func (e *env) start() {
	e.eng = New(e.db, e.clk, slog.New(slog.NewTextHandler(io.Discard, nil)), e.sent, e.maint)
	if err := e.eng.Load(ctx); err != nil {
		e.t.Fatal(err)
	}
	if err := e.eng.Reload(ctx, e.nodes, DefaultSettings); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) report(failing bool, keys ...string) {
	for _, k := range keys {
		e.eng.Report(k, failing, "test reason", e.clk.Now())
	}
}

// advance moves time in steps of step, ticking the engine and reporting keys as failing or not
// at every step, as the schedulers would.
func (e *env) advance(d, step time.Duration, failing bool, keys ...string) {
	for elapsed := time.Duration(0); elapsed < d; elapsed += step {
		e.clk.Advance(step)
		e.report(failing, keys...)
		e.eng.Tick(ctx)
	}
}

func (e *env) expect(want ...string) {
	e.t.Helper()
	got := e.sent.kinds()
	if fmt.Sprint(got) != fmt.Sprint(want) {
		e.t.Errorf("notifications:\n got  %v\n want %v", got, want)
	}
}

func host(name string, parents ...string) inventory.Node {
	ps := make([]string, len(parents))
	for i, p := range parents {
		ps[i] = "host:" + p
	}
	return inventory.Node{Key: "host:" + name, Name: name, Parents: ps, Severity: inventory.Critical, ConfirmS: 60,
		Flapping: true, Reminders: true}
}

func svc(id int, hostName string) inventory.Node {
	return inventory.Node{Key: fmt.Sprintf("check:%d", id), Name: fmt.Sprintf("%s/svc%d", hostName, id),
		Parents: []string{"host:" + hostName}, Severity: inventory.High, ConfirmS: 60, Flapping: true, Reminders: true}
}

// nodeWithGuests is ADR-0005's first confirmation item: a node with 7 guests and 3 service checks.
func nodeWithGuests() ([]inventory.Node, []string) {
	nodes := []inventory.Node{host("pve1")}
	var dependents []string
	for i := 1; i <= 7; i++ {
		nodes = append(nodes, host(fmt.Sprintf("guest%d", i), "pve1"))
		dependents = append(dependents, fmt.Sprintf("host:guest%d", i))
	}
	for i := 1; i <= 3; i++ {
		nodes = append(nodes, svc(i, "pve1"))
		dependents = append(dependents, fmt.Sprintf("check:%d", i))
	}
	return nodes, dependents
}

func TestNodeOutageIsOneIncident(t *testing.T) {
	nodes, deps := nodeWithGuests()
	e := newEnv(t, nodes...)
	all := append([]string{"host:pve1"}, deps...)
	e.report(false, all...)
	// Dependents report before the node at every step, so they confirm first and must wait.
	e.advance(90*time.Second, 10*time.Second, true, append(deps, "host:pve1")...)
	open := e.eng.Open()
	if len(open) != 1 || open[0].Root != "host:pve1" || open[0].ImpactedCount != 10 {
		t.Fatalf("open: %+v", open)
	}
	e.expect("opened:pve1")
	// The node comes back with one guest still down: that guest opens its own incident.
	e.sent.reset()
	e.advance(10*time.Second, 10*time.Second, false, "host:pve1")
	e.advance(10*time.Second, 10*time.Second, false, deps[1:]...)
	e.expect("resolved:pve1") // a guest still down has its return time, counted from the node's recovery
	e.advance(ReturnTime-30*time.Second, 10*time.Second, true, deps[0])
	e.expect("resolved:pve1")
	e.advance(30*time.Second, 10*time.Second, true, deps[0])
	e.expect("resolved:pve1", "opened:guest1")
	if open := e.eng.Open(); len(open) != 1 || open[0].Root != "host:guest1" {
		t.Errorf("after recovery: %+v", open)
	}
}

// An agent confirms at once, its minute of silence being the confirmation. When its host's node
// comes back, that minute was counted during the outage: an agent still reconnecting has the return
// time, from the recovery, before its silence is an incident of its own (FR-013).
func agentBehindNode(t *testing.T) *env {
	agent := inventory.Node{Key: "agent:guest1", Name: "guest1", Parents: []string{"host:guest1"}, Severity: inventory.High, ReleaseS: 60}
	e := newEnv(t, host("pve1"), host("guest1", "pve1"), agent)
	e.report(false, "host:pve1", "host:guest1", "agent:guest1")
	// The pings fail first; the agent counts as failing after its minute of silence.
	e.advance(70*time.Second, 10*time.Second, true, "host:guest1", "host:pve1")
	e.advance(30*time.Second, 10*time.Second, true, "agent:guest1", "host:guest1", "host:pve1")
	e.expect("opened:pve1")
	e.sent.reset()
	e.advance(10*time.Second, 10*time.Second, false, "host:pve1", "host:guest1") // the node is back
	return e
}

func TestAgentReconnectingAfterItsNodeIsNotAnIncident(t *testing.T) {
	e := agentBehindNode(t)
	e.advance(30*time.Second, 10*time.Second, true, "agent:guest1")
	e.report(false, "agent:guest1")
	e.expect("resolved:pve1")
	if open := e.eng.Open(); len(open) != 0 {
		t.Errorf("open: %+v", open)
	}
}

func TestAgentSilentAfterItsNodeOpensAfterItsReturnTime(t *testing.T) {
	e := agentBehindNode(t)
	e.advance(ReturnTime-20*time.Second, 10*time.Second, true, "agent:guest1")
	e.expect("resolved:pve1")
	e.advance(30*time.Second, 10*time.Second, true, "agent:guest1")
	e.expect("resolved:pve1", "opened:guest1")
}

func TestServiceIncidentMergesIntoTheHost(t *testing.T) {
	e := newEnv(t, host("web1"), svc(1, "web1"))
	e.report(false, "host:web1", "check:1")
	e.advance(70*time.Second, 10*time.Second, true, "check:1") // the host still answers
	e.expect("opened:web1/svc1")
	e.advance(70*time.Second, 10*time.Second, true, "check:1", "host:web1")
	e.expect("opened:web1/svc1", "merged:web1/svc1", "opened:web1")
	open := e.eng.Open()
	if len(open) != 1 || open[0].ImpactedCount != 1 || open[0].Impacted[0].Object != "check:1" {
		t.Errorf("open: %+v", open)
	}
}

// #255: a service failing for hours is not explained by its host going down now. Its incident
// stays its own, acknowledged, and the host's recovery does not open it again.
func TestOlderIncidentIsNotMergedIntoANewRoot(t *testing.T) {
	e := newEnv(t, host("web1"), svc(1, "web1"))
	e.report(false, "host:web1", "check:1")
	e.advance(70*time.Second, 10*time.Second, true, "check:1")
	e.expect("opened:web1/svc1")
	svcInc := e.eng.Open()[0].ID
	if _, err := e.eng.Acknowledge(ctx, svcInc, "admin"); err != nil {
		t.Fatal(err)
	}
	e.advance(2*time.Hour, time.Minute, true, "check:1")
	e.sent.reset()

	e.advance(70*time.Second, 10*time.Second, true, "check:1", "host:web1")
	e.expect("opened:web1")
	e.advance(70*time.Second, 10*time.Second, false, "host:web1")
	e.advance(10*time.Second, 10*time.Second, true, "check:1")
	e.expect("opened:web1", "resolved:web1")
	open := e.eng.Open()
	if len(open) != 1 || open[0].ID != svcInc || open[0].AcknowledgedBy == nil {
		t.Errorf("the service's own incident, still acknowledged: %+v", open)
	}
}

func TestFlapping(t *testing.T) {
	n := svc(1, "web1")
	n.ConfirmS, n.Parents = 0, nil
	e := newEnv(t, n)
	for i := range 6 { // down, up, down, up, down, up: one minute each
		e.clk.Advance(time.Minute)
		e.report(i%2 == 0, "check:1")
	}
	e.expect("opened:web1/svc1", "resolved:web1/svc1", "opened:web1/svc1", "unstable:web1/svc1")
	e.advance(31*time.Minute, time.Minute, false, "check:1")
	got := e.sent.kinds()
	if len(got) != 5 || got[4] != "resolved:web1/svc1" || e.sent.sent[4].snap.Changes != 6 {
		t.Errorf("end of instability: %v, changes %d", got, e.sent.sent[len(e.sent.sent)-1].snap.Changes)
	}

	// Ending down: the incident goes on as an outage.
	e.sent.reset()
	for i := range 4 {
		e.clk.Advance(time.Minute)
		e.report(i%2 == 0, "check:1")
	}
	e.advance(31*time.Minute, time.Minute, true, "check:1")
	e.expect("opened:web1/svc1", "resolved:web1/svc1", "opened:web1/svc1", "unstable:web1/svc1", "still_down:web1/svc1")

	// With flapping detection off, every change notifies.
	n.Flapping = false
	e2 := newEnv(t, n)
	for i := range 6 {
		e2.clk.Advance(time.Minute)
		e2.report(i%2 == 0, "check:1")
	}
	if got := e2.sent.kinds(); len(got) != 6 {
		t.Errorf("flapping off: %v", got)
	}
}

// TestFlappingIgnoresMaintenance: changes inside a window do not count toward flapping.
func TestFlappingIgnoresMaintenance(t *testing.T) {
	n := svc(1, "web1")
	n.ConfirmS, n.Parents = 0, nil
	e := newEnv(t, n)
	e.maint.set("check:1", true)
	for i := range 4 { // down, up, down, up inside the window
		e.clk.Advance(time.Minute)
		e.report(i%2 == 0, "check:1")
	}
	e.expect()
	e.maint.set("check:1", false)
	for i := range 2 { // down and back after it: an outage, not an instability
		e.clk.Advance(time.Minute)
		e.report(i%2 == 0, "check:1")
	}
	e.expect("opened:web1/svc1", "resolved:web1/svc1")
	// Outside maintenance the rule is unchanged: two more changes make four.
	for i := range 2 {
		e.clk.Advance(time.Minute)
		e.report(i%2 == 0, "check:1")
	}
	e.expect("opened:web1/svc1", "resolved:web1/svc1", "opened:web1/svc1", "unstable:web1/svc1")
}

func TestMicroOutages(t *testing.T) {
	n := svc(1, "web1")
	n.Parents, n.MicroOutages = nil, true
	e := newEnv(t, n)
	for range 15 { // 15 failures of 10 s, every 100 s: none lasts the 60 s confirmation
		e.clk.Advance(90 * time.Second)
		e.report(true, "check:1")
		e.clk.Advance(10 * time.Second)
		e.report(false, "check:1")
	}
	e.expect("opened:web1/svc1")
	open := e.eng.Open()
	if len(open) != 1 || open[0].Root != "check:1/blips" || open[0].Severity != inventory.Medium || open[0].Reason != "@blips|15|1800" {
		t.Fatalf("micro-outages: %+v", open)
	}
	e.advance(30*time.Minute, time.Minute, false, "check:1")
	e.expect("opened:web1/svc1", "resolved:web1/svc1")
}

func TestReminders(t *testing.T) {
	crit := host("pve1")
	high := svc(1, "other")
	high.Parents = nil
	med := svc(2, "other")
	med.Parents, med.Severity = nil, inventory.Medium
	quiet := svc(3, "other")
	quiet.Parents, quiet.Reminders = nil, false
	e := newEnv(t, crit, high, med, quiet)
	keys := []string{"host:pve1", "check:1", "check:2", "check:3"}
	e.advance(70*time.Second, 10*time.Second, true, keys...)
	e.sent.reset()
	e.advance(2*time.Hour, time.Minute, true, keys...)
	var crits, highs, others int
	for _, s := range e.sent.sent {
		switch {
		case s.kind != EventReminder:
			others++
		case s.snap.Root == "host:pve1":
			crits++
		case s.snap.Root == "check:1":
			highs++
		default:
			others++
		}
	}
	if crits != 4 || highs != 1 || others != 0 {
		t.Errorf("reminders in 2 h: critical %d (want 4), high %d (want 1), others %d", crits, highs, others)
	}
	var id int64
	for _, s := range e.eng.Open() {
		if s.Root == "host:pve1" {
			id = s.ID
		}
	}
	snap, err := e.eng.Acknowledge(ctx, id, "alexander")
	if err != nil || snap.AcknowledgedBy == nil || *snap.AcknowledgedBy != "alexander" {
		t.Fatalf("ack: %+v %v", snap, err)
	}
	e.sent.reset()
	e.advance(time.Hour, time.Minute, true, keys...)
	for _, s := range e.sent.sent {
		if s.snap.Root == "host:pve1" {
			t.Errorf("after ack: %s", s.kind)
		}
	}
	// The resolution is still notified.
	e.sent.reset()
	e.report(false, "host:pve1")
	e.expect("resolved:pve1")
}

// Spec 032: nothing opens while an object is in maintenance; what is still failing when it ends
// opens then, as an ordinary incident, notified once.
func TestMaintenance(t *testing.T) {
	e := newEnv(t, host("pve1"), host("guest1", "pve1"))
	keys := []string{"host:pve1", "host:guest1"}
	e.maint.set("host:pve1", true)
	// Down and back inside the window: no incident at all.
	e.advance(2*time.Minute, 10*time.Second, true, keys...)
	e.advance(time.Minute, 10*time.Second, false, keys...)
	e.expect()
	if open := e.eng.Open(); len(open) != 0 {
		t.Fatalf("recovered inside the window: %+v", open)
	}
	// Down again, still down when the window ends: nothing meanwhile, then one incident for the
	// parent with its dependent under it, notified once.
	e.advance(2*time.Minute, 10*time.Second, true, keys...)
	if open := e.eng.Open(); len(open) != 0 {
		t.Fatalf("in maintenance: %+v", open)
	}
	e.advance(time.Hour, time.Minute, true, keys...) // and no reminders
	e.expect()
	e.maint.set("host:pve1", false)
	e.advance(10*time.Second, 10*time.Second, true, keys...)
	e.expect("opened:pve1")
	if open := e.eng.Open(); len(open) != 1 || open[0].Maintenance || open[0].ImpactedCount != 1 || open[0].Root != "host:pve1" {
		t.Fatalf("after the window: %+v", open)
	}
	// An incident notified before the window keeps its conversation inside it: its resolution is notified.
	e.maint.set("host:pve1", true)
	e.advance(time.Hour, time.Minute, true, keys...) // no reminders in maintenance
	e.advance(10*time.Second, 10*time.Second, false, keys...)
	e.expect("opened:pve1", "resolved:pve1")
	if e.eng.State("host:guest1", e.clk.Now()) != "maintenance" {
		t.Error("a dependent of an object in maintenance is in maintenance")
	}
}

// The maintenance that began after the incident did does not touch it: the problem predates it.
func TestIncidentOpenBeforeMaintenanceStays(t *testing.T) {
	e := newEnv(t, host("pve1"))
	e.advance(70*time.Second, 10*time.Second, true, "host:pve1")
	e.expect("opened:pve1")
	e.maint.set("host:pve1", true)
	e.advance(10*time.Minute, 10*time.Second, true, "host:pve1")
	if open := e.eng.Open(); len(open) != 1 || open[0].Maintenance {
		t.Fatalf("open: %+v", open)
	}
}

// A failure that outlasts the maintenance opens when it ends, with no new result needed to
// trigger it: the tick does it; and one that ended inside it opens nothing.
func TestMaintenanceEndsOnTick(t *testing.T) {
	e := newEnv(t, host("pve1"))
	e.maint.set("host:pve1", true)
	e.advance(5*time.Minute, 10*time.Second, true, "host:pve1")
	e.expect()
	e.maint.set("host:pve1", false)
	e.eng.Tick(ctx)
	e.expect("opened:pve1")
	if open := e.eng.Open(); len(open) != 1 || open[0].OpenedAt.Before(e.clk.Now().Add(-time.Second)) {
		t.Fatalf("opened when the maintenance ended: %+v", open)
	}
}

// What opened in maintenance by an older version is closed, and opens again if it outlasts it.
func TestLegacyMaintenanceIncidentIsClosed(t *testing.T) {
	e := newEnv(t, host("pve1"))
	e.advance(70*time.Second, 10*time.Second, true, "host:pve1")
	e.expect("opened:pve1")
	e.eng.mu.Lock()
	for _, inc := range e.eng.open {
		inc.maintenance = true // as an older version left it
	}
	e.eng.mu.Unlock()
	e.maint.set("host:pve1", true)
	e.eng.Tick(ctx)
	if open := e.eng.Open(); len(open) != 0 {
		t.Fatalf("an incident opened in maintenance is closed: %+v", open)
	}
	e.maint.set("host:pve1", false)
	e.eng.Tick(ctx)
	if open := e.eng.Open(); len(open) != 1 || open[0].Maintenance {
		t.Fatalf("the failure outlasted the maintenance: %+v", open)
	}
}

func TestRestart(t *testing.T) {
	e := newEnv(t, host("pve1"), host("guest1", "pve1"))
	e.advance(70*time.Second, 10*time.Second, true, "host:pve1", "host:guest1")
	e.expect("opened:pve1")
	e.start() // a restart: the engine forgets everything but the database
	e.advance(5*time.Minute, 10*time.Second, true, "host:pve1", "host:guest1")
	e.expect("opened:pve1")
	if open := e.eng.Open(); len(open) != 1 || open[0].ImpactedCount != 1 {
		t.Fatalf("after restart: %+v", open)
	}
	e.start()
	e.report(false, "host:pve1", "host:guest1")
	e.expect("opened:pve1", "resolved:pve1")
	// An object removed while its incident is open: closed as removed.
	e.advance(70*time.Second, 10*time.Second, true, "host:guest1")
	e.nodes = []inventory.Node{host("pve1")}
	e.start()
	var resolution string
	_ = e.db.Read().QueryRow(`SELECT resolution FROM incidents ORDER BY id DESC LIMIT 1`).Scan(&resolution)
	if resolution != Removed || len(e.eng.Open()) != 0 {
		t.Errorf("removed: %q %v", resolution, e.eng.Open())
	}
}

// A machine still booting when the server comes back fails its first result, then passes before its
// confirmation time: that pass is the recovery, for an incident's root and for what it impacts (#427).
func TestRestartFirstResultFailsThenPasses(t *testing.T) {
	e := newEnv(t, host("web1"), svc(1, "web1"), host("ucg"), svc(2, "ucg"))
	e.report(false, "host:ucg")
	e.advance(70*time.Second, 10*time.Second, true, "host:web1", "check:1", "check:2")
	e.expect("opened:web1", "opened:ucg/svc2")
	e.start()
	e.report(false, "host:ucg")
	e.report(true, "host:web1", "check:1", "check:2")
	e.advance(20*time.Second, 10*time.Second, false, "host:web1", "check:1", "check:2")
	e.expect("opened:web1", "opened:ucg/svc2", "resolved:web1", "resolved:ucg/svc2")
}

// A threshold's series is known again only when its evaluator runs; a restart keeps its open
// incident instead of closing it as removed and opening a new one a minute later.
func TestRestartKeepsSelfAppearingIncidents(t *testing.T) {
	e := newEnv(t, host("web1"))
	th := inventory.Node{Key: "threshold:1/abc", Name: "web1 · /var", Parents: []string{"host:web1"}, Quiet: true,
		Severity: inventory.High, Flapping: true, Reminders: true}
	e.eng.Ensure(th)
	e.advance(70*time.Second, 10*time.Second, true, th.Key)
	e.expect("opened:web1 · /var")
	e.start()
	if open := e.eng.Open(); len(open) != 1 || open[0].Root != th.Key {
		t.Fatalf("after restart: %+v", open)
	}
	if roots := e.eng.OpenRoots(SelfAppearing); len(roots) != 1 || roots[0] != th.Key {
		t.Errorf("open roots = %v", roots)
	}
	e.eng.Ensure(th) // the evaluator's first pass
	e.advance(time.Minute, 10*time.Second, true, th.Key)
	e.expect("opened:web1 · /var")
	e.report(false, th.Key)
	e.expect("opened:web1 · /var", "resolved:web1 · /var")
}

func TestQuietDependents(t *testing.T) {
	target := inventory.Node{Key: "target:node", Name: "node", Parents: []string{"host:pve1"}, Severity: inventory.High,
		ConfirmS: 60, Reminders: true, Quiet: true}
	e := newEnv(t, host("pve1"), target)
	e.advance(70*time.Second, 10*time.Second, true, "host:pve1", "target:node")
	if open := e.eng.Open(); len(open) != 1 || open[0].ImpactedCount != 0 {
		t.Fatalf("a quiet dependent must not be listed: %+v", open)
	}
	e.advance(10*time.Second, 10*time.Second, false, "host:pve1")
	e.advance(ReturnTime+10*time.Second, 10*time.Second, true, "target:node")
	e.expect("opened:pve1", "resolved:pve1", "opened:node")
}

func TestInfoIsPanelOnly(t *testing.T) {
	n := inventory.Node{Key: "check:1/notice", Name: "web1/cert", Severity: inventory.Info}
	e := newEnv(t, n)
	e.report(true, "check:1/notice")
	if len(e.eng.Open()) != 1 {
		t.Fatal("no Info incident")
	}
	e.report(false, "check:1/notice")
	e.expect()
}

// A threshold's key carries a hash after the check's id; its host's maintenance still applies.
func TestThresholdInMaintenanceOfItsHost(t *testing.T) {
	e := newEnv(t, host("web1"))
	th := inventory.Node{Key: "threshold:1/abc", Name: "web1 · /var", Parents: []string{"host:web1"}, Quiet: true,
		Severity: inventory.High, Flapping: true, Reminders: true}
	e.eng.Ensure(th)
	e.maint.set("host:web1", true)
	e.advance(70*time.Second, 10*time.Second, true, th.Key)
	if open := e.eng.Open(); len(open) != 0 {
		t.Fatalf("a threshold on a host in maintenance: %+v", open)
	}
	e.expect()
}

// An Info incident follows the same rule: none in maintenance, and its row is not flagged after.
func TestInfoIncidentWaitsForMaintenanceToEnd(t *testing.T) {
	c := svc(1, "web1")
	n := inventory.Node{Key: "check:1/notice", Name: "web1/cert", Parents: []string{c.Key}, Severity: inventory.Info}
	e := newEnv(t, host("web1"), c, n)
	e.maint.set("host:web1", true)
	e.report(true, n.Key)
	if open := e.eng.Open(); len(open) != 0 {
		t.Fatalf("an Info incident in maintenance: %+v", open)
	}
	e.maint.set("host:web1", false)
	e.eng.Tick(ctx)
	var maintenance int
	if err := e.db.Read().QueryRow(`SELECT maintenance FROM incidents`).Scan(&maintenance); err != nil {
		t.Fatal(err)
	}
	if maintenance != 0 {
		t.Errorf("maintenance = %d, want 0", maintenance)
	}
}

// An unstable incident restored after a restart is not closed because the engine has heard nothing
// yet: it decides only once its root has reported, and measures the quiet time from the restart.
func TestRestartDoesNotCloseAnUnstableIncidentBeforeItsRootReports(t *testing.T) {
	n := svc(1, "web1")
	n.ConfirmS, n.Parents = 0, nil
	e := newEnv(t, n)
	for i := range 4 {
		e.clk.Advance(time.Minute)
		e.report(i%2 == 0, "check:1")
	}
	e.expect("opened:web1/svc1", "resolved:web1/svc1", "opened:web1/svc1", "unstable:web1/svc1")
	e.start()
	e.advance(10*time.Second, 5*time.Second, false) // no results yet
	e.expect("opened:web1/svc1", "resolved:web1/svc1", "opened:web1/svc1", "unstable:web1/svc1")
	if open := e.eng.Open(); len(open) != 1 || open[0].State != "unstable" {
		t.Fatalf("after the restart: %+v", open)
	}
	e.advance(31*time.Minute, time.Minute, true, "check:1")
	e.expect("opened:web1/svc1", "resolved:web1/svc1", "opened:web1/svc1", "unstable:web1/svc1", "still_down:web1/svc1")
	if open := e.eng.Open(); len(open) != 1 {
		t.Errorf("a second incident was opened: %+v", open)
	}
}

// Until the root of a restored incident reports, objects behind it stay held by it.
func TestRestoredRootStillHoldsItsDescendants(t *testing.T) {
	p := host("pve1")
	p.ConfirmS = 0
	g := host("guest1", "pve1")
	e := newEnv(t, p, g)
	for i := range 4 {
		e.clk.Advance(time.Minute)
		e.report(i%2 == 0, "host:pve1")
	}
	e.start()
	e.eng.Tick(ctx)
	e.advance(2*time.Minute, 10*time.Second, true, "host:guest1")
	for _, o := range e.eng.Open() {
		if o.Root == "host:guest1" {
			t.Fatalf("the guest opened its own incident while its root is unheard: %+v", e.eng.Open())
		}
	}
}

// failEvents makes every incident event of the given kind fail to insert, as a write error in the
// middle of a transaction would; healEvents undoes it.
func (e *env) failEvents(kind string) {
	e.t.Helper()
	err := e.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`CREATE TRIGGER inject_failure BEFORE INSERT ON incident_events WHEN NEW.kind = '` + kind +
			`' BEGIN SELECT RAISE(ABORT, 'injected'); END`)
		return err
	})
	if err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) healEvents() {
	e.t.Helper()
	err := e.db.Write(ctx, func(tx *sql.Tx) error { _, err := tx.Exec(`DROP TRIGGER inject_failure`); return err })
	if err != nil {
		e.t.Fatal(err)
	}
}

// openIDs are the ids of the incidents the database has open.
func (e *env) openIDs() []int64 {
	e.t.Helper()
	rows, err := e.db.Read().Query(`SELECT id FROM incidents WHERE state != 'resolved' ORDER BY id`)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			e.t.Fatal(err)
		}
		ids = append(ids, id)
	}
	return ids
}

func (e *env) engineIDs() []int64 {
	var ids []int64
	for _, s := range e.eng.Open() {
		ids = append(ids, s.ID)
	}
	return ids
}

// A client hanging up must not abort an acknowledgement half-way.
func TestAcknowledgeSurvivesACancelledContext(t *testing.T) {
	e := newEnv(t, host("web1"))
	e.advance(70*time.Second, 10*time.Second, true, "host:web1")
	id := e.eng.Open()[0].ID
	gone, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := e.eng.Acknowledge(gone, id, "ana"); err != nil {
		t.Fatalf("acknowledge with a cancelled context: %v", err)
	}
	var by sql.NullString
	if err := e.db.Read().QueryRow(`SELECT acknowledged_by FROM incidents WHERE id = ?`, id).Scan(&by); err != nil || by.String != "ana" {
		t.Errorf("stored acknowledgement = %v, %v", by, err)
	}
}

// A failed acknowledgement leaves no trace in memory, so it can be repeated.
func TestFailedAcknowledgeLeavesMemoryUnchanged(t *testing.T) {
	e := newEnv(t, host("web1"))
	e.advance(70*time.Second, 10*time.Second, true, "host:web1")
	id := e.eng.Open()[0].ID
	e.failEvents("acknowledged")
	if _, err := e.eng.Acknowledge(ctx, id, "ana"); err == nil {
		t.Fatal("acknowledge succeeded with the write failing")
	}
	if by := e.eng.Open()[0].AcknowledgedBy; by != nil {
		t.Fatalf("memory kept the failed acknowledgement: %v", *by)
	}
	e.healEvents()
	if _, err := e.eng.Acknowledge(ctx, id, "ana"); err != nil {
		t.Fatal(err)
	}
	var by sql.NullString
	if err := e.db.Read().QueryRow(`SELECT acknowledged_by FROM incidents WHERE id = ?`, id).Scan(&by); err != nil || by.String != "ana" {
		t.Errorf("stored acknowledgement = %v, %v", by, err)
	}
}

// A write that fails after inserting an incident leaves no phantom behind: the id is reused by the
// next insert, so a phantom would rewrite another incident.
func TestFailedWriteRollsBackTheEngine(t *testing.T) {
	e := newEnv(t, host("web1"))
	e.failEvents("opened")
	e.advance(70*time.Second, 10*time.Second, true, "host:web1")
	if got, want := e.engineIDs(), e.openIDs(); fmt.Sprint(got) != fmt.Sprint(want) || len(got) != 0 {
		t.Fatalf("after the failed write: engine %v, database %v", got, want)
	}
	e.healEvents()
	e.advance(10*time.Second, 5*time.Second, true, "host:web1")
	if got, want := e.engineIDs(), e.openIDs(); fmt.Sprint(got) != fmt.Sprint(want) || len(got) != 1 {
		t.Fatalf("after the retry: engine %v, database %v", got, want)
	}
	e.expect("opened:web1")
}

// Spec 051: a check can depend on another host's check, and a host on a check.
func TestDependencyOnACheck(t *testing.T) {
	db := inventory.Node{Key: "check:1", Name: "db1/sql", Parents: []string{"host:db1"}, Severity: inventory.High, ConfirmS: 60, Reminders: true, Flapping: true}
	app := inventory.Node{Key: "check:2", Name: "app1/web", Parents: []string{"host:app1", "check:1"}, Severity: inventory.High, ConfirmS: 60, Reminders: true, Flapping: true}
	e := newEnv(t, host("db1"), host("app1"), db, app)
	e.advance(70*time.Second, 10*time.Second, true, "check:1", "check:2")
	open := e.eng.Open()
	if len(open) != 1 || open[0].Root != "check:1" || open[0].ImpactedCount != 1 {
		t.Fatalf("one incident rooted on the database check, the application impacted: %+v", open)
	}
	e.advance(10*time.Second, 10*time.Second, false, "check:1", "check:2")
	e.advance(70*time.Second, 10*time.Second, true, "check:2")
	if open := e.eng.Open(); len(open) != 1 || open[0].Root != "check:2" {
		t.Fatalf("failing alone, the application is its own root: %+v", open)
	}
}

// #641: the agent of web1 died and its incident is acknowledged. After a restart of the server the
// agent's silence is reported again once its minute has passed, never as a pass first: the incident
// stays the same one, acknowledgement included, with nothing said.
func TestSilentAgentAcrossARestartStaysOneIncident(t *testing.T) {
	e := newEnv(t, owned(host("web1"), agentOf("web1"))...)
	e.report(false, "host:web1")
	e.report(true, "agent:web1")
	e.advance(10*time.Second, 10*time.Second, false, "host:web1")
	e.expect("opened:web1")
	if _, err := e.eng.Acknowledge(ctx, e.eng.Open()[0].ID, "admin"); err != nil {
		t.Fatal(err)
	}
	e.start()
	e.advance(time.Minute, 10*time.Second, false, "host:web1")
	e.report(true, "agent:web1")
	e.advance(5*time.Minute, 10*time.Second, false, "host:web1")
	e.expect("opened:web1", "acknowledged:web1")
	if open := e.eng.Open(); len(open) != 1 || open[0].Root != "agent:web1" || open[0].AcknowledgedBy == nil {
		t.Errorf("open: %+v", open)
	}
}
