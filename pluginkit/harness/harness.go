// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package harness runs a built plugin module the way Epiak does and checks it against the
// epiak.plugin/v1 contract, saying exactly what is wrong: the path of the field, what was expected
// and what came back. It is made for a plugin author, and for an AI assistant writing a plugin in
// a loop: build, run the harness, read the problems, fix, repeat.
//
//	GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared -o plugin.wasm .
//
//	func TestPlugin(t *testing.T) {
//		wasm, _ := os.ReadFile("plugin.wasm")
//		harness.Check(t, wasm, harness.Options{Settings: map[string]any{"url": srv.URL}})
//	}
//
// It applies the limits Epiak's defaults set (64 MiB of memory, 30 s per call, answers of at most
// 4 MiB, 64 KiB of output), no files, no environment, and an HTTP host function that reaches only
// the hosts named by the url settings that describe lists under "hosts".
package harness

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
	"github.com/tetratelabs/wazero/sys"

	"github.com/rbferreira/epiak/pluginkit"
)

// Options says how to run the module.
type Options struct {
	// Settings are the values the administrator would configure, by key.
	Settings map[string]any
	// Approve lists extra hosts (host:port) the plugin may reach. The hosts of the url settings
	// that describe names under "hosts" are approved automatically, as an administrator would.
	Approve []string
	// Limits; zero means Epiak's default (64 MiB, 30 s, 4 MiB of HTTP answer).
	MemoryMiB, TimeoutS, HTTPCapMiB int
}

// Problem is one thing that is wrong, with where.
type Problem struct {
	Path    string // for example discover.objects[2].kind
	Message string
}

func (p Problem) String() string { return p.Path + ": " + p.Message }

// Report is what a run found.
type Report struct {
	Description *pluginkit.Description
	Objects     []pluginkit.Object
	TestRan     bool
	Problems    []Problem
	// Output is what the module wrote to stdout, stderr and its log, at most 64 KiB per call.
	Output string
	// Requests are the HTTP requests the plugin made, with what Epiak would have answered.
	Requests []string
}

// OK reports whether nothing is wrong.
func (r *Report) OK() bool { return len(r.Problems) == 0 }

func (r *Report) add(path, format string, args ...any) {
	r.Problems = append(r.Problems, Problem{Path: path, Message: fmt.Sprintf(format, args...)})
}

// String is the report as text, ready to paste back to whoever is fixing the plugin.
func (r *Report) String() string {
	var b strings.Builder
	if r.Description != nil {
		fmt.Fprintf(&b, "plugin %s %s (%s)\n", r.Description.Name, r.Description.Version, r.Description.Title)
	}
	fmt.Fprintf(&b, "discover returned %d objects; test %s\n", len(r.Objects), map[bool]string{true: "ran", false: "is not exported (Epiak will run discover instead)"}[r.TestRan])
	for _, rq := range r.Requests {
		fmt.Fprintf(&b, "  http %s\n", rq)
	}
	if r.OK() {
		b.WriteString("OK: the module follows epiak.plugin/v1\n")
	} else {
		fmt.Fprintf(&b, "%d problem(s):\n", len(r.Problems))
		for _, p := range r.Problems {
			fmt.Fprintf(&b, "  - %s\n", p)
		}
	}
	if r.Output != "" {
		fmt.Fprintf(&b, "module output:\n%s\n", indent(r.Output))
	}
	return b.String()
}

func indent(s string) string {
	return "    " + strings.ReplaceAll(strings.TrimRight(s, "\n"), "\n", "\n    ")
}

// Check runs the module and fails the test, with the whole report, if anything is wrong.
func Check(t testing.TB, wasm []byte, opt Options) *Report {
	t.Helper()
	r, err := Run(context.Background(), wasm, opt)
	if err != nil {
		t.Fatalf("the harness could not run the module: %v", err)
	}
	if !r.OK() {
		t.Fatalf("the module breaks the contract:\n%s", r)
	}
	t.Logf("\n%s", r)
	return r
}

const outputCap = 64 << 10

