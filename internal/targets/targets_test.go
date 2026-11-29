// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package targets

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/secrets"
	"github.com/rbferreira/epiak/internal/tlscert"
)

var ctx = context.Background()

func newStore(t *testing.T) (*Store, *db.DB) {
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
	return New(d, clock.NewFake(time.Date(2026, 10, 14, 12, 0, 0, 0, time.UTC)), sealer), d
}

func valid() Target {
	return Target{Name: "node-a", URL: "http://192.0.2.10:9100/metrics", Enabled: true}
}

func TestValidate(t *testing.T) {
	ca, _, err := tlscert.SelfSigned([]string{"exporter.example.com"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	limit := func(v int64) *int64 { return &v }
	for name, tc := range map[string]struct {
		mutate func(*Target)
		secret string
		field  string // "" = valid
		code   string
	}{
		"defaults":           {func(*Target) {}, "", "", ""},
		"uppercase name":     {func(t *Target) { t.Name = "Node" }, "", "name", "invalid_target_name"},
		"ftp url":            {func(t *Target) { t.URL = "ftp://192.0.2.10/x" }, "", "url", "invalid_target_url"},
		"credentials in url": {func(t *Target) { t.URL = "http://u:p@192.0.2.10/x" }, "", "url", "invalid_target_url"},
		"interval 5s":        {func(t *Target) { t.IntervalS = 5 }, "", "interval_s", "out_of_range"},
		"timeout > interval": {func(t *Target) { t.IntervalS, t.TimeoutS = 10, 11 }, "", "timeout_s", "out_of_range"},
		"label job":          {func(t *Target) { t.Labels = map[string]string{"job": "x"} }, "", "labels", "reserved_label"},
		"label __x":          {func(t *Target) { t.Labels = map[string]string{"__x": "y"} }, "", "labels", "invalid_label_name"},
		"label ok":           {func(t *Target) { t.Labels = map[string]string{"site": "lab"} }, "", "", ""},
		"series limit 0":     {func(t *Target) { t.SeriesLimit = limit(0) }, "", "series_limit", "out_of_range"},
		"drop without list":  {func(t *Target) { t.Filter.Mode = "drop" }, "", "filter", "filter_patterns_required"},
		"bad pattern":        {func(t *Target) { t.Filter = Filter{"drop", []string{"node systemd"}} }, "", "filter", "invalid_filter_pattern"},
		"drop systemd":       {func(t *Target) { t.Filter = Filter{"drop", []string{"node_systemd_*"}} }, "", "", ""},
		"basic no password":  {func(t *Target) { t.Auth = Auth{Kind: "basic", Username: "u"} }, "", "auth", "auth_incomplete"},
		"basic ok":           {func(t *Target) { t.Auth = Auth{Kind: "basic", Username: "u"} }, "pw", "", ""},
		"bearer ok":          {func(t *Target) { t.Auth = Auth{Kind: "bearer"} }, "tok", "", ""},
		"bad ca":             {func(t *Target) { t.TLS.CAPEM = "nope" }, "", "tls", "invalid_ca"},
		"good ca":            {func(t *Target) { t.TLS.CAPEM = string(ca) }, "", "", ""},
	} {
		tg := valid()
		tc.mutate(&tg)
		err := Validate(&tg, tc.secret, false)
		var fe *FieldError
		switch {
		case tc.field == "" && err != nil:
			t.Errorf("%s: unexpected %v", name, err)
		case tc.field != "" && (!errors.As(err, &fe) || fe.Field != tc.field || fe.Code != tc.code):
			t.Errorf("%s: err %v, want %s/%s", name, err, tc.field, tc.code)
		}
	}
	tg := valid()
	if err := Validate(&tg, "", false); err != nil || tg.IntervalS != 60 || tg.TimeoutS != 10 || tg.Filter.Mode != "none" {
		t.Errorf("defaults filled: %+v, %v", tg, err)
	}
}

func TestLifecycleAndSecrets(t *testing.T) {
	s, d := newStore(t)
	in := valid()
	in.Auth = Auth{Kind: "bearer"}
	got, err := s.Create(ctx, in, "exporter-token")
	if err != nil {
		t.Fatal(err)
	}
	if !got.Auth.HasSecret || got.Version != 1 {
		t.Fatalf("created: %+v", got)
	}
	if _, err := s.Create(ctx, in, "x"); !errors.Is(err, ErrNameTaken) {
		t.Errorf("duplicate: %v", err)
	}
	var raw []byte
	if err := d.Read().QueryRow(`SELECT auth_secret FROM targets WHERE name = 'node-a'`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte("exporter-token")) {
		t.Fatal("the secret is stored in clear")
	}

	// An update without a secret keeps the stored one.
	got.IntervalS = 15
	updated, err := s.Update(ctx, got, "")
	if err != nil || updated.IntervalS != 15 || !updated.Auth.HasSecret || updated.Version != 2 {
		t.Fatalf("update: %+v, %v", updated, err)
	}
	enabled, err := s.Enabled(ctx)
	if err != nil || len(enabled) != 1 || enabled[0].Secret != "exporter-token" {
		t.Fatalf("enabled: %+v, %v", enabled, err)
	}
	if _, err := s.Update(ctx, got, ""); !errors.Is(err, ErrVersionConflict) {
		t.Errorf("stale update: %v", err)
	}

	// Switching authentication off drops the secret.
	updated.Auth = Auth{Kind: "none"}
	off, err := s.Update(ctx, updated, "")
	if err != nil || off.Auth.HasSecret {
		t.Fatalf("auth off: %+v, %v", off, err)
	}
	off.Enabled = false
	off, _ = s.Update(ctx, off, "")
	if enabled, _ := s.Enabled(ctx); len(enabled) != 0 {
		t.Errorf("disabled target still collected: %+v", enabled)
	}
	if all, _ := s.List(ctx); len(all) != 1 {
		t.Errorf("list: %+v", all)
	}
	if err := s.Delete(ctx, "node-a", off.Version-1); !errors.Is(err, ErrVersionConflict) {
		t.Errorf("stale delete: %v", err)
	}
	if err := s.Delete(ctx, "node-a", off.Version); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ctx, "node-a"); !errors.Is(err, ErrNotFound) {
		t.Errorf("after delete: %v", err)
	}
}
