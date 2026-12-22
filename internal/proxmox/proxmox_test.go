// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package proxmox

import (
	"bufio"
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/secrets"
)

const (
	testTokenID = "epiak@pve!monitor"
	testSecret  = "00000000-1111-2222-3333-444444444444"
)

// fakeCluster answers as the lab cluster did on 2026-10-26 (testdata/lab, recorded with a
// PVEAuditor token). perms replaces the token's permissions when set.
type fakeCluster struct {
	*httptest.Server
	perms    string
	down     atomic.Bool
	requests atomic.Int64
}

var routes = []struct {
	re   *regexp.Regexp
	file func(m []string) string
}{
	{regexp.MustCompile(`^/version$`), func([]string) string { return "version" }},
	{regexp.MustCompile(`^/cluster/status$`), func([]string) string { return "cluster_status" }},
	{regexp.MustCompile(`^/cluster/resources$`), func([]string) string { return "cluster_resources" }},
	{regexp.MustCompile(`^/access/permissions$`), func([]string) string { return "access_permissions" }},
	{regexp.MustCompile(`^/cluster/backup-info/not-backed-up$`), func([]string) string { return "not_backed_up" }},
	{regexp.MustCompile(`^/nodes/[^/]+/(lxc|qemu)/(\d+)/config$`), func(m []string) string { return "config_" + m[1] + "_" + m[2] }},
	{regexp.MustCompile(`^/nodes/[^/]+/lxc/(\d+)/interfaces$`), func(m []string) string { return "interfaces_lxc_" + m[1] }},
	{regexp.MustCompile(`^/nodes/[^/]+/qemu/(\d+)/agent/network-get-interfaces$`), func(m []string) string { return "interfaces_qemu_" + m[1] }},
	{regexp.MustCompile(`^/nodes/([^/]+)/storage/([^/]+)/content$`), func(m []string) string { return "backups_" + m[1] + "_" + m[2] }},
}

