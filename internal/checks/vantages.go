// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package checks

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/probe"
	"github.com/rbferreira/epiak/internal/store"
)

// Series of each vantage's runs (spec 092): the check's own series hold the combined state.
const (
	MetricVantageUp      = "epiak_check_vantage_up"
	MetricVantageLatency = "epiak_check_vantage_latency_seconds"
)

// ServerVantageName is how a reason names the server's vantage: the product, in every language.
const ServerVantageName = "Epiak"

// ProbeSender sends one run of a check to a host's agent and waits for its answer: the agent
// service (spec 092). An error with a Code() string method says why the vantage is unknown.
type ProbeSender interface {
	Probe(ctx context.Context, host string, job agentproto.ProbeJob) (agentproto.ProbeResult, error)
}

// SetProbes sets who sends runs to agents. Without it, every agent vantage is unknown. Call it
// before Start.
func (s *Scheduler) SetProbes(p ProbeSender) { s.probes = p }

// VantageStatus is the last round of one vantage of a check.
type VantageStatus struct {
	Vantage      string     `json:"vantage"` // "server" or "agent:<host>"
	State        string     `json:"state"`   // up, down or unknown
	LastResultAt *time.Time `json:"last_result_at"`
	LatencyMs    *float64   `json:"latency_ms"`
	LastError    string     `json:"last_error" i18n:"coded"`
}

// vantageRun is what one vantage said in a round.
type vantageRun struct {
	vantage   string
	state     string // up, down, unknown
	latency   time.Duration
	reason    string
	notAfter  time.Time
	noticeDue bool
}

// verdict is a round's combined result.
type verdict struct {
	known   bool // at least one vantage knows
	failing bool
	result  probe.Result
}

// vantageName is how a reason names a vantage.
func vantageName(v string) string {
	if v == inventory.VantageServer {
		return ServerVantageName
	}
	return strings.TrimPrefix(v, inventory.AgentVantagePrefix)
}

// combine applies the rule to the vantages that know (ADR-0021): all fails when every one fails,
// any when one does. The latency and the certificate are the server's when it knows, else the
// first agent's that does.
func combine(rule string, runs []vantageRun) verdict {
	var known, down []vantageRun
	for _, r := range runs {
		switch r.state {
		case "up":
			known = append(known, r)
		case "down":
			known = append(known, r)
			down = append(down, r)
		}
	}
	if len(known) == 0 {
		return verdict{}
	}
	v := verdict{known: true}
	if rule == inventory.RuleAny {
		v.failing = len(down) > 0
	} else {
		v.failing = len(down) == len(known)
	}
	first := known[0] // the server comes first in a check's vantages
	v.result = probe.Result{Up: !v.failing, Latency: first.latency, NotAfter: first.notAfter, NoticeDue: first.noticeDue}
	if v.failing {
		names := make([]string, len(down))
		for i, r := range down {
			names[i] = vantageName(r.vantage)
		}
		v.result.Reason = fmt.Sprintf("@vantages_down|%s|%d|%d", strings.Join(names, ", "), len(down), len(known))
	}
	return v
}

// wire is a check's parameters as a run carries them.
func wire(p inventory.Params) agentproto.ProbeParams {
	return agentproto.ProbeParams{Address: p.Address, Port: p.Port, Name: p.Name, RecordType: p.RecordType, Server: p.Server,
		Expected: p.Expected, URL: p.URL, Method: p.Method, Headers: p.Headers, Body: p.Body, ExpectedStatus: p.ExpectedStatus,
		ExpectedContent: p.ExpectedContent, ContentMatch: p.ContentMatch, JSONPath: p.JSONPath, JSONOp: p.JSONOp, JSONValue: p.JSONValue,
		FollowRedirects: p.FollowRedirects, AuthKind: p.AuthKind,
		AuthUsername: p.AuthUsername, ServerName: p.ServerName, NoticeDays: p.NoticeDays, AlertDays: p.AlertDays, TLSCAPEM: p.TLSCAPEM,
		TLSSkipVerify: p.TLSSkipVerify}
}

// runVantage runs the check once from one vantage.
func (l *loop) runVantage(ctx context.Context, v string, timeout time.Duration) vantageRun {
	out := vantageRun{vantage: v, state: "unknown"}
	host, isAgent := strings.CutPrefix(v, inventory.AgentVantagePrefix)
	if !isAgent {
		runCtx, cancel := context.WithTimeout(ctx, timeout)
		r := l.prober.Run(runCtx)
		cancel()
		out.latency, out.reason, out.notAfter, out.noticeDue = r.Latency, r.Reason, r.NotAfter, r.NoticeDue
		out.state = "down"
		if r.Up {
			out.state = "up"
		}
		return out
	}
	if l.s.probes == nil {
		out.reason = "@probe_agent_offline"
		return out
	}
	p := l.c.Params // with its host's address filled in, as the inventory hands it over
	job := agentproto.ProbeJob{ID: l.s.jobs.Add(1), Check: l.c.ID, Kind: l.c.Type, Params: wire(p), TimeoutMS: timeout.Milliseconds()}
	if p.AuthKind == "basic" || p.AuthKind == "bearer" {
		job.Secret = l.c.Secret // only to an agent whose host accepts secrets: the agent service holds it back otherwise
	}
	waitCtx, cancel := context.WithTimeout(ctx, timeout+agentproto.ProbeAnswerGrace)
	res, err := l.s.probes.Probe(waitCtx, host, job)
	cancel()
	var coded interface{ Code() string }
	switch {
	case errors.As(err, &coded):
		out.reason = "@" + coded.Code()
		return out
	case errors.Is(err, context.DeadlineExceeded):
		out.reason = "@probe_no_answer"
		return out
	case err != nil:
		out.reason = "@probe_agent_offline"
		return out
	}
	// What an agent reports is bounded here: a run cannot have taken longer than it was given, and a
	// certificate's end is a date of this century, not far past it.
	ms := min(max(res.DurationMS, 0), (timeout + agentproto.ProbeAnswerGrace).Milliseconds())
	out.latency, out.reason = time.Duration(ms)*time.Millisecond, res.Reason
	if res.NotAfter != nil && plausibleNotAfter(*res.NotAfter, l.s.clock.Now()) {
		out.notAfter, out.noticeDue = *res.NotAfter, res.NoticeDue
	}
	switch res.State {
	case agentproto.ProbeUp:
		out.state, out.reason = "up", ""
	case agentproto.ProbeDown:
		out.state = "down"
	}
	return out
}

