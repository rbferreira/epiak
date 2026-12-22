// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/rbferreira/epiak/pluginkit"
	"github.com/rbferreira/epiak/pluginkit/harness"
)

const key = "planted-key-0123456789abcdef"

// fake is a small UniFi OS console, site "default": a gateway, a switch under it, an access point
// wired to the switch, one meshed to that access point, one upgrading, one not adopted, and three
// clients. Addresses are RFC 5737 and MACs the documentation range. It records every request.
type fake struct {
	mu       sync.Mutex
	requests []string
	refuse   bool
	super    bool
	extra    []any // more entries of /stat/device
}

func (f *fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, r.Method+" "+r.URL.Path)
	data := func(v any) {
		_ = json.NewEncoder(w).Encode(map[string]any{"meta": map[string]any{"rc": "ok"}, "data": v})
	}
	if !strings.HasPrefix(r.URL.Path, "/proxy/network/api/s/default/") {
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(map[string]any{"meta": map[string]any{"rc": "error", "msg": "api.err.NoSiteContext"}, "data": []any{}})
		return
	}
	if f.refuse || r.Header.Get("X-API-KEY") != key {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	switch strings.TrimPrefix(r.URL.Path, "/proxy/network/api/s/default") {
	case "/self":
		role := "readonly"
		if f.super {
			role = "admin"
		}
		data([]any{map[string]any{"site_role": role, "is_super": f.super, "site_permissions": []string{}}})
	case "/stat/device":
		data(append([]any{
			map[string]any{"mac": "00:00:5E:00:53:01", "name": "gw", "type": "udm", "model": "UDRULT", "ip": "203.0.113.7",
				"lan_ip": "192.0.2.1", "version": "6.0.17", "state": 1, "adopted": true, "uptime": 1000, "num_sta": 9,
				"system-stats": map[string]any{"cpu": "98.4", "mem": "73.7"},
				"uplink":       map[string]any{"type": "wire", "uplink_mac": "00:00:5e:00:53:ff", "speed": 1000},
				"port_table": []any{
					map[string]any{"port_idx": 5, "name": "Port 5", "up": true, "speed": 1000, "rx_bytes": 10, "tx_bytes": 20,
						"rx_errors": 0, "tx_errors": 0, "rx_dropped": 107684, "is_uplink": true, "network_name": "wan"},
					map[string]any{"port_idx": 1, "name": `Port "1"`, "up": true, "speed": 100, "rx_bytes": 1, "tx_bytes": 2},
				},
				"wan1": map[string]any{"ip": "203.0.113.7", "up": true, "speed": 1000, "latency": 2, "availability": 100},
				"wan2": map[string]any{"ip": "198.51.100.52", "up": true, "speed": 100, "latency": 15, "availability": 99.5},
			},
			map[string]any{"mac": "00:00:5e:00:53:02", "name": "sw", "type": "usw", "model": "US8P150", "ip": "192.0.2.2",
				"version": "7.6.7", "state": 1, "adopted": true, "upgradable": true, "has_temperature": true, "general_temperature": 65,
				"system-stats": map[string]any{"cpu": "57.5", "mem": "47.7"},
				"uplink":       map[string]any{"type": "wire", "uplink_mac": "00:00:5e:00:53:01", "speed": 1000},
				"port_table": []any{
					map[string]any{"port_idx": 1, "name": "Port 1", "up": true, "speed": 1000, "port_poe": true, "poe_power": "5.30",
						"link_down_count": 2, "rx_bytes": 508442963094, "tx_bytes": 1, "rx_errors": 3, "tx_errors": 0, "rx_dropped": 0},
					map[string]any{"port_idx": 4, "name": "Port 4", "up": false, "speed": 10, "port_poe": true, "poe_power": "0.00"},
				},
			},
			map[string]any{"mac": "00:00:5e:00:53:03", "name": "ap-wired", "type": "uap", "model": "U7LR", "ip": "192.0.2.3",
				"version": "6.8.5", "state": 1, "adopted": true, "num_sta": 14,
				"uplink": map[string]any{"type": "wire", "uplink_mac": "00:00:5e:00:53:02", "speed": 1000},
				"radio_table_stats": []any{
					map[string]any{"radio": "na", "channel": 40, "num_sta": 8, "cu_total": 14},
					map[string]any{"radio": "ng", "channel": 6, "num_sta": 6, "cu_total": 26},
				},
			},
			map[string]any{"mac": "00:00:5e:00:53:04", "name": "", "type": "uap", "model": "U7 Lite", "ip": "192.0.2.4",
				"state": 1, "adopted": true, "uplink": map[string]any{"type": "wireless", "uplink_mac": "00:00:5e:00:53:03"}},
			map[string]any{"mac": "00:00:5e:00:53:05", "name": "ap-upgrading", "type": "uap", "ip": "192.0.2.5", "state": 4, "adopted": true},
			map[string]any{"mac": "00:00:5e:00:53:06", "name": "new", "type": "uap", "state": 2, "adopted": false},
			map[string]any{"mac": "00:00:5e:00:53:07", "name": "lost", "type": "usw", "ip": "192.0.2.7", "state": 0, "adopted": true},
			"not an object",
		}, f.extra...))
	case "/stat/sta":
		data([]any{
			map[string]any{"mac": "00:00:5e:00:53:a1", "hostname": "laptop", "ip": "192.0.2.101", "is_wired": false, "ap_mac": "00:00:5e:00:53:03", "vlan": 20},
			map[string]any{"mac": "00:00:5e:00:53:a2", "name": "tv", "ip": "192.0.2.102", "is_wired": true, "sw_mac": "00:00:5e:00:53:02", "sw_port": 1},
			map[string]any{"mac": "00:00:5e:00:53:a3", "is_wired": false, "ap_mac": "00:00:5e:00:53:99"},
		})
	default:
		http.NotFound(w, r)
	}
}

