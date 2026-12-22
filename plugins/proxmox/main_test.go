// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rbferreira/epiak/pluginkit"
	"github.com/rbferreira/epiak/pluginkit/harness"
)

// fake is a small Proxmox VE: two nodes, one of them offline, and four guests. It records every
// request, and the test fails on any that is not a GET.
type fake struct {
	mu       sync.Mutex
	requests []string
	perms    map[string]map[string]int
	refuse   bool
	broken   map[string]bool // paths that answer 500
}

func (f *fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.requests = append(f.requests, r.Method+" "+r.URL.Path)
	refuse, perms, broken := f.refuse, f.perms, f.broken[r.URL.Path]
	f.mu.Unlock()
	if broken {
		http.Error(w, "busy", http.StatusInternalServerError)
		return
	}
	if refuse || !strings.HasPrefix(r.Header.Get("Authorization"), "PVEAPIToken=epiak@pve!monitor=") {
		http.Error(w, "authentication failure", http.StatusUnauthorized)
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/api2/json")
	var data any
	switch path {
	case "/version":
		data = map[string]string{"version": "9.0.10"}
	case "/access/permissions":
		data = perms
	case "/cluster/status":
		data = []map[string]any{
			{"type": "cluster", "name": "lab", "nodes": 2},
			{"type": "node", "name": "pve1", "ip": "192.0.2.1", "online": 1},
			{"type": "node", "name": "pve2", "ip": "192.0.2.2", "online": 0},
		}
	case "/cluster/resources":
		data = []map[string]any{
			{"id": "node/pve1", "type": "node", "node": "pve1", "status": "online"},
			{"id": "node/pve2", "type": "node", "node": "pve2", "status": "offline"},
			{"id": "storage/pve1/local", "type": "storage", "node": "pve1", "status": "available"},
			{"id": "qemu/100", "type": "qemu", "node": "pve1", "vmid": 100, "name": "web", "status": "running", "tags": "prod;web"},
			{"id": "lxc/101", "type": "lxc", "node": "pve1", "vmid": 101, "name": "dns", "status": "stopped"},
			{"id": "lxc/102", "type": "lxc", "node": "pve1", "vmid": 102, "name": "scratch", "status": "stopped"},
			{"id": "qemu/103", "type": "qemu", "node": "pve2", "vmid": 103, "name": "away", "status": "unknown"},
			{"id": "qemu/9000", "type": "qemu", "node": "pve1", "vmid": 9000, "name": "tmpl", "status": "stopped", "template": 1},
		}
	case "/nodes/pve1/qemu/100/config":
		data = map[string]any{"onboot": 1, "agent": "enabled=1", "net0": "virtio=BC:24:11:AA:BB:CC,bridge=vmbr0"}
	case "/nodes/pve1/qemu/100/agent/network-get-interfaces":
		data = map[string]any{"result": []map[string]any{
			{"name": "lo", "ip-addresses": []map[string]string{{"ip-address": "127.0.0.1"}}},
			{"name": "docker0", "ip-addresses": []map[string]string{{"ip-address": "172.17.0.1"}}},
			{"name": "eth0", "ip-addresses": []map[string]string{{"ip-address": "fe80::1"}, {"ip-address": "192.0.2.50"}}},
		}}
	case "/nodes/pve1/lxc/101/config":
		data = map[string]any{"onboot": "1", "net0": "name=eth0,hwaddr=BC:24:11:00:00:01,ip=192.0.2.51/24"}
	case "/nodes/pve1/lxc/102/config":
		data = map[string]any{"net0": "name=eth0,ip=dhcp"}
	default:
		http.NotFound(w, r)
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
}

func (f *fake) nonGET() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, r := range f.requests {
		if !strings.HasPrefix(r, "GET ") {
			out = append(out, r)
		}
	}
	return out
}

func newFake(t *testing.T) (*fake, *client) {
	t.Helper()
	f := &fake{perms: map[string]map[string]int{"/": {"Sys.Audit": 1, "VM.Audit": 1, "Datastore.Audit": 1, "VM.Console": 0}}}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return f, &client{base: srv.URL + "/api2/json", auth: "PVEAPIToken=epiak@pve!monitor=s3cret", now: time.Now}
}

func byID(objs []pluginkit.Object) map[string]pluginkit.Object {
	m := map[string]pluginkit.Object{}
	for _, o := range objs {
		m[o.ID] = o
	}
	return m
}

func TestDiscover(t *testing.T) {
	f, c := newFake(t)
	objs, err := c.discover()
	if err != nil {
		t.Fatal(err)
	}
	if len(objs) != 6 { // two nodes, four guests; no storage, no template
		t.Fatalf("%d objects: %+v", len(objs), objs)
	}
	o := byID(objs)
	for id, want := range map[string]struct{ kind, state, parent, addr string }{
		"node/pve1": {"node", "up", "", "192.0.2.1"},
		"node/pve2": {"node", "down", "", "192.0.2.2"},
		"qemu/100":  {"guest", "up", "node/pve1", "192.0.2.50"},
		"lxc/101":   {"container", "down", "node/pve1", "192.0.2.51"}, // stopped though it starts at boot
		"lxc/102":   {"container", "stopped", "node/pve1", ""},        // stopped, not at boot: quiet
		"qemu/103":  {"guest", "unknown", "node/pve2", ""},            // its node is offline
	} {
		g := o[id]
		var addr string
		if len(g.Addresses) > 0 {
			addr = g.Addresses[0]
		}
		if g.Kind != want.kind || g.State != want.state || g.Parent != want.parent || addr != want.addr {
			t.Errorf("%s: %+v, want %+v", id, g, want)
		}
	}
	if g := o["qemu/100"]; g.Identifiers["proxmox.vmid"] != "100" || g.Identifiers["mac"] != "bc:24:11:aa:bb:cc" ||
		g.Labels["cluster"] != "lab" || g.Labels["tags"] != "prod;web" || g.Labels["type"] != "qemu" {
		t.Errorf("qemu/100 identifiers and labels: %+v %+v", g.Identifiers, g.Labels)
	}
	if o["lxc/101"].Identifiers["mac"] != "bc:24:11:00:00:01" || o["node/pve1"].Identifiers["hostname"] != "pve1" {
		t.Errorf("identifiers: %+v %+v", o["lxc/101"].Identifiers, o["node/pve1"].Identifiers)
	}
	// A node Proxmox VE lost is not asked about its guests.
	for _, r := range f.requests {
		if strings.Contains(r, "/nodes/pve2/") {
			t.Errorf("asked an offline node: %s", r)
		}
	}
	if n := f.nonGET(); len(n) != 0 {
		t.Fatalf("requests that are not GET: %v", n)
	}
}

// A guest whose configuration could not be read is not reported as a state the data does not support:
// a stopped guest that starts at boot must not turn "stopped" for one failed request.
func TestGuestWhoseConfigFailsIsUnknown(t *testing.T) {
	f, c := newFake(t)
	f.broken = map[string]bool{"/api2/json/nodes/pve1/lxc/101/config": true}
	objs, err := c.discover()
	if err != nil {
		t.Fatal(err)
	}
	if got := byID(objs)["lxc/101"].State; got != "unknown" {
		t.Errorf("lxc/101 with its config failing is %q, want unknown", got)
	}
	if got := byID(objs)["qemu/100"].State; got != "up" {
		t.Errorf("a running guest is %q, want up", got)
	}
}

func TestTestChecksTheTokenCanOnlyRead(t *testing.T) {
	f, c := newFake(t)
	if v, err := c.check(); err != nil || v != "9.0.10" {
		t.Fatalf("%q %v", v, err)
	}
	f.mu.Lock()
	f.perms = map[string]map[string]int{"/": {"Sys.Audit": 1, "VM.PowerMgmt": 1}}
	f.mu.Unlock()
	if _, err := c.check(); err == nil || err.(*pluginkit.Error).Code != "token_not_read_only" {
		t.Fatalf("a token that can write: %v", err)
	}
	f.mu.Lock()
	f.refuse = true
	f.mu.Unlock()
	if _, err := c.check(); err == nil || err.(*pluginkit.Error).Code != "token_refused" {
		t.Fatalf("a refused token: %v", err)
	}
	if _, err := c.discover(); err == nil || err.(*pluginkit.Error).Code != "token_refused" {
		t.Fatalf("discover with a refused token: %v", err)
	}
}

func TestSettings(t *testing.T) {
	for _, bad := range []pluginkit.Settings{
		{"url": "http://192.0.2.10:8006", "token_id": "a@pve!b", "secret": "x"},
		{"url": "https://192.0.2.10:8006", "secret": "x"},
		{"url": "", "token_id": "a@pve!b", "secret": "x"},
	} {
		if _, err := newClient(bad); err == nil {
			t.Errorf("accepted %v", bad)
		}
	}
	c, err := newClient(pluginkit.Settings{"url": "https://192.0.2.10:8006/", "token_id": "a@pve!b", "secret": "x"})
	if err != nil || c.base != "https://192.0.2.10:8006/api2/json" || c.auth != "PVEAPIToken=a@pve!b=x" {
		t.Fatalf("%+v %v", c, err)
	}
}

// TestContract builds the module and runs it the way Epiak does, against the fake over TLS with its
// certificate pinned by fingerprint, as an administrator pins a cluster's.
func TestContract(t *testing.T) {
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("the Go toolchain is not available")
	}
	out := filepath.Join(t.TempDir(), "proxmox.wasm")
	cmd := exec.Command(goBin, "build", "-buildmode=c-shared", "-o", out, ".")
	cmd.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm", "CGO_ENABLED=0")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("cannot build the module: %v\n%s", err, b)
	}
	wasm, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	f := &fake{perms: map[string]map[string]int{"/": {"Sys.Audit": 1}}}
	srv := httptest.NewTLSServer(f)
	t.Cleanup(srv.Close)
	sum := sha256.Sum256(srv.Certificate().Raw)
	settings := map[string]any{"url": srv.URL, "token_id": "epiak@pve!monitor", "secret": "s3cret",
		"fingerprint": hex.EncodeToString(sum[:])}
	r := harness.Check(t, wasm, harness.Options{Settings: settings})
	if len(r.Objects) != 6 || !r.TestRan {
		t.Fatalf("%d objects, test ran: %v", len(r.Objects), r.TestRan)
	}
	if n := f.nonGET(); len(n) != 0 {
		t.Fatalf("requests that are not GET: %v", n)
	}
	// Another certificate is not the pinned one.
	settings["fingerprint"] = strings.Repeat("ab", 32)
	rep, err := harness.Run(t.Context(), wasm, harness.Options{Settings: settings})
	if err != nil || rep.OK() {
		t.Fatalf("a certificate that is not pinned was accepted: %v %v", rep, err)
	}
}