// Run runs the module and returns what it found. The error is for the harness itself failing;
// everything wrong with the module is in the report's problems.
func Run(ctx context.Context, wasm []byte, opt Options) (*Report, error) {
	rep := &Report{}
	if opt.MemoryMiB == 0 {
		opt.MemoryMiB = 64
	}
	if opt.TimeoutS == 0 {
		opt.TimeoutS = 30
	}
	if opt.HTTPCapMiB == 0 {
		opt.HTTPCapMiB = 4
	}
	rt := wazero.NewRuntimeWithConfig(ctx, wazero.NewRuntimeConfig().
		WithCloseOnContextDone(true).WithMemoryLimitPages(uint32(opt.MemoryMiB)*16))
	defer func() { _ = rt.Close(context.WithoutCancel(ctx)) }()
	if _, err := wasi_snapshot_preview1.Instantiate(ctx, rt); err != nil {
		return nil, err
	}
	compiled, err := rt.CompileModule(ctx, wasm)
	if err != nil {
		rep.add("module", "this is not a WebAssembly module that can run (build with GOOS=wasip1 GOARCH=wasm -buildmode=c-shared): %v", err)
		return rep, nil
	}
	if !checkShape(rep, compiled) {
		return rep, nil
	}
	h := &host{opt: opt, rep: rep, out: &capBuffer{limit: outputCap}}
	hb := rt.NewHostModuleBuilder("epiak")
	hb.NewFunctionBuilder().WithGoModuleFunction(api.GoModuleFunc(h.http),
		[]api.ValueType{api.ValueTypeI32, api.ValueTypeI32}, []api.ValueType{api.ValueTypeI64}).Export("http")
	hb.NewFunctionBuilder().WithGoModuleFunction(api.GoModuleFunc(h.log),
		[]api.ValueType{api.ValueTypeI32, api.ValueTypeI32, api.ValueTypeI32}, nil).Export("log")
	if _, err := hb.Instantiate(ctx); err != nil {
		return nil, err
	}
	defer func() { rep.Output = h.out.String() }()

	call := func(name string, in []byte) ([]byte, bool) {
		out, err := h.call(ctx, rt, compiled, name, in)
		if err != nil {
			rep.add(name, "%v", err)
			return nil, false
		}
		return out, true
	}

	// describe
	raw, ok := call("describe", nil)
	if !ok {
		return rep, nil
	}
	d, ok := checkDescribe(rep, raw)
	if !ok {
		return rep, nil
	}
	rep.Description = d
	h.approved = approvedHosts(d, opt)
	for _, def := range d.Settings {
		if def.Required && isEmpty(opt.Settings[def.Key]) {
			rep.add("settings."+def.Key, "required by describe but not given in Options.Settings: the harness cannot run the plugin without it")
		}
	}
	for _, key := range d.Hosts {
		if s, _ := opt.Settings[key].(string); s != "" && canonical(s) == "" {
			rep.add("settings."+key, "%q is not an http or https URL", s)
		}
	}
	if !rep.OK() {
		return rep, nil
	}
	in, _ := json.Marshal(opt.Settings)

	// test, when exported
	if _, has := compiled.ExportedFunctions()["test"]; has {
		rep.TestRan = true
		if raw, ok := call("test", in); ok {
			checkTest(rep, raw)
		}
	}

	// discover
	raw, ok = call("discover", in)
	if !ok {
		return rep, nil
	}
	checkDiscover(rep, raw)
	if h.failure != nil {
		rep.add("epiak.http", "%v: Epiak fails the whole call, whatever the plugin answers", h.failure)
	}
	return rep, nil
}

func isEmpty(v any) bool { return v == nil || v == "" }

// approvedHosts are the hosts an administrator approves: those of the url settings describe names.
func approvedHosts(d *pluginkit.Description, opt Options) []string {
	var out []string
	for _, key := range d.Hosts {
		if s, _ := opt.Settings[key].(string); s != "" {
			if c := canonical(s); c != "" {
				out = append(out, c)
			}
		}
	}
	for _, a := range opt.Approve {
		if c := canonical("https://" + a); c != "" {
			out = append(out, c)
		}
	}
	return out
}

func canonical(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" {
		return ""
	}
	port := u.Port()
	if port == "" {
		port = map[string]string{"http": "80", "https": "443"}[u.Scheme]
	}
	return net.JoinHostPort(strings.ToLower(u.Hostname()), port)
}

// ---- the shape of the module