func (f *fake) seen(prefix string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, r := range f.requests {
		if strings.HasPrefix(r, prefix) || (prefix == "!GET" && !strings.HasPrefix(r, "GET ")) {
			out = append(out, r)
		}
	}
	return out
}

func newFake(t *testing.T, extra pluginkit.Settings) (*fake, *client, *httptest.Server) {
	t.Helper()
	f := &fake{}
	srv := httptest.NewServer(f) // plain HTTP: the kit's native client has no test roots; TLS is TestContract's
	t.Cleanup(srv.Close)
	return f, plainClient(t, srv, extra), srv
}

// plainClient is newClient's client for an https URL, pointed at srv over HTTP.
func plainClient(t *testing.T, srv *httptest.Server, extra pluginkit.Settings) *client {
	t.Helper()
	s := pluginkit.Settings{"url": strings.Replace(srv.URL, "http://", "https://", 1), "api_key": key}
	for k, v := range extra {
		s[k] = v
	}
	c, err := newClient(s)
	if err != nil {
		t.Fatal(err)
	}
	c.base = strings.Replace(c.base, "https://", "http://", 1)
	return c
}

func byID(objs []pluginkit.Object) map[string]pluginkit.Object {
	m := map[string]pluginkit.Object{}
	for _, o := range objs {
		m[o.ID] = o
	}
	return m
}

func TestDiscoverDevices(t *testing.T) {
	f, c, _ := newFake(t, nil)
	objs, err := c.discover()
	if err != nil {
		t.Fatal(err)
	}
	if len(objs) != 6 { // the device that is not adopted and the entry that is no object are skipped
		t.Fatalf("%d objects: %+v", len(objs), objs)
	}
	o := byID(objs)
	for id, want := range map[string]struct{ name, state, parent, addr string }{
		"gateway/00:00:5e:00:53:01": {"gw", "up", "", "192.0.2.1"}, // its LAN address; its uplink is no device
		"switch/00:00:5e:00:53:02":  {"sw", "up", "gateway/00:00:5e:00:53:01", "192.0.2.2"},
		"ap/00:00:5e:00:53:03":      {"ap-wired", "up", "switch/00:00:5e:00:53:02", "192.0.2.3"},
		"ap/00:00:5e:00:53:04":      {"U7 Lite 005304", "up", "ap/00:00:5e:00:53:03", "192.0.2.4"},
		"ap/00:00:5e:00:53:05":      {"ap-upgrading", "unknown", "", "192.0.2.5"},
		"switch/00:00:5e:00:53:07":  {"lost", "down", "", "192.0.2.7"},
	} {
		g, ok := o[id]
		addr := ""
		if len(g.Addresses) > 0 {
			addr = g.Addresses[0]
		}
		if !ok || g.Kind != "device" || g.Name != want.name || g.State != want.state || g.Parent != want.parent || addr != want.addr {
			t.Errorf("%s: %+v, want %+v", id, g, want)
		}
	}
	gw := o["gateway/00:00:5e:00:53:01"]
	if gw.Identifiers["mac"] != "00:00:5e:00:53:01" || gw.Labels["type"] != "gateway" || gw.Labels["model"] != "UDRULT" || gw.Labels["firmware"] != "6.0.17" {
		t.Errorf("gateway identifiers and labels: %+v %+v", gw.Identifiers, gw.Labels)
	}
	if n := f.seen("GET /proxy/network/api/s/default/stat/sta"); len(n) != 0 {
		t.Errorf("clients read while the setting is off: %v", n)
	}
	if n := f.seen("!GET"); len(n) != 0 {
		t.Fatalf("requests that are not GET: %v", n)
	}
	if all, _ := json.Marshal(objs); strings.Contains(string(all), key) {
		t.Fatalf("the key reached the objects")
	}
}

