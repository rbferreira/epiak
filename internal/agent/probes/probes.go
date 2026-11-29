// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package probes runs checks for the server from this host, when the host allows it (spec 092,
// ADR-0021). Root allows it in /etc/epiak/vantage.yaml, which sets what may be checked from here,
// with which kinds, and how often; without that file nothing runs. Every run uses the server's own
// probe code (internal/probe) behind a guard that resolves each name here, checks every address
// against the file before connecting, and connects only to the address it checked. What goes back
// is whether the target answered, how fast, and a reason code: never what the target said.
package probes

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rbferreira/epiak/internal/agent/localfiles"
	"github.com/rbferreira/epiak/internal/agentproto"
	"github.com/rbferreira/epiak/internal/checkparams"
	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/jsonexpect"
	"github.com/rbferreira/epiak/internal/probe"
	"github.com/rbferreira/epiak/internal/probepolicy"
)

// maxFile is the most of the host file that is read; a longer one is ignored.
const maxFile = 64 << 10

// Load reads the host file at path under rule. A missing file is "off"; one that root alone could
// not have written, that is too long, or that does not parse is "ignored" with the reason. Only an
// "on" report comes with a policy.
func Load(path string, rule localfiles.Rule) (*probepolicy.Policy, agentproto.ProbePolicy) {
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return nil, agentproto.ProbePolicy{State: agentproto.PolicyOff, Path: path}
	}
	ignored := func(reason string) (*probepolicy.Policy, agentproto.ProbePolicy) {
		return nil, agentproto.ProbePolicy{State: agentproto.PolicyIgnored, Path: path, Reason: reason}
	}
	if r := localfiles.Trusted(path, rule); r != "" {
		return ignored(r)
	}
	f, err := os.Open(path)
	if err != nil {
		return ignored("@unreadable|" + path)
	}
	defer func() { _ = f.Close() }()
	raw, err := io.ReadAll(io.LimitReader(f, maxFile+1))
	if err != nil {
		return ignored("@unreadable|" + path)
	}
	if len(raw) > maxFile {
		return ignored("@vantage_too_long")
	}
	p, err := probepolicy.Parse(raw)
	if err != nil {
		return ignored(err.Error())
	}
	r := p.Report()
	r.Path = path
	return &p, r
}

// Sender takes the results: the connection to the server.
type Sender interface {
	Results(ctx context.Context, res agentproto.Results) error
}

// Resolver resolves names on this host; *net.Resolver is one.
type Resolver interface {
	LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error)
}

// Dialer opens connections; *net.Dialer is one.
type Dialer interface {
	DialContext(ctx context.Context, network, address string) (net.Conn, error)
}

// BuildFunc builds a prober; probe.NewWith, or a fake in tests.
type BuildFunc func(kind string, p checkparams.Params, secret string, now func() time.Time, o probe.Options) (probe.Prober, error)

// Runner runs the server's jobs under the host's policy.
type Runner struct {
	send  Sender
	log   *slog.Logger
	clock clock.Clock
	res   Resolver
	dial  Dialer
	build BuildFunc

	policy  atomic.Pointer[probepolicy.Policy] // nil: the host allows nothing
	running atomic.Int32

	mu     sync.Mutex
	starts []time.Time // runs started in the last minute
}

// New returns a Runner on the real network, allowing nothing until SetPolicy.
func New(send Sender, log *slog.Logger) *Runner {
	return &Runner{send: send, log: log, clock: clock.Real(), res: net.DefaultResolver, dial: &net.Dialer{}, build: probe.NewWith}
}

// SetPolicy replaces what the host allows; nil allows nothing. A run already going finishes under
// the policy it started with.
func (r *Runner) SetPolicy(p *probepolicy.Policy) { r.policy.Store(p) }

// Run makes one run and sends its result. The caller runs it in its own goroutine.
func (r *Runner) Run(ctx context.Context, job agentproto.ProbeJob) {
	res := r.Do(ctx, job)
	if ctx.Err() != nil {
		return // the agent is stopping
	}
	if err := r.send.Results(ctx, agentproto.Results{Probes: []agentproto.ProbeResult{res}}); err != nil {
		r.log.Warn("sending the result of a check for the server failed", "run", job.ID, "check", job.Check, "err", err)
	}
}

