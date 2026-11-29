// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package configio

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/secrets"
	"github.com/rbferreira/epiak/internal/settings"
	"github.com/rbferreira/epiak/internal/targets"
)

var ctx = context.Background()

func newService(t *testing.T) *Service {
	t.Helper()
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
	clk := clock.NewFake(time.Date(2026, 10, 14, 12, 0, 0, 0, time.UTC))
	s := &Service{DB: d, Targets: targets.New(d, clk, sealer), Settings: settings.New(d, clk, sealer, filepath.Join(dir, "backups"))}
	if _, err := s.Targets.Create(ctx, targets.Target{Name: "node-a", URL: "http://192.0.2.10:9100/metrics", Enabled: true,
		Filter: targets.Filter{Mode: "drop", Patterns: []string{"node_systemd_*"}}}, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Targets.Create(ctx, targets.Target{Name: "web", URL: "https://web.example.com/metrics", Enabled: true,
		Auth: targets.Auth{Kind: "bearer"}}, "exporter-token-value"); err != nil {
		t.Fatal(err)
	}
	return s
}

// edit exports, lets fn change the parsed file, and returns it as YAML again.
func edit(t *testing.T, s *Service, fn func(*File)) []byte {
	t.Helper()
	raw, err := s.Export(ctx)
	if err != nil {
		t.Fatal(err)
	}
	f, err := parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	fn(f)
	out, err := yaml.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func empty(d Diff) bool { return len(d.Added)+len(d.Changed)+len(d.Removed)+len(d.MissingSecrets) == 0 }

func TestExportHasNoSecretsOrUsers(t *testing.T) {
	s := newService(t)
	raw, err := s.Export(ctx)
	if err != nil {
		t.Fatal(err)
	}
	out := string(raw)
	for _, want := range []string{"apiVersion: epiak/v1", "kind: Configuration", "node-a:", "web:", "node_systemd_*",
		"secret: targets/web/auth", "raw_retention_days: 15"} {
		if !strings.Contains(out, want) {
			t.Errorf("export lacks %q:\n%s", want, out)
		}
	}
	for _, never := range []string{"exporter-token-value", "admin", "password", "backup_dir", "epiak:"} {
		if strings.Contains(out, never) {
			t.Errorf("export contains %q:\n%s", never, out)
		}
	}
}

func TestRoundTripShowsNoDifference(t *testing.T) {
	s := newService(t)
	raw, _ := s.Export(ctx)
	d, err := s.Preview(ctx, raw, true)
	if err != nil || !empty(d) {
		t.Fatalf("round trip: %+v %v", d, err)
	}
}

func TestEditsAreShownThenApplied(t *testing.T) {
	s := newService(t)
	edited := edit(t, s, func(f *File) {
		f.Targets["node-a"].IntervalS = 15
		thirty := int64(30)
		f.Settings.RawRetentionDays = &thirty
		f.Targets["new-one"] = &Target{URL: "http://192.0.2.20:9100/metrics"}
	})
	d, err := s.Preview(ctx, edited, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Added) != 1 || d.Added[0].Name != "new-one" || len(d.Removed) != 0 {
		t.Errorf("added/removed: %+v", d)
	}
	changed := map[string][]string{}
	for _, c := range d.Changed {
		changed[c.Name] = c.Fields
	}
	if f := changed["node-a"]; len(f) != 1 || f[0] != "interval_s" {
		t.Errorf("node-a change: %v", changed)
	}
	if f := changed["settings"]; len(f) != 1 || f[0] != "raw_retention_days" {
		t.Errorf("settings change: %v", changed)
	}
	if _, err := s.Apply(ctx, edited, false, "not-the-hash"); !errors.Is(err, ErrStaleDiff) {
		t.Errorf("stale hash: %v", err)
	}
	if _, err := s.Apply(ctx, edited, false, d.Hash); err != nil {
		t.Fatal(err)
	}
	if tg, _ := s.Targets.Get(ctx, "node-a"); tg.IntervalS != 15 {
		t.Errorf("interval not applied: %+v", tg)
	}
	if set, _ := s.Settings.Get(ctx); set.RawRetentionDays != 30 {
		t.Errorf("settings not applied: %+v", set)
	}
	if web, _ := s.Targets.Get(ctx, "web"); !web.Auth.HasSecret {
		t.Error("the placeholder lost the stored secret")
	}
	if after, _ := s.Preview(ctx, edited, false); !empty(after) {
		t.Errorf("applying again would still change: %+v", after)
	}
}

func TestMissingObjectsAreKeptUnlessAsked(t *testing.T) {
	s := newService(t)
	only := "apiVersion: epiak/v1\nkind: Configuration\ntargets:\n    node-a:\n        url: http://192.0.2.10:9100/metrics\n        filter:\n            mode: drop\n            patterns: [node_systemd_*]\n"
	d, _ := s.Preview(ctx, []byte(only), false)
	if !empty(d) {
		t.Errorf("without remove_missing: %+v", d)
	}
	d, _ = s.Preview(ctx, []byte(only), true)
	if len(d.Removed) != 1 || d.Removed[0].Name != "web" {
		t.Fatalf("with remove_missing: %+v", d)
	}
	if _, err := s.Apply(ctx, []byte(only), true, d.Hash); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Targets.Get(ctx, "web"); !errors.Is(err, targets.ErrNotFound) {
		t.Errorf("web not removed: %v", err)
	}
}

func TestSecretsForNewTargets(t *testing.T) {
	s := newService(t)
	placeholderOnly := edit(t, s, func(f *File) {
		f.Targets["api"] = &Target{URL: "https://api.example.com/metrics",
			Auth: &Auth{Kind: "bearer", Secret: Secret{Placeholder: "targets/api/auth"}}}
	})
	d, err := s.Preview(ctx, placeholderOnly, false)
	if err != nil || len(d.MissingSecrets) != 1 || d.MissingSecrets[0] != "targets/api/auth" {
		t.Fatalf("missing secret: %+v %v", d, err)
	}
	if _, err := s.Apply(ctx, placeholderOnly, false, d.Hash); !errors.Is(err, ErrNoSecret) {
		t.Errorf("apply with a missing secret: %v", err)
	}
	// A value written in place of the placeholder is accepted. Marshal never writes values, so
	// the file is edited as text, as a person would.
	withValue := strings.Replace(string(placeholderOnly), "secret:\n            secret: targets/api/auth", "secret: a-real-token", 1)
	if withValue == string(placeholderOnly) {
		withValue = strings.Replace(string(placeholderOnly), "secret: targets/api/auth", "a-real-token", 1)
	}
	d, err = s.Preview(ctx, []byte(withValue), false)
	if err != nil || len(d.MissingSecrets) != 0 {
		t.Fatalf("with a value: %+v %v\n%s", d, err, withValue)
	}
	if _, err := s.Apply(ctx, []byte(withValue), false, d.Hash); err != nil {
		t.Fatal(err)
	}
	ts, _ := s.Targets.Enabled(ctx)
	found := false
	for _, x := range ts {
		if x.Name == "api" {
			found = x.Secret == "a-real-token"
		}
	}
	if !found {
		t.Error("the secret from the file was not stored")
	}
}

func TestBadFilesChangeNothing(t *testing.T) {
	s := newService(t)
	base, _ := s.Export(ctx)
	oneBad := edit(t, s, func(f *File) {
		f.Targets["good"] = &Target{URL: "http://192.0.2.30:9100/metrics"}
		f.Targets["bad"] = &Target{URL: "ftp://192.0.2.31/x"}
	})
	outOfRange := edit(t, s, func(f *File) {
		v := int64(91)
		f.Settings.RawRetentionDays = &v
	})
	for name, raw := range map[string]string{
		"unknown field":   strings.Replace(string(base), "url:", "uri:", 1),
		"wrong kind":      strings.Replace(string(base), "kind: Configuration", "kind: Other", 1),
		"one bad target":  string(oneBad),
		"out of range":    string(outOfRange),
		"not yaml at all": "{{{",
	} {
		if _, err := s.Preview(ctx, []byte(raw), false); err == nil {
			t.Errorf("%s: accepted", name)
		}
		if _, err := s.Apply(ctx, []byte(raw), false, ""); err == nil {
			t.Errorf("%s: applied", name)
		}
	}
	if ts, _ := s.Targets.List(ctx); len(ts) != 2 {
		t.Errorf("targets changed by refused imports: %d", len(ts))
	}
	if set, _ := s.Settings.Get(ctx); set.RawRetentionDays != 15 {
		t.Errorf("settings changed by refused imports: %+v", set)
	}
}

// TestSyntaxErrorsNameTheLine: the YAML editor (spec 050) shows the line the server reports, so a
// file that does not parse must say which line.
func TestSyntaxErrorsNameTheLine(t *testing.T) {
	s := newService(t)
	base, _ := s.Export(ctx)
	for name, raw := range map[string]string{
		"syntax":        "apiVersion: epiak/v1\nkind: Configuration\ntargets: {{{\n",
		"unknown field": strings.Replace(string(base), "url:", "uri:", 1),
	} {
		_, err := s.Preview(ctx, []byte(raw), false)
		if err == nil {
			t.Fatalf("%s: accepted", name)
		}
		if !strings.Contains(err.Error(), "line ") {
			t.Errorf("%s: no line in %q", name, err)
		}
	}
}

// TestAgentAutoUpdateTravels: the setting of spec 003 is exported and imported like the others.
func TestAgentAutoUpdateTravels(t *testing.T) {
	s := newService(t)
	raw, err := s.Export(ctx)
	if err != nil {
		t.Fatal(err)
	}
	f, err := parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if f.Settings.AgentAutoUpdate == nil || *f.Settings.AgentAutoUpdate {
		t.Fatalf("exported agent_auto_update = %v", f.Settings.AgentAutoUpdate)
	}
	edited := edit(t, s, func(f *File) {
		on := true
		f.Settings.AgentAutoUpdate = &on
	})
	d, err := s.Preview(ctx, edited, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Changed) != 1 || d.Changed[0].Name != "settings" || len(d.Changed[0].Fields) != 1 ||
		d.Changed[0].Fields[0] != "agent_auto_update" {
		t.Fatalf("diff: %+v", d.Changed)
	}
	if _, err := s.Apply(ctx, edited, false, d.Hash); err != nil {
		t.Fatal(err)
	}
	if set, _ := s.Settings.Get(ctx); !set.AgentAutoUpdate {
		t.Error("agent_auto_update not applied")
	}
}

// TestVantageHostsTravel: the hosts of Epiak's path to the network are exported and imported; a
// file without them leaves them as they are (spec 019, FR-005).
func TestVantageHostsTravel(t *testing.T) {
	s := newService(t)
	edited := edit(t, s, func(f *File) {
		f.Settings.VantageHosts = &[]string{"gateway", "internet"}
	})
	d, err := s.Preview(ctx, edited, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Changed) != 1 || len(d.Changed[0].Fields) != 1 || d.Changed[0].Fields[0] != "vantage_hosts" {
		t.Fatalf("diff: %+v", d.Changed)
	}
	if _, err := s.Apply(ctx, edited, false, d.Hash); err != nil {
		t.Fatal(err)
	}
	raw, err := s.Export(ctx)
	if err != nil {
		t.Fatal(err)
	}
	f, err := parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if f.Settings.VantageHosts == nil || !slices.Equal(*f.Settings.VantageHosts, []string{"gateway", "internet"}) {
		t.Fatalf("exported vantage_hosts = %v", f.Settings.VantageHosts)
	}
	again := edit(t, s, func(f *File) {})
	if d, err := s.Preview(ctx, again, false); err != nil || len(d.Changed) != 0 {
		t.Fatalf("exporting and importing back changed something: %+v %v", d, err)
	}
	without := edit(t, s, func(f *File) { f.Settings.VantageHosts = nil })
	if d, err := s.Preview(ctx, without, false); err != nil || len(d.Changed) != 0 {
		t.Fatalf("a file without vantage_hosts changed: %+v %v", d, err)
	}
}

// TestAgentURLTravels: the agent address of spec 011 is exported and imported; a file without it
// leaves it as it is (FR-005).
func TestAgentURLTravels(t *testing.T) {
	s := newService(t)
	edited := edit(t, s, func(f *File) {
		u := "https://10.0.0.5:8443"
		f.Settings.AgentURL = &u
	})
	d, err := s.Preview(ctx, edited, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Changed) != 1 || len(d.Changed[0].Fields) != 1 || d.Changed[0].Fields[0] != "agent_url" {
		t.Fatalf("diff: %+v", d.Changed)
	}
	if _, err := s.Apply(ctx, edited, false, d.Hash); err != nil {
		t.Fatal(err)
	}
	raw, err := s.Export(ctx)
	if err != nil {
		t.Fatal(err)
	}
	f, err := parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if f.Settings.AgentURL == nil || *f.Settings.AgentURL != "https://10.0.0.5:8443" {
		t.Fatalf("exported agent_url = %v", f.Settings.AgentURL)
	}
	without := edit(t, s, func(f *File) { f.Settings.AgentURL = nil })
	if d, err := s.Preview(ctx, without, false); err != nil || len(d.Changed) != 0 {
		t.Fatalf("a file without agent_url changed: %+v %v", d, err)
	}
}

// TestSelfProfileTravels: Epiak's own profile is exported and imported; a file without it leaves
// it as it is (spec 038).
func TestSelfProfileTravels(t *testing.T) {
	s := newService(t)
	small := "small"
	edited := edit(t, s, func(f *File) { f.Settings.SelfProfile = &small })
	d, err := s.Preview(ctx, edited, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Changed) != 1 || len(d.Changed[0].Fields) != 1 || d.Changed[0].Fields[0] != "self_profile" {
		t.Fatalf("diff: %+v", d.Changed)
	}
	if _, err := s.Apply(ctx, edited, false, d.Hash); err != nil {
		t.Fatal(err)
	}
	raw, err := s.Export(ctx)
	if err != nil {
		t.Fatal(err)
	}
	f, err := parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if f.Settings.SelfProfile == nil || *f.Settings.SelfProfile != "small" {
		t.Fatalf("exported self_profile = %v", f.Settings.SelfProfile)
	}
	without := edit(t, s, func(f *File) { f.Settings.SelfProfile = nil })
	if d, err := s.Preview(ctx, without, false); err != nil || len(d.Changed) != 0 {
		t.Fatalf("a file without self_profile changed: %+v %v", d, err)
	}
}

func TestEscalationTravels(t *testing.T) {
	s := newService(t)
	n, w := int64(3), int64(7200)
	edited := edit(t, s, func(f *File) { f.Settings.EscalationCount, f.Settings.EscalationWindowS = &n, &w })
	d, err := s.Preview(ctx, edited, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Changed) != 1 || len(d.Changed[0].Fields) != 2 {
		t.Fatalf("diff: %+v", d.Changed)
	}
	if _, err := s.Apply(ctx, edited, false, d.Hash); err != nil {
		t.Fatal(err)
	}
	raw, err := s.Export(ctx)
	if err != nil {
		t.Fatal(err)
	}
	f, err := parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if f.Settings.EscalationCount == nil || *f.Settings.EscalationCount != 3 || *f.Settings.EscalationWindowS != 7200 {
		t.Fatalf("exported %v %v", f.Settings.EscalationCount, f.Settings.EscalationWindowS)
	}
}

// TestTelegramAckLinkedOnlyTravels: the setting that limits Telegram acknowledgement to linked
// users is exported and imported; a file without it leaves it as it is (spec 061).
func TestTelegramAckLinkedOnlyTravels(t *testing.T) {
	s := newService(t)
	cur, err := s.Settings.Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	on := !cur.TelegramAckLinkedOnly // on for a new database (spec 082): flip it, whatever it is
	edited := edit(t, s, func(f *File) { f.Settings.TelegramAckLinkedOnly = &on })
	d, err := s.Preview(ctx, edited, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Changed) != 1 || len(d.Changed[0].Fields) != 1 || d.Changed[0].Fields[0] != "telegram_ack_linked_only" {
		t.Fatalf("diff: %+v", d.Changed)
	}
	if _, err := s.Apply(ctx, edited, false, d.Hash); err != nil {
		t.Fatal(err)
	}
	raw, err := s.Export(ctx)
	if err != nil {
		t.Fatal(err)
	}
	f, err := parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if f.Settings.TelegramAckLinkedOnly == nil || *f.Settings.TelegramAckLinkedOnly != on {
		t.Fatalf("exported telegram_ack_linked_only = %v", f.Settings.TelegramAckLinkedOnly)
	}
	without := edit(t, s, func(f *File) { f.Settings.TelegramAckLinkedOnly = nil })
	if d, err := s.Preview(ctx, without, false); err != nil || len(d.Changed) != 0 {
		t.Fatalf("a file without it changed: %+v %v", d, err)
	}
}
