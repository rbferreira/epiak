// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package probe

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/checkparams"
	"github.com/rbferreira/epiak/internal/jsonexpect"
	"github.com/rbferreira/epiak/internal/secrets"
	"github.com/rbferreira/epiak/internal/version"
)

// maxContent is how much of an HTTP response is searched for the expected content, by default.
const maxContent = 1 << 20

type dnsProber struct {
	resolver *net.Resolver
	p        checkparams.Params
}

// newDNS asks p.Server, through the guard when there is one, or the system's resolver, which is
// the host's own and is not guarded: the answer never leaves the probe.
func newDNS(p checkparams.Params, o Options) *dnsProber {
	r := &net.Resolver{PreferGo: true}
	if p.Server != "" {
		server, dial := p.Server, o.dialer()
		r.Dial = func(ctx context.Context, network, _ string) (net.Conn, error) {
			return dial(ctx, network, server)
		}
	}
	return &dnsProber{resolver: r, p: p}
}

func (d *dnsProber) Run(ctx context.Context) Result {
	start := time.Now()
	answers, err := d.lookup(ctx)
	lat := time.Since(start)
	if err != nil {
		return Result{Latency: lat, Reason: reason(err)}
	}
	if len(answers) == 0 {
		return Result{Latency: lat, Reason: coded("dns_no_record", d.p.RecordType, d.p.Name)}
	}
	if d.p.Expected != "" && !slices.Contains(answers, normalizeName(d.p.Expected)) {
		return Result{Latency: lat, Reason: coded("dns_answer", strings.Join(answers, ", "), d.p.Expected)}
	}
	return Result{Up: true, Latency: lat}
}

func (d *dnsProber) lookup(ctx context.Context) ([]string, error) {
	r, name := d.resolver, d.p.Name
	var out []string
	switch d.p.RecordType {
	case "A", "AAAA":
		network := "ip4"
		if d.p.RecordType == "AAAA" {
			network = "ip6"
		}
		ips, err := r.LookupIP(ctx, network, name)
		for _, ip := range ips {
			out = append(out, ip.String())
		}
		return out, err
	case "CNAME":
		c, err := r.LookupCNAME(ctx, name)
		return []string{normalizeName(c)}, err
	case "MX":
		mx, err := r.LookupMX(ctx, name)
		for _, m := range mx {
			out = append(out, normalizeName(m.Host))
		}
		return out, err
	case "NS":
		ns, err := r.LookupNS(ctx, name)
		for _, n := range ns {
			out = append(out, normalizeName(n.Host))
		}
		return out, err
	case "TXT":
		return r.LookupTXT(ctx, name)
	case "PTR":
		names, err := r.LookupAddr(ctx, name)
		for _, n := range names {
			out = append(out, normalizeName(n))
		}
		return out, err
	case "SRV":
		_, srv, err := r.LookupSRV(ctx, "", "", name)
		for _, s := range srv {
			out = append(out, normalizeName(s.Target))
		}
		return out, err
	}
	return nil, fmt.Errorf("unsupported record type %s", d.p.RecordType)
}

// normalizeName compares names without case or trailing dot; addresses and text are unchanged
// except for case, which DNS ignores anyway for names.
func normalizeName(s string) string { return strings.TrimSuffix(strings.ToLower(s), ".") }

type httpProber struct {
	client  *http.Client
	p       checkparams.Params
	secret  string
	status  [][2]int
	pattern *regexp.Regexp
	json    []jsonexpect.Step // spec 080: nil when the check expects no JSON value
	max     int64             // how much of a response is searched
	// skipBody leaves a response unread when the check expects no content: a run on someone else's
	// behalf reads nothing it does not need. The server's own checks read it, and time it.
	skipBody bool
}

func tlsConfig(p checkparams.Params, serverName string) (*tls.Config, error) {
	// Skipping verification is an explicit, per-check choice of the administrator.
	tc := &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: p.TLSSkipVerify, ServerName: serverName}
	if p.TLSCAPEM != "" {
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM([]byte(p.TLSCAPEM)) {
			return nil, errors.New("invalid CA")
		}
		tc.RootCAs = pool
	}
	return tc, nil
}

// maxRedirects is Go's own limit on a chain of redirects, which a custom policy replaces.
const maxRedirects = 10