func checkShape(rep *Report, c wazero.CompiledModule) bool {
	for _, f := range c.ImportedFunctions() {
		mod, name, _ := f.Import()
		switch {
		case strings.HasPrefix(mod, "extism"):
			rep.add("imports", "the module imports %q: it was built with an Extism kit. Epiak's interface is its own; use the Epiak plugin kit", mod)
		case mod == "wasi_snapshot_preview1":
		case mod == "epiak" && (name == "http" || name == "log"):
		default:
			rep.add("imports", "the module imports %s.%s, which Epiak does not provide (only wasi_snapshot_preview1, epiak.http and epiak.log)", mod, name)
		}
	}
	exports := c.ExportedFunctions()
	if _, ok := exports["epiak_abi"]; !ok {
		rep.add("exports", "no epiak_abi export: the module was not built with the Epiak plugin kit")
	}
	i32, i64 := api.ValueTypeI32, api.ValueTypeI64
	want := map[string][2][]api.ValueType{
		"epiak_abi":   {nil, {i32}},
		"epiak_alloc": {{i32}, {i32}},
		"describe":    {nil, {i64}},
		"discover":    {{i32, i32}, {i64}},
		"_initialize": {nil, nil},
	}
	if _, ok := exports["test"]; ok {
		want["test"] = [2][]api.ValueType{{i32, i32}, {i64}}
	}
	for _, name := range []string{"_initialize", "epiak_abi", "epiak_alloc", "describe", "discover", "test"} {
		w, need := want[name]
		if !need {
			continue
		}
		f, ok := exports[name]
		switch {
		case !ok && name == "_initialize":
			rep.add("exports", "no _initialize export: build it as a reactor with -buildmode=c-shared")
		case !ok && name != "epiak_abi":
			rep.add("exports", "no %s export", name)
		case ok && (!slices.Equal(f.ParamTypes(), w[0]) || !slices.Equal(f.ResultTypes(), w[1])):
			rep.add("exports."+name, "has the wrong signature: params %v results %v, expected %v and %v", f.ParamTypes(), f.ResultTypes(), w[0], w[1])
		}
	}
	return len(rep.Problems) == 0
}

// ---- host functions and calls

type capBuffer struct {
	mu        sync.Mutex
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (c *capBuffer) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	room := c.limit - c.buf.Len()
	if room > 0 {
		c.buf.Write(p[:min(room, len(p))])
	}
	if len(p) > room {
		c.truncated = true
	}
	return len(p), nil
}

func (c *capBuffer) String() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.buf.String()
	if c.truncated {
		s += "\n[output cut at 64 KiB: Epiak drops the rest]"
	}
	return s
}

type host struct {
	opt      Options
	rep      *Report
	out      *capBuffer
	approved []string
	failure  error
}

func (h *host) call(ctx context.Context, rt wazero.Runtime, c wazero.CompiledModule, fn string, in []byte) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Duration(h.opt.TimeoutS)*time.Second)
	defer cancel()
	ctx = context.WithValue(ctx, hostKey{}, h)
	mod, err := rt.InstantiateModule(ctx, c, wazero.NewModuleConfig().WithName("").WithStartFunctions("_initialize").
		WithStdout(h.out).WithStderr(h.out).WithSysWalltime().WithSysNanotime().WithSysNanosleep().WithRandSource(rand.Reader))
	if err != nil {
		return nil, h.explain(ctx, err)
	}
	defer func() { _ = mod.Close(context.WithoutCancel(ctx)) }()
	var args []uint64
	if in != nil {
		res, err := mod.ExportedFunction("epiak_alloc").Call(ctx, uint64(len(in)))
		if err != nil {
			return nil, h.explain(ctx, err)
		}
		if !mod.Memory().Write(uint32(res[0]), in) {
			return nil, errors.New("epiak_alloc returned memory outside the module")
		}
		args = []uint64{res[0], uint64(len(in))}
	}
	res, err := mod.ExportedFunction(fn).Call(ctx, args...)
	if err != nil {
		return nil, h.explain(ctx, err)
	}
	b, ok := mod.Memory().Read(uint32(res[0]>>32), uint32(res[0]))
	if !ok {
		return nil, errors.New("the result points outside the module's memory (a result is ptr<<32 | len)")
	}
	return bytes.Clone(b), nil
}

