// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package discovery

import (
	"context"
	"log/slog"
	"net/netip"
	"slices"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/inventory"
)

// Running is the scan that is running now.
type Running struct {
	RangeID   int64     `json:"range_id"`
	Name      string    `json:"name"`
	Total     int       `json:"total"` // addresses to probe
	Done      int       `json:"done"`
	StartedAt time.Time `json:"started_at"`
	Agent     string    `json:"agent,omitempty"` // the host whose agent is scanning (spec 070); empty for the server
}

// Queued is a range waiting for its turn.
type Queued struct {
	RangeID int64  `json:"range_id"`
	Name    string `json:"name"`
	Agent   string `json:"agent,omitempty"`
}

// Status is what is scanning and what waits.
type Status struct {
	Running *Running `json:"running"`
	Queue   []Queued `json:"queue"`
	// Agents are the scans running on agents, one at most for each (spec 070); their queues are in Queue.
	Agents []Running `json:"agents"`
}

// Manager runs scans one at a time from a queue, and queues the scheduled ones when they fall due.
// Its state is in memory: a restart forgets a running scan and the queue, and the schedule starts
// again. Enqueue, Tick and RunNext are synchronous, so tests drive them without goroutines; Run is
// the loop of the server.
type Manager struct {
	Store   *Store
	Scanner *Scanner
	Clock   clock.Clock
	Log     *slog.Logger
	// Audit records what the schedule does (a scan it starts); the API records what a person does.
	Audit func(ctx context.Context, action, object string, detail map[string]any)

	// Spec 066. OUI keeps the vendor registry while its setting is on (nil: no registry). Inventory
	// lets rules make hosts (nil: rules do nothing); PackageOK says whether a host package exists;
	// HostsMade is told which hosts a rule made, and which of them got a package, so the monitoring
	// applies them. Watch is the neighbor listener (WatchNeighbors by default; tests give a fake).
	OUI       *OUIUpdater
	Inventory *inventory.Store
	PackageOK func(id string) bool
	HostsMade func(ctx context.Context, hosts, withPackage []string)
	Watch     func(ctx context.Context, fn func(Neighbor)) error
	// Agents scans ranges assigned to an agent (spec 070); nil: such ranges are skipped as offline.
	Agents AgentLink

	mu      sync.Mutex
	queue   []int64
	running *Running
	skipped map[int64]bool // a skip already logged for the current due time
	wake    chan struct{}

	agentQ      map[int64][]int64  // agent host id -> its queue of ranges (spec 070)
	agentRun    map[int64]*Running // agent host id -> its running scan
	agentWorker map[int64]bool     // agent host id -> a goroutine is draining its queue
	runCtx      context.Context    // set by Run: agent scans start on their own goroutines
	runWG       *sync.WaitGroup

	passive      []passiveProbe
	lastPassive  map[netip.Addr]time.Time
	lastIPv6     time.Time
	stopWatch    context.CancelFunc // non-nil while the neighbor listener runs
	watchFailed  bool               // the listener cannot run here
	watchRetryAt time.Time          // after an error that may pass, the listener starts again at this time
	ouiRefreshes atomic.Bool
}

func (m *Manager) init() {
	if m.skipped == nil {
		m.skipped = map[int64]bool{}
	}
	if m.wake == nil {
		m.wake = make(chan struct{}, 1)
	}
	if m.Log == nil {
		m.Log = slog.Default()
	}
	if m.lastPassive == nil {
		m.lastPassive = map[netip.Addr]time.Time{}
	}
	if m.agentQ == nil {
		m.agentQ, m.agentRun, m.agentWorker = map[int64][]int64{}, map[int64]*Running{}, map[int64]bool{}
	}
}

