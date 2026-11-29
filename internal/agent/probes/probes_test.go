// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package probes

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/agent/localfiles"
	"github.com/rbferreira/epiak/internal/agentproto"
	"github.com/rbferreira/epiak/internal/checkparams"
	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/probe"
	"github.com/rbferreira/epiak/internal/probepolicy"
)

// fakeNet resolves from a table and sends every connection to one real local listener, recording
// the address it was asked for.
type fakeNet struct {
	names map[string][]string
	to    string

	mu    sync.Mutex
	dials []string
	looks []string
}

func (f *fakeNet) LookupNetIP(_ context.Context, _, host string) ([]netip.Addr, error) {
	f.mu.Lock()
	f.looks = append(f.looks, host)
	f.mu.Unlock()
	var out []netip.Addr
	for _, a := range f.names[host] {
		out = append(out, netip.MustParseAddr(a))
	}
	if len(out) == 0 {
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	return out, nil
}

func (f *fakeNet) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	f.mu.Lock()
	f.dials = append(f.dials, address)
	f.mu.Unlock()
	if f.to == "" {
		return nil, errors.New("connect: connection refused by 10.9.8.7")
	}
	var d net.Dialer
	return d.DialContext(ctx, network, f.to)
}

func (f *fakeNet) dialed() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.dials...)
}

type rig struct {
	r   *Runner
	net *fakeNet
	log *bytes.Buffer
	clk *clock.Fake
}

func newRig(t *testing.T, policy string, to string) *rig {
	t.Helper()
	var buf bytes.Buffer
	n := &fakeNet{to: to, names: map[string][]string{
		"site.example.test":   {"192.0.2.10"},
		"db.example.test":     {"198.51.100.7"},
		"rebind.example.test": {"127.0.0.1", "192.0.2.11"},
		"inside.example.test": {"127.0.0.1"},
		"far.example.test":    {"203.0.113.9"},
	}}
	clk := clock.NewFake(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC))
	r := &Runner{send: nil, log: slog.New(slog.NewTextHandler(&buf, nil)), clock: clk, res: n, dial: n, build: probe.NewWith}
	if policy != "" {
		p, err := probepolicy.Parse([]byte(policy))
		if err != nil {
			t.Fatal(err)
		}
		r.SetPolicy(&p)
	}
	return &rig{r: r, net: n, log: &buf, clk: clk}
}

func job(kind string, p agentproto.ProbeParams) agentproto.ProbeJob {
	return agentproto.ProbeJob{ID: 7, Check: 3, Kind: kind, Params: p, TimeoutMS: 2000}
}

func localServer(t *testing.T, h http.HandlerFunc) string {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv.Listener.Addr().String()
}

const scope = "targets: [192.0.2.0/24, db.example.test]\n"

