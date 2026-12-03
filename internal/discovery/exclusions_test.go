// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package discovery

import (
	"context"
	"database/sql"
	"errors"
	"net/netip"
	"slices"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
	"github.com/rbferreira/epiak/internal/inventory"
)

func (fx *fixture) exclude(t *testing.T, entry string) Exclusion {
	t.Helper()
	e, err := fx.store.CreateExclusion(bg, Exclusion{Entry: entry}, "admin")
	if err != nil {
		t.Fatalf("exclude %s: %v", entry, err)
	}
	return e
}

func addr(s string) netip.Addr { return netip.MustParseAddr(s) }

// leftAlone fails when anything at all was asked of one of the addresses.
func (fx *fixture) leftAlone(t *testing.T, what string, ips ...string) {
	t.Helper()
	for _, ip := range ips {
		if n := fx.net.asked(addr(ip)); n != 0 {
			t.Errorf("%s: %s was asked %d times", what, ip, n)
		}
	}
}

func TestExclusionEntriesAreCheckedAndKept(t *testing.T) {
	fx := newFixture(t)
	e := fx.exclude(t, " 192.0.2.10 - 192.0.2.20 ")
	if e.Entry != "192.0.2.10-192.0.2.20" || e.Kind != "range" || e.Addresses != 11 || e.CreatedBy != "admin" || e.Version != 1 {
		t.Errorf("kept %+v", e)
	}
	if n := fx.exclude(t, "192.0.2.77/28"); n.Entry != "192.0.2.64/28" || n.Kind != "network" || n.Addresses != 16 {
		t.Errorf("network %+v", n)
	}
	fx.exclude(t, "192.0.2.15") // overlaps the range: allowed

	for _, c := range []struct{ in, code string }{
		{"", "discovery_exclusion_invalid"},
		{"web1", "discovery_exclusion_invalid"},
		{"192.0.2.0/40", "discovery_exclusion_invalid"},
		{"192.0.2.20-192.0.2.10", "discovery_exclusion_order"},
		{"2001:db8::1", "discovery_exclusion_ipv6"},
		{"2001:db8::/32", "discovery_exclusion_ipv6"},
		{"192.0.2.15", "discovery_exclusion_taken"},
	} {
		var fe *FieldError
		if _, err := fx.store.CreateExclusion(bg, Exclusion{Entry: c.in}, "admin"); !errors.As(err, &fe) || fe.Code != c.code || fe.Field != "entry" {
			t.Errorf("%q: %v, want %s", c.in, err, c.code)
		}
	}
	var fe *FieldError
	long := make([]rune, maxExclusionNote+1)
	for i := range long {
		long[i] = 'x'
	}
	if _, err := fx.store.CreateExclusion(bg, Exclusion{Entry: "192.0.2.99", Note: string(long)}, "admin"); !errors.As(err, &fe) || fe.Field != "note" {
		t.Errorf("a long note: %v", err)
	}

	// Change, then a stale change, then remove.
	e.Note = "a printer that crashes when probed"
	up, err := fx.store.UpdateExclusion(bg, e)
	if err != nil || up.Note != e.Note || up.Version != 2 {
		t.Fatalf("update %+v %v", up, err)
	}
	if _, err := fx.store.UpdateExclusion(bg, e); !errors.Is(err, ErrVersionConflict) {
		t.Errorf("stale: %v", err)
	}
	if err := fx.store.DeleteExclusion(bg, up.ID, 1); !errors.Is(err, ErrVersionConflict) {
		t.Errorf("stale delete: %v", err)
	}
	if err := fx.store.DeleteExclusion(bg, up.ID, up.Version); err != nil {
		t.Error(err)
	}
	if _, err := fx.store.GetExclusion(bg, up.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("after removal: %v", err)
	}
}

func TestTheListHoldsAtMost256Entries(t *testing.T) {
	fx := newFixture(t)
	for i := range MaxExclusions {
		fx.exclude(t, netip.AddrFrom4([4]byte{198, 51, 100, byte(i)}).String())
	}
	var fe *FieldError
	if _, err := fx.store.CreateExclusion(bg, Exclusion{Entry: "203.0.113.1"}, "admin"); !errors.As(err, &fe) || fe.Code != "discovery_exclusion_limit" {
		t.Errorf("the 257th: %v", err)
	}
}