func newFakeCluster(t *testing.T) *fakeCluster {
	t.Helper()
	f := &fakeCluster{}
	f.Server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.requests.Add(1)
		if f.down.Load() {
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		if r.Header.Get("Authorization") != "PVEAPIToken="+testTokenID+"="+testSecret {
			http.Error(w, `{"data":null}`, http.StatusUnauthorized)
			return
		}
		path := strings.TrimPrefix(r.URL.Path, "/api2/json")
		if path == "/access/permissions" && f.perms != "" {
			_, _ = w.Write([]byte(f.perms))
			return
		}
		for _, rt := range routes {
			if m := rt.re.FindStringSubmatch(path); m != nil {
				b, err := os.ReadFile(filepath.Join("testdata", "lab", rt.file(m)+".json"))
				switch {
				case err == nil:
					_, _ = w.Write(b)
				case strings.HasPrefix(path, "/nodes/") && strings.HasSuffix(path, "/content"):
					_, _ = w.Write([]byte(`{"data":[]}`)) // a storage with no backup files
				default:
					// A stopped guest's interfaces, or a guest agent that does not run.
					http.Error(w, `{"data":null}`, http.StatusInternalServerError)
				}
				return
			}
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeCluster) fingerprint() string { return Fingerprint(f.Certificate().Raw) }

func (f *fakeCluster) conn() Conn {
	return Conn{URL: f.URL, TokenID: testTokenID, Secret: testSecret, Fingerprint: f.fingerprint()}
}

func TestClientSendsTheTokenAndChecksIt(t *testing.T) {
	f := newFakeCluster(t)
	c, err := NewClient(f.conn())
	if err != nil {
		t.Fatal(err)
	}
	v, err := c.Check(context.Background())
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	if v.Version != "9.2.21" || v.Release != "9.2" {
		t.Fatalf("version %+v", v)
	}

	bad := f.conn()
	bad.Secret = "wrong"
	c, _ = NewClient(bad)
	if _, err := c.Check(context.Background()); !errors.Is(err, ErrTokenRefused) {
		t.Fatalf("a refused token: %v, want ErrTokenRefused", err)
	}
}

func TestClientRefusesATokenThatCanWrite(t *testing.T) {
	f := newFakeCluster(t)
	f.perms = `{"data":{"/":{"Sys.Audit":1,"VM.Audit":1},"/vms":{"VM.Audit":1,"VM.PowerMgmt":1}}}`
	c, _ := NewClient(f.conn())
	if _, err := c.Check(context.Background()); !errors.Is(err, ErrNotReadOnly) {
		t.Fatalf("got %v, want ErrNotReadOnly", err)
	}
	// A privilege listed as not granted does not count.
	f.perms = `{"data":{"/":{"Sys.Audit":1,"VM.PowerMgmt":0}}}`
	if _, err := c.Check(context.Background()); err != nil {
		t.Fatalf("got %v, want nil", err)
	}
}

func TestClientPinsTheCertificate(t *testing.T) {
	f := newFakeCluster(t)
	for name, fp := range map[string]string{"none": "", "another": strings.Repeat("AB:", 31) + "AB"} {
		conn := f.conn()
		conn.Fingerprint = fp
		c, err := NewClient(conn)
		if err != nil {
			t.Fatal(err)
		}
		_, err = c.Check(context.Background())
		var tlsErr *TLSUnknownError
		if !errors.As(err, &tlsErr) {
			t.Fatalf("%s: got %v, want a TLSUnknownError", name, err)
		}
		if tlsErr.Fingerprint != f.fingerprint() {
			t.Fatalf("%s: fingerprint %q, want the server's %q", name, tlsErr.Fingerprint, f.fingerprint())
		}
	}
	// Proxmox shows it upper-case with colons; lower-case without them pins as well.
	conn := f.conn()
	conn.Fingerprint = strings.ToLower(strings.ReplaceAll(conn.Fingerprint, ":", ""))
	c, _ := NewClient(conn)
	if _, err := c.Check(context.Background()); err != nil {
		t.Fatalf("lower-case fingerprint: %v", err)
	}
}

// #257: a certificate an authority vouches for, for the URL's host, needs no pin: the renewal of
// a public certificate (Let's Encrypt, every ~60 days) must not stop the reader.
func TestClientAcceptsACertificateAnAuthorityVouchesFor(t *testing.T) {
	f := newFakeCluster(t)
	pool := x509.NewCertPool()
	pool.AddCert(f.Certificate())
	publicRoots = pool
	t.Cleanup(func() { publicRoots = nil })
	for name, fp := range map[string]string{"none": "", "an old pin": strings.Repeat("AB:", 31) + "AB"} {
		conn := f.conn()
		conn.Fingerprint = fp
		c, err := NewClient(conn)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.Check(context.Background()); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestClientUnreachable(t *testing.T) {
	c, _ := NewClient(Conn{URL: "https://127.0.0.1:1", TokenID: testTokenID, Secret: testSecret, Fingerprint: strings.Repeat("00", 32)})
	if _, err := c.Check(context.Background()); !errors.Is(err, ErrUnreachable) {
		t.Fatalf("got %v, want ErrUnreachable", err)
	}
}

func readLab(t *testing.T) *Snapshot {
	t.Helper()
	f := newFakeCluster(t)
	c, _ := NewClient(f.conn())
	at := time.Date(2026, 10, 26, 3, 30, 0, 0, time.UTC)
	s, err := c.readFast(context.Background(), at)
	if err != nil {
		t.Fatal(err)
	}
	s.Slow = c.readSlow(context.Background(), s, at, nil)
	return s
}

func TestReadTheLabCluster(t *testing.T) {
	s := readLab(t)
	if s.Cluster.Name != "homelab" || s.Cluster.Nodes != 3 || !s.Cluster.Quorate {
		t.Fatalf("cluster %+v", s.Cluster)
	}
	if len(s.Nodes) != 3 || len(s.Guests) != 24 || len(s.Storages) != 7 {
		t.Fatalf("%d nodes, %d guests, %d storages; want 3, 24, 7", len(s.Nodes), len(s.Guests), len(s.Storages))
	}
	sl := s.Slow
	for id, want := range map[string]bool{"lxc/129": true, "qemu/104": true, "lxc/100": false, "qemu/103": false} {
		if got, ok := sl.OnBoot[id]; !ok || got != want {
			t.Errorf("onboot %s = %v (read %v), want %v", id, got, ok, want)
		}
	}
	for id, want := range map[string]string{
		"lxc/129":  "10.100.0.99",  // the container's interfaces
		"qemu/104": "10.100.0.212", // the guest agent's, not its Docker bridge's 10.0.1.1
		"lxc/110":  "10.100.1.17",  // stopped: its configured address
	} {
		if got := sl.Addresses[id]; got != want {
			t.Errorf("address %s = %q, want %q", id, got, want)
		}
	}
	if _, ok := sl.Addresses["lxc/100"]; ok {
		t.Errorf("a stopped container on DHCP has no address to ping")
	}
	if got, want := sl.LastBackup[129], time.Unix(1761350400, 0); !got.Equal(want) {
		t.Errorf("last backup of 129 = %v, want the newest, %v", got, want)
	}
	if len(sl.NotBackedUp) != 24 {
		t.Errorf("%d guests without a backup job, want 24", len(sl.NotBackedUp))
	}
}

// A request that fails keeps what the last slow read learned: a cluster that does not answer, or a
// deadline that runs out, must not wipe the start-at-boot settings, the addresses and the backups.
func TestSlowReadKeepsTheOldValueOfARequestThatFailed(t *testing.T) {
	f := newFakeCluster(t)
	c, _ := NewClient(f.conn())
	at := time.Date(2026, 10, 26, 3, 30, 0, 0, time.UTC)
	s, err := c.readFast(context.Background(), at)
	if err != nil {
		t.Fatal(err)
	}
	first := c.readSlow(context.Background(), s, at, nil)
	f.down.Store(true)
	again := c.readSlow(context.Background(), s, at.Add(SlowEvery), first)
	if len(again.OnBoot) != len(first.OnBoot) || !again.OnBoot["lxc/129"] || again.Addresses["lxc/129"] != "10.100.0.99" {
		t.Errorf("on boot %v, addresses %v: the failed requests wiped them", again.OnBoot, again.Addresses)
	}
	if got, want := again.LastBackup[129], first.LastBackup[129]; want.IsZero() || !got.Equal(want) {
		t.Errorf("last backup of 129 = %v, want the old %v", got, want)
	}
	if len(again.NotBackedUp) != len(first.NotBackedUp) || len(again.Errors) == 0 {
		t.Errorf("%d not backed up (was %d), %d errors noted", len(again.NotBackedUp), len(first.NotBackedUp), len(again.Errors))
	}
}

// The guests of a node that is not online are not asked about: each request would wait for the
// timeout and use up the deadline of the guests after them.
func TestSlowReadSkipsTheGuestsOfANodeThatIsNotOnline(t *testing.T) {
	f := newFakeCluster(t)
	c, _ := NewClient(f.conn())
	at := time.Date(2026, 10, 26, 3, 30, 0, 0, time.UTC)
	s, err := c.readFast(context.Background(), at)
	if err != nil {
		t.Fatal(err)
	}
	all := c.readSlow(context.Background(), s, at, nil)
	off := s.Nodes[0].Node
	s.Nodes[0].Status = "offline"
	skipped := 0
	for _, g := range s.Guests {
		if g.Node == off {
			skipped++
		}
	}
	if skipped == 0 {
		t.Fatal("the fixture has no guest on its first node")
	}
	before := f.requests.Load()
	some := c.readSlow(context.Background(), s, at, nil)
	if len(some.OnBoot) != len(all.OnBoot)-skipped {
		t.Errorf("%d guests read, want %d: the offline node's %d guests are not asked about", len(some.OnBoot), len(all.OnBoot)-skipped, skipped)
	}
	for _, g := range s.Guests {
		if _, ok := some.OnBoot[g.ID]; ok == (g.Node == off) {
			t.Errorf("%s on %s: read %v", g.ID, g.Node, ok)
		}
	}
	if f.requests.Load()-before >= 2*int64(len(all.OnBoot)) {
		t.Errorf("%d requests for a read with a node away", f.requests.Load()-before)
	}
}

// exporterSeries reads testdata/lab/exporter.prom: what prometheus-pve-exporter 3.8.3 answered
// for the same cluster a few seconds after the API answers were recorded.
func exporterSeries(t *testing.T) map[string]float64 {
	t.Helper()
	fh, err := os.Open(filepath.Join("testdata", "lab", "exporter.prom"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = fh.Close() }()
	out := map[string]float64{}
	sc := bufio.NewScanner(fh)
	for sc.Scan() {
		line := sc.Text()
		if line == "" || line[0] == '#' {
			continue
		}
		i := strings.LastIndexByte(line, ' ')
		v, err := strconv.ParseFloat(line[i+1:], 64)
		if err != nil {
			t.Fatalf("%q: %v", line, err)
		}
		out[line[:i]] = v
	}
	return out
}

// exporterKey writes a series the way the exporter's exposition does, without Epiak's labels.
func exporterKey(smp Sample) string {
	var b strings.Builder
	b.WriteString(smp.Get("__name__"))
	var parts []string
	for i := 0; i+1 < len(smp.Labels); i += 2 {
		if n := smp.Labels[i]; n != "__name__" && n != "host" && n != "cluster" {
			parts = append(parts, n+`="`+smp.Labels[i+1]+`"`)
		}
	}
	if len(parts) > 0 {
		b.WriteString("{" + strings.Join(parts, ",") + "}")
	}
	return b.String()
}

func TestSeriesAreTheExportersSeries(t *testing.T) {
	s := readLab(t)
	exp := exporterSeries(t)
	hosts := map[string]string{"node/pve2": "pve2", "lxc/129": "vpn", "qemu/104": "coolify"}
	samples := s.Series("lab", func(id string) string { return hosts[id] })
	// Values that do not move between two reads seconds apart must be equal; usage may differ.
	steady := regexp.MustCompile(`^pve_(.*_info|.*_size_bytes|cpu_usage_limit|storage_shared|onboot_status|not_backed_up_total)$`)
	seen := map[string]bool{}
	for _, smp := range samples {
		name := smp.Get("__name__")
		if smp.Get("cluster") != "lab" {
			t.Fatalf("%v: no cluster label", smp.Labels)
		}
		if name == "pve_guest_last_backup_timestamp_seconds" {
			continue // Epiak's own
		}
		key := exporterKey(smp)
		v, ok := exp[key]
		if !ok && name == "pve_onboot_status" && smp.Get("node") != "pve2" {
			continue // the exporter reads it only on the node it was pointed at; Epiak, on every node
		}
		if !ok {
			t.Errorf("%s: the exporter has no such series", key)
			continue
		}
		seen[key] = true
		if steady.MatchString(name) && v != smp.Value {
			t.Errorf("%s = %v, the exporter's %v", key, smp.Value, v)
		}
	}
	// Every exporter series a package or a dashboard reads is written.
	wanted := regexp.MustCompile(`^pve_(up|cpu_usage_ratio|cpu_usage_limit|memory_(usage|size)_bytes|disk_(usage|size)_bytes|network_(receive|transmit)_bytes|disk_(read|write)_bytes|uptime_seconds|guest_info|node_info|storage_info|cluster_info|version_info|not_backed_up_(total|info)|onboot_status|storage_shared)\b`)
	for key := range exp {
		if wanted.MatchString(key) && !strings.Contains(key, `id="/pool/`) && !seen[key] {
			t.Errorf("%s: not written", key)
		}
	}
	// Host labels follow hostOf, storages take their node's.
	for _, smp := range samples {
		id := smp.Get("id")
		want := hosts[id]
		if strings.HasPrefix(id, "storage/pve2/") {
			want = "pve2"
		}
		if got := smp.Get("host"); got != want {
			t.Errorf("%v: host %q, want %q", smp.Labels, got, want)
		}
	}
	// About 15 series a guest (R9).
	perGuest := 0
	for _, smp := range samples {
		if smp.Get("id") == "lxc/129" {
			perGuest++
		}
	}
	if perGuest < 13 || perGuest > 16 {
		t.Errorf("%d series for one guest, want about 15", perGuest)
	}
}

// TestClusterURLCarriesNoCredentials: a URL with a password would be shown to every viewer.
func TestClusterURLCarriesNoCredentials(t *testing.T) {
	c := ClusterConfig{Name: "pve", URL: "https://bot:s3cret@pve.example.com:8006", TokenID: testTokenID}
	var fe *FieldError
	if err := Validate(&c, testSecret, false); !errors.As(err, &fe) || fe.Code != "invalid_cluster_url" {
		t.Errorf("cluster URL with credentials: %v", err)
	}
}

// TestNewClusterAddressNeedsTheSecret: the stored token secret goes only to the host it was given
// for, so a change of host without a new secret is refused; the same host keeps it.
func TestNewClusterAddressNeedsTheSecret(t *testing.T) {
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
	s := NewStore(d, clock.Real(), sealer)
	c, err := s.Create(ctx, ClusterConfig{Name: "pve", URL: "https://pve.example.com:8006", TokenID: testTokenID, Enabled: true}, testSecret)
	if err != nil {
		t.Fatal(err)
	}
	c.URL = "https://attacker.example:8006"
	var fe *FieldError
	if _, err := s.Update(ctx, c, ""); !errors.As(err, &fe) || fe.Field != "secret" || fe.Code != "new_address_needs_key" {
		t.Fatalf("new host without a secret: %v", err)
	}
	c.URL = "https://pve.example.com:8006"
	if c, err = s.Update(ctx, c, ""); err != nil || !c.HasSecret {
		t.Fatalf("same host, secret kept: %+v %v", c, err)
	}
}

// What reaches the incident is a plain sentence, not the Go error chain with the address and the
// socket in it (#535).
func TestFailureReasonIsPlain(t *testing.T) {
	for name, err := range map[string]error{
		"refused": fmt.Errorf("%w: %w", ErrUnreachable, errors.New(`Get "https://192.0.2.10:8006/api2/json/version": dial tcp 192.0.2.10:8006: connect: connection refused`)),
		"status":  &HTTPError{Path: "/version", Status: 502},
	} {
		got := failureReason(err)
		if strings.Contains(got, "Get ") || strings.Contains(got, "dial tcp") || strings.Contains(got, "192.0.2.10") || strings.Contains(got, "proxmox:") {
			t.Errorf("%s: %q", name, got)
		}
	}
	if got := failureReason(&HTTPError{Path: "/version", Status: 502}); !strings.HasSuffix(got, "|502") {
		t.Errorf("the status is the parameter: %q", got)
	}
}