func (h *host) explain(ctx context.Context, err error) error {
	var exit *sys.ExitError
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded) || (errors.As(err, &exit) && exit.ExitCode() == sys.ExitCodeDeadlineExceeded):
		return fmt.Errorf("it did not finish within %d s: Epiak stops it and counts the call as failed", h.opt.TimeoutS)
	case strings.Contains(h.out.String(), "out of memory"):
		return fmt.Errorf("it went over %d MiB of memory: Epiak stops it", h.opt.MemoryMiB)
	}
	out := strings.TrimSpace(h.out.String())
	if out != "" {
		return fmt.Errorf("the module stopped: %v (its output: %s)", err, strings.ReplaceAll(out, "\n", " | "))
	}
	return fmt.Errorf("the module stopped: %w", err)
}

type hostKey struct{}

func (h *host) log(ctx context.Context, mod api.Module, stack []uint64) {
	level, ptr, n := api.DecodeU32(stack[0]), api.DecodeU32(stack[1]), min(api.DecodeU32(stack[2]), 4096)
	if b, ok := mod.Memory().Read(ptr, n); ok {
		_, _ = fmt.Fprintf(h.out, "[%s] %s\n", []string{"debug", "info", "warn", "error"}[min(level, 3)], strings.TrimRight(string(b), "\n"))
	}
}

type httpReq struct {
	Method  string            `json:"method"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers"`
	Body    []byte            `json:"body"`
}

