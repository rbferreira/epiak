// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package scan runs the scan of its own segment that the server asks of the agent (spec 070,
// ADR-0018). It probes with the code the server's scans use (internal/netscan): an ICMP echo, a TCP
// connect to the port list, the MAC from the kernel's neighbor table, and the names. It opens no
// port (ADR-0008): the request came over the connection the agent already has and the answer goes
// back over it. The server sends the pace; the limits of agentproto hold whatever it asks, and the
// agent refuses a range none of its own addresses is in, so a server cannot point agents at a
// network of its choice.
package scan

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"runtime/debug"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/netscan"
)

// Sender takes the reports: the connection to the server.
type Sender interface {
	Results(ctx context.Context, res agentproto.Results) error
}

// Runner runs scans, one at a time.
type Runner struct {
	send  Sender
	log   *slog.Logger
	net   netscan.Network
	clock clock.Clock
	addrs func() []netip.Addr // the host's own addresses
	busy  atomic.Bool

	mu     sync.Mutex
	curID  int64              // the job running, 0 when none
	cancel context.CancelFunc // ends it
	idle   chan struct{}      // closed when it has ended
}

// New returns a Runner on the real network.
func New(send Sender, log *slog.Logger) *Runner {
	return &Runner{send: send, log: log, net: netscan.RealNetwork{}, clock: clock.Real(), addrs: HostAddresses}
}

// HostAddresses lists the addresses of the host's interfaces, loopback and link-local left out.
func HostAddresses() []netip.Addr {
	as, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	var out []netip.Addr
	for _, a := range as {
		n, ok := a.(*net.IPNet)
		if !ok {
			continue
		}
		ip, ok := netip.AddrFromSlice(n.IP)
		if !ok {
			continue
		}
		if ip = ip.Unmap(); ip.IsLoopback() || ip.IsLinkLocalUnicast() {
			continue
		}
		out = append(out, ip)
	}
	return out
}

// Refusal codes, in ScanReport.Error.
const (
	errInvalid = "@scan_invalid"
	errOutside = "@scan_outside_segment"
	errBusy    = "@scan_busy"
)

// Plan is a job that passed the checks: what to probe and how fast.
type Plan struct {
	Addrs   []netip.Addr
	Ports   []int
	Pace    netscan.Pace
	Exclude netscan.Exclusions // never probed (spec 106)
}

// Validate checks a job against the agent's limits and the host's own addresses. The error is a
// refusal code.
func Validate(job agentproto.ScanJob, own []netip.Addr) (Plan, error) {
	p, err := netip.ParsePrefix(job.CIDR)
	if err != nil || !p.Addr().Is4() || p.Bits() < agentproto.ScanMinPrefix || p.Bits() > 32 {
		return Plan{}, errors.New(errInvalid)
	}
	p = p.Masked()
	wait := time.Duration(job.WaitMS) * time.Millisecond
	if job.Rate < 1 || job.Rate > agentproto.ScanMaxRate || wait < 100*time.Millisecond || wait > agentproto.ScanMaxWait ||
		len(job.Ports) > agentproto.ScanMaxPorts {
		return Plan{}, errors.New(errInvalid)
	}
	for _, port := range job.Ports {
		if port < 1 || port > 65535 {
			return Plan{}, errors.New(errInvalid)
		}
	}
	if len(job.Exclude) > agentproto.ScanMaxExclude {
		return Plan{}, errors.New(errInvalid)
	}
	exclude, err := netscan.ParseEntries(job.Exclude) // an entry the agent cannot read is a refusal, never a scan that ignores it
	if err != nil {
		return Plan{}, errors.New(errInvalid)
	}
	if !slices.ContainsFunc(own, p.Contains) {
		return Plan{}, errors.New(errOutside)
	}
	return Plan{Addrs: netscan.Addresses(p), Ports: slices.Clone(job.Ports), Pace: netscan.Pace{Name: "server", Rate: job.Rate, Wait: wait}, Exclude: exclude}, nil
}

