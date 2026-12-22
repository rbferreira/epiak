// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package discovery

import (
	"context"
	"database/sql"
	"errors"
	"net/netip"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
	"github.com/rbferreira/epiak/internal/inventory"
)

// fakeAgents stands for the server's agents: which can scan now, what they were asked, and what they
// report. Nothing is scanned.
type fakeAgents struct {
	mu     sync.Mutex
	online map[string]bool
	jobs   []agentproto.ScanJob
	hosts  []string
	report agentproto.ScanReport
}

func (f *fakeAgents) CanScan(host string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.online[host]
}

func (f *fakeAgents) RunScan(_ context.Context, host string, job agentproto.ScanJob, progress func(done, total int)) (agentproto.ScanReport, error) {
	f.mu.Lock()
	f.jobs = append(f.jobs, job)
	f.hosts = append(f.hosts, host)
	rep := f.report
	f.mu.Unlock()
	progress(5, 6)
	rep.ID = job.ID
	return rep, nil
}

// addAgent makes a host with an address and an enrolled agent, which can scan or not.
func (fx *fixture) addAgent(t *testing.T, name, address string, canScan bool) int64 {
	t.Helper()
	h, err := fx.inv.CreateHost(bg, inventory.Host{Name: name, Address: address}, true)
	if err != nil {
		t.Fatal(err)
	}
	err = fx.store.DB.Write(bg, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(bg, `INSERT INTO agents (host_id, cert_serial, cert_not_after, version, arch, enrolled_at, can_scan)
			VALUES (?, ?, '2027-01-01T00:00:00Z', '0.3.0', 'amd64', '2026-11-16T12:00:00Z', ?)`, h.ID, "serial-"+name, canScan)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return h.ID
}

func (fx *fixture) addAgentRange(t *testing.T, name, cidr, agent string) Range {
	t.Helper()
	r, err := fx.store.CreateRange(bg, Range{Name: name, CIDR: cidr, ScanFrom: ScanFromAgent, Agent: agent})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func newAgentFixture(t *testing.T) (*fixture, *fakeAgents) {
	fx := newFixture(t)
	fa := &fakeAgents{online: map[string]bool{"edge": true}}
	fx.mgr.Agents = fa
	return fx, fa
}

// Only an agent whose host has an address inside the range is offered; one too old to know the job is
// listed with the reason, and cannot be chosen.
func TestOnlyAgentsInTheRangeAreOfferedAndOldOnesSayWhy(t *testing.T) {
	fx, _ := newAgentFixture(t)
	fx.addAgent(t, "edge", "192.0.2.10", true)
	fx.addAgent(t, "old", "192.0.2.11", false)
	fx.addAgent(t, "elsewhere", "198.51.100.5", true)
	fx.addAgent(t, "by-name", "gw.example.com", true)

	p, _ := ParseCIDR("192.0.2.0/24")
	opts, err := fx.store.AgentOptions(bg, p)
	if err != nil {
		t.Fatal(err)
	}
	if len(opts) != 2 || opts[0].Host != "edge" || !opts[0].Eligible || opts[0].Reason != "" ||
		opts[1].Host != "old" || opts[1].Eligible || opts[1].Reason != SkipAgentTooOld {
		t.Fatalf("offered %+v", opts)
	}

	var fe *FieldError
	for _, c := range []struct{ agent, code string }{
		{"old", "discovery_agent_too_old"},
		{"elsewhere", "discovery_agent_outside"},
		{"by-name", "discovery_agent_outside"},
		{"nobody", "discovery_agent_unknown"},
		{"", "discovery_agent_required"},
	} {
		_, err := fx.store.CreateRange(bg, Range{Name: "r-" + c.agent, CIDR: "192.0.2.0/24", ScanFrom: ScanFromAgent, Agent: c.agent})
		if !errors.As(err, &fe) || fe.Code != c.code {
			t.Errorf("agent %q: %v, want %s", c.agent, err, c.code)
		}
	}
	if r := fx.addAgentRange(t, "ok", "192.0.2.0/24", "edge"); r.ScanFrom != ScanFromAgent || r.Agent != "edge" {
		t.Errorf("range %+v", r)
	}
	if _, err := fx.store.CreateRange(bg, Range{Name: "x", CIDR: "192.0.2.0/24", ScanFrom: "cloud"}); !errors.As(err, &fe) || fe.Field != "scan_from" {
		t.Errorf("a bad scan_from: %v", err)
	}
}

// A range assigned to an agent is never scanned by the server, whatever starts the scan.
func TestAgentRangeIsNeverScannedByTheServer(t *testing.T) {
	fx, fa := newAgentFixture(t)
	fx.addAgent(t, "edge", "192.0.2.2", true)
	r := fx.addAgentRange(t, "vlan", "192.0.2.0/29", "edge")
	fx.net.add("192.0.2.1", fakeHost{ping: true, open: []int{22}})
	fx.setSchedule(t, r.ID)

	// Scan now and the schedule.
	if queued, skipped, err := fx.mgr.Request(bg, r.ID); err != nil || !queued || skipped != "" {
		t.Fatalf("request: %v %q %v", queued, skipped, err)
	}
	fx.clk.Advance(2 * time.Hour)
	fx.mgr.Tick(bg)
	// Something that put the range in the server's own queue anyway is dropped, not scanned.
	fx.mgr.mu.Lock()
	fx.mgr.queue = append(fx.mgr.queue, r.ID)
	fx.mgr.mu.Unlock()
	if !fx.mgr.RunNext(bg) {
		t.Fatal("the queue entry should have been taken")
	}
	if fx.mgr.RunNext(bg) {
		t.Error("the server's queue should be empty")
	}
	if fx.net.probes.Load() != 0 {
		t.Fatalf("the server sent %d probes for a range an agent scans", fx.net.probes.Load())
	}
	if st := fx.mgr.Status(bg); st.Running != nil {
		t.Errorf("the server is running %+v", st.Running)
	}
	if len(fa.jobs) != 0 {
		t.Errorf("the agent was asked before its turn: %+v", fa.jobs)
	}
}

func (fx *fixture) setSchedule(t *testing.T, id int64) {
	t.Helper()
	r, err := fx.store.GetRange(bg, id)
	if err != nil {
		t.Fatal(err)
	}
	r.ScheduleEnabled = true
	if _, err := fx.store.UpdateRange(bg, r); err != nil {
		t.Fatal(err)
	}
}

// The agent is sent the server's pace and port list, and what it finds lands in the Found list with
// the agent named; the vendor, the new-device entry and the rules are the server's, as for any scan.
func TestAgentScanResultsLandInFoundWithTheAgentNamed(t *testing.T) {
	fx, fa := newAgentFixture(t)
	hid := fx.addAgent(t, "edge", "192.0.2.10", true)
	fx.setSettings(t, func(s *Settings) { s.Pace = "quiet"; s.PortList = ListShort; s.ExtraPorts = []int{8888} })
	r := fx.addAgentRange(t, "vlan", "192.0.2.0/24", "edge")
	fa.report = agentproto.ScanReport{State: agentproto.ScanDone, Done: 254, Total: 254, Devices: []agentproto.ScanDevice{
		{Address: "192.0.2.1", Names: []string{"gw.example.com"}, MAC: "aa:bb:cc:00:00:01", Ports: []int{22, 443}, Pingable: true},
		{Address: "192.0.2.2", Ports: []int{}},
		{Address: "198.51.100.9", Ports: []int{80}}, // outside the range: not taken
		{Address: "not an address"},
	}}
	if queued, _, err := fx.mgr.Request(bg, r.ID); err != nil || !queued {
		t.Fatalf("request: %v %v", queued, err)
	}
	if st := fx.mgr.Status(bg); len(st.Queue) != 1 || st.Queue[0].Agent != "edge" {
		t.Errorf("status %+v", st)
	}
	if !fx.mgr.RunNextAgent(bg, hid) {
		t.Fatal("nothing queued on the agent")
	}
	if fx.mgr.RunNextAgent(bg, hid) {
		t.Error("the queue should be empty")
	}

	if len(fa.jobs) != 1 {
		t.Fatalf("jobs %+v", fa.jobs)
	}
	job := fa.jobs[0]
	want := Quiet
	if fa.hosts[0] != "edge" || job.CIDR != "192.0.2.0/24" || job.Rate != want.Rate || job.WaitMS != int(want.Wait.Milliseconds()) ||
		!slices.Equal(job.Ports, PortList(ListShort, []int{8888})) {
		t.Errorf("job %+v for %v", job, fa.hosts)
	}

	ds, _ := fx.store.ListDevices(bg, ShowListed)
	if len(ds) != 2 {
		t.Fatalf("devices %+v", ds)
	}
	d := ds[0]
	if d.Address != "192.0.2.1" || d.ScannedBy != "edge" || d.MAC != "aa:bb:cc:00:00:01" || d.Names[0] != "gw.example.com" || !slices.Equal(d.Ports, []int{22, 443}) ||
		d.Range != "vlan" || !d.New || d.NewAt == nil {
		t.Errorf("device %+v", d)
	}
	got, _ := fx.store.GetRange(bg, r.ID)
	if got.LastScanAt == nil || *got.LastScanFound != 4 || got.LastScanError != "" || got.LastSkipAt != nil {
		t.Errorf("range %+v", got)
	}
	if st := fx.mgr.Status(bg); len(st.Agents) != 0 || len(st.Queue) != 0 {
		t.Errorf("status after the scan %+v", st)
	}

	// A later scan by the server of the same address clears the agent's mark.
	if _, err := fx.store.Upsert(bg, r.ID, []Found{{Address: netip.MustParseAddr("192.0.2.1"), Ports: []int{22}}}); err != nil {
		t.Fatal(err)
	}
	if d, _ = fx.store.GetDevice(bg, d.ID); d.ScannedBy != "" {
		t.Errorf("scanned by %q after a server scan", d.ScannedBy)
	}
}

// An agent that is offline when a scan is asked for, or due, is skipped and shown, never queued.
func TestOfflineAgentScanIsSkippedAndShownNotQueued(t *testing.T) {
	fx, fa := newAgentFixture(t)
	hid := fx.addAgent(t, "edge", "192.0.2.10", true)
	r := fx.addAgentRange(t, "vlan", "192.0.2.0/24", "edge")
	fa.online["edge"] = false

	queued, skipped, err := fx.mgr.Request(bg, r.ID)
	if err != nil || queued || skipped != SkipAgentOffline {
		t.Fatalf("request: %v %q %v", queued, skipped, err)
	}
	if st := fx.mgr.Status(bg); len(st.Queue) != 0 || fx.mgr.RunNextAgent(bg, hid) {
		t.Fatalf("a skipped scan was kept: %+v", st)
	}
	got, _ := fx.store.GetRange(bg, r.ID)
	if got.LastSkipReason != SkipAgentOffline || got.LastSkipAt == nil || !got.LastSkipAt.Equal(fx.clk.Now()) {
		t.Errorf("range %+v", got)
	}

	// The schedule: due, skipped once, and tried again one interval later, not at every tick.
	fx.setSchedule(t, r.ID)
	fx.clk.Advance(2 * time.Hour)
	fx.mgr.Tick(bg)
	first, _ := fx.store.GetRange(bg, r.ID)
	fx.clk.Advance(time.Minute)
	fx.mgr.Tick(bg)
	again, _ := fx.store.GetRange(bg, r.ID)
	if !again.LastSkipAt.Equal(*first.LastSkipAt) || !first.LastSkipAt.After(*got.LastSkipAt) {
		t.Errorf("skips at %v then %v", first.LastSkipAt, again.LastSkipAt)
	}
	fa.online["edge"] = true
	fx.clk.Advance(2 * time.Hour)
	fx.mgr.Tick(bg)
	if st := fx.mgr.Status(bg); len(st.Queue) != 1 {
		t.Errorf("back online and due: %+v", st)
	}

	// An agent that goes away while the scan waits: skipped when its turn comes.
	fa.online["edge"] = false
	if !fx.mgr.RunNextAgent(bg, hid) {
		t.Fatal("nothing queued")
	}
	if len(fa.jobs) != 0 {
		t.Errorf("an offline agent was asked: %+v", fa.jobs)
	}
}

// An agent too old, or removed, is skipped with its own reason. A scan the agent could not finish is
// the scan's outcome.
func TestAgentScanFailuresAreShown(t *testing.T) {
	fx, fa := newAgentFixture(t)
	hid := fx.addAgent(t, "edge", "192.0.2.10", true)
	r := fx.addAgentRange(t, "vlan", "192.0.2.0/24", "edge")

	fa.report = agentproto.ScanReport{State: agentproto.ScanRefused, Error: "@scan_outside_segment"}
	_, _, _ = fx.mgr.Request(bg, r.ID)
	fx.mgr.RunNextAgent(bg, hid)
	got, _ := fx.store.GetRange(bg, r.ID)
	if got.LastScanError != "@scan_outside_segment" || got.LastScanAt == nil {
		t.Errorf("a refused scan: %+v", got)
	}

	// Its host is removed: the range stays an agent's range that nobody scans.
	if err := fx.store.DB.Write(bg, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(bg, `DELETE FROM hosts WHERE id = ?`, hid)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	got, _ = fx.store.GetRange(bg, r.ID)
	if got.ScanFrom != ScanFromAgent || got.Agent != "" {
		t.Fatalf("range after the host went: %+v", got)
	}
	if queued, skipped, _ := fx.mgr.Request(bg, r.ID); queued || skipped != SkipAgentRemoved {
		t.Errorf("request: %v %q", queued, skipped)
	}
	got.Name = "renamed" // an edit that keeps it as it is
	if saved, err := fx.store.UpdateRange(bg, got); err != nil || saved.ScanFrom != ScanFromAgent || saved.Agent != "" {
		t.Errorf("rename: %+v %v", saved, err)
	}
	if fx.net.probes.Load() != 0 {
		t.Errorf("the server probed %d times", fx.net.probes.Load())
	}
}

// Two ranges of one agent run one after the other, and a server scan is not held back by an agent's.
func TestScansAreQueuedPerAgent(t *testing.T) {
	fx, fa := newAgentFixture(t)
	hid := fx.addAgent(t, "edge", "192.0.2.10", true)
	a := fx.addAgentRange(t, "a", "192.0.2.0/25", "edge")
	b := fx.addAgentRange(t, "b", "192.0.2.0/26", "edge")
	srv := fx.addRange(t, "server-side", "198.51.100.0/30")
	fa.report = agentproto.ScanReport{State: agentproto.ScanDone}
	for _, id := range []int64{a.ID, b.ID} {
		if q, _, _ := fx.mgr.Request(bg, id); !q {
			t.Fatalf("range %d not queued", id)
		}
	}
	if q, _, _ := fx.mgr.Request(bg, a.ID); q {
		t.Error("a range already waiting was queued twice")
	}
	if q, _, _ := fx.mgr.Request(bg, srv.ID); !q {
		t.Fatal("the server's range is not held back by the agent's queue")
	}
	st := fx.mgr.Status(bg)
	if len(st.Queue) != 3 {
		t.Fatalf("queue %+v", st.Queue)
	}
	fx.mgr.RunNextAgent(bg, hid)
	fx.mgr.RunNextAgent(bg, hid)
	if len(fa.jobs) != 2 || fa.jobs[0].CIDR != "192.0.2.0/25" || fa.jobs[1].CIDR != "192.0.2.0/26" {
		t.Errorf("jobs %+v", fa.jobs)
	}
}

// A neighbor in a range an agent scans is the agent's to look at: the server's own table does not
// make it probe the range.
func TestPassiveDiscoveryLeavesAnAgentsRangeToTheAgent(t *testing.T) {
	fx, _ := newAgentFixture(t)
	fx.addAgent(t, "edge", "192.0.2.10", true)
	fx.addAgentRange(t, "vlan", "192.0.2.0/24", "edge")
	fx.setSettings(t, func(s *Settings) { s.PassiveEnabled = true })
	if fx.mgr.HandleNeighbor(bg, Neighbor{IP: netip.MustParseAddr("192.0.2.4"), MAC: iana}) {
		t.Error("the server queued a probe in a range an agent scans")
	}
}