type httpAns struct {
	Status  int               `json:"status,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
	Body    []byte            `json:"body,omitempty"`
	Error   *pluginkit.Error  `json:"error,omitempty"`
}

func (h *host) http(ctx context.Context, mod api.Module, stack []uint64) {
	ptr, n := api.DecodeU32(stack[0]), api.DecodeU32(stack[1])
	stack[0] = 0
	var ans httpAns
	var req httpReq
	raw, ok := mod.Memory().Read(ptr, n)
	switch {
	case !ok || json.Unmarshal(raw, &req) != nil:
		ans.Error = &pluginkit.Error{Code: "bad_request", Message: "the request is not the JSON of epiak.http"}
		h.rep.Requests = append(h.rep.Requests, "(malformed request)")
	default:
		ans = h.perform(ctx, req)
		h.rep.Requests = append(h.rep.Requests, fmt.Sprintf("%s %s -> %s", strings.ToUpper(req.Method), req.URL, summary(ans)))
	}
	out, _ := json.Marshal(ans)
	res, err := mod.ExportedFunction("epiak_alloc").Call(ctx, uint64(len(out)))
	if err != nil || !mod.Memory().Write(uint32(res[0]), out) {
		return
	}
	stack[0] = res[0]<<32 | uint64(len(out))
}

func summary(a httpAns) string {
	if a.Error != nil {
		return "refused or failed: " + a.Error.Code
	}
	return fmt.Sprintf("%d (%d bytes)", a.Status, len(a.Body))
}

func (h *host) perform(ctx context.Context, req httpReq) httpAns {
	fail := func(code, format string, args ...any) httpAns {
		return httpAns{Error: &pluginkit.Error{Code: code, Message: fmt.Sprintf(format, args...)}}
	}
	if !slices.Contains(h.approved, canonical(req.URL)) {
		return fail("host_not_approved", "%s is not a host this plugin declared: list the url setting that holds it under describe.hosts", req.URL)
	}
	method := strings.ToUpper(req.Method)
	if method == "" {
		method = "GET"
	}
	var body io.Reader
	if len(req.Body) > 0 {
		body = bytes.NewReader(req.Body)
	}
	hreq, err := http.NewRequestWithContext(ctx, method, req.URL, body)
	if err != nil {
		return fail("bad_request", "%v", err)
	}
	for k, v := range req.Headers {
		hreq.Header.Set(k, v)
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy, tr.DisableKeepAlives = nil, true
	tr.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	if fp, _ := h.opt.Settings["fingerprint"].(string); fp != "" {
		want := strings.ToLower(strings.NewReplacer(":", "", " ", "").Replace(fp))
		tr.TLSClientConfig.InsecureSkipVerify = true
		tr.TLSClientConfig.VerifyPeerCertificate = func(raw [][]byte, _ [][]*x509.Certificate) error {
			sum := sha256.Sum256(raw[0])
			if hex.EncodeToString(sum[:]) != want {
				return errors.New("the certificate is not the pinned one")
			}
			return nil
		}
	}
	client := &http.Client{Transport: tr, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if len(via) >= 5 || !slices.Contains(h.approved, canonical(r.URL.String())) {
			return fmt.Errorf("redirect to %s refused: not an approved host", r.URL.Host)
		}
		return nil
	}}
	resp, err := client.Do(hreq)
	if err != nil {
		return fail("unreachable", "%v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	limit := int64(h.opt.HTTPCapMiB) << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return fail("unreachable", "%v", err)
	}
	if int64(len(data)) > limit {
		h.failure = fmt.Errorf("an HTTP answer was over the cap of %d MiB", h.opt.HTTPCapMiB)
		return fail("response_too_large", "the answer is over the cap of %d MiB", h.opt.HTTPCapMiB)
	}
	ans := httpAns{Status: resp.StatusCode, Body: data, Headers: map[string]string{}}
	for k := range resp.Header {
		ans.Headers[strings.ToLower(k)] = strings.Join(resp.Header.Values(k), ", ")
	}
	return ans
}

// ---- the rules of the contract (the same as the server's; testdata/contract is the corpus both
// are tested against)

var (
	namePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,62}$`)
	keyPattern  = regexp.MustCompile(`^[a-z][a-z0-9_]{0,40}$`)
	hostPattern = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?)*$`)

	settingTypes = []string{"string", "secret", "url", "fingerprint", "int", "bool"}
	kinds        = []string{"node", "guest", "container", "application", "service", "device"}
	states       = []string{"up", "down", "stopped", "unknown"}
)

func checkDescribe(rep *Report, raw []byte) (*pluginkit.Description, bool) {
	var env struct {
		Error *pluginkit.Error `json:"error"`
	}
	if json.Unmarshal(raw, &env) == nil && env.Error != nil {
		rep.add("describe", "failed: %s", env.Error)
		return nil, false
	}
	var d pluginkit.Description
	if err := json.Unmarshal(raw, &d); err != nil {
		rep.add("describe", "did not answer JSON of the right shape: %v", err)
		return nil, false
	}
	before := len(rep.Problems)
	if d.ABI != pluginkit.ABI {
		rep.add("describe.abi", "is %q, expected %q", d.ABI, pluginkit.ABI)
	}
	if !namePattern.MatchString(d.Name) {
		rep.add("describe.name", "%q must be lower-case letters, digits, '.', '_' or '-' (1 to 63, starting with a letter or digit)", d.Name)
	}
	if strings.TrimSpace(d.Version) == "" || len(d.Version) > 64 {
		rep.add("describe.version", "must be 1 to 64 characters")
	}
	if len(d.Title) > 120 {
		rep.add("describe.title", "is longer than 120 characters")
	}
	if len(d.Settings) > 40 {
		rep.add("describe.settings", "has more than 40 entries")
	}
	byKey := map[string]pluginkit.Setting{}
	for i, s := range d.Settings {
		at := fmt.Sprintf("describe.settings[%d]", i)
		if !keyPattern.MatchString(s.Key) {
			rep.add(at+".key", "%q must be lower-case letters, digits and '_', starting with a letter", s.Key)
		}
		if _, dup := byKey[s.Key]; dup {
			rep.add(at+".key", "%q is repeated", s.Key)
		}
		if !slices.Contains(settingTypes, s.Type) {
			rep.add(at+".type", "%q must be one of %s", s.Type, strings.Join(settingTypes, ", "))
		}
		if len(s.Label) > 120 {
			rep.add(at+".label", "is longer than 120 characters")
		}
		byKey[s.Key] = s
	}
	seen := map[string]bool{}
	for i, key := range d.Hosts {
		at := fmt.Sprintf("describe.hosts[%d]", i)
		switch s, ok := byKey[key]; {
		case !ok:
			rep.add(at, "%q is not the key of a setting", key)
		case s.Type != "url":
			rep.add(at, "%q is a %s setting; hosts name url settings", key, s.Type)
		case seen[key]:
			rep.add(at, "%q is repeated", key)
		}
		seen[key] = true
	}
	return &d, len(rep.Problems) == before
}

func checkTest(rep *Report, raw []byte) {
	var ans struct {
		OK    bool             `json:"ok"`
		Error *pluginkit.Error `json:"error"`
	}
	if err := json.Unmarshal(raw, &ans); err != nil {
		rep.add("test", "did not answer JSON of the right shape ({\"ok\": true} or {\"ok\": false, \"error\": {...}}): %v", err)
		return
	}
	if ans.Error != nil && ans.Error.Code == "test_not_implemented" {
		rep.TestRan = false
		return
	}
	if !ans.OK && ans.Error == nil {
		rep.add("test", "answered ok: false with no error {code, message}")
	}
	if !ans.OK && ans.Error != nil {
		rep.add("test", "failed with the settings given: %s", ans.Error)
	}
}

func checkDiscover(rep *Report, raw []byte) {
	var ans struct {
		Objects []pluginkit.Object `json:"objects"`
		Error   *pluginkit.Error   `json:"error"`
	}
	if err := json.Unmarshal(raw, &ans); err != nil {
		rep.add("discover", "did not answer JSON of the right shape ({\"objects\": [...]}): %v", err)
		return
	}
	if ans.Error != nil {
		rep.add("discover", "failed with the settings given: %s", ans.Error)
		return
	}
	rep.Objects = ans.Objects
	ids := map[string]bool{}
	for i, o := range ans.Objects {
		at := func(f string) string { return fmt.Sprintf("discover.objects[%d].%s", i, f) }
		switch {
		case o.ID == "" || len(o.ID) > 200:
			rep.add(at("id"), "must be 1 to 200 characters")
		case ids[o.ID]:
			rep.add(at("id"), "%q is repeated; ids are unique in one answer", o.ID)
		}
		ids[o.ID] = true
		if !slices.Contains(kinds, o.Kind) {
			rep.add(at("kind"), "%q must be one of %s", o.Kind, strings.Join(kinds, ", "))
		}
		if strings.TrimSpace(o.Name) == "" || len(o.Name) > 200 {
			rep.add(at("name"), "must be 1 to 200 characters")
		}
		if o.State != "" && !slices.Contains(states, o.State) {
			rep.add(at("state"), "%q must be one of %s", o.State, strings.Join(states, ", "))
		}
		for j, a := range o.Addresses {
			if net.ParseIP(a) == nil && !(len(a) <= 253 && hostPattern.MatchString(a)) {
				rep.add(at(fmt.Sprintf("addresses[%d]", j)), "%q is neither an IP address nor a host name", a)
			}
		}
		for k := range o.Identifiers {
			if !slices.Contains([]string{"mac", "machine-id", "hostname"}, k) && !strings.Contains(k, ".") {
				rep.add(at("identifiers"), "key %q must be mac, machine-id, hostname or namespaced such as proxmox.vmid", k)
			}
		}
		if o.VLAN < 0 || o.VLAN > 4094 {
			rep.add(at("vlan"), "must be 0 to 4094")
		}
		// The limits of the server: an answer over them is refused whole once installed.
		if len(o.Addresses) > 16 {
			rep.add(at("addresses"), "has more than 16 entries")
		}
		if len(o.Labels) > 32 {
			rep.add(at("labels"), "has more than 32 entries")
		}
		if len(o.Identifiers) > 16 {
			rep.add(at("identifiers"), "has more than 16 entries")
		}
		if len(o.Metrics) > 1<<20 {
			rep.add(at("metrics"), "is larger than 1 MiB")
		}
	}
	for i, o := range ans.Objects {
		if o.Parent != "" && !ids[o.Parent] {
			rep.add(fmt.Sprintf("discover.objects[%d].parent", i), "%q is not the id of any object in the answer (a parent is the id of the node or server this object runs on)", o.Parent)
		}
	}
	if len(ans.Objects) > 10000 {
		rep.add("discover.objects", "has %d entries; at most 10000", len(ans.Objects))
	}
}

// CheckAnswer validates one answer of a call ("describe" or "discover") against the contract. It
// is what the corpus in testdata/contract is run through, and it needs no module.
func CheckAnswer(call string, raw []byte) []Problem {
	rep := &Report{}
	switch call {
	case "describe":
		checkDescribe(rep, raw)
	case "discover":
		checkDiscover(rep, raw)
	default:
		rep.add(call, "unknown call")
	}
	return rep.Problems
}
