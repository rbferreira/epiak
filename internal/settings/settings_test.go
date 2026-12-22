// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package settings

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/secrets"
)

var ctx = context.Background()

func newStore(t *testing.T) *Store {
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
	return New(d, clock.NewFake(time.Date(2026, 10, 14, 12, 0, 0, 0, time.UTC)), sealer, filepath.Join(dir, "backups"))
}

func TestDefaults(t *testing.T) {
	st := newStore(t)
	s, err := st.Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if s.RawRetentionDays != 15 || s.TotalRetentionDays != 1825 || s.HistoryRetentionDays != nil ||
		s.DefaultSeriesLimit != 10000 || s.QueryTimeoutS != 30 || s.QueryMaxSamples != 10_000_000 ||
		s.QueryConcurrency != 4 || !s.BackupEnabled || s.BackupFrequency != "daily" || s.BackupKeep != 7 ||
		s.BackupDir != st.defaultBk || s.Version != 1 || s.PublicURL != "" || s.Timezone != "" ||
		s.CheckRetryS != 10 || s.FlapChanges != 4 || s.FlapWindowS != 1800 || s.FlapQuietS != 1800 ||
		s.ReminderCriticalS != 1800 || s.ReminderHighS != 7200 || s.BlipCount != 15 || s.BlipWindowS != 1800 ||
		s.BlipSeverity != "medium" || s.Location() != time.Local || s.AgentAutoUpdate {
		t.Errorf("defaults: %+v", s)
	}
	if err := s.Validate(); err != nil {
		t.Errorf("defaults do not validate: %v", err)
	}
}

func TestValidate(t *testing.T) {
	st := newStore(t)
	base, _ := st.Get(ctx)
	hist := func(v int64) *int64 { return &v }
	for name, tc := range map[string]struct {
		mutate func(*Settings)
		field  string
	}{
		"raw too long":      {func(s *Settings) { s.RawRetentionDays = 91 }, "raw_retention_days"},
		"raw zero":          {func(s *Settings) { s.RawRetentionDays = 0 }, "raw_retention_days"},
		"total below raw":   {func(s *Settings) { s.RawRetentionDays, s.TotalRetentionDays = 30, 20 }, "total_retention_days"},
		"total past 5y":     {func(s *Settings) { s.TotalRetentionDays = 1826 }, "total_retention_days"},
		"history too short": {func(s *Settings) { s.HistoryRetentionDays = hist(29) }, "history_retention_days"},
		"concurrency":       {func(s *Settings) { s.QueryConcurrency = 0 }, "query_concurrency"},
		"frequency":         {func(s *Settings) { s.BackupFrequency = "monthly" }, "backup_frequency"},
		"relative dir":      {func(s *Settings) { s.BackupDir = "backups" }, "backup_dir"},
		"retry":             {func(s *Settings) { s.CheckRetryS = 4 }, "check_retry_s"},
		"flap changes":      {func(s *Settings) { s.FlapChanges = 1 }, "flap_changes"},
		"reminder":          {func(s *Settings) { s.ReminderCriticalS = 60 }, "reminder_critical_s"},
		"blip severity":     {func(s *Settings) { s.BlipSeverity = "low" }, "blip_severity"},
		"public url":        {func(s *Settings) { s.PublicURL = "epiak.example.com" }, "public_url"},
		"time zone":         {func(s *Settings) { s.Timezone = "Mars/Olympus" }, "timezone"},
		"agent url bare":    {func(s *Settings) { s.AgentURL = "10.0.0.5:8443" }, "agent_url"},
		"agent url http":    {func(s *Settings) { s.AgentURL = "http://10.0.0.5:8443" }, "agent_url"},
		"agent url user":    {func(s *Settings) { s.AgentURL = "https://me@10.0.0.5:8443" }, "agent_url"},
		"agent url path":    {func(s *Settings) { s.AgentURL = "https://10.0.0.5:8443/epiak" }, "agent_url"},
		"agent url query":   {func(s *Settings) { s.AgentURL = "https://10.0.0.5:8443/?a=1" }, "agent_url"},
		"agent url frag":    {func(s *Settings) { s.AgentURL = "https://10.0.0.5:8443#x" }, "agent_url"},
		"heartbeat short":   {func(s *Settings) { s.HeartbeatIntervalS = 29 }, "heartbeat_interval_s"},
		"heartbeat long":    {func(s *Settings) { s.HeartbeatIntervalS = 86401 }, "heartbeat_interval_s"},
		"heartbeat no url":  {func(s *Settings) { s.HeartbeatEnabled = true }, "heartbeat_url"},
		"heartbeat bare":    {func(s *Settings) { s.HeartbeatURL = "hc.example.test/ping" }, "heartbeat_url"},
		"heartbeat ftp":     {func(s *Settings) { s.HeartbeatURL = "ftp://hc.example.test/ping" }, "heartbeat_url"},
		"heartbeat user":    {func(s *Settings) { s.HeartbeatURL = "https://me:secret@hc.example.test/ping" }, "heartbeat_url"},
	} {
		s := base
		tc.mutate(&s)
		err := s.Validate()
		var re *RangeError
		var ce *ChoiceError
		switch {
		case errors.As(err, &re):
			if re.Field != tc.field {
				t.Errorf("%s: field %s", name, re.Field)
			}
		case errors.As(err, &ce):
			if ce.Field != tc.field {
				t.Errorf("%s: field %s", name, ce.Field)
			}
		default:
			t.Errorf("%s: err %v", name, err)
		}
	}
}

