// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rbferreira/epiak/bench/coolifysim/sim"
	"github.com/rbferreira/epiak/internal/audit"
	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/coolify"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/plugin"
	"github.com/rbferreira/epiak/internal/plugin/plugintest"
	"github.com/rbferreira/epiak/internal/proxmox"
	"github.com/rbferreira/epiak/internal/secrets"
)

// The proof ADR-0017 asks for (spec 071): the official Proxmox VE and Coolify plugins, run through
// the plugin host, against the simulators the built-in readers are tested with, compared with what
// the built-in readers make of the same simulator. Each comparison is made twice over: the members
// (id, name, address, parent), and what the server does with them, through the real sync hooks of
// both sides (`proxmoxSync`, `coolifySync`, `pluginSync`): the hosts, their dependencies and ping
// checks, and which of them the hook reports failing. A difference is either fixed or listed in the
// test, with the reason, in spec 071's "Known differences".

// proofLab is one Epiak: a database and an inventory.
type proofLab struct {
	ctx    context.Context
	d      *db.DB
	inv    *inventory.Store
	clk    *clock.Fake
	log    *slog.Logger
	logs   *lockedBuffer
	sealer *secrets.Sealer
	dir    string
	audit  *audit.Log
}

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func newProofLab(t *testing.T) *proofLab {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	d, err := db.Open(ctx, filepath.Join(dir, "epiak.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	sealer, err := secrets.LoadOrCreate(filepath.Join(dir, "secret.key"))
	if err != nil {
		t.Fatal(err)
	}
	clk := clock.NewFake(time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC))
	logs := &lockedBuffer{}
	return &proofLab{ctx: ctx, d: d, inv: inventory.New(d, clk, sealer), clk: clk, sealer: sealer, dir: dir,
		log: slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})), logs: logs,
		audit: audit.New(d, clk)}
}

// proofMember is what both sides are reduced to for the first comparison.
type proofMember struct {
	ID, Name, Address, Parent string
	Machine, Up               bool // a node or server, and whether it is up
}

// proofHost is what a host looks like afterwards.
type proofHost struct {
	Address string
	Deps    string
	Ping    bool
}

// pipeline is one reader and the sync hook that follows it, in a lab of its own.
type pipeline struct {
	lab     *proofLab
	reports map[string]bool // host key → failing, as last told to the incident engine
	members []proofMember
	read    func() error
}

func (p *pipeline) report(key string, failing bool, _ string, _ time.Time) { p.reports[key] = failing }

func (p *pipeline) hosts(t *testing.T) map[string]proofHost {
	t.Helper()
	all, err := p.lab.inv.ListHosts(p.lab.ctx)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]proofHost{}
	for _, h := range all {
		deps := slices.Clone(h.DependsOn)
		slices.Sort(deps)
		out[h.Name] = proofHost{Address: h.Address, Deps: strings.Join(deps, ","), Ping: h.HostCheck != nil}
	}
	return out
}

func (p *pipeline) failing() []string {
	var out []string
	for k, f := range p.reports {
		if f {
			out = append(out, k)
		}
	}
	slices.Sort(out)
	return out
}