// A device whose fields come in another type stays a device (without metrics): decoding must not
// decide whether a host exists. One whose MAC cannot be read is an error of the read.
func TestDeviceThatDoesNotDecodeStays(t *testing.T) {
	f, c, _ := newFake(t, nil)
	f.mu.Lock()
	f.extra = []any{map[string]any{"mac": "00:00:5e:00:53:08", "name": "odd", "type": "usw", "ip": "192.0.2.8", "state": "1", "adopted": 1,
		"port_table": []any{map[string]any{"port_idx": 1, "up": 1}}}}
	f.mu.Unlock()
	objs, err := c.discover()
	if err != nil {
		t.Fatal(err)
	}
	o, ok := byID(objs)["switch/00:00:5e:00:53:08"]
	if !ok || o.Name != "odd" || o.State != "up" || o.Metrics != "" || len(o.Addresses) != 1 {
		t.Fatalf("the device that does not decode: %+v (found %v)", o, ok)
	}
	if len(objs) != 7 {
		t.Fatalf("%d objects, want the six and this one", len(objs))
	}

	f.mu.Lock()
	f.extra = []any{map[string]any{"mac": []any{"00:00:5e:00:53:09"}, "adopted": true}}
	f.mu.Unlock()
	if _, err := c.discover(); err == nil || err.(*pluginkit.Error).Code != "bad_json" {
		t.Fatalf("a device whose mac is not text: %v", err)
	}
}

func TestMetrics(t *testing.T) {
	_, c, _ := newFake(t, nil)
	objs, err := c.discover()
	if err != nil {
		t.Fatal(err)
	}
	o := byID(objs)
	for id, lines := range map[string][]string{
		"gateway/00:00:5e:00:53:01": {
			"unifi_device_up 1", "unifi_device_cpu_percent 98.4", "unifi_device_memory_percent 73.7", "unifi_device_clients 9",
			`unifi_port_receive_dropped_total{port="5",name="Port 5"} 107684`, `unifi_port_uplink{port="5",name="Port 5"} 1`,
			`unifi_port_up{port="1",name="Port \"1\""} 1`,
			`unifi_wan_latency_ms{wan="wan2"} 15`, `unifi_wan_availability_percent{wan="wan2"} 99.5`, `unifi_wan_speed_mbps{wan="wan1"} 1000`,
			"# TYPE unifi_port_receive_bytes_total counter", "# TYPE unifi_device_up gauge",
		},
		"switch/00:00:5e:00:53:02": {
			"unifi_device_temperature_celsius 65", "unifi_device_upgradable 1", "unifi_uplink_speed_mbps 1000", "unifi_uplink_wireless 0",
			`unifi_port_poe_watts{port="1",name="Port 1"} 5.3`, `unifi_port_link_down_total{port="1",name="Port 1"} 2`,
			`unifi_port_receive_bytes_total{port="1",name="Port 1"} 5.08442963094e+11`, `unifi_port_receive_errors_total{port="1",name="Port 1"} 3`,
			`unifi_port_up{port="4",name="Port 4"} 0`, `unifi_port_speed_mbps{port="4",name="Port 4"} 0`,
		},
		"ap/00:00:5e:00:53:03": {
			`unifi_radio_clients{radio="na"} 8`, `unifi_radio_channel{radio="ng"} 6`, `unifi_radio_utilization_percent{radio="ng"} 26`,
		},
		"ap/00:00:5e:00:53:04":     {"unifi_uplink_wireless 1"},
		"switch/00:00:5e:00:53:07": {"unifi_device_up 0"},
	} {
		m := o[id].Metrics
		for _, l := range lines {
			if !strings.Contains(m, l+"\n") {
				t.Errorf("%s: no line %q in\n%s", id, l, m)
			}
		}
		if strings.Contains(m, "host=") {
			t.Errorf("%s: a host label: %s", id, m)
		}
	}
	// Each family is whole: its TYPE line comes once, before all its samples.
	m := o["switch/00:00:5e:00:53:02"].Metrics
	if strings.Count(m, "# TYPE unifi_port_up ") != 1 {
		t.Errorf("TYPE of unifi_port_up not once:\n%s", m)
	}
	if strings.Contains(o["ap/00:00:5e:00:53:03"].Metrics, "temperature") {
		t.Error("a temperature where the device has no sensor")
	}
}