// followRedirects follows redirects like the standard client, up to limit (0: Go's own), and, when
// the check has a secret, sends it only to the endpoint it was typed for (secrets.SameEndpoint, the
// comparison saving uses): a hop to another scheme, host or port loses the Authorization header,
// where Go keeps it for the same host name on any port and for its subdomains (spec 088). Both the
// server's checks and an agent's runs under a guard (spec 092) follow this policy.
func followRedirects(withSecret bool, limit int) func(*http.Request, []*http.Request) error {
	return func(req *http.Request, via []*http.Request) error {
		if limit > 0 && len(via) > limit {
			return fmt.Errorf("stopped after %d redirects", limit)
		}
		if limit <= 0 && len(via) >= maxRedirects {
			return fmt.Errorf("stopped after %d redirects", maxRedirects)
		}
		if (withSecret || limit > 0) && !secrets.SameEndpoint(via[0].URL.String(), req.URL.String()) {
			req.Header.Del("Authorization")
			if limit > 0 { // an agent's run: whatever the check's own headers carry stays with its endpoint too
				req.Header.Del("Proxy-Authorization")
				req.Header.Del("Cookie")
			}
		}
		return nil
	}
}

func newHTTP(p checkparams.Params, secret string, o Options) (*httpProber, error) {
	tc, err := tlsConfig(p, "")
	if err != nil {
		return nil, err
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.TLSClientConfig = tc
	tr.DisableKeepAlives = true // every run measures a fresh connection, as a user would make
	if o.Guard != nil {
		// Every connection, a redirect's too, goes where the guard checked; a proxy would make the
		// guard check the proxy instead of the destination.
		tr.Proxy = nil
		tr.DialContext = o.Guard.Dial
	}
	client := &http.Client{Transport: tr}
	switch {
	case p.FollowRedirects != nil && !*p.FollowRedirects:
		client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	case secret != "" || o.MaxRedirects > 0:
		client.CheckRedirect = followRedirects(secret != "", o.MaxRedirects)
	}
	h := &httpProber{client: client, p: p, secret: secret, status: parseStatus(p.ExpectedStatus), max: maxContent, skipBody: o.Guard != nil}
	if o.MaxContent > 0 {
		h.max = o.MaxContent
	}
	if p.ContentMatch == "regex" && p.ExpectedContent != "" {
		if h.pattern, err = regexp.Compile(p.ExpectedContent); err != nil {
			return nil, err
		}
	}
	if p.JSONPath != "" {
		if h.json, err = jsonexpect.ParsePath(p.JSONPath); err != nil {
			return nil, err
		}
	}
	return h, nil
}

// parseStatus reads "200-299,301" into ranges; inventory has validated it.
func parseStatus(s string) [][2]int {
	var out [][2]int
	for _, part := range strings.Split(s, ",") {
		lo, hi, found := strings.Cut(part, "-")
		a, _ := strconv.Atoi(lo)
		b := a
		if found {
			b, _ = strconv.Atoi(hi)
		}
		out = append(out, [2]int{a, b})
	}
	return out
}

func (h *httpProber) Run(ctx context.Context) Result {
	start := time.Now()
	var body io.Reader
	if h.p.Body != "" {
		body = strings.NewReader(h.p.Body)
	}
	req, err := http.NewRequestWithContext(ctx, h.p.Method, h.p.URL, body)
	if err != nil {
		return fail(start, coded("error", err.Error()))
	}
	// Where the run lands is its first connection, which a redirect does not move and a later
	// failure does not undo; it is read again after every run, so a reuse reports only its own.
	var remote string
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		GotConn: func(info httptrace.GotConnInfo) {
			if remote == "" && info.Conn != nil {
				remote = remoteIP(info.Conn.RemoteAddr())
			}
		},
	})
	req = req.WithContext(ctx)
	req.Header.Set("User-Agent", "Epiak/"+version.Version)
	for k, v := range h.p.Headers {
		req.Header.Set(k, v)
	}
	switch h.p.AuthKind {
	case "basic":
		req.SetBasicAuth(h.p.AuthUsername, h.secret)
	case "bearer":
		req.Header.Set("Authorization", "Bearer "+h.secret)
	}
	resp, err := h.client.Do(req)
	if err != nil {
		return Result{Latency: time.Since(start), Reason: reason(err), Remote: remote}
	}
	defer func() { _ = resp.Body.Close() }()
	var content []byte
	if h.p.ExpectedContent != "" || h.json != nil || !h.skipBody { // a JSON expectation reads it too (spec 080)
		content, err = io.ReadAll(io.LimitReader(resp.Body, h.max))
	}
	lat := time.Since(start)
	if err != nil {
		return Result{Latency: lat, Reason: reason(err), Remote: remote}
	}
	if !h.statusOK(resp.StatusCode) {
		return Result{Latency: lat, Reason: coded("http_status", strconv.Itoa(resp.StatusCode), h.p.ExpectedStatus), Remote: remote}
	}
	if want := h.p.ExpectedContent; want != "" {
		found := strings.Contains(string(content), want)
		if h.pattern != nil {
			found = h.pattern.Match(content)
		}
		if !found {
			return Result{Latency: lat, Reason: coded("http_content", want), Args: []string{want}, Remote: remote}
		}
	}
	out := Result{Up: true, Latency: lat, Remote: remote}
	if h.json != nil {
		r, bad := h.judgeJSON(content)
		out.JSONFound, out.JSONFoundSet = r.JSONFound, r.JSONFoundSet
		if bad {
			out.Up, out.Reason, out.Args = false, r.Reason, r.Args
		}
	}
	return out
}

