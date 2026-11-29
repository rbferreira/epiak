// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package configio

import (
	"errors"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/coolify"
	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/proxmox"
	"github.com/rbferreira/epiak/internal/secrets"
	"github.com/rbferreira/epiak/internal/thresholds"
)

const clusterSecret = "00000000-1111-2222-3333-444444444444"

func withPackages(t *testing.T) *Service {
	t.Helper()
	s := newMonitoringService(t)
	sealer, err := secrets.LoadOrCreate(filepath.Join(t.TempDir(), "secret.key"))
	if err != nil {
		t.Fatal(err)
	}
	s.Proxmox = proxmox.NewStore(s.DB, clock.NewFake(time.Date(2026, 10, 26, 12, 0, 0, 0, time.UTC)), sealer)
	s.Coolify = coolify.NewStore(s.DB, clock.NewFake(time.Date(2026, 11, 13, 12, 0, 0, 0, time.UTC)), sealer)
	s.HostPackages = []string{"linux"}
	return s
}

// The configuration file carries a host's package when an administrator chose it, hosts' own
// threshold values, and Proxmox VE clusters without their token (spec 005, research R13).
func TestPackagesRoundTrip(t *testing.T) {
	s := withPackages(t)
	web, err := s.Inventory.CreateHost(ctx, inventory.Host{Name: "web1", Address: "192.0.2.10"}, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Inventory.SetPackage(ctx, "web1", nil, false, web.Version); err != nil { // "none", by an administrator
		t.Fatal(err)
	}
	if _, err := s.Inventory.CreateHost(ctx, inventory.Host{Name: "db1", Address: "192.0.2.11"}, true); err != nil {
		t.Fatal(err)
	}
	ts, _ := s.Thresholds.List(ctx)
	v := 97.0
	if _, err := s.Thresholds.SetOverride(ctx, thresholds.Override{ThresholdID: ts[0].ID, Host: "db1", Value: &v, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Proxmox.Create(ctx, proxmox.ClusterConfig{Name: "lab", URL: "https://192.0.2.20:8006",
		TokenID: "epiak@pve!monitor", TLSFingerprint: strings.Repeat("ab", 32), Enabled: true}, clusterSecret); err != nil {
		t.Fatal(err)
	}

	raw, err := s.Export(ctx)
	if err != nil {
		t.Fatal(err)
	}
	out := string(raw)
	for _, want := range []string{"package: none", "db1:", "value: 97", "proxmox_clusters:", "lab:",
		"token_id: epiak@pve!monitor", "secret: proxmox/lab/token"} {
		if !strings.Contains(out, want) {
			t.Errorf("export lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, clusterSecret) {
		t.Fatal("the export contains the token's secret")
	}
	if strings.Count(out, "package:") != 1 {
		t.Errorf("only an administrator's choice is written:\n%s", out)
	}
	if d, err := s.Preview(ctx, raw, true); err != nil || !empty(d) {
		t.Fatalf("round trip: %+v %v", d, err)
	}

	// Into a fresh installation: the token is asked for, then all of it lands.
	fresh := withPackages(t)
	d, err := fresh.Preview(ctx, raw, false)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(d.MissingSecrets, ",") != "proxmox/lab/token" {
		t.Fatalf("missing secrets: %v", d.MissingSecrets)
	}
	full := regexp.MustCompile(`secret:\n\s+secret: proxmox/lab/token`).ReplaceAll(raw, []byte("secret: "+clusterSecret))
	d, err = fresh.Preview(ctx, full, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fresh.Apply(ctx, full, false, d.Hash); err != nil {
		t.Fatal(err)
	}
	if h, _ := fresh.Inventory.GetHost(ctx, "web1"); h.PackageChosenBy != inventory.ChosenAdmin || h.Package != nil {
		t.Errorf("web1's package: %+v", h)
	}
	if h, _ := fresh.Inventory.GetHost(ctx, "db1"); h.PackageChosenBy != inventory.ChosenAuto {
		t.Errorf("db1's package is Epiak's to choose: %+v", h)
	}
	fts, _ := fresh.Thresholds.List(ctx)
	if o, ok, _ := fresh.Thresholds.Override(ctx, fts[0].ID, "db1"); !ok || o.Value == nil || *o.Value != 97 {
		t.Errorf("db1's own value: %+v %v", o, ok)
	}
	if c, err := fresh.Proxmox.Resolve(ctx, "lab"); err != nil || c.Secret != clusterSecret || c.TokenID != "epiak@pve!monitor" {
		t.Errorf("cluster: %+v %v", c.ClusterConfig, err)
	}
	again, _ := fresh.Export(ctx)
	if d, err := fresh.Preview(ctx, again, true); err != nil || !empty(d) {
		t.Errorf("a second round trip: %+v %v", d, err)
	}

	// A host left out of a threshold's hosts goes back to the threshold's values; a file without the
	// cluster, with removeMissing, removes it.
	f, err := parse(again)
	if err != nil {
		t.Fatal(err)
	}
	f.ProxmoxClusters = nil
	f.Thresholds["linux/Disk usage"].Hosts = nil
	trimmed, err := yaml.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	d, err = fresh.Preview(ctx, trimmed, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fresh.Apply(ctx, trimmed, true, d.Hash); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := fresh.Thresholds.Override(ctx, fts[0].ID, "db1"); ok {
		t.Errorf("db1 kept its own value: %+v", d)
	}
	if cs, _ := fresh.Proxmox.List(ctx); len(cs) != 0 {
		t.Errorf("the cluster stayed: %+v", d)
	}

	bad := strings.Replace(out, "package: none", "package: windows", 1)
	if _, err := s.Preview(ctx, []byte(bad), false); !errors.Is(err, ErrValidation) {
		t.Errorf("an unknown package: %v", err)
	}
}

// A file that moves a stored cluster to another host carries no token, so the import asks for it
// and changes nothing.
func TestClusterImportNewHostNeedsSecret(t *testing.T) {
	s := withPackages(t)
	if _, err := s.Proxmox.Create(ctx, proxmox.ClusterConfig{Name: "lab", URL: "https://192.0.2.20:8006",
		TokenID: "epiak@pve!monitor", Enabled: true}, clusterSecret); err != nil {
		t.Fatal(err)
	}
	moved := edit(t, s, func(f *File) { f.ProxmoxClusters["lab"].URL = "https://192.0.2.21:8006" })
	d, err := s.Preview(ctx, moved, false)
	if err != nil || strings.Join(d.MissingSecrets, ",") != "proxmox/lab/token" || len(d.Changed) != 0 {
		t.Fatalf("new host: %+v %v", d, err)
	}
}
