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

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/plugin"
	"github.com/rbferreira/epiak/internal/plugin/plugintest"
	"github.com/rbferreira/epiak/internal/secrets"
)

const pluginToken = "plugin-token-value-123"

// A plugin's configuration travels in the file; its module and its secret do not: the module stays
// in the data directory, the secret is a placeholder (spec 067).
func TestPluginsRoundTrip(t *testing.T) {
	s := withPackages(t)
	dir := t.TempDir()
	sealer, err := secrets.LoadOrCreate(filepath.Join(dir, "secret.key"))
	if err != nil {
		t.Fatal(err)
	}
	s.Plugins = plugin.NewStore(s.DB, clock.NewFake(time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)), sealer, filepath.Join(dir, "plugins"), nil)
	cfg, err := s.Plugins.Install(ctx, plugintest.Fixture(t, "behave"), nil, "", plugin.SourceUpload)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Settings = map[string]any{"mode": "ok", "url": "https://pve.example.com:8006"}
	cfg.ApprovedHosts = []string{"pve.example.com:8006"}
	cfg.Acknowledged, cfg.Active = true, true
	cfg.Limits.IntervalS = 90
	if _, err := s.Plugins.Update(ctx, cfg, map[string]string{"token": pluginToken}); err != nil {
		t.Fatal(err)
	}

	raw, err := s.Export(ctx)
	if err != nil {
		t.Fatal(err)
	}
	out := string(raw)
	for _, want := range []string{"plugins:", "behave:", "url: https://pve.example.com:8006", "secret: plugins/behave/token",
		"approved_hosts:", "interval_s: 90", "active: true", "acknowledged_unofficial: true"} {
		if !strings.Contains(out, want) {
			t.Errorf("the file has no %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, pluginToken) {
		t.Fatal("the secret is in the file")
	}

	// Importing the file as it is changes nothing.
	d, err := s.Preview(ctx, raw, false)
	if err != nil || !empty(d) {
		t.Fatalf("the same file: %+v %v", d, err)
	}

	// A limit changes; the placeholder keeps the stored secret.
	changed := edit(t, s, func(f *File) { f.Plugins["behave"].MemoryMiB = 128 })
	applyFile(t, s, changed, false)
	r, err := s.Plugins.Resolve(ctx, "behave")
	if err != nil || r.Secrets["token"] != pluginToken || r.Limits.MemoryMiB != 128 || r.Limits.IntervalS != 90 || !r.Active {
		t.Fatalf("after the change: %+v %v", r, err)
	}

	// A new secret value in the file replaces the stored one.
	exported, _ := s.Export(ctx)
	renewed := regexp.MustCompile(`token:\s+secret: plugins/behave/token`).ReplaceAll(exported, []byte("token: another-token"))
	applyFile(t, s, renewed, false)
	if r, _ = s.Plugins.Resolve(ctx, "behave"); r.Secrets["token"] != "another-token" {
		t.Fatalf("the new secret was not stored: %v", r.Secrets)
	}

	// A file cannot put code on the server, or start a plugin that was not approved.
	_, err = s.Preview(ctx, edit(t, s, func(f *File) { f.Plugins["ghost"] = &FilePlugin{} }), false)
	if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "ghost is not installed") {
		t.Fatalf("an uninstalled plugin: %v", err)
	}
	_, err = s.Preview(ctx, edit(t, s, func(f *File) { f.Plugins["behave"].ApprovedHosts = nil }), false)
	if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "plugin_hosts_not_approved") {
		t.Fatalf("an active plugin with its host unapproved: %v", err)
	}
	// Removing the plugin from the file never removes the module.
	applyFile(t, s, edit(t, s, func(f *File) { f.Plugins = nil }), true)
	if _, err := s.Plugins.Get(ctx, "behave"); err != nil {
		t.Fatalf("an import removed an installed plugin: %v", err)
	}
}