// TestHeartbeat: the heartbeat is off by default, every 60 s, and its settings round-trip (spec 046).
func TestHeartbeat(t *testing.T) {
	st := newStore(t)
	s, _ := st.Get(ctx)
	if s.HeartbeatEnabled || s.HeartbeatURL != "" || s.HeartbeatIntervalS != 60 {
		t.Fatalf("defaults: enabled %v url %q interval %d", s.HeartbeatEnabled, s.HeartbeatURL, s.HeartbeatIntervalS)
	}
	s.HeartbeatEnabled, s.HeartbeatURL, s.HeartbeatIntervalS = true, "https://hc.example.test/ping/abc", 300
	got, err := st.Update(ctx, s)
	if err != nil {
		t.Fatal(err)
	}
	if !got.HeartbeatEnabled || got.HeartbeatURL != "https://hc.example.test/ping/abc" || got.HeartbeatIntervalS != 300 {
		t.Errorf("after update: %+v", got)
	}
}

// TestAgentURL: the agent address is empty by default, keeps an https:// address with or without
// a trailing slash, and an http:// public address stays allowed beside it (spec 011, FR-001, FR-003).
func TestAgentURL(t *testing.T) {
	st := newStore(t)
	s, _ := st.Get(ctx)
	if s.AgentURL != "" {
		t.Fatalf("default agent_url %q", s.AgentURL)
	}
	for _, u := range []string{"https://10.0.0.5:8443", "https://epiak-direct.example.com/", ""} {
		s.AgentURL, s.PublicURL = u, "http://epiak.example.com"
		got, err := st.Update(ctx, s)
		if err != nil {
			t.Fatalf("%q: %v", u, err)
		}
		if got.AgentURL != u {
			t.Errorf("after update: %q, want %q", got.AgentURL, u)
		}
		s = got
	}
}

// TestVantageHosts: the hosts of Epiak's path to the network are empty by default, round-trip in
// order, and a name that is not a host name, a repeat or too many are refused (spec 019, FR-005).
func TestVantageHosts(t *testing.T) {
	st := newStore(t)
	s, _ := st.Get(ctx)
	if s.VantageHosts == nil || len(s.VantageHosts) != 0 {
		t.Fatalf("default vantage_hosts %#v, want an empty list", s.VantageHosts)
	}
	s.VantageHosts = []string{"gateway", "internet"}
	got, err := st.Update(ctx, s)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.VantageHosts) != 2 || got.VantageHosts[0] != "gateway" || got.VantageHosts[1] != "internet" {
		t.Fatalf("after update: %v", got.VantageHosts)
	}
	bad := map[string][]string{
		"a space":   {"my gateway"},
		"a comma":   {"a,b"},
		"empty":     {""},
		"uppercase": {"Gateway"},
		"repeated":  {"gateway", "gateway"},
		"too many":  {"h1", "h2", "h3", "h4", "h5", "h6", "h7", "h8", "h9"},
	}
	for name, hosts := range bad {
		next := got
		next.VantageHosts = hosts
		var ce *ChoiceError
		if _, err := st.Update(ctx, next); !errors.As(err, &ce) || ce.Field != "vantage_hosts" {
			t.Errorf("%s: err = %v, want a vantage_hosts choice error", name, err)
		}
	}
	got.VantageHosts = nil
	if got, err = st.Update(ctx, got); err != nil || len(got.VantageHosts) != 0 {
		t.Errorf("cleared: %v %v", got.VantageHosts, err)
	}
}