func TestAnEntryThatCoversAWholeRangeSaysSo(t *testing.T) {
	fx := newFixture(t)
	fx.addRange(t, "lab", "192.0.2.0/29")
	fx.addRange(t, "dmz", "198.51.100.0/24")
	whole := fx.exclude(t, "192.0.2.0/24")
	part := fx.exclude(t, "198.51.100.0/25")
	touching := fx.exclude(t, "192.0.2.1-192.0.2.6") // exactly the addresses a scan of lab probes
	if !slices.Equal(whole.Covers, []string{"lab"}) || len(part.Covers) != 0 || !slices.Equal(touching.Covers, []string{"lab"}) {
		t.Errorf("covers: %v, %v, %v", whole.Covers, part.Covers, touching.Covers)
	}
	list, _ := fx.store.ListExclusions(bg)
	if len(list) != 3 {
		t.Fatalf("%d listed", len(list))
	}
	rs, _ := fx.store.ListRanges(bg)
	for _, r := range rs {
		want := map[string]int{"lab": 6, "dmz": 127}[r.Name]
		if r.Excluded != want {
			t.Errorf("%s: %d excluded, want %d", r.Name, r.Excluded, want)
		}
	}
}

// Story 2.3: a device already found leaves the list at once when its address is excluded, whatever its
// mark; a host made from it stays; when the entry is removed the next scan finds it again, as new.
func TestAFoundDeviceLeavesTheListWhenItsAddressIsExcluded(t *testing.T) {
	fx := newFixture(t)
	r := fx.addRange(t, "lab", "192.0.2.0/29")
	fx.net.add("192.0.2.1", fakeHost{ping: true, open: []int{22}})
	fx.net.add("192.0.2.2", fakeHost{ping: true})
	fx.net.add("192.0.2.3", fakeHost{ping: true})
	if _, err := fx.mgr.Enqueue(bg, r.ID); err != nil {
		t.Fatal(err)
	}
	fx.runScan(t)
	ds, _ := fx.store.ListDevices(bg, ShowAll)
	if len(ds) != 3 {
		t.Fatalf("%d found before", len(ds))
	}
	var two Device
	for _, d := range ds {
		if d.Address == "192.0.2.2" {
			two = d
		}
	}
	if err := fx.store.SetState(bg, two.ID, StateKnown); err != nil {
		t.Fatal(err)
	}
	h, err := fx.inv.CreateHost(bg, inventory.Host{Name: "web1", Address: "192.0.2.1"}, true)
	if err != nil {
		t.Fatal(err)
	}

	e := fx.exclude(t, "192.0.2.1-192.0.2.2")
	ds, _ = fx.store.ListDevices(bg, ShowAll)
	if len(ds) != 1 || ds[0].Address != "192.0.2.3" {
		t.Fatalf("after the exclusion: %+v", ds)
	}
	if got, err := fx.inv.GetHost(bg, h.Name); err != nil || got.Address != "192.0.2.1" {
		t.Errorf("the host was touched: %+v %v", got, err)
	}

	if err := fx.store.DeleteExclusion(bg, e.ID, e.Version); err != nil {
		t.Fatal(err)
	}
	if ds, _ = fx.store.ListDevices(bg, ShowAll); len(ds) != 1 {
		t.Fatalf("removing the entry brought something back without a scan: %+v", ds)
	}
	if _, err := fx.mgr.Enqueue(bg, r.ID); err != nil {
		t.Fatal(err)
	}
	fx.runScan(t)
	ds, _ = fx.store.ListDevices(bg, ShowAll)
	if len(ds) != 3 {
		t.Fatalf("found again: %+v", ds)
	}
	for _, d := range ds {
		if d.Address == "192.0.2.2" && (d.State != StateNew || !d.New) {
			t.Errorf("a device found again should be new: %+v", d)
		}
	}
}