// judgeJSON checks the JSON expectation of the check; bad says it failed, with the reason in r.
func (h *httpProber) judgeJSON(content []byte) (r Result, bad bool) {
	path := jsonexpect.Cut(h.p.JSONPath, jsonexpect.MaxFoundRune)
	op := h.p.JSONOp
	want := jsonexpect.Cut(h.p.JSONValue, jsonexpect.MaxFoundRune)
	verdict, found := jsonexpect.JudgeValue(content, h.json, op, h.p.JSONValue)
	r.JSONFound = found
	r.JSONFoundSet = verdict == jsonexpect.Met || verdict == jsonexpect.Mismatch
	switch verdict {
	case jsonexpect.NotJSON:
		r.Reason = coded("http_json_invalid")
	case jsonexpect.Missing:
		r.Reason, r.Args = coded("http_json_missing", path), []string{path}
	case jsonexpect.Mismatch:
		r.Reason, r.Args = coded("http_json_"+op, path, want, found), []string{path, want, found}
	default:
		return r, false
	}
	return r, true
}

func (h *httpProber) statusOK(code int) bool {
	for _, r := range h.status {
		if code >= r[0] && code <= r[1] {
			return true
		}
	}
	return false
}

type tlsProber struct {
	address string
	config  *tls.Config
	p       checkparams.Params
	now     func() time.Time
	guard   Guard
	dial    dialFunc
}

func newTLS(p checkparams.Params, now func() time.Time, o Options) (*tlsProber, error) {
	name := p.ServerName
	if name == "" && net.ParseIP(p.Address) == nil {
		name = p.Address
	}
	tc, err := tlsConfig(p, name)
	if err != nil {
		return nil, err
	}
	return &tlsProber{address: net.JoinHostPort(p.Address, strconv.Itoa(p.Port)), config: tc, p: p, now: now, guard: o.Guard, dial: o.dialer()}, nil
}

// connect makes the TLS connection: as the system dials, or through the guard, with the server
// name tls.Dialer would have inferred from the address. remote is the address reached, set as soon
// as the TCP connection is made, even when the handshake then fails.
func (t *tlsProber) connect(ctx context.Context) (conn net.Conn, remote string, err error) {
	raw, err := t.dial(ctx, "tcp", t.address)
	if err != nil {
		return nil, "", err
	}
	remote = remoteIP(raw.RemoteAddr())
	cfg := t.config
	if cfg.ServerName == "" {
		cfg = cfg.Clone()
		cfg.ServerName, _, _ = net.SplitHostPort(t.address)
	}
	tlsConn := tls.Client(raw, cfg)
	if err := tlsConn.HandshakeContext(ctx); err != nil {
		_ = raw.Close()
		return nil, remote, err
	}
	return tlsConn, remote, nil
}

func (t *tlsProber) Run(ctx context.Context) Result {
	start := time.Now()
	conn, remote, err := t.connect(ctx)
	if err != nil {
		code := reason(err)
		var verr *tls.CertificateVerificationError
		if errors.As(err, &verr) {
			code = coded("tls_invalid", verr.Err.Error())
		}
		return Result{Latency: time.Since(start), Reason: code, Remote: remote}
	}
	lat := time.Since(start)
	state := conn.(*tls.Conn).ConnectionState()
	_ = conn.Close()
	if len(state.PeerCertificates) == 0 {
		return Result{Latency: lat, Reason: coded("tls_none"), Remote: remote}
	}
	notAfter := state.PeerCertificates[0].NotAfter
	left := notAfter.Sub(t.now())
	r := Result{Up: true, Latency: lat, Remote: remote, NotAfter: notAfter, NoticeDue: left <= days(t.p.NoticeDays)}
	switch {
	case left <= 0:
		r.Up, r.Reason = false, coded("tls_expired", notAfter.UTC().Format(time.DateOnly))
	case left <= days(t.p.AlertDays):
		r.Up, r.Reason = false, coded("tls_expires", strconv.Itoa(int(left.Hours()/24)), notAfter.UTC().Format(time.DateOnly))
	}
	return r
}

func days(n int) time.Duration { return time.Duration(n) * 24 * time.Hour }