// Wake asks the loop to look at the settings again: a switch changed, so the vendor registry is
// brought in line and the neighbor listener starts or stops.
func (m *Manager) Wake() {
	m.mu.Lock()
	m.init()
	m.mu.Unlock()
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

// Status reports the running scan and the queue.
func (m *Manager) Status(ctx context.Context) Status {
	m.mu.Lock()
	m.init()
	var run *Running
	if m.running != nil {
		r := *m.running
		run = &r
	}
	ids := append([]int64{}, m.queue...)
	var agentIDs []int64
	agents := []Running{}
	for _, q := range m.agentQ {
		agentIDs = append(agentIDs, q...)
	}
	for _, r := range m.agentRun {
		agents = append(agents, *r)
	}
	m.mu.Unlock()
	sort.Slice(agents, func(i, j int) bool { return agents[i].Agent < agents[j].Agent })
	st := Status{Running: run, Queue: []Queued{}, Agents: agents}
	for _, id := range ids {
		if r, err := m.Store.GetRange(ctx, id); err == nil {
			st.Queue = append(st.Queue, Queued{RangeID: id, Name: r.Name})
		}
	}
	for _, id := range agentIDs {
		if r, err := m.Store.GetRange(ctx, id); err == nil {
			st.Queue = append(st.Queue, Queued{RangeID: id, Name: r.Name, Agent: r.Agent})
		}
	}
	return st
}

// active says whether a range is running or queued. The caller holds the lock.
func (m *Manager) active(id int64) bool {
	if m.running != nil && m.running.RangeID == id {
		return true
	}
	for _, r := range m.agentRun {
		if r.RangeID == id {
			return true
		}
	}
	for _, q := range m.agentQ {
		if slices.Contains(q, id) {
			return true
		}
	}
	for _, q := range m.queue {
		if q == id {
			return true
		}
	}
	return false
}

// Enqueue asks for a scan of a range. It is false when the range is already running or queued, or,
// for a range an agent scans, when the scan was skipped (see Request).
func (m *Manager) Enqueue(ctx context.Context, id int64) (bool, error) {
	queued, _, err := m.Request(ctx, id)
	return queued, err
}

// Request asks for a scan of a range, as a person does with Scan now. queued is false when the
// range is already running or queued; skipped is then empty. A range an agent scans is queued on
// that agent, never on the server's queue; when its agent cannot take it now (offline, too old, or
// its host removed) the scan is not queued but skipped: skipped says why (spec 070), and the skip is
// kept on the range.
func (m *Manager) Request(ctx context.Context, id int64) (queued bool, skipped string, err error) {
	r, err := m.Store.GetRange(ctx, id)
	if err != nil {
		return false, "", err
	}
	if r.ScanFrom == ScanFromAgent {
		queued, skipped = m.queueAgent(ctx, r)
		return queued, skipped, nil
	}
	m.mu.Lock()
	m.init()
	defer m.mu.Unlock()
	if m.active(id) {
		return false, "", nil
	}
	m.queue = append(m.queue, id)
	select {
	case m.wake <- struct{}{}:
	default:
	}
	return true, "", nil
}

// queueAgent puts a range on its agent's queue, or skips it, recording why, when the agent cannot
// scan now. A scan is never kept waiting for an agent that is away.
func (m *Manager) queueAgent(ctx context.Context, r Range) (queued bool, skipped string) {
	hid := m.Store.agentHostID(ctx, r.ID)
	reason := ""
	switch {
	case hid == 0:
		reason = SkipAgentRemoved
	case !m.Store.agentCanScan(ctx, hid):
		reason = SkipAgentTooOld
	case m.Agents == nil || !m.Agents.CanScan(r.Agent):
		reason = SkipAgentOffline
	default:
		reason = m.exclusionBlock(ctx, r)
	}
	m.mu.Lock()
	m.init()
	if reason == "" && m.active(r.ID) {
		m.mu.Unlock()
		return false, ""
	}
	if reason == "" {
		m.agentQ[hid] = append(m.agentQ[hid], r.ID)
		m.startAgentWorker(hid)
		select {
		case m.wake <- struct{}{}:
		default:
		}
	}
	m.mu.Unlock()
	if reason != "" {
		m.skip(ctx, r, reason)
	}
	return reason == "", reason
}

// skip records that a scan of the range was skipped and logs it.
func (m *Manager) skip(ctx context.Context, r Range, reason string) {
	m.Log.Info("discovery: scan skipped, its agent cannot scan now", "range", r.Name, "agent", r.Agent, "reason", reason)
	if err := m.Store.RecordSkip(context.WithoutCancel(ctx), r.ID, m.Clock.Now(), reason); err != nil {
		m.Log.Warn("discovery: record skip", "error", err)
	}
}

// Tick queues the scheduled scans that are due. A range due while its previous scan still runs, or
// waits, is skipped and logged once. A range an agent scans goes to its agent's queue, or is skipped
// and shown when the agent is away. It also drops the devices unseen for 90 days.
func (m *Manager) Tick(ctx context.Context) {
	m.mu.Lock()
	m.init()
	m.mu.Unlock()
	ranges, err := m.Store.ListRanges(ctx)
	if err != nil {
		m.Log.Warn("discovery: schedule", "error", err)
		return
	}
	now := m.Clock.Now()
	for _, r := range ranges {
		if !r.ScheduleEnabled || now.Before(dueAt(r)) {
			continue
		}
		m.mu.Lock()
		if m.active(r.ID) {
			if !m.skipped[r.ID] {
				m.skipped[r.ID] = true
				m.Log.Info("discovery: scheduled scan skipped, the previous one of the range is still running", "range", r.Name)
			}
			m.mu.Unlock()
			continue
		}
		m.mu.Unlock()
		detail := map[string]any{"trigger": "schedule", "cidr": r.CIDR}
		if r.ScanFrom == ScanFromAgent {
			if queued, _ := m.queueAgent(ctx, r); !queued {
				continue // skipped and recorded: the next try is one interval later
			}
			detail["agent"] = r.Agent
		} else {
			m.mu.Lock()
			m.queue = append(m.queue, r.ID)
			select {
			case m.wake <- struct{}{}:
			default:
			}
			m.mu.Unlock()
		}
		m.mu.Lock()
		m.skipped[r.ID] = false
		m.mu.Unlock()
		if m.Audit != nil {
			m.Audit(ctx, "discovery.scan", "discovery_range:"+r.Name, detail)
		}
	}
	if _, err := m.Store.Expire(ctx); err != nil {
		m.Log.Warn("discovery: expire", "error", err)
	}
}

// dueAt is when a scheduled range is next due: one interval after its last scan or skipped scan, or
// after it was last saved if it never ran.
func dueAt(r Range) time.Time {
	base := r.UpdatedAt
	if r.LastScanAt != nil && r.LastScanAt.After(base) {
		base = *r.LastScanAt
	}
	if r.LastSkipAt != nil && r.LastSkipAt.After(base) {
		base = *r.LastSkipAt
	}
	return base.Add(time.Duration(r.IntervalS) * time.Second)
}

// RunNext runs the first scan of the queue to its end; it is false when the queue is empty.
func (m *Manager) RunNext(ctx context.Context) bool {
	m.mu.Lock()
	m.init()
	if len(m.queue) == 0 {
		m.mu.Unlock()
		return false
	}
	id := m.queue[0]
	m.queue = m.queue[1:]
	m.mu.Unlock()

	r, err := m.Store.GetRange(ctx, id)
	if err != nil {
		return true // removed while it waited
	}
	if r.ScanFrom == ScanFromAgent {
		return true // an agent's range is never scanned by the server, whatever put it in the queue
	}
	set, err := m.Store.GetSettings(ctx)
	if err != nil {
		m.Log.Warn("discovery: settings", "error", err)
		return true
	}
	pace, _ := PaceByName(set.Pace)
	ports := PortList(set.PortList, set.ExtraPorts)
	prefix, err := ParseCIDR(r.CIDR)
	if err != nil {
		return true
	}
	skip, err := m.Store.Exclusions(ctx)
	if err != nil {
		m.Log.Warn("discovery: exclusions", "error", err) // never scan without knowing what is left alone
		return true
	}
	addrs := Addresses(prefix)
	started := m.Clock.Now()
	m.mu.Lock()
	m.running = &Running{RangeID: id, Name: r.Name, Total: len(addrs) - skip.CountIn(prefix), StartedAt: started}
	m.mu.Unlock()
	m.Log.Info("discovery: scan started", "range", r.Name, "addresses", len(addrs), "never_scanned", skip.CountIn(prefix), "pace", pace.Name, "ports", len(ports))

	found, skipped, scanErr := m.Scanner.ScanExcluding(ctx, addrs, skip, ports, pace, func(done int) {
		m.mu.Lock()
		if m.running != nil {
			m.running.Done = done
		}
		m.mu.Unlock()
	})
	// A stopped server must still be able to write what it found.
	wctx := context.WithoutCancel(ctx)
	errText := ""
	if scanErr != nil {
		errText = scanErr.Error()
	}
	created, err := m.Store.Upsert(wctx, id, found)
	if err != nil {
		errText = err.Error()
		m.Log.Warn("discovery: store", "error", err)
	}
	// A scan the server's stop cut short is not an outcome to record (the agent path does the same):
	// recorded, the range would wait a whole interval after the restart.
	if ctx.Err() == nil {
		if err := m.Store.RecordScan(wctx, id, m.Clock.Now(), len(found), m.Clock.Now().Sub(started), errText); err != nil {
			m.Log.Warn("discovery: record", "error", err)
		}
	}
	if err := m.Store.RecordScanSkipped(wctx, id, skipped); err != nil {
		m.Log.Warn("discovery: record", "error", err)
	}
	m.afterProbes(wctx)
	m.mu.Lock()
	m.running = nil
	m.skipped[id] = false
	m.mu.Unlock()
	m.Log.Info("discovery: scan finished", "range", r.Name, "found", len(found), "new", created, "never_scanned", skipped, "error", errText)
	return true
}

// Run is the loop of the server: it checks the schedule every half minute and runs what is queued,
// until ctx ends.
func (m *Manager) Run(ctx context.Context) {
	m.mu.Lock()
	m.init()
	wake := m.wake
	var wg sync.WaitGroup
	m.runCtx, m.runWG = ctx, &wg
	m.mu.Unlock()
	tick := m.Clock.NewTicker(30 * time.Second)
	defer tick.Stop()
	defer m.stopWatching()
	defer wg.Wait() // the agent scans end with the server
	m.Sync(ctx)
	for {
		for ctx.Err() == nil && (m.RunNext(ctx) || m.RunPassive(ctx)) {
		}
		select {
		case <-ctx.Done():
			return
		case <-wake:
			m.Sync(ctx)
		case <-tick.C():
			m.Tick(ctx)
			m.Sync(ctx)
		}
	}
}