// Story 2.1, server scan: no probe of any kind reaches an excluded address (the echo, the ports, the
// reverse lookup, mDNS, NetBIOS, the neighbor table); the others are scanned; the summary says how many.
func TestServerScanSendsNothingToAnExcludedAddress(t *testing.T) {
	fx := newFixture(t)
	r := fx.addRange(t, "lab", "192.0.2.0/28") // .1 to .14
	for _, ip := range []string{"192.0.2.1", "192.0.2.3", "192.0.2.5", "192.0.2.6", "192.0.2.9"} {
		fx.net.add(ip, fakeHost{ping: true, open: []int{22}, names: []string{"x.example.com"}, mac: "aa:bb:cc:00:00:01", mdns: []string{"x"}, netbios: []string{"X"}})
	}
	fx.exclude(t, "192.0.2.3")
	fx.exclude(t, "192.0.2.5-192.0.2.6")
	fx.exclude(t, "192.0.2.8/30") // .8 to .11, with .9 in it

	if _, err := fx.mgr.Enqueue(bg, r.ID); err != nil {
		t.Fatal(err)
	}
	fx.runScan(t)
	fx.leftAlone(t, "server scan", "192.0.2.3", "192.0.2.5", "192.0.2.6", "192.0.2.8", "192.0.2.9", "192.0.2.10", "192.0.2.11")
	for _, ip := range []string{"192.0.2.1", "192.0.2.2", "192.0.2.4", "192.0.2.7", "192.0.2.12"} {
		if fx.net.asked(addr(ip)) == 0 {
			t.Errorf("%s, not excluded, was not scanned", ip)
		}
	}
	ds, _ := fx.store.ListDevices(bg, ShowAll)
	if len(ds) != 1 || ds[0].Address != "192.0.2.1" {
		t.Errorf("found %+v", ds)
	}
	got, _ := fx.store.GetRange(bg, r.ID)
	if got.Addresses != 14 || got.Excluded != 7 || got.LastScanSkipped != 7 || got.LastScanFound == nil || *got.LastScanFound != 1 {
		t.Errorf("range %+v", got)
	}
}

// The check is made when the scan starts, so an entry added while the range waits in the queue holds.
func TestAnEntryAddedWhileTheScanWaitsStillHolds(t *testing.T) {
	fx := newFixture(t)
	r := fx.addRange(t, "lab", "192.0.2.0/29")
	fx.net.add("192.0.2.2", fakeHost{ping: true})
	if _, err := fx.mgr.Enqueue(bg, r.ID); err != nil {
		t.Fatal(err)
	}
	fx.exclude(t, "192.0.2.2")
	fx.runScan(t)
	fx.leftAlone(t, "queued scan", "192.0.2.2")
}

// A scan whose reply comes after the entry was added records nothing for the address.
func TestStoringWhatAScanFoundDropsExcludedAddresses(t *testing.T) {
	fx := newFixture(t)
	r := fx.addRange(t, "lab", "192.0.2.0/29")
	fx.exclude(t, "192.0.2.2")
	_, err := fx.store.Upsert(bg, r.ID, []Found{{Address: addr("192.0.2.2"), Ports: []int{22}}, {Address: addr("192.0.2.3"), Ports: []int{}}})
	if err != nil {
		t.Fatal(err)
	}
	ds, _ := fx.store.ListDevices(bg, ShowAll)
	if len(ds) != 1 || ds[0].Address != "192.0.2.3" {
		t.Errorf("stored %+v", ds)
	}
}