// pluginPipeline installs a module in the lab like an administrator does (upload, settings, the host
// approved, the unofficial notice acknowledged, active) and reads it through the host runtime with
// the limits of ADR-0017.
func (l *proofLab) pluginPipeline(t *testing.T, wasm []byte, settings map[string]any, secret map[string]string) *pipeline {
	t.Helper()
	store := plugin.NewStore(l.d, l.clk, l.sealer, filepath.Join(l.dir, "plugins"), l.log)
	cfg, err := store.Install(l.ctx, wasm, nil, "lab", plugin.SourceUpload)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Settings = settings
	cfg.ApprovedHosts = []string{plugin.CanonicalHost(settings["url"].(string))}
	cfg.Acknowledged, cfg.Active = true, true
	if _, err := store.Update(l.ctx, cfg, secret); err != nil {
		t.Fatal(err)
	}
	res, err := store.Resolve(l.ctx, "lab")
	if err != nil {
		t.Fatal(err)
	}
	mod, err := plugin.Load(l.ctx, "lab", res.Module, res.Limits, l.log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(mod.Close)
	p := &pipeline{lab: l, reports: map[string]bool{}}
	sync := pluginSync(l.inv, &pveStopped{}, l.audit, p.report, func() {}, l.log)
	p.read = func() error {
		objs, err := mod.Discover(l.ctx, res.AllSettings(), res.Env())
		if err != nil {
			return err
		}
		p.members = p.members[:0]
		for _, m := range pluginMembers(objs) {
			p.members = append(p.members, proofMember{ID: m.ID, Name: m.Name, Address: m.Address, Parent: m.Parent,
				Machine: m.IsMachine(), Up: m.Up})
		}
		_, err = sync(l.ctx, "lab", &plugin.Snapshot{At: l.clk.Now(), Objects: objs})
		return err
	}
	return p
}

// compare reports every difference between the built-in reader's pipeline and the plugin's, and
// fails unless the failing-state differences are exactly the ones the test lists as known.
func compare(t *testing.T, step string, builtin, plug *pipeline, onlyBuiltin, onlyPlugin []string) {
	t.Helper()
	bm, pm := map[string]proofMember{}, map[string]proofMember{}
	for _, m := range builtin.members {
		bm[m.ID] = m
	}
	for _, m := range plug.members {
		pm[m.ID] = m
	}
	for id, b := range bm {
		p, ok := pm[id]
		switch {
		case !ok:
			t.Errorf("%s: the plugin does not return %s (%s)", step, id, b.Name)
		case b.Name != p.Name || b.Address != p.Address || b.Parent != p.Parent:
			t.Errorf("%s: %s: built-in %+v, plugin %+v", step, id, b, p)
		case b.Machine && b.Up != p.Up:
			t.Errorf("%s: %s: built-in up=%v, plugin up=%v", step, id, b.Up, p.Up)
		}
	}
	for id, p := range pm {
		if _, ok := bm[id]; !ok {
			t.Errorf("%s: the plugin returns %s (%s) that the built-in reader does not", step, id, p.Name)
		}
	}
	bh, ph := builtin.hosts(t), plug.hosts(t)
	for name, b := range bh {
		if p, ok := ph[name]; !ok || p != b {
			t.Errorf("%s: host %s: built-in %+v, plugin %+v (present: %v)", step, name, b, p, ok)
		}
	}
	for name := range ph {
		if _, ok := bh[name]; !ok {
			t.Errorf("%s: the plugin made host %s that the built-in reader did not", step, name)
		}
	}
	bf, pf := builtin.failing(), plug.failing()
	gotB := slices.DeleteFunc(slices.Clone(bf), func(k string) bool { return slices.Contains(pf, k) })
	gotP := slices.DeleteFunc(slices.Clone(pf), func(k string) bool { return slices.Contains(bf, k) })
	if !slices.Equal(gotB, nonNil(onlyBuiltin)) || !slices.Equal(gotP, nonNil(onlyPlugin)) {
		t.Errorf("%s: failing only for the built-in reader %v (known: %v), only for the plugin %v (known: %v)",
			step, gotB, onlyBuiltin, gotP, onlyPlugin)
	}
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func freePort(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	return l.Addr().String()
}

// pvesimProc is bench/pvesim running as a process, built from the repository.
type pvesimProc struct {
	url, fingerprint, control string
}

var (
	pvesimOnce sync.Once
	pvesimBin  string
	pvesimErr  error
)

func startPvesim(t *testing.T, nodes, guests, adopt int) *pvesimProc {
	t.Helper()
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("the Go toolchain is not available: bench/pvesim is built when the test runs")
	}
	pvesimOnce.Do(func() {
		dir, err := os.MkdirTemp("", "epiak-pvesim-")
		if err != nil {
			pvesimErr = err
			return
		}
		pvesimBin = filepath.Join(dir, "pvesim")
		cmd := exec.Command(goBin, "build", "-o", pvesimBin, "./bench/pvesim")
		cmd.Dir = plugintest.RepoRoot()
		cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
		if b, err := cmd.CombinedOutput(); err != nil {
			pvesimErr = fmt.Errorf("%w\n%s", err, b)
		}
	})
	if pvesimErr != nil {
		t.Skipf("cannot build bench/pvesim: %v", pvesimErr)
	}
	listen, control := freePort(t), freePort(t)
	fpFile := filepath.Join(t.TempDir(), "fingerprint")
	cmd := exec.Command(pvesimBin, "-listen", listen, "-control", control, "-fingerprint", fpFile,
		"-nodes", fmt.Sprint(nodes), "-guests", fmt.Sprint(guests), "-adopt", fmt.Sprint(adopt), "-node-net", "198.51.100")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	for range 200 {
		if c, err := tls.Dial("tcp", listen, &tls.Config{InsecureSkipVerify: true}); err == nil { //nolint:gosec // the simulator's own certificate
			_ = c.Close()
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	var fp []byte
	for range 100 {
		if fp, err = os.ReadFile(fpFile); err == nil && len(fp) > 0 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	return &pvesimProc{url: "https://" + listen, fingerprint: strings.TrimSpace(string(fp)), control: "http://" + control}
}

// change is one of the control address's scenario changes (spec 005, T021).
func (p *pvesimProc) change(t *testing.T, path string) {
	t.Helper()
	resp, err := http.Post(p.control+path, "text/plain", nil) //nolint:noctx // a local simulator
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("%s: HTTP %d", path, resp.StatusCode)
	}
}

func (p *pvesimProc) settings() (map[string]any, map[string]string) {
	return map[string]any{"url": p.url, "token_id": "epiak@pve!monitor", "fingerprint": p.fingerprint},
		map[string]string{"secret": "simulated-secret"}
}

// pveBuiltin reads the simulator with the built-in reader and its sync hook.
func (l *proofLab) pveBuiltin(t *testing.T, p *pvesimProc) *pipeline {
	t.Helper()
	if err := l.d.Write(l.ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(l.ctx, `INSERT INTO proxmox_clusters (name, url, token_id, secret, created_at, updated_at)
			VALUES ('lab', ?, 'epiak@pve!monitor', x'00', '', '')`, p.url)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	c, err := proxmox.NewClient(proxmox.Conn{URL: p.url, TokenID: "epiak@pve!monitor", Secret: "simulated-secret", Fingerprint: p.fingerprint})
	if err != nil {
		t.Fatal(err)
	}
	pl := &pipeline{lab: l, reports: map[string]bool{}}
	sync := proxmoxSync(l.inv, &pveHosts{inv: l.inv}, &pveStopped{}, l.audit, pl.report, func() {}, l.log)
	pl.read = func() error {
		snap, err := c.Read(l.ctx, l.clk.Now())
		if err != nil {
			return err
		}
		pl.members = pl.members[:0]
		for _, m := range inventory.ProxmoxMembers(snap) {
			pl.members = append(pl.members, proofMember{ID: m.ID, Name: m.Name, Address: m.Address, Parent: m.Node,
				Machine: m.IsNode(), Up: m.Running})
		}
		return sync(l.ctx, "lab", snap)
	}
	return pl
}

// spec 005's cluster scenarios against bench/pvesim: the cluster as it is, a guest that migrates, a
// node that goes offline and comes back.
func TestProxmoxPluginSeesWhatTheBuiltInReaderSees(t *testing.T) {
	wasm := plugintest.Official(t, "proxmox")
	pve := startPvesim(t, 4, 24, 20)
	settings, secret := pve.settings()
	builtin := newProofLab(t).pveBuiltin(t, pve)
	plug := newProofLab(t).pluginPipeline(t, wasm, settings, secret)

	step := func(name string, onlyBuiltin []string) {
		t.Helper()
		for _, p := range []*pipeline{builtin, plug} {
			p.lab.clk.Advance(time.Minute)
			if err := p.read(); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
		}
		compare(t, name, builtin, plug, onlyBuiltin, nil)
	}

	step("the cluster as it is", nil)
	h := plug.hosts(t)
	if len(h) != 4+24 || h["pve-00"].Address != "198.51.100.1" || !h["pve-00"].Ping || h["host-003"].Deps != "pve-03" {
		t.Fatalf("hosts the plugin made: %d, pve-00 %+v, host-003 %+v", len(h), h["pve-00"], h["host-003"])
	}

	pve.change(t, "/migrate?guest=host-003&node=pve-01")
	step("a guest migrates", nil)
	if d := plug.hosts(t)["host-003"].Deps; d != "pve-01" {
		t.Fatalf("host-003 depends on %q after the migration, want pve-01", d)
	}

	// The node's guests are asked for nothing while it is offline, so the plugin cannot know which
	// start at boot: it holds them quiet where the built-in reader reports the ones that do. They are
	// held under the node's own failure by the incident engine either way (known difference 5).
	pve.change(t, "/node?name=pve-02&online=0")
	step("a node goes offline", []string{"host:host-002", "host:host-006", "host:host-010", "host:host-014", "host:host-018"})
	if plug.members == nil {
		t.Fatal("no members")
	}
	pve.change(t, "/node?name=pve-02&online=1")
	step("the node is back", nil)
}

// A guest that already has a host (an agent) is adopted by the built-in reader, by name. A plugin's
// guest never adopts (spec 067, assumption 8): it is a host of its own beside it, until the matching
// of #115 offers the link. This pins that known difference (4).
func TestProxmoxPluginDoesNotAdoptGuests(t *testing.T) {
	wasm := plugintest.Official(t, "proxmox")
	pve := startPvesim(t, 4, 24, 20)
	settings, secret := pve.settings()
	builtin := newProofLab(t).pveBuiltin(t, pve)
	plug := newProofLab(t).pluginPipeline(t, wasm, settings, secret)
	for _, p := range []*pipeline{builtin, plug} {
		if _, err := p.lab.inv.CreateHost(p.lab.ctx, inventory.Host{Name: "host-000", Address: "192.0.2.10"}, false); err != nil {
			t.Fatal(err)
		}
		if err := p.read(); err != nil {
			t.Fatal(err)
		}
	}
	b, err := builtin.lab.inv.GetHost(builtin.lab.ctx, "host-000")
	if err != nil || b.Proxmox == nil || b.Proxmox.Created {
		t.Fatalf("the built-in reader adopts host-000: %+v %v", b.Proxmox, err)
	}
	a, err := plug.lab.inv.GetHost(plug.lab.ctx, "host-000")
	if err != nil || a.Plugin != nil {
		t.Fatalf("the plugin must leave host-000 alone: %+v %v", a.Plugin, err)
	}
	c, err := plug.lab.inv.GetHost(plug.lab.ctx, "host-000-container")
	if err != nil || c.Plugin == nil || !c.Plugin.Created || c.Plugin.ID != "lxc/100" {
		t.Fatalf("the plugin makes its own host beside it: %+v %v", c.Plugin, err)
	}
}

// A certificate that is not the pinned one, and no pin at all for a certificate the system does not
// trust, both fail with the certificate's name in the message, as the built-in reader's
// TLSUnknownError does; and the answer to a token Proxmox VE refuses is a code of its own.
func TestProxmoxPluginTLSPinning(t *testing.T) {
	wasm := plugintest.Official(t, "proxmox")
	pve := startPvesim(t, 2, 4, 4)
	settings, secret := pve.settings()
	for name, fp := range map[string]string{"another certificate": strings.Repeat("ab", 32), "no pin": ""} {
		s := map[string]any{"url": settings["url"], "token_id": settings["token_id"]}
		if fp != "" {
			s["fingerprint"] = fp
		}
		err := newProofLab(t).pluginPipeline(t, wasm, s, secret).read()
		code, detail := plugin.FailureCode(err)
		if err == nil || code != plugin.HTTPTLSUnverified || !strings.Contains(strings.ToLower(detail), "certificate") {
			t.Errorf("%s: %v (code %q, %q)", name, err, code, detail)
		}
	}
	// The built-in reader says the same thing in its own way.
	c, _ := proxmox.NewClient(proxmox.Conn{URL: pve.url, TokenID: "x", Secret: "y", Fingerprint: strings.Repeat("ab", 32)})
	var tlsErr *proxmox.TLSUnknownError
	if _, err := c.Read(context.Background(), time.Now()); !errors.As(err, &tlsErr) {
		t.Errorf("the built-in reader: %v", err)
	}
}

// The standard benchmark profile (ADR-0011): 10 nodes and 200 guests. The plugin reads the slow part
// of every guest on every call (known difference 5); this measures what that costs, and that it fits
// the default limits (30 s, 64 MiB).
func TestProxmoxPluginAtBenchmarkScale(t *testing.T) {
	if testing.Short() {
		t.Skip("short")
	}
	wasm := plugintest.Official(t, "proxmox")
	pve := startPvesim(t, 10, 200, 190)
	settings, secret := pve.settings()
	builtin := newProofLab(t).pveBuiltin(t, pve)
	plug := newProofLab(t).pluginPipeline(t, wasm, settings, secret)
	t0 := time.Now()
	if err := builtin.read(); err != nil {
		t.Fatal(err)
	}
	built := time.Since(t0)
	t0 = time.Now()
	if err := plug.read(); err != nil {
		t.Fatalf("the plugin at the benchmark's size, with the default limits: %v", err)
	}
	took := time.Since(t0)
	t.Logf("10 nodes, 200 guests: the built-in reader's full read %v; the plugin's discovery %v (limit 30 s)", built, took)
	if took > 25*time.Second {
		t.Errorf("a discovery of %v leaves no room under the 30 s limit", took)
	}
	compare(t, "benchmark profile", builtin, plug, nil, nil)
}

// ---- Coolify

func (l *proofLab) coolifyBuiltin(t *testing.T, url string) *pipeline {
	t.Helper()
	st := coolify.NewStore(l.d, l.clk, l.sealer)
	if _, err := st.Create(l.ctx, coolify.InstanceConfig{Name: "lab", URL: url, IntervalS: 60, Enabled: true}, sim.Token); err != nil {
		t.Fatal(err)
	}
	c, err := coolify.NewClient(coolify.Conn{URL: url, Token: sim.Token})
	if err != nil {
		t.Fatal(err)
	}
	pl := &pipeline{lab: l, reports: map[string]bool{}}
	sync := coolifySync(l.inv, &coolHosts{inv: l.inv}, l.audit, pl.report, func() {}, l.log)
	pl.read = func() error {
		snap, err := c.Read(l.ctx, l.clk.Now())
		if err != nil {
			return err
		}
		pl.members = pl.members[:0]
		for _, m := range inventory.CoolifyMembers(snap) {
			pl.members = append(pl.members, proofMember{ID: m.ID, Name: m.Name, Address: m.Address, Parent: m.Server,
				Machine: m.IsServer(), Up: m.Alive})
		}
		return sync(l.ctx, "lab", snap)
	}
	return pl
}

// spec 012's scenarios against its simulator. old-demo is an application that is exited from the
// first read: the built-in reader keeps quiet about it until it has seen it running, the plugin has
// no such memory and reports it down (known difference 2), in every scenario.
func TestCoolifyPluginSeesWhatTheBuiltInReaderSees(t *testing.T) {
	wasm := plugintest.Official(t, "coolify")
	oldDemo := []string{"host:old-demo"}
	for _, scenario := range []string{sim.Healthy, sim.AppExits, sim.ServerUnreachable} {
		t.Run(scenario, func(t *testing.T) {
			s := sim.New()
			ts := httptest.NewServer(s)
			t.Cleanup(ts.Close)
			builtin := newProofLab(t).coolifyBuiltin(t, ts.URL)
			plug := newProofLab(t).pluginPipeline(t, wasm, map[string]any{"url": ts.URL}, map[string]string{"token": sim.Token})
			step := func(name string) {
				t.Helper()
				for _, p := range []*pipeline{builtin, plug} {
					p.lab.clk.Advance(time.Minute)
					if err := p.read(); err != nil {
						t.Fatalf("%s: %v", name, err)
					}
				}
				compare(t, scenario+": "+name, builtin, plug, nil, oldDemo)
			}
			// Everything runs first, so the built-in reader has seen what it will hear about.
			if err := s.Scenario(sim.Healthy); err != nil {
				t.Fatal(err)
			}
			step("healthy first")
			if scenario != sim.Healthy {
				if err := s.Scenario(scenario); err != nil {
					t.Fatal(err)
				}
				step("then " + scenario)
			}
			want := map[string][]string{
				sim.Healthy:           {"host:old-demo"},
				sim.AppExits:          {"host:old-demo", "host:shop-web"},
				sim.ServerUnreachable: {"host:old-demo", "host:pg-main", "host:shop-api", "host:shop-web"},
			}[scenario]
			if got := plug.failing(); !slices.Equal(got, want) {
				t.Errorf("failing for the plugin: %v, want %v", got, want)
			}
			if n := s.NonGET(); len(n) != 0 {
				t.Errorf("requests that are not GET: %v", n)
			}
		})
	}
}

// The simulator's api-down and unauthorized scenarios: both readers fail, with the same reason.
func TestCoolifyPluginFailsWhereTheBuiltInReaderFails(t *testing.T) {
	wasm := plugintest.Official(t, "coolify")
	s := sim.New()
	ts := httptest.NewServer(s)
	t.Cleanup(ts.Close)
	builtin := newProofLab(t).coolifyBuiltin(t, ts.URL)
	plug := newProofLab(t).pluginPipeline(t, wasm, map[string]any{"url": ts.URL}, map[string]string{"token": sim.Token})

	if err := s.Scenario(sim.APIDown); err != nil {
		t.Fatal(err)
	}
	var he *coolify.HTTPError
	if err := builtin.read(); !errors.As(err, &he) || he.Status != 503 {
		t.Fatalf("built-in, api-down: %v", err)
	}
	if code, _ := plugin.FailureCode(plug.read()); code != "http_503" {
		t.Fatalf("plugin, api-down: code %q", code)
	}

	if err := s.Scenario(sim.Unauthorized); err != nil {
		t.Fatal(err)
	}
	if err := builtin.read(); !errors.Is(err, coolify.ErrTokenRefused) {
		t.Fatalf("built-in, unauthorized: %v", err)
	}
	if code, _ := plugin.FailureCode(plug.read()); code != "token_refused" {
		t.Fatalf("plugin, unauthorized: code %q", code)
	}
	// A wrong token is the same refusal.
	if err := s.Scenario(sim.Healthy); err != nil {
		t.Fatal(err)
	}
	wrong := newProofLab(t).pluginPipeline(t, wasm, map[string]any{"url": ts.URL}, map[string]string{"token": "nope"})
	if code, _ := plugin.FailureCode(wrong.read()); code != "token_refused" {
		t.Fatalf("plugin, wrong token: code %q", code)
	}
}

// Spec 012 FR-008: what Coolify puts in /api/v1/resources for a token that may see it (git
// passwords, database passwords, webhook secrets) is never decoded, so it is in no object, no
// label, no error and no log line. The simulator plants the same value in all of those fields.
func TestCoolifyPluginNeverKeepsPlantedSecrets(t *testing.T) {
	wasm := plugintest.Official(t, "coolify")
	s := sim.New()
	ts := httptest.NewServer(s)
	t.Cleanup(ts.Close)
	lab := newProofLab(t)
	store := plugin.NewStore(lab.d, lab.clk, lab.sealer, filepath.Join(lab.dir, "plugins"), lab.log)
	cfg, err := store.Install(lab.ctx, wasm, nil, "lab", plugin.SourceUpload)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Settings = map[string]any{"url": ts.URL}
	cfg.ApprovedHosts = []string{plugin.CanonicalHost(ts.URL)}
	if _, err = store.Update(lab.ctx, cfg, map[string]string{"token": sim.Token}); err != nil {
		t.Fatal(err)
	}
	res, err := store.Resolve(lab.ctx, "lab")
	if err != nil {
		t.Fatal(err)
	}
	mod, err := plugin.Load(lab.ctx, "lab", res.Module, res.Limits, lab.log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(mod.Close)
	objs, err := mod.Discover(lab.ctx, res.AllSettings(), res.Env())
	if err != nil || len(objs) == 0 {
		t.Fatalf("%d objects, %v", len(objs), err)
	}
	all, _ := json.Marshal(objs)
	if strings.Contains(string(all), sim.PlantedSecret) || strings.Contains(lab.logs.String(), sim.PlantedSecret) {
		t.Fatal("a planted secret reached an object or the log")
	}
	// The token is the plugin's secret: it is in no object and no log line either.
	if strings.Contains(string(all), sim.Token) || strings.Contains(lab.logs.String(), sim.Token) {
		t.Fatal("the token reached an object or the log")
	}
	// A refused token's error does not carry it.
	_, err = mod.Discover(lab.ctx, map[string]any{"url": ts.URL, "token": "wrong-token-xyz"}, res.Env())
	if err == nil || strings.Contains(err.Error(), "wrong-token-xyz") {
		t.Fatalf("a refused token: %v", err)
	}
	if n := s.NonGET(); len(n) != 0 {
		t.Fatalf("requests that are not GET: %v", n)
	}
}
