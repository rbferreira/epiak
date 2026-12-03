// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package discovery

import (
	"context"
	"database/sql"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
)

// AgentLink is what the manager asks of the server's agents (spec 070): whether an agent can take a
// scan now, and to run one and wait for its report. *agentsrv.Service is one.
type AgentLink interface {
	// CanScan reports whether the host's agent has an open connection and announced it can scan.
	CanScan(host string) bool
	// RunScan sends the job, passes progress along, and returns the agent's final report. A scan
	// that cannot finish (the agent went away, or stopped reporting) comes back as a report in the
	// failed state with a coded Error; the error is only for ctx.
	RunScan(ctx context.Context, host string, job agentproto.ScanJob, progress func(done, total int)) (agentproto.ScanReport, error)
}

// CancellingAgents is what an AgentLink may also offer: to stop a scan it gave an agent, so that it
// can be given again with a changed list (spec 106). It says whether the agent was asked to stop: an
// agent that does not know how is left to finish, and the devices it reports at an address added
// meanwhile are dropped when they come back.
type CancellingAgents interface {
	CancelScan(host string, id int64) bool
}

// ExcludingAgents is what an AgentLink may also offer: whether the host's connected agent knows the
// list of addresses never scanned (spec 106). A link without it is taken not to know.
type ExcludingAgents interface {
	CanExclude(host string) bool
}

// exclusionBlock says why a scan of an agent's range cannot be given to its agent: some address of
// the range is excluded and the agent does not know the list. An older agent only reads a CIDR, so
// it could not be given the addresses either; it would probe what must be left alone. The scan is
// skipped, shown on the range, until the agent is updated. A range with nothing excluded in it is
// never blocked.
func (m *Manager) exclusionBlock(ctx context.Context, r Range) string {
	prefix, err := ParseCIDR(r.CIDR)
	if err != nil {
		return ""
	}
	skip, err := m.Store.Exclusions(ctx)
	if err != nil {
		m.Log.Warn("discovery: exclusions", "error", err)
		return SkipAgentNoExclusions // not knowing the list is not a reason to scan
	}
	if skip.CountIn(prefix) == 0 {
		return ""
	}
	if ea, ok := m.Agents.(ExcludingAgents); ok && ea.CanExclude(r.Agent) {
		return ""
	}
	return SkipAgentNoExclusions
}

// agentCanScan says whether the host's agent ever announced it can scan.
func (s *Store) agentCanScan(ctx context.Context, hostID int64) bool {
	var can sql.NullBool
	_ = s.DB.Read().QueryRowContext(ctx, `SELECT can_scan FROM agents WHERE host_id = ?`, hostID).Scan(&can)
	return can.Bool
}

// startAgentWorker drains an agent's queue on its own goroutine, so a long scan of the server does
// not hold it back and the agent's scans run one after the other. Only the loop of the server (Run)
// has a context to run them on; tests call RunNextAgent themselves. The caller holds m.mu.
func (m *Manager) startAgentWorker(hostID int64) {
	if m.runCtx == nil || m.agentWorker[hostID] {
		return
	}
	m.agentWorker[hostID] = true
	ctx := m.runCtx
	m.runWG.Add(1)
	go func() {
		defer m.runWG.Done()
		for ctx.Err() == nil && m.RunNextAgent(ctx, hostID) {
		}
		m.mu.Lock()
		delete(m.agentWorker, hostID)
		again := len(m.agentQ[hostID]) > 0 && ctx.Err() == nil
		if again {
			m.startAgentWorker(hostID)
		}
		m.mu.Unlock()
	}()
}