// Story 2.2, passive: an excluded neighbor is not queued, not probed and not recorded, and one that
// was queued before the entry was added is dropped when its turn comes.
func TestPassiveDiscoveryLeavesExcludedNeighborsAlone(t *testing.T) {
	fx := newFixture(t)
	fx.addRange(t, "lab", "192.0.2.0/29")
	fx.setSettings(t, func(s *Settings) { s.PassiveEnabled = true })
	fx.net.add("192.0.2.2", fakeHost{ping: true, open: []int{80}, mac: iana})
	fx.net.add("192.0.2.4", fakeHost{ping: true, open: []int{80}, mac: iana})
	fx.exclude(t, "192.0.2.2")

	if fx.mgr.HandleNeighbor(bg, Neighbor{IP: addr("192.0.2.2"), MAC: iana}) {
		t.Error("an excluded neighbor was queued")
	}
	if !fx.mgr.HandleNeighbor(bg, Neighbor{IP: addr("192.0.2.4"), MAC: iana}) {
		t.Fatal("a neighbor that is not excluded was not queued")
	}
	fx.exclude(t, "192.0.2.4") // while it waits
	fx.runPassive(t)
	fx.leftAlone(t, "passive", "192.0.2.2", "192.0.2.4")
	if ds, _ := fx.store.ListDevices(bg, ShowAll); len(ds) != 0 {
		t.Errorf("recorded %+v", ds)
	}
}

// Story 2.1, agent scan: the agent receives the entries with the job and the devices it reports at
// excluded addresses are not recorded. An agent that does not know the list is not given a range with
// an exclusion in it: the scan is skipped and says why. A range with nothing excluded still goes.
type excludingAgents struct {
	*fakeAgents
	knows bool
}

func (e excludingAgents) CanExclude(string) bool { return e.knows }

func TestAgentScanIsGivenTheListAndReportsAreFiltered(t *testing.T) {
	fx, fa := newAgentFixture(t)
	fx.mgr.Agents = excludingAgents{fa, true}
	hid := fx.addAgent(t, "edge", "192.0.2.10", true)
	r := fx.addAgentRange(t, "vlan", "192.0.2.0/28", "edge")
	fx.exclude(t, "192.0.2.5-192.0.2.6")
	fx.exclude(t, "192.0.2.3")
	fa.report = agentproto.ScanReport{State: agentproto.ScanDone, Devices: []agentproto.ScanDevice{
		{Address: "192.0.2.1", Ports: []int{22}}, {Address: "192.0.2.3", Ports: []int{22}}, // the agent should not, but a bug must not list it
	}}
	if queued, skipped, err := fx.mgr.Request(bg, r.ID); err != nil || !queued || skipped != "" {
		t.Fatalf("request: %v %q %v", queued, skipped, err)
	}
	if !fx.mgr.RunNextAgent(bg, hid) {
		t.Fatal("nothing queued")
	}
	if len(fa.jobs) != 1 || !slices.Equal(fa.jobs[0].Exclude, []string{"192.0.2.3", "192.0.2.5-192.0.2.6"}) {
		t.Fatalf("jobs %+v", fa.jobs)
	}
	ds, _ := fx.store.ListDevices(bg, ShowAll)
	if len(ds) != 1 || ds[0].Address != "192.0.2.1" {
		t.Errorf("stored %+v", ds)
	}
	if got, _ := fx.store.GetRange(bg, r.ID); got.LastScanSkipped != 3 || got.Excluded != 3 {
		t.Errorf("range %+v", got)
	}
}

func TestAnAgentThatDoesNotKnowTheListIsNotGivenAScanWithExclusions(t *testing.T) {
	fx, fa := newAgentFixture(t) // fakeAgents does not offer CanExclude: an agent of an older version
	hid := fx.addAgent(t, "edge", "192.0.2.40", true)
	with := fx.addAgentRange(t, "vlan", "192.0.2.0/26", "edge")
	without := fx.addAgentRange(t, "other", "192.0.2.32/27", "edge")
	fx.exclude(t, "192.0.2.5")

	queued, skipped, err := fx.mgr.Request(bg, with.ID)
	if err != nil || queued || skipped != SkipAgentNoExclusions {
		t.Fatalf("request: %v %q %v", queued, skipped, err)
	}
	if len(fa.jobs) != 0 {
		t.Errorf("the agent was sent %+v", fa.jobs)
	}
	if got, _ := fx.store.GetRange(bg, with.ID); got.LastSkipReason != SkipAgentNoExclusions {
		t.Errorf("not recorded on the range: %+v", got)
	}
	// An entry added after the scan was queued is checked again when the scan starts.
	if queued, _, err := fx.mgr.Request(bg, without.ID); err != nil || !queued {
		t.Fatalf("a range with nothing excluded: %v %v", queued, err)
	}
	fx.exclude(t, "192.0.2.32/28")
	if !fx.mgr.RunNextAgent(bg, hid) || len(fa.jobs) != 0 {
		t.Errorf("a scan was sent after the entry was added: %+v", fa.jobs)
	}
	if got, _ := fx.store.GetRange(bg, without.ID); got.LastSkipReason != SkipAgentNoExclusions {
		t.Errorf("range %+v", got)
	}
}