func TestRefusedBeforeAnyConnection(t *testing.T) {
	to := localServer(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) })
	for name, tc := range map[string]struct {
		policy string
		job    agentproto.ProbeJob
		code   string
	}{
		"no file":          {"", job("tcp", agentproto.ProbeParams{Address: "192.0.2.10", Port: 80}), "@probe_off"},
		"kind":             {scope + "kinds: [ping]\n", job("tcp", agentproto.ProbeParams{Address: "192.0.2.10", Port: 80}), "@probe_kind_not_allowed"},
		"speed":            {scope, job("speed", agentproto.ProbeParams{URL: "https://192.0.2.10"}), "@probe_kind_not_allowed"},
		"local":            {scope, job("local", agentproto.ProbeParams{}), "@probe_kind_not_allowed"},
		"secret":           {scope, agentproto.ProbeJob{ID: 1, Kind: "http", Secret: "hunter2", TimeoutMS: 1000, Params: agentproto.ProbeParams{URL: "http://192.0.2.10/", AuthKind: "bearer"}}, "@probe_secret_not_allowed"},
		"auth, no secret":  {scope, job("http", agentproto.ProbeParams{URL: "http://192.0.2.10/", AuthKind: "basic", AuthUsername: "alex"}), "@probe_secret_not_allowed"},
		"post":             {scope, job("http", agentproto.ProbeParams{URL: "http://192.0.2.10/", Method: "POST"}), "@probe_request_not_allowed"},
		"delete":           {scope, job("http", agentproto.ProbeParams{URL: "http://192.0.2.10/", Method: "delete"}), "@probe_request_not_allowed"},
		"header":           {scope, job("http", agentproto.ProbeParams{URL: "http://192.0.2.10/", Headers: map[string]string{"X-A": "1"}}), "@probe_request_not_allowed"},
		"body":             {scope, job("http", agentproto.ProbeParams{URL: "http://192.0.2.10/", Method: "GET", Body: "x"}), "@probe_request_not_allowed"},
		"content":          {scope, job("http", agentproto.ProbeParams{URL: "http://192.0.2.10/", ExpectedContent: "ok"}), "@probe_content_not_allowed"},
		"json":             {scope, job("http", agentproto.ProbeParams{URL: "http://192.0.2.10/", JSONPath: "status", JSONOp: "exists"}), "@probe_content_not_allowed"},
		"bad url":          {scope, job("http", agentproto.ProbeParams{URL: "file:///etc/shadow"}), "@probe_invalid"},
		"user in url":      {scope, job("http", agentproto.ProbeParams{URL: "http://alex:pw@192.0.2.10/"}), "@probe_invalid"},
		"no timeout":       {scope, agentproto.ProbeJob{ID: 1, Kind: "tcp", Params: agentproto.ProbeParams{Address: "192.0.2.10", Port: 80}}, "@probe_invalid"},
		"outside":          {scope, job("tcp", agentproto.ProbeParams{Address: "203.0.113.9", Port: 80}), "@probe_out_of_scope"},
		"name outside":     {scope, job("tcp", agentproto.ProbeParams{Address: "far.example.test", Port: 80}), "@probe_out_of_scope"},
		"loopback":         {"targets: [0.0.0.0/0]\n", job("tcp", agentproto.ProbeParams{Address: "127.0.0.1", Port: 22}), "@probe_refused_address"},
		"name to loopback": {"targets: [0.0.0.0/0]\n", job("tcp", agentproto.ProbeParams{Address: "inside.example.test", Port: 22}), "@probe_refused_address"},
		"metadata":         {"targets: [0.0.0.0/0]\nallow: {link_local: true}\n", job("http", agentproto.ProbeParams{URL: "http://169.254.169.254/latest/meta-data/"}), "@probe_refused_address"},
		"unspecified":      {"targets: [0.0.0.0/0]\nallow: {loopback: true}\n", job("tcp", agentproto.ProbeParams{Address: "0.0.0.0", Port: 22}), "@probe_refused_address"},
		"link-local":       {"targets: [0.0.0.0/0]\n", job("ping", agentproto.ProbeParams{Address: "169.254.3.3"}), "@probe_refused_address"},
		"port":             {scope + "ports: [443]\n", job("tcp", agentproto.ProbeParams{Address: "192.0.2.10", Port: 22}), "@probe_port_not_allowed"},
		"dns server":       {scope, job("dns", agentproto.ProbeParams{Name: "x.example.test", RecordType: "A", Server: "203.0.113.53:53"}), "@probe_out_of_scope"},
	} {
		rg := newRig(t, tc.policy, to)
		res := rg.r.Do(context.Background(), tc.job)
		if res.State != agentproto.ProbeRefused || res.Reason != tc.code {
			t.Errorf("%s: %+v, want refused %s", name, res, tc.code)
		}
		if d := rg.net.dialed(); len(d) != 0 {
			t.Errorf("%s: connected to %v", name, d)
		}
		if strings.Contains(rg.log.String(), "hunter2") || strings.Contains(rg.log.String(), "192.0.2.10") {
			t.Errorf("%s: the log has the job's parameters: %s", name, rg.log.String())
		}
	}
}