// Run scans for the job and reports progress and the result. It returns when the scan ends; the
// caller runs it in its own goroutine.
func (r *Runner) Run(ctx context.Context, job agentproto.ScanJob) {
	if !r.busy.CompareAndSwap(false, true) {
		r.report(ctx, agentproto.ScanReport{ID: job.ID, State: agentproto.ScanRefused, Error: errBusy})
		return
	}
	sctx, cancel := context.WithCancel(ctx)
	idle := make(chan struct{})
	r.mu.Lock()
	r.curID, r.cancel, r.idle = job.ID, cancel, idle
	r.mu.Unlock()
	defer func() {
		cancel()
		r.mu.Lock()
		r.curID, r.cancel, r.idle = 0, nil, nil
		r.mu.Unlock()
		r.busy.Store(false)
		close(idle)
	}()
	plan, err := Validate(job, r.addrs())
	if err != nil {
		r.log.Warn("refused a scan", "range", job.CIDR, "reason", err.Error())
		r.report(ctx, agentproto.ScanReport{ID: job.ID, State: agentproto.ScanRefused, Error: err.Error()})
		return
	}
	_, skipped := plan.Exclude.Filter(plan.Addrs)
	total := len(plan.Addrs) - skipped
	r.log.Info("scanning", "range", job.CIDR, "addresses", total, "never_scanned", skipped, "rate", job.Rate, "ports", len(plan.Ports))
	r.report(ctx, agentproto.ScanReport{ID: job.ID, State: agentproto.ScanRunning, Total: total})

	var (
		mu   sync.Mutex
		last = r.clock.Now()
	)
	progress := func(done int) {
		mu.Lock()
		now := r.clock.Now()
		due := now.Sub(last) >= agentproto.ScanProgressGap
		if due {
			last = now
		}
		mu.Unlock()
		if due {
			r.report(ctx, agentproto.ScanReport{ID: job.ID, State: agentproto.ScanRunning, Done: done, Total: total})
		}
	}
	found, _, err := (&netscan.Scanner{Net: r.net, Clock: r.clock}).ScanExcluding(sctx, plan.Addrs, plan.Exclude, plan.Ports, plan.Pace, progress)
	if ctx.Err() != nil {
		return // the agent is stopping: the server sees the connection end
	}
	if sctx.Err() != nil {
		r.log.Info("scan cancelled by the server", "range", job.CIDR) // it gives the job again, with a changed list
		return
	}
	rep := agentproto.ScanReport{ID: job.ID, State: agentproto.ScanDone, Done: total, Total: total}
	if err != nil {
		rep.State, rep.Error = agentproto.ScanFailed, fmt.Sprintf("@scan_failed|%s", err)
	}
	for _, f := range found {
		if len(rep.Devices) == agentproto.ScanMaxDevices {
			break
		}
		rep.Devices = append(rep.Devices, agentproto.ScanDevice{Address: f.Address.String(), Names: f.Names, MAC: f.MAC, Ports: f.Ports, Pingable: f.Pingable})
	}
	r.log.Info("scan finished", "range", job.CIDR, "found", len(found))
	// Under sctx, not ctx: a cancel that comes while the final report is being retried ends the
	// retries at once, instead of Cancel giving up after 5 seconds with the agent still busy.
	r.report(sctx, rep)
	// A scan parks dozens of goroutines at once; give their stacks and the garbage back, so the agent
	// returns to its usual size (ADR-0011's 25 MB) when it is over.
	debug.FreeOSMemory()
}

// Cancel stops the scan with this id, if it is the one running, and waits until it has ended, so that
// the job the server gives next finds the agent free. It is a request of the server, which sends it
// when the list of addresses never scanned changes while the scan runs; nothing is reported for the
// scan it stopped.
func (r *Runner) Cancel(id int64) {
	r.mu.Lock()
	cancel, idle := r.cancel, r.idle
	match := r.curID == id
	r.mu.Unlock()
	if !match || cancel == nil {
		return
	}
	cancel()
	select {
	case <-idle:
	case <-time.After(5 * time.Second):
	}
}

// report sends one report. The final ones are tried again a few times, since the connection may be
// coming back; progress is not worth it.
func (r *Runner) report(ctx context.Context, rep agentproto.ScanReport) {
	tries := 1
	if rep.State != agentproto.ScanRunning {
		tries = 3
	}
	for i := range tries {
		if err := r.send.Results(ctx, agentproto.Results{Scan: &rep}); err == nil {
			return
		} else if i == tries-1 {
			r.log.Warn("sending a scan report failed", "state", rep.State, "err", err)
			return
		}
		select {
		case <-r.clock.After(2 * time.Second):
		case <-ctx.Done():
			return
		}
	}
}