func TestRemovingARangeKeepsTheList(t *testing.T) {
	fx := newFixture(t)
	r := fx.addRange(t, "lab", "192.0.2.0/29")
	fx.exclude(t, "192.0.2.2")
	if err := fx.store.DeleteRange(bg, r.ID, r.Version); err != nil {
		t.Fatal(err)
	}
	if es, _ := fx.store.ListExclusions(bg); len(es) != 1 {
		t.Errorf("%+v", es)
	}
}

// An entry added after a list was read still holds for it: the scan that runs, and the follow-up of a
// neighbor notification that was already past its check, send nothing to the address.
func TestAnEntryAddedAfterTheListWasReadStillHolds(t *testing.T) {
	fx := newFixture(t)
	fx.net.add("192.0.2.9", fakeHost{ping: true, open: []int{22}})
	before, err := fx.store.Exclusions(bg)
	if err != nil {
		t.Fatal(err)
	}
	if before.Contains(addr("192.0.2.9")) {
		t.Fatal("excluded before the entry exists")
	}
	fx.exclude(t, "192.0.2.9")
	if !before.Contains(addr("192.0.2.9")) {
		t.Fatal("the list read earlier does not see the entry added later")
	}
	found, skipped, _ := fx.mgr.Scanner.ScanExcluding(bg, []netip.Addr{addr("192.0.2.9")}, before, []int{22}, Normal, nil)
	if len(found) != 0 || skipped != 1 {
		t.Errorf("found %v, skipped %d", found, skipped)
	}
	fx.leftAlone(t, "a scan that began before the entry", "192.0.2.9")
	// Changing and removing it are seen too.
	es, _ := fx.store.ListExclusions(bg)
	if err := fx.store.DeleteExclusion(bg, es[0].ID, es[0].Version); err != nil {
		t.Fatal(err)
	}
	if before.Contains(addr("192.0.2.9")) {
		t.Error("a removed entry still holds")
	}
}

// The list is read once for an agent's job: the entries sent and the addresses counted come from the
// same read.
func TestTheListIsReadOnceForTheEntriesAndTheCheck(t *testing.T) {
	fx := newFixture(t)
	fx.exclude(t, "192.0.2.5-192.0.2.6")
	fx.exclude(t, "192.0.2.3")
	ex, entries, err := fx.store.ExclusionList(bg)
	if err != nil || !slices.Equal(entries, []string{"192.0.2.3", "192.0.2.5-192.0.2.6"}) {
		t.Fatalf("%v %v", entries, err)
	}
	if got := ex.CountIn(netip.MustParsePrefix("192.0.2.0/28")); got != 3 {
		t.Errorf("counted %d", got)
	}
}