// plausibleNotAfter says whether a certificate end an agent reported can be one: after 2000 and not
// more than twenty years from now.
func plausibleNotAfter(t, now time.Time) bool {
	return t.Year() >= 2000 && t.Before(now.AddDate(20, 0, 0))
}

// runRound runs the check from every vantage at once and judges the round (spec 092, FR-012). It
// returns whether the check failed; a round where no vantage knows reports nothing.
func (l *loop) runRound(ctx context.Context, scheduled bool) bool {
	timeout := l.c.Timeout()
	runs := make([]vantageRun, len(l.c.Vantages))
	var wg sync.WaitGroup
	for i, v := range l.c.Vantages {
		wg.Go(func() { runs[i] = l.runVantage(ctx, v, timeout) })
	}
	wg.Wait()
	if ctx.Err() != nil {
		return false
	}
	now := l.s.clock.Now()
	l.recordVantages(ctx, runs, now, scheduled)
	v := combine(l.c.VantageRule, runs)
	if !v.known {
		// Nobody knows: the check keeps its state and an open incident stays open (ADR-0021).
		l.mu.Lock()
		l.status.State = "unknown"
		l.status.LastError = ""
		l.mu.Unlock()
		return false
	}
	return l.apply(ctx, v.result, scheduled)
}

// recordVantages keeps each vantage's status and, on a scheduled round, writes its series. An
// unknown vantage writes nothing.
func (l *loop) recordVantages(ctx context.Context, runs []vantageRun, at time.Time, scheduled bool) {
	sts := make([]VantageStatus, len(runs))
	l.mu.Lock()
	prev := l.status.Vantages
	for i, r := range runs {
		st := VantageStatus{Vantage: r.vantage, State: r.state, LastError: r.reason}
		if r.state != "unknown" {
			t := at
			ms := float64(r.latency.Microseconds()) / 1000
			st.LastResultAt, st.LatencyMs = &t, &ms
		} else if j := slices.IndexFunc(prev, func(p VantageStatus) bool { return p.Vantage == r.vantage }); j >= 0 {
			st.LastResultAt, st.LatencyMs = prev[j].LastResultAt, prev[j].LatencyMs // when it last knew
		}
		sts[i] = st
	}
	l.status.Vantages = sts
	l.mu.Unlock()
	if !scheduled {
		return
	}
	app := l.s.sink.Appender(ctx)
	ts := at.UnixMilli()
	wrote := false
	for _, r := range runs {
		if r.state == "unknown" {
			continue
		}
		up := 0.0
		if r.state == "up" {
			up = 1
		}
		name := vantageLabel(r.vantage)
		_, _ = app.Append(0, store.Labels(l.labels(MetricVantageUp, "vantage", name)...), ts, up)
		_, _ = app.Append(0, store.Labels(l.labels(MetricVantageLatency, "vantage", name)...), ts, r.latency.Seconds())
		if l.vantageSeries == nil {
			l.vantageSeries = map[string]bool{}
		}
		l.vantageSeries[name] = true
		wrote = true
	}
	if !wrote {
		_ = app.Rollback()
		return
	}
	if err := app.Commit(); err != nil {
		_ = app.Rollback()
		l.s.log.Warn("writing vantage results failed", "check", l.c.DisplayName(), "err", err)
	}
}

// vantageLabel is the vantage label of a series: "server", or the agent's host.
func vantageLabel(v string) string { return strings.TrimPrefix(v, inventory.AgentVantagePrefix) }

// endVantageSeries marks the vantage series of a stopped check stale.
func (l *loop) endVantageSeries(app store.Appender, ts int64) {
	for name := range l.vantageSeries {
		_, _ = app.Append(0, store.Labels(l.labels(MetricVantageUp, "vantage", name)...), ts, store.StaleNaN)
		_, _ = app.Append(0, store.Labels(l.labels(MetricVantageLatency, "vantage", name)...), ts, store.StaleNaN)
	}
}

// runsAnywhere says whether a check has a vantage left: one whose agents' hosts were all removed
// runs from nowhere until it is edited.
func runsAnywhere(c inventory.Check) bool { return c.FromServer() || len(c.AgentVantages()) > 0 }
