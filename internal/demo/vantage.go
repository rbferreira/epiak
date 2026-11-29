// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package demo

import (
	"context"
	"fmt"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
	"github.com/rbferreira/epiak/internal/checks"
	"github.com/rbferreira/epiak/internal/inventory"
	tsstore "github.com/rbferreira/epiak/internal/store"
)

// The check that runs from two vantages (spec 092): the website, from the server and from the
// agent of the offsite machine, which sees it from outside.
const (
	vantageCheckHost = "web1"
	vantageCheck     = "http"
	vantageAgentHost = "offsite1"
)

// vantageOutage is when one vantage failed and the other did not.
type vantageOutage struct {
	from, to time.Time
	vantage  string // the agent's host
}

// VantageDown reports whether the offsite agent's run of the check fails at t.
func (sc *Scenario) VantageDown(t time.Time) bool {
	for _, o := range sc.vantages {
		if !t.Before(o.from) && t.Before(o.to) {
			return true
		}
	}
	return false
}

// StartOffset is when each check first runs after the demo starts: within a few seconds, spread by
// the check's number so they do not all run at the same instant, so every check has a state at
// once (the product spreads them over their interval).
func (d *Demo) StartOffset(c inventory.Check, _ time.Duration) time.Duration {
	return time.Duration(c.ID%20) * 150 * time.Millisecond
}

// ProbeSender answers for the demo's agents the runs the server would send them: what the scenario
// says the offsite machine sees. Give it to checks.Scheduler.SetProbes.
func (d *Demo) ProbeSender() checks.ProbeSender { return probeSender{d} }

type probeSender struct{ d *Demo }

func (p probeSender) Probe(_ context.Context, host string, job agentproto.ProbeJob) (agentproto.ProbeResult, error) {
	sc := p.d.Scenario
	now := time.Now().UTC()
	res := agentproto.ProbeResult{ID: job.ID, Check: job.Check, State: agentproto.ProbeUp,
		DurationMS: int64(sc.LatencyMs(vantageCheckHost, vantageCheck, now)) + 26}
	if host == vantageAgentHost && sc.VantageDown(now) {
		res.State, res.Reason = agentproto.ProbeDown, "@timeout"
	}
	return res, nil
}

// vantageGen writes the per-vantage series of the check (spec 092): what the scheduler writes on
// each scheduled round.
type vantageGen struct {
	up, lat [2]tsstore.LabelSet
	refs    [4]uint64
}

func newVantageGen(host string, cs checkSpec) *vantageGen {
	g := &vantageGen{}
	for i, v := range []string{inventory.VantageServer, vantageAgentHost} {
		pairs := func(name string) tsstore.LabelSet {
			return tsstore.Labels("__name__", name, "check", cs.name, "type", cs.typ, "host", host, "vantage", v)
		}
		g.up[i], g.lat[i] = pairs(checks.MetricVantageUp), pairs(checks.MetricVantageLatency)
	}
	return g
}

func (g *vantageGen) emit(put func(*uint64, tsstore.LabelSet, float64) error, sc *Scenario, t time.Time) error {
	lat := sc.LatencyMs(vantageCheckHost, vantageCheck, t) / 1000
	for i := range g.up {
		up, l := 1.0, lat
		if i == 1 {
			l += 0.026
			if sc.VantageDown(t) {
				up, l = 0, 10
			}
		}
		if err := put(&g.refs[2*i], g.up[i], up); err != nil {
			return fmt.Errorf("demo: vantage series: %w", err)
		}
		if err := put(&g.refs[2*i+1], g.lat[i], l); err != nil {
			return fmt.Errorf("demo: vantage series: %w", err)
		}
	}
	return nil
}

// seedVantages makes the website's check run from the server and from the offsite agent, through
// the store's own update (which checks that the agent's file allows it).
func (d *Demo) seedVantages(ctx context.Context, inv *inventory.Store) error {
	id := d.ids[vantageCheckHost+"/"+vantageCheck]
	c, err := inv.GetCheck(ctx, id)
	if err != nil {
		return fmt.Errorf("demo: vantage check: %w", err)
	}
	c.Vantages = []string{inventory.VantageServer, inventory.AgentVantage(vantageAgentHost)}
	if _, err := inv.UpdateCheck(ctx, c, ""); err != nil {
		return fmt.Errorf("demo: vantages of %s/%s: %w", vantageCheckHost, vantageCheck, err)
	}
	return nil
}