func TestClients(t *testing.T) {
	f, c, _ := newFake(t, pluginkit.Settings{"clients": true})
	objs, err := c.discover()
	if err != nil {
		t.Fatal(err)
	}
	if len(objs) != 9 {
		t.Fatalf("%d objects", len(objs))
	}
	o := byID(objs)
	if g := o["client/00:00:5e:00:53:a1"]; g.Name != "laptop" || g.Parent != "ap/00:00:5e:00:53:03" || g.VLAN != 20 || g.Addresses[0] != "192.0.2.101" || g.State != "up" {
		t.Errorf("wireless client: %+v", g)
	}
	if g := o["client/00:00:5e:00:53:a2"]; g.Name != "tv" || g.Parent != "switch/00:00:5e:00:53:02" || g.Switch != "sw" || g.Port != "1" {
		t.Errorf("wired client: %+v", g)
	}
	if g := o["client/00:00:5e:00:53:a3"]; g.Name != "00:00:5e:00:53:a3" || g.Parent != "" {
		t.Errorf("client of an unknown access point: %+v", g)
	}
	if n := f.seen("!GET"); len(n) != 0 {
		t.Fatalf("requests that are not GET: %v", n)
	}
}

func TestFailures(t *testing.T) {
	f, c, srv := newFake(t, nil)
	f.mu.Lock()
	f.refuse = true
	f.mu.Unlock()
	if _, err := c.discover(); err == nil || err.(*pluginkit.Error).Code != "key_refused" {
		t.Errorf("refused key: %v", err)
	}
	other := plainClient(t, srv, pluginkit.Settings{"site": "branch"})
	if _, err := other.self(); err == nil || err.(*pluginkit.Error).Code != "no_site" {
		t.Errorf("unknown site: %v", err)
	}
	for _, bad := range []pluginkit.Settings{
		{"url": "http://192.0.2.1", "api_key": "k"}, {"url": "https://192.0.2.1"}, {"url": "https://192.0.2.1", "api_key": "k", "site": "../x"},
	} {
		if _, err := newClient(bad); err == nil {
			t.Errorf("accepted %v", bad)
		}
	}
}

func TestAdminRole(t *testing.T) {
	f, c, _ := newFake(t, nil)
	a, err := c.self()
	if err != nil || a.canWrite() {
		t.Fatalf("read-only administrator: %+v %v", a, err)
	}
	f.mu.Lock()
	f.super = true
	f.mu.Unlock()
	if a, _ := c.self(); !a.canWrite() {
		t.Fatalf("super administrator not seen as able to write: %+v", a)
	}
}

// TestContract builds the module and runs it the way Epiak does.
func TestContract(t *testing.T) {
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("the Go toolchain is not available")
	}
	out := filepath.Join(t.TempDir(), "unifi.wasm")
	cmd := exec.Command(goBin, "build", "-buildmode=c-shared", "-o", out, ".")
	cmd.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm", "CGO_ENABLED=0")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("cannot build the module: %v\n%s", err, b)
	}
	wasm, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	f := &fake{}
	srv := httptest.NewTLSServer(f)
	t.Cleanup(srv.Close)
	sum := sha256.Sum256(srv.Certificate().Raw) // the console's self-signed certificate, pinned
	r := harness.Check(t, wasm, harness.Options{Settings: map[string]any{"url": srv.URL, "api_key": key, "fingerprint": hex.EncodeToString(sum[:])}})
	if len(r.Objects) != 6 || !r.TestRan {
		t.Fatalf("%d objects, test ran: %v", len(r.Objects), r.TestRan)
	}
	if n := f.seen("!GET"); len(n) != 0 {
		t.Fatalf("requests that are not GET: %v", n)
	}
	if strings.Contains(fmt.Sprint(r), key) {
		t.Fatalf("the key reached the report")
	}
}