func TestConnectsOnlyToTheAddressItChecked(t *testing.T) {
	to := localServer(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) })
	rg := newRig(t, "targets: [192.0.2.0/24, db.example.test]\n", to)
	ctx := context.Background()
	// A name that resolves to loopback and to an allowed address is dialled only on the allowed one.
	if res := rg.r.Do(ctx, job("tcp", agentproto.ProbeParams{Address: "rebind.example.test", Port: 80})); res.State != agentproto.ProbeUp {
		t.Fatalf("rebind: %+v", res)
	}
	// A listed name is allowed whatever range it resolves into.
	if res := rg.r.Do(ctx, job("http", agentproto.ProbeParams{URL: "http://db.example.test:8080/", ExpectedStatus: "200"})); res.State != agentproto.ProbeUp {
		t.Fatalf("listed name: %+v", res)
	}
	want := []string{"192.0.2.11:80", "198.51.100.7:8080"}
	if got := rg.net.dialed(); strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("dialled %v, want %v", got, want)
	}
}

func TestResultCarriesNoResponseText(t *testing.T) {
	to := localServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/away" {
			http.Redirect(w, r, "http://far.example.test/secret-path", http.StatusFound)
			return
		}
		w.WriteHeader(http.StatusTeapot)
		_, _ = w.Write([]byte("internal-token-abc"))
	})
	rg := newRig(t, scope+"allow: {content: true}\n", to)
	ctx := context.Background()
	res := rg.r.Do(ctx, job("http", agentproto.ProbeParams{URL: "http://site.example.test/", ExpectedStatus: "200-299", ExpectedContent: "nothing-like-it"}))
	if res.State != agentproto.ProbeDown || res.Reason != "@http_status|418|200-299" {
		t.Errorf("status: %+v", res)
	}
	// A redirect outside the scope is a refusal, and its target's path does not come back.
	res = rg.r.Do(ctx, job("http", agentproto.ProbeParams{URL: "http://site.example.test/away", ExpectedStatus: "200-299"}))
	if res.State != agentproto.ProbeRefused || res.Reason != "@probe_out_of_scope" {
		t.Errorf("redirect: %+v", res)
	}
	// The system's error text (it names an address) stays here.
	rg = newRig(t, scope, "")
	res = rg.r.Do(ctx, job("tcp", agentproto.ProbeParams{Address: "192.0.2.10", Port: 80}))
	if res.State != agentproto.ProbeDown || res.Reason != "@probe_error" {
		t.Errorf("error text: %+v", res)
	}
	raw, _ := json.Marshal(res)
	for _, leak := range []string{"internal-token", "secret-path", "10.9.8.7", "far.example"} {
		if strings.Contains(string(raw), leak) {
			t.Errorf("result %s carries %q", raw, leak)
		}
	}
}