// Do makes one run and returns its result. A run the policy or the limits do not allow is refused
// before anything is resolved or connected to; it is logged with its numbers and the reason, never
// with its parameters or secret.
func (r *Runner) Do(ctx context.Context, job agentproto.ProbeJob) agentproto.ProbeResult {
	out := agentproto.ProbeResult{ID: job.ID, Check: job.Check}
	refuse := func(code string) agentproto.ProbeResult {
		r.log.Warn("refused a check for the server", "run", job.ID, "check", job.Check, "kind", job.Kind, "reason", code)
		out.State, out.Reason = agentproto.ProbeRefused, "@"+code
		return out
	}
	pol := r.policy.Load()
	if pol == nil {
		return refuse(probepolicy.CodeOff)
	}
	params, code := allowed(*pol, job)
	if code != "" {
		return refuse(code)
	}
	if !r.take() {
		return refuse(probepolicy.CodeRateLimited)
	}
	if n := r.running.Add(1); n > agentproto.ProbeMaxConcurrent {
		r.running.Add(-1)
		return refuse(probepolicy.CodeBusy)
	}
	defer r.running.Add(-1)

	timeout := time.Duration(min(job.TimeoutMS, int64(agentproto.ProbeMaxTimeout/time.Millisecond))) * time.Millisecond
	g := &guard{p: *pol, res: r.res, dial: r.dial}
	// The target is checked before the run, so a refusal is one whatever the probe makes of the
	// guard's error (the resolver of a DNS check hides it); every connection is checked again.
	if code := g.precheck(ctx, job.Kind, params); code != "" {
		return refuse(code)
	}
	pr, err := r.build(job.Kind, params, job.Secret, r.clock.Now,
		probe.Options{Guard: g, MaxRedirects: agentproto.ProbeMaxRedirects, MaxContent: agentproto.ProbeMaxContent})
	if err != nil {
		return refuse(probepolicy.CodeInvalid)
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	res := pr.Run(runCtx)
	cancel()
	out.DurationMS = res.Latency.Milliseconds()
	if !res.NotAfter.IsZero() {
		at := res.NotAfter.UTC()
		out.NotAfter, out.NoticeDue = &at, res.NoticeDue
	}
	if res.Up {
		out.State = agentproto.ProbeUp
		return out
	}
	reason := Sanitize(res.Reason, job)
	if refusedCode(reason) {
		r.log.Warn("refused a connection of a check for the server", "run", job.ID, "check", job.Check, "reason", reason)
		out.State, out.Reason, out.NotAfter, out.NoticeDue = agentproto.ProbeRefused, reason, nil, false
		return out
	}
	out.State, out.Reason = agentproto.ProbeDown, reason
	return out
}

// take counts a run against the policy's rate, or says it is over.
func (r *Runner) take() bool {
	pol := r.policy.Load()
	if pol == nil {
		return false
	}
	now := r.clock.Now()
	r.mu.Lock()
	defer r.mu.Unlock()
	keep := r.starts[:0]
	for _, t := range r.starts {
		if now.Sub(t) < time.Minute {
			keep = append(keep, t)
		}
	}
	r.starts = keep
	if len(r.starts) >= pol.RunsPerMinute {
		return false
	}
	r.starts = append(r.starts, now)
	return true
}

// allowed checks a job against the policy and turns it into a probe's parameters, or says why it
// is refused. Only the parameters of the job's kind are kept.
func allowed(pol probepolicy.Policy, job agentproto.ProbeJob) (checkparams.Params, string) {
	if !pol.AllowsKind(job.Kind) {
		return checkparams.Params{}, probepolicy.CodeKind
	}
	if job.TimeoutMS <= 0 {
		return checkparams.Params{}, probepolicy.CodeInvalid
	}
	j := job.Params
	if job.Secret != "" && !pol.Allow.Secrets {
		return checkparams.Params{}, probepolicy.CodeSecret
	}
	tlsParams := func(p checkparams.Params) checkparams.Params {
		p.TLSCAPEM, p.TLSSkipVerify = j.TLSCAPEM, j.TLSSkipVerify
		return p
	}
	switch job.Kind {
	case checkparams.TypePing:
		return checkparams.Params{Address: j.Address}, ""
	case checkparams.TypeTCP:
		return checkparams.Params{Address: j.Address, Port: j.Port}, ""
	case checkparams.TypeDNS:
		return checkparams.Params{Name: j.Name, RecordType: j.RecordType, Server: j.Server, Expected: j.Expected}, ""
	case checkparams.TypeTLS:
		return tlsParams(checkparams.Params{Address: j.Address, Port: j.Port, ServerName: j.ServerName, NoticeDays: j.NoticeDays,
			AlertDays: j.AlertDays}), ""
	case checkparams.TypeHTTP:
		u, err := url.Parse(j.URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
			return checkparams.Params{}, probepolicy.CodeInvalid
		}
		method := strings.ToUpper(j.Method)
		if method == "" {
			method = "GET"
		}
		if (method != "GET" && method != "HEAD" || len(j.Headers) > 0 || j.Body != "") && !pol.Allow.Requests {
			return checkparams.Params{}, probepolicy.CodeRequest
		}
		if (j.ExpectedContent != "" || j.JSONPath != "") && !pol.Allow.Content { // a JSON expectation reads the answer too
			return checkparams.Params{}, probepolicy.CodeContent
		}
		if j.AuthKind != "" && j.AuthKind != "none" && !pol.Allow.Secrets {
			return checkparams.Params{}, probepolicy.CodeSecret
		}
		return tlsParams(checkparams.Params{URL: j.URL, Method: method, Headers: j.Headers, Body: j.Body, ExpectedStatus: j.ExpectedStatus,
			ExpectedContent: j.ExpectedContent, ContentMatch: j.ContentMatch, JSONPath: j.JSONPath, JSONOp: j.JSONOp, JSONValue: j.JSONValue,
			FollowRedirects: j.FollowRedirects, AuthKind: j.AuthKind, AuthUsername: j.AuthUsername}), ""
	}
	return checkparams.Params{}, probepolicy.CodeKind
}

// refusedCode says whether a reason is the guard's refusal: the agent would not connect, so the run
// says nothing about the target.
func refusedCode(reason string) bool {
	code, _, _ := strings.Cut(strings.TrimPrefix(reason, "@"), "|")
	return slices.Contains(refusalCodes, code)
}

// refusalCodes are the codes the guard refuses a connection with.
var refusalCodes = []string{probepolicy.CodeOutside, probepolicy.CodeAddress, probepolicy.CodePort, probepolicy.CodeInvalid}

// Sanitize keeps of a probe's reason only what the server already knows or what cannot carry the
// target's words (ADR-0021): a code from a closed list, with parameters that are the job's own
// values, a status code, a number of days or a date. Anything else, system error texts and DNS
// answers above all, becomes a code without parameters.
func Sanitize(reason string, job agentproto.ProbeJob) string {
	parts := strings.Split(strings.TrimPrefix(reason, "@"), "|")
	code, params := parts[0], parts[1:]
	j := job.Params
	known := []string{j.Address, j.Name, j.RecordType, j.Server, j.Expected, j.ExpectedStatus, j.ExpectedContent}
	if u, err := url.Parse(j.URL); err == nil {
		known = append(known, u.Hostname())
	}
	if h, _, err := net.SplitHostPort(j.Server); err == nil {
		known = append(known, h)
	}
	isKnown := func(s string) bool { return s != "" && slices.Contains(known, s) }
	isStatus := func(s string) bool {
		n, err := strconv.Atoi(s)
		return err == nil && len(s) == 3 && n >= 100 && n <= 599
	}
	isDays := func(s string) bool { n, err := strconv.Atoi(s); return err == nil && n >= -100000 && n <= 100000 }
	isDate := func(s string) bool { _, err := time.Parse(time.DateOnly, s); return err == nil }
	isPath := func(s string) bool {
		return j.JSONPath != "" && s == jsonexpect.Cut(j.JSONPath, jsonexpect.MaxFoundRune)
	}
	want := func(checks ...func(string) bool) bool {
		if len(params) != len(checks) {
			return false
		}
		for i, c := range checks {
			if !c(params[i]) {
				return false
			}
		}
		return true
	}
	switch code {
	case "timeout", "refused", "reset", "unreachable", "ping_no_reply", "ping_not_allowed", "tls_none",
		probepolicy.CodeOutside, probepolicy.CodeAddress, probepolicy.CodePort, probepolicy.CodeInvalid:
		return "@" + code
	case "tls_invalid":
		return "@probe_tls_invalid"
	case "dns_answer":
		if len(params) == 2 && isKnown(params[1]) {
			return "@probe_dns_answer|" + params[1] // the answers stay here; what was expected is the server's
		}
	case "http_status":
		if want(isStatus, isKnown) {
			return reason
		}
	case "http_content":
		if want(isKnown) {
			return reason
		}
	case "tls_expires":
		if want(isDays, isDate) {
			return reason
		}
	case "tls_expired":
		if want(isDate) {
			return reason
		}
	case "http_json_invalid":
		if len(params) == 0 {
			return reason
		}
	case "http_json_missing":
		if want(isPath) {
			return reason
		}
	case "http_json_exists", "http_json_equals", "http_json_not_equals", "http_json_contains", "http_json_greater_than", "http_json_less_than":
		// The value found is the target's words: only the path, the check's own, goes back.
		if len(params) == 3 && isPath(params[0]) {
			return "@probe_json_mismatch|" + params[0]
		}
	case "dns_no_record":
		if want(isKnown, isKnown) {
			return reason
		}
	case "dns_not_found", "dns_timeout":
		if want(isKnown) {
			return reason
		}
	}
	return "@probe_error"
}

// guard is probe.Guard over the host's policy.
type guard struct {
	p    probepolicy.Policy
	res  Resolver
	dial Dialer
}

// allowedAddrs resolves host here and keeps the addresses the policy allows, in the resolver's
// order. When none is allowed, the error is the refusal of the first.
func (g *guard) allowedAddrs(ctx context.Context, host string) ([]netip.Addr, error) {
	var addrs []netip.Addr
	byName := false
	if a, err := netip.ParseAddr(strings.Trim(host, "[]")); err == nil {
		addrs = []netip.Addr{a}
	} else {
		byName = g.p.Listed(host)
		if addrs, err = g.res.LookupNetIP(ctx, "ip", host); err != nil {
			return nil, err
		}
	}
	var ok []netip.Addr
	first := ""
	for _, a := range addrs {
		code := g.p.CheckAddr(a, byName)
		if code == "" {
			ok = append(ok, a.Unmap())
		} else if first == "" {
			first = code
		}
	}
	if len(ok) == 0 {
		if first == "" {
			first = probepolicy.CodeOutside
		}
		return nil, &probe.RefusedError{Code: first}
	}
	return ok, nil
}

// precheck says why the run's own target is refused, or "". A name that does not resolve is left
// to the run, which reports it as the probe does.
func (g *guard) precheck(ctx context.Context, kind string, p checkparams.Params) string {
	host, port := "", 0
	switch kind {
	case checkparams.TypePing:
		host = p.Address
	case checkparams.TypeTCP, checkparams.TypeTLS:
		host, port = p.Address, p.Port
	case checkparams.TypeHTTP:
		u, err := url.Parse(p.URL)
		if err != nil {
			return probepolicy.CodeInvalid
		}
		host, port = u.Hostname(), 80
		if u.Scheme == "https" {
			port = 443
		}
		if u.Port() != "" {
			if port, err = strconv.Atoi(u.Port()); err != nil {
				return probepolicy.CodeInvalid
			}
		}
	case checkparams.TypeDNS:
		if p.Server == "" {
			return "" // the host's own resolver
		}
		h, portText, err := net.SplitHostPort(p.Server)
		if err != nil {
			return probepolicy.CodeInvalid
		}
		host = h
		if port, err = strconv.Atoi(portText); err != nil {
			return probepolicy.CodeInvalid
		}
	}
	if port != 0 && !g.p.AllowsPort(port) {
		return probepolicy.CodePort
	}
	_, err := g.allowedAddrs(ctx, host)
	var refused *probe.RefusedError
	if errors.As(err, &refused) {
		return refused.Code
	}
	return ""
}

// Dial connects to the first allowed address of address's host that answers, on its port.
func (g *guard) Dial(ctx context.Context, network, address string) (net.Conn, error) {
	switch network {
	case "tcp", "tcp4", "tcp6", "udp", "udp4", "udp6":
	default:
		return nil, &probe.RefusedError{Code: probepolicy.CodeInvalid}
	}
	host, portText, err := net.SplitHostPort(address)
	if err != nil {
		return nil, &probe.RefusedError{Code: probepolicy.CodeInvalid}
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 {
		return nil, &probe.RefusedError{Code: probepolicy.CodeInvalid}
	}
	if !g.p.AllowsPort(port) {
		return nil, &probe.RefusedError{Code: probepolicy.CodePort}
	}
	addrs, err := g.allowedAddrs(ctx, host)
	if err != nil {
		return nil, err
	}
	var last error
	for _, a := range addrs {
		conn, err := g.dial.DialContext(ctx, network, net.JoinHostPort(a.String(), portText))
		if err == nil {
			return conn, nil
		}
		last = err
		if ctx.Err() != nil {
			break
		}
	}
	return nil, last
}

// Addr is the address a ping goes to: the first allowed one, IPv4 first.
func (g *guard) Addr(ctx context.Context, host string) (net.IP, error) {
	addrs, err := g.allowedAddrs(ctx, host)
	if err != nil {
		return nil, err
	}
	pick := addrs[0]
	for _, a := range addrs {
		if a.Is4() {
			pick = a
			break
		}
	}
	return net.IP(pick.AsSlice()), nil
}