func TestUpdateWithVersion(t *testing.T) {
	st := newStore(t)
	s, _ := st.Get(ctx)
	s.RawRetentionDays = 30
	h := int64(365)
	s.HistoryRetentionDays = &h
	s.BackupDir = "/srv/epiak-backups"
	s.AgentAutoUpdate = true
	got, err := st.Update(ctx, s)
	if err != nil {
		t.Fatal(err)
	}
	if got.RawRetentionDays != 30 || *got.HistoryRetentionDays != 365 || got.BackupDir != "/srv/epiak-backups" || got.Version != 2 ||
		!got.AgentAutoUpdate {
		t.Errorf("after update: %+v", got)
	}
	if _, err := st.Update(ctx, s); !errors.Is(err, ErrVersionConflict) {
		t.Errorf("stale version: %v", err)
	}
	got.BackupDir = st.defaultBk
	got.HistoryRetentionDays = nil
	back, err := st.Update(ctx, got)
	if err != nil || back.BackupDir != st.defaultBk || back.HistoryRetentionDays != nil {
		t.Errorf("back to defaults: %+v, %v", back, err)
	}
}

func TestGeneratedBackupPasswordIsShownOnce(t *testing.T) {
	st := newStore(t)
	if err := st.EnsureBackupPassword(ctx, ""); err != nil {
		t.Fatal(err)
	}
	first, err := st.TakeBackupPasswordOnce(ctx)
	if err != nil || len(first) != 32 {
		t.Fatalf("first take: %q, %v", first, err)
	}
	if again, err := st.TakeBackupPasswordOnce(ctx); again != "" || err != nil {
		t.Errorf("second take: %q, %v", again, err)
	}
	used, err := st.BackupPassword(ctx)
	if err != nil || used != first {
		t.Errorf("the backup job gets %q, %v; want the shown password", used, err)
	}
	// A later start does not replace it.
	if err := st.EnsureBackupPassword(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if used, _ := st.BackupPassword(ctx); used != first {
		t.Error("a second start replaced the password")
	}
}

func TestGivenBackupPasswordIsNeverShown(t *testing.T) {
	st := newStore(t)
	if err := st.EnsureBackupPassword(ctx, "from-the-installer"); err != nil {
		t.Fatal(err)
	}
	if pw, err := st.TakeBackupPasswordOnce(ctx); pw != "" || err != nil {
		t.Errorf("given password shown: %q, %v", pw, err)
	}
	if err := st.SetBackupPassword(ctx, "a-new-backup-password"); err != nil {
		t.Fatal(err)
	}
	if pw, _ := st.BackupPassword(ctx); pw != "a-new-backup-password" {
		t.Errorf("after set: %q", pw)
	}
	if pw, _ := st.TakeBackupPasswordOnce(ctx); pw != "" {
		t.Error("a password set by an admin was shown")
	}
}

func TestTimezone(t *testing.T) {
	st := newStore(t)
	s, _ := st.Get(ctx)
	s.Timezone, s.PublicURL = "America/Sao_Paulo", "https://epiak.example.com"
	got, err := st.Update(ctx, s)
	if err != nil {
		t.Fatal(err)
	}
	if got.Location().String() != "America/Sao_Paulo" || got.PublicURL != "https://epiak.example.com" {
		t.Errorf("after update: %s %s", got.Location(), got.PublicURL)
	}
}

// TestSelfProfile: Epiak's own profile is standard by default, round-trips, and anything but
// standard or small is refused (spec 038).
func TestSelfProfile(t *testing.T) {
	st := newStore(t)
	s, _ := st.Get(ctx)
	if s.SelfProfile != "standard" {
		t.Fatalf("default self_profile %q", s.SelfProfile)
	}
	s.SelfProfile = "small"
	got, err := st.Update(ctx, s)
	if err != nil || got.SelfProfile != "small" {
		t.Fatalf("after update: %q %v", got.SelfProfile, err)
	}
	for _, bad := range []string{"", "huge", "Small"} {
		next := got
		next.SelfProfile = bad
		var ce *ChoiceError
		if _, err := st.Update(ctx, next); !errors.As(err, &ce) || ce.Field != "self_profile" {
			t.Errorf("%q: err = %v, want a self_profile choice error", bad, err)
		}
	}
}

// Spec 042: escalation is off by default; 1 and 51 are refused, 0 and 2..50 are not.
func TestEscalation(t *testing.T) {
	st := newStore(t)
	s, _ := st.Get(ctx)
	if s.EscalationCount != 0 || s.EscalationWindowS != 86400 {
		t.Fatalf("defaults %d, %d", s.EscalationCount, s.EscalationWindowS)
	}
	for _, n := range []int64{0, 2, 3, 50} {
		next := s
		next.EscalationCount = n
		got, err := st.Update(ctx, next)
		if err != nil || got.EscalationCount != n {
			t.Fatalf("count %d: %d %v", n, got.EscalationCount, err)
		}
		s = got
	}
	for _, c := range []struct {
		field string
		set   func(*Settings)
	}{
		{"escalation_count", func(x *Settings) { x.EscalationCount = 1 }},
		{"escalation_count", func(x *Settings) { x.EscalationCount = 51 }},
		{"escalation_window_s", func(x *Settings) { x.EscalationWindowS = 3599 }},
		{"escalation_window_s", func(x *Settings) { x.EscalationWindowS = 2592001 }},
	} {
		next := s
		c.set(&next)
		var re *RangeError
		if _, err := st.Update(ctx, next); !errors.As(err, &re) || re.Field != c.field {
			t.Errorf("%s: err = %v", c.field, err)
		}
	}
}

// Spec 058: the remote-write receiver is off by default with a cap of 10,000 series per source;
// 99 and 1,000,001 are refused.
func TestRemoteWriteSettings(t *testing.T) {
	st := newStore(t)
	s, _ := st.Get(ctx)
	if s.RemoteWriteEnabled || s.RemoteWriteSeriesCap != 10000 {
		t.Fatalf("defaults %v, %d", s.RemoteWriteEnabled, s.RemoteWriteSeriesCap)
	}
	next := s
	next.RemoteWriteEnabled, next.RemoteWriteSeriesCap = true, 100
	got, err := st.Update(ctx, next)
	if err != nil || !got.RemoteWriteEnabled || got.RemoteWriteSeriesCap != 100 {
		t.Fatalf("update: %+v %v", got, err)
	}
	for _, n := range []int64{99, 1_000_001} {
		bad := got
		bad.RemoteWriteSeriesCap = n
		var re *RangeError
		if _, err := st.Update(ctx, bad); !errors.As(err, &re) || re.Field != "remote_write_series_cap" {
			t.Errorf("cap %d: err = %v", n, err)
		}
	}
}

// A change of the time zone runs the hook in the same transaction, and only that (#506).
func TestZoneChangeRunsTheHook(t *testing.T) {
	st := newStore(t)
	var zones []string
	st.OnZoneChange = func(ctx context.Context, tx *sql.Tx) error {
		var z string
		err := tx.QueryRowContext(ctx, `SELECT timezone FROM settings WHERE id = 1`).Scan(&z)
		zones = append(zones, z)
		return err
	}
	s, _ := st.Get(ctx)
	s.PublicURL = "https://epiak.example.com"
	got, err := st.Update(ctx, s)
	if err != nil || len(zones) != 0 {
		t.Fatalf("no zone change: %v %v", zones, err)
	}
	got.Timezone = "America/Sao_Paulo"
	if _, err := st.Update(ctx, got); err != nil || len(zones) != 1 || zones[0] != "America/Sao_Paulo" {
		t.Fatalf("zone change: %v %v", zones, err)
	}
}