func TestSanitize(t *testing.T) {
	j := job("http", agentproto.ProbeParams{URL: "https://shop.example.com/x", ExpectedStatus: "200-299", ExpectedContent: "healthy",
		Name: "shop.example.com", RecordType: "TXT", Expected: "v=1", JSONPath: "queue.depth", JSONOp: "less_than", JSONValue: "10"})
	for in, want := range map[string]string{
		"@timeout":                                     "@timeout",
		"@refused":                                     "@refused",
		"@http_status|503|200-299":                     "@http_status|503|200-299",
		"@http_status|503|200-399":                     "@probe_error", // not the job's expectation
		"@http_status|5034|200-299":                    "@probe_error",
		"@http_content|healthy":                        "@http_content|healthy",
		"@http_content|internal":                       "@probe_error",
		"@dns_answer|secret-txt-record|v=1":            "@probe_dns_answer|v=1",
		"@dns_answer|secret|v=2":                       "@probe_error",
		"@dns_not_found|shop.example.com":              "@dns_not_found|shop.example.com",
		"@dns_not_found|other.example.com":             "@probe_error", // a redirect's host is the target's words
		"@dns_no_record|TXT|shop.example.com":          "@dns_no_record|TXT|shop.example.com",
		"@dns_failed|shop.example.com|server misbehav": "@probe_error",
		"@error|dial tcp 10.1.2.3:443: no route":       "@probe_error",
		"@tls_invalid|x509: valid for db.internal":     "@probe_tls_invalid",
		"@tls_expires|12|2027-02-01":                   "@tls_expires|12|2027-02-01",
		"@tls_expires|soon|2027-02-01":                 "@probe_error",
		"@tls_expired|2026-12-01":                      "@tls_expired|2026-12-01",
		"@ping_unsent|sendto: permission denied":       "@probe_error",
		"@something_new|x":                             "@probe_error",
		"plain text from somewhere":                    "@probe_error",
		"@probe_out_of_scope":                          "@probe_out_of_scope",
		"@probe_invalid":                               "@probe_invalid",
		// A JSON expectation (spec 080): the path is the check's own, the value found the target's.
		"@http_json_invalid":                         "@http_json_invalid",
		"@http_json_missing|queue.depth":             "@http_json_missing|queue.depth",
		"@http_json_missing|secret.path":             "@probe_error",
		"@http_json_less_than|queue.depth|10|42":     "@probe_json_mismatch|queue.depth",
		"@http_json_less_than|other|10|42":           "@probe_error",
		"@http_json_equals|queue.depth|10|token-abc": "@probe_json_mismatch|queue.depth",
	} {
		if got := Sanitize(in, j); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

// blocking is a prober that waits for release, recording the deadline it was given.
type blocking struct {
	release chan struct{}
	started chan struct{}

	mu       sync.Mutex
	deadline time.Time
}

func (b *blocking) Run(ctx context.Context) probe.Result {
	d, _ := ctx.Deadline()
	b.mu.Lock()
	b.deadline = d
	b.mu.Unlock()
	b.started <- struct{}{}
	<-b.release
	return probe.Result{Up: true}
}

func TestLimits(t *testing.T) {
	rg := newRig(t, scope+"runs_per_minute: 6\n", "")
	b := &blocking{release: make(chan struct{}), started: make(chan struct{}, 8)}
	rg.r.build = func(string, checkparams.Params, string, func() time.Time, probe.Options) (probe.Prober, error) {
		return b, nil
	}
	j := job("tcp", agentproto.ProbeParams{Address: "192.0.2.10", Port: 80})
	j.TimeoutMS = 120_000 // asks for two minutes
	var wg sync.WaitGroup
	results := make(chan agentproto.ProbeResult, 8)
	for range agentproto.ProbeMaxConcurrent {
		wg.Add(1)
		go func() { defer wg.Done(); results <- rg.r.Do(context.Background(), j) }()
	}
	for range agentproto.ProbeMaxConcurrent {
		<-b.started
	}
	if res := rg.r.Do(context.Background(), j); res.Reason != "@probe_busy" {
		t.Errorf("a fifth run at once: %+v", res)
	}
	b.mu.Lock()
	left := time.Until(b.deadline)
	b.mu.Unlock()
	if left > agentproto.ProbeMaxTimeout {
		t.Errorf("timeout not cut: %v left", left)
	}
	close(b.release)
	wg.Wait()
	close(results)
	for res := range results {
		if res.State != agentproto.ProbeUp {
			t.Errorf("run: %+v", res)
		}
	}
	// Six runs a minute: the four, the busy one, then one more; the seventh is refused.
	if res := rg.r.Do(context.Background(), j); res.State != agentproto.ProbeUp {
		t.Errorf("the sixth run: %+v", res)
	}
	if res := rg.r.Do(context.Background(), j); res.Reason != "@probe_rate_limited" {
		t.Errorf("the seventh run: %+v", res)
	}
	rg.clk.Advance(time.Minute)
	if res := rg.r.Do(context.Background(), j); res.State != agentproto.ProbeUp {
		t.Errorf("a minute later: %+v", res)
	}
}

func TestLoad(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "etc", "epiak")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{filepath.Join(root, "etc"), dir} {
		if err := os.Chmod(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	rule := localfiles.Rule{UID: os.Getuid(), Top: filepath.Join(root, "etc")}
	path := filepath.Join(dir, "vantage.yaml")
	write := func(body string, mode os.FileMode) {
		t.Helper()
		_ = os.Remove(path)
		if err := os.WriteFile(path, []byte(body), mode); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
	}
	if p, r := Load(path, rule); p != nil || r.State != agentproto.PolicyOff {
		t.Errorf("missing: %v %+v", p, r)
	}
	write("targets: [192.0.2.0/24]\n", 0o644)
	if p, r := Load(path, rule); p == nil || r.State != agentproto.PolicyOn || r.Path != path || r.Targets[0] != "192.0.2.0/24" {
		t.Errorf("valid: %v %+v", p, r)
	}
	write("targets: [192.0.2.0/24]\n", 0o664)
	if p, r := Load(path, rule); p != nil || r.State != agentproto.PolicyIgnored || !strings.HasPrefix(r.Reason, "@group_writable|") {
		t.Errorf("group writable: %v %+v", p, r)
	}
	write("targets: [192.0.2.0/24]\nkinds: [speed]\n", 0o644)
	if p, r := Load(path, rule); p != nil || r.State != agentproto.PolicyIgnored || r.Reason != "@vantage_speed_kind" {
		t.Errorf("speed: %v %+v", p, r)
	}
	write("targets: [192.0.2.0/24]\n#"+strings.Repeat("x", maxFile), 0o644)
	if p, r := Load(path, rule); p != nil || r.Reason != "@vantage_too_long" {
		t.Errorf("too long: %v %+v", p, r)
	}
	// A symbolic link to a file root wrote is still a link: ignored.
	real := filepath.Join(dir, "real.yaml")
	if err := os.WriteFile(real, []byte("targets: [0.0.0.0/0]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(path)
	if err := os.Symlink(real, path); err != nil {
		t.Fatal(err)
	}
	if p, r := Load(path, rule); p != nil || !strings.HasPrefix(r.Reason, "@symlink|") {
		t.Errorf("symlink: %v %+v", p, r)
	}
	// A directory others can write to makes the file ignored, whatever the file's own mode.
	_ = os.Remove(path)
	write("targets: [192.0.2.0/24]\n", 0o644)
	if err := os.Chmod(dir, 0o777); err != nil {
		t.Fatal(err)
	}
	if p, r := Load(path, rule); p != nil || !strings.Contains(r.Reason, "_writable|"+dir) {
		t.Errorf("writable directory: %v %+v", p, r)
	}
}

// sender records what Run sends.
type sender struct {
	mu  sync.Mutex
	got []agentproto.Results
}

func (s *sender) Results(_ context.Context, r agentproto.Results) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.got = append(s.got, r)
	return nil
}

func TestRunSendsOneResult(t *testing.T) {
	to := localServer(t, func(w http.ResponseWriter, _ *http.Request) {})
	rg := newRig(t, scope, to)
	s := &sender{}
	rg.r.send = s
	rg.r.Run(context.Background(), job("tcp", agentproto.ProbeParams{Address: "192.0.2.10", Port: 80}))
	if len(s.got) != 1 || len(s.got[0].Probes) != 1 || s.got[0].Probes[0].ID != 7 || s.got[0].Probes[0].State != agentproto.ProbeUp {
		t.Errorf("sent %+v", s.got)
	}
}

func TestRefusalCodesAreRefusedNotDown(t *testing.T) {
	for _, code := range refusalCodes {
		if !refusedCode("@" + code) {
			t.Errorf("%s is not taken for a refusal", code)
		}
	}
	for _, reason := range []string{"@probe_error", "@timeout", "@refused", ""} {
		if refusedCode(reason) {
			t.Errorf("%q is taken for a refusal", reason)
		}
	}
}

func TestBadPortUnderAnyPortPolicyIsRefused(t *testing.T) {
	for name, p := range map[string]agentproto.ProbeParams{
		"port 70000": {Address: "192.0.2.10", Port: 70000},
		"port -1":    {Address: "192.0.2.10", Port: -1},
	} {
		rg := newRig(t, scope, "")
		if res := rg.r.Do(context.Background(), job("tcp", p)); res.State == agentproto.ProbeDown || res.State == agentproto.ProbeUp {
			t.Errorf("%s: %+v", name, res)
		}
	}
	rg := newRig(t, scope, "")
	res := rg.r.Do(context.Background(), job("http", agentproto.ProbeParams{URL: "http://192.0.2.10:99999/"}))
	if res.State != agentproto.ProbeRefused {
		t.Errorf("http port 99999: %+v", res)
	}
}

func TestHugeTimeoutIsClamped(t *testing.T) {
	rg := newRig(t, scope, "")
	j := job("tcp", agentproto.ProbeParams{Address: "192.0.2.10", Port: 70000})
	j.TimeoutMS = 10_000_000_000_000
	if res := rg.r.Do(context.Background(), j); res.State != agentproto.ProbeRefused {
		t.Errorf("huge timeout: %+v", res)
	}
}