// Something is recorded at an excluded address only if the entry came after: the check and the insert
// are one transaction, serial with the creation of an entry and its purge. Here the entry is being
// created (its transaction holds the write connection) when the scan's devices arrive; they must wait
// for it and then not be recorded.
func TestDevicesAreNotRecordedAtAnAddressExcludedAMomentBefore(t *testing.T) {
	fx := newFixture(t)
	r := fx.addRange(t, "lab", "192.0.2.0/28")
	holding, release := make(chan struct{}), make(chan struct{})
	created := make(chan error, 1)
	go func() {
		created <- fx.store.DB.Write(bg, func(tx *sql.Tx) error {
			if _, err := fx.store.CreateExclusionTx(bg, tx, Exclusion{Entry: "192.0.2.7"}, "admin"); err != nil {
				return err
			}
			close(holding)
			<-release
			return nil
		})
	}()
	<-holding
	recorded := make(chan error, 1)
	go func() {
		_, err := fx.store.Upsert(bg, r.ID, []Found{{Address: addr("192.0.2.7"), Ports: []int{22}}, {Address: addr("192.0.2.8"), Ports: []int{22}}})
		recorded <- err
	}()
	time.Sleep(200 * time.Millisecond) // the scan's write is waiting behind the entry's
	close(release)
	if err := <-created; err != nil {
		t.Fatal(err)
	}
	if err := <-recorded; err != nil {
		t.Fatal(err)
	}
	ds, _ := fx.store.ListDevices(bg, ShowAll)
	if len(ds) != 1 || ds[0].Address != "192.0.2.8" {
		t.Errorf("recorded %+v", ds)
	}
}

// An entry of the whole address space is counted in 64 bits.
func TestAWholeNetworkIsCountedWithoutOverflow(t *testing.T) {
	fx := newFixture(t)
	e := fx.exclude(t, "0.0.0.0/0")
	if n := e.Addresses; n != int64(1)<<32 { // an int64: a /0 does not fit 32 bits
		t.Errorf("%d addresses", n)
	}
}

// cancellingAgents hands out the first job and keeps it until it is cancelled, as an agent in the
// middle of a long scan does; the second job it answers at once.
type cancellingAgents struct {
	excludingAgents
	started   chan struct{}
	cancelled []int64
	calls     int
}

func (c *cancellingAgents) RunScan(ctx context.Context, host string, job agentproto.ScanJob, progress func(done, total int)) (agentproto.ScanReport, error) {
	c.mu.Lock()
	c.calls++
	first := c.calls == 1
	c.mu.Unlock()
	if !first {
		return c.excludingAgents.RunScan(ctx, host, job, progress)
	}
	c.mu.Lock()
	c.jobs = append(c.jobs, job)
	c.mu.Unlock()
	close(c.started)
	<-ctx.Done()
	return agentproto.ScanReport{}, ctx.Err()
}

func (c *cancellingAgents) CancelScan(_ string, id int64) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cancelled = append(c.cancelled, id)
	return true
}

// An entry added while an agent scans: the job is cancelled and given again with the new list.
func TestAnEntryAddedWhileAnAgentScansGivesTheJobAgainWithTheNewList(t *testing.T) {
	fx, fa := newAgentFixture(t)
	ca := &cancellingAgents{excludingAgents: excludingAgents{fa, true}, started: make(chan struct{})}
	fx.mgr.Agents = ca
	hid := fx.addAgent(t, "edge", "192.0.2.10", true)
	r := fx.addAgentRange(t, "vlan", "192.0.2.0/28", "edge")
	fx.exclude(t, "192.0.2.3")
	fa.report = agentproto.ScanReport{State: agentproto.ScanDone}
	if queued, _, err := fx.mgr.Request(bg, r.ID); err != nil || !queued {
		t.Fatalf("request: %v %v", queued, err)
	}
	done := make(chan struct{})
	go func() { defer close(done); fx.mgr.RunNextAgent(bg, hid) }()
	<-ca.started
	fx.exclude(t, "192.0.2.9")
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the scan did not finish")
	}
	if len(ca.cancelled) != 1 || ca.calls != 2 || len(ca.jobs) != 2 {
		t.Fatalf("cancelled %v, calls %d, jobs %+v", ca.cancelled, ca.calls, ca.jobs)
	}
	if slices.Contains(ca.jobs[0].Exclude, "192.0.2.9") || !slices.Equal(ca.jobs[1].Exclude, []string{"192.0.2.3", "192.0.2.9"}) {
		t.Errorf("the lists given: %v then %v", ca.jobs[0].Exclude, ca.jobs[1].Exclude)
	}
	if got, _ := fx.store.GetRange(bg, r.ID); got.LastScanSkipped != 2 || got.LastScanError != "" {
		t.Errorf("range %+v", got)
	}
}