// RunNextAgent runs the first scan of the agent's queue to its end; it is false when the queue is
// empty. The agent probes and the manager stores what it reports, as it does for a scan of the
// server. A scan whose agent is away by then is skipped, not kept.
func (m *Manager) RunNextAgent(ctx context.Context, hostID int64) bool {
	m.mu.Lock()
	m.init()
	q := m.agentQ[hostID]
	if len(q) == 0 {
		m.mu.Unlock()
		return false
	}
	id := q[0]
	m.agentQ[hostID] = q[1:]
	if len(m.agentQ[hostID]) == 0 {
		delete(m.agentQ, hostID)
	}
	m.mu.Unlock()

	r, err := m.Store.GetRange(ctx, id)
	if err != nil || r.ScanFrom != ScanFromAgent || m.Store.agentHostID(ctx, id) != hostID {
		return true // removed or given to someone else while it waited
	}
	if m.Agents == nil || !m.Agents.CanScan(r.Agent) {
		m.skip(ctx, r, SkipAgentOffline)
		return true
	}
	set, err := m.Store.GetSettings(ctx)
	if err != nil {
		m.Log.Warn("discovery: settings", "error", err)
		return true
	}
	if reason := m.exclusionBlock(ctx, r); reason != "" {
		m.skip(ctx, r, reason)
		return true
	}
	pace, _ := PaceByName(set.Pace)
	ports := PortList(set.PortList, set.ExtraPorts)
	prefix, err := ParseCIDR(r.CIDR)
	if err != nil {
		return true
	}
	// The list is read once per dispatch: the count and the entries sent agree. When it changes while
	// the agent scans, the job is cancelled and given again with the new list, so that what the agent
	// has not yet probed is left alone too.
	var (
		skipped int
		started time.Time
		run     *Running
		rep     agentproto.ScanReport
		runErr  error
	)
	first := m.Clock.Now()
	for {
		changed := m.Store.ExclusionsChanged() // taken before the list is read: a change in between is not lost
		skip, entries, err := m.Store.ExclusionList(ctx)
		if err != nil {
			m.Log.Warn("discovery: exclusions", "error", err)
			m.mu.Lock()
			delete(m.agentRun, hostID)
			m.mu.Unlock()
			return true
		}
		skipped = skip.CountIn(prefix)
		started = m.Clock.Now()
		run = &Running{RangeID: id, Name: r.Name, Total: Count(prefix) - skipped, StartedAt: first, Agent: r.Agent}
		m.mu.Lock()
		m.agentRun[hostID] = run
		m.mu.Unlock()
		m.Log.Info("discovery: agent scan started", "range", r.Name, "agent", r.Agent, "addresses", run.Total, "never_scanned", skipped, "pace", pace.Name, "ports", len(ports))

		job := agentproto.ScanJob{ID: started.UnixNano(), CIDR: prefix.String(), Ports: ports, Rate: pace.Rate, WaitMS: int(pace.Wait.Milliseconds()), Exclude: entries}
		jctx, cancel := context.WithCancel(ctx)
		var restart atomic.Bool
		watched := make(chan struct{})
		go func() {
			defer close(watched)
			select {
			case <-changed:
				if c, ok := m.Agents.(CancellingAgents); ok && c.CancelScan(r.Agent, job.ID) {
					restart.Store(true)
					cancel()
				}
			case <-jctx.Done():
			}
		}()
		rep, runErr = m.Agents.RunScan(jctx, r.Agent, job, func(done, total int) {
			m.mu.Lock()
			run.Done = done
			if total > 0 {
				run.Total = total
			}
			m.mu.Unlock()
		})
		cancel()
		<-watched
		if restart.Load() && ctx.Err() == nil {
			m.Log.Info("discovery: the list of addresses never scanned changed during an agent scan; scanning again with it", "range", r.Name, "agent", r.Agent)
			continue
		}
		break
	}
	started = first
	if runErr != nil && ctx.Err() != nil { // the server is stopping: the scan is not an outcome to record
		m.mu.Lock()
		delete(m.agentRun, hostID)
		m.mu.Unlock()
		return false
	}
	wctx := context.WithoutCancel(ctx) // a stopped server must still be able to write what it found
	errText, found, created := "", 0, 0
	switch {
	case runErr != nil:
		errText = runErr.Error()
	case rep.State == agentproto.ScanDone:
		found = len(rep.Devices)
		created, err = m.Store.UpsertFromAgent(wctx, id, hostID, prefix, rep.Devices)
		if err != nil {
			errText = fmt.Sprint(err)
			m.Log.Warn("discovery: store", "error", err)
		}
	default:
		errText = rep.Error
		if errText == "" {
			errText = "@scan_failed"
		}
	}
	if err := m.Store.RecordScan(wctx, id, m.Clock.Now(), found, m.Clock.Now().Sub(started), errText); err != nil {
		m.Log.Warn("discovery: record", "error", err)
	}
	if err := m.Store.RecordScanSkipped(wctx, id, skipped); err != nil {
		m.Log.Warn("discovery: record", "error", err)
	}
	if rep.State == agentproto.ScanDone {
		m.afterProbes(wctx)
	}
	m.mu.Lock()
	delete(m.agentRun, hostID)
	m.skipped[id] = false
	m.mu.Unlock()
	m.Log.Info("discovery: agent scan finished", "range", r.Name, "agent", r.Agent, "found", found, "new", created, "error", errText)
	return true
}
