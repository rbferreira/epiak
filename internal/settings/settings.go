// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package settings holds the single row of server-wide settings (data-model.md) with their
// allowed ranges, and the automatic-backup password.
package settings

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	_ "time/tzdata" // every zone is known, even in a minimal container (spec 002, research R12)

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/secrets"
)

// ErrVersionConflict means the settings changed since the caller read them.
var ErrVersionConflict = errors.New("settings: changed by someone else")

// RangeError reports a value outside its allowed range, with the range, so the API can say it.
type RangeError struct {
	Field    string
	Min, Max int64
}

func (e *RangeError) Error() string {
	return fmt.Sprintf("settings: %s must be between %d and %d", e.Field, e.Min, e.Max)
}

// ChoiceError reports a value that is not one of the allowed choices.
type ChoiceError struct {
	Field   string
	Allowed []string
}

func (e *ChoiceError) Error() string {
	return fmt.Sprintf("settings: %s must be one of %v", e.Field, e.Allowed)
}

// Settings are the server-wide settings. The backup password is not part of it: it is
// write-only (Principle VI).
type Settings struct {
	RawRetentionDays     int64  `json:"raw_retention_days"`
	TotalRetentionDays   int64  `json:"total_retention_days"`
	HistoryRetentionDays *int64 `json:"history_retention_days"` // nil follows TotalRetentionDays
	DefaultSeriesLimit   int64  `json:"default_series_limit"`
	QueryTimeoutS        int64  `json:"query_timeout_s"`
	QueryMaxSamples      int64  `json:"query_max_samples"`
	QueryConcurrency     int64  `json:"query_concurrency"`
	BackupEnabled        bool   `json:"backup_enabled"`
	BackupFrequency      string `json:"backup_frequency"`
	BackupKeep           int64  `json:"backup_keep"`
	BackupDir            string `json:"backup_dir"`

	// Spec 002: incidents and notifications.
	PublicURL         string `json:"public_url"` // Epiak's address for links in messages; empty leaves them out
	Timezone          string `json:"timezone"`   // IANA name; empty is the machine's zone
	CheckRetryS       int64  `json:"check_retry_s"`
	FlapChanges       int64  `json:"flap_changes"`
	FlapWindowS       int64  `json:"flap_window_s"`
	FlapQuietS        int64  `json:"flap_quiet_s"`
	ReminderCriticalS int64  `json:"reminder_critical_s"`
	ReminderHighS     int64  `json:"reminder_high_s"`
	BlipCount         int64  `json:"blip_count"`
	BlipWindowS       int64  `json:"blip_window_s"`
	// Spec 009: incidents shorter than this, nobody took and no action ran on, write no draft.
	KnowledgeDraftThresholdS int64  `json:"knowledge_draft_threshold_s"`
	BlipSeverity             string `json:"blip_severity"`

	// Spec 042: an object that opens its EscalationCount-th incident inside EscalationWindowS opens
	// it one severity level higher. EscalationCount 0 is off.
	EscalationCount   int64 `json:"escalation_count"`
	EscalationWindowS int64 `json:"escalation_window_s"`

	// Spec 003: agents follow the server's version by themselves, in waves (FR-019).
	AgentAutoUpdate bool `json:"agent_auto_update"`

	// Spec 010: the MCP endpoint answers clients only when switched on.
	MCPEnabled bool `json:"mcp_enabled"`

	// Spec 011: the address agents reach Epiak at directly, for the install command; empty follows
	// the public address. Behind a proxy that ends TLS the two differ (ADR-0008: pin and mTLS).
	AgentURL string `json:"agent_url"`

	// Spec 019: the hosts that are Epiak's own path to the network. While one fails, what Epiak
	// probes from the server is held under its incident, not announced one by one. Empty: none.
	VantageHosts []string `json:"vantage_hosts"`

	// Spec 038: the profile of ADR-0011 whose budgets Settings > Epiak itself compares Epiak's own
	// use against: "standard" (default) or "small".
	SelfProfile string `json:"self_profile"`

	// Spec 046: the external heartbeat. While enabled, Epiak GETs HeartbeatURL every interval
	// as long as its engine loop runs. The URL carries no credentials (refused on save). It is
	// itself a secret, sealed at rest and never in an answer (spec 082, E4): answers say whether
	// one is set and its scheme and host.
	HeartbeatEnabled   bool   `json:"heartbeat_enabled"`
	HeartbeatURL       string `json:"-"`
	HasHeartbeatURL    bool   `json:"has_heartbeat_url"`
	HeartbeatHost      string `json:"heartbeat_host"`
	HeartbeatIntervalS int64  `json:"heartbeat_interval_s"`
	// Spec 058: the endpoint a Prometheus sends remote-write to answers only when switched on; each
	// source (API token) may keep at most RemoteWriteSeriesCap series active.
	RemoteWriteEnabled   bool  `json:"remote_write_enabled"`
	RemoteWriteSeriesCap int64 `json:"remote_write_series_cap"`
	// Spec 061: "I'm on it" from Telegram acts only for linked operators and administrators when
	// on; off keeps it open to anyone in a configured chat. On for a new database (spec 082, E6);
	// a database from before keeps its value.
	TelegramAckLinkedOnly bool `json:"telegram_ack_linked_only"`

	// Spec 087, part 2: the server may try one TCP connect to a new listening port of a host it
	// monitors, at the host's own address, to learn whether another machine can reach it. On by
	// default; off, reachability stays "not checked" and no port alerts as reachable.
	PortsProbe bool `json:"ports_probe"`

	Version int64 `json:"version"`
}

// Location is the configured time zone, for messages and recurring maintenance windows.
func (s Settings) Location() *time.Location {
	if s.Timezone == "" {
		return time.Local
	}
	loc, err := time.LoadLocation(s.Timezone)
	if err != nil {
		return time.Local // Validate refuses unknown zones; this only guards old rows
	}
	return loc
}

// HistoryRetention is how long incidents and the audit log are kept: the history setting, or the
// total retention while it follows that (ADR-0007).
func (s Settings) HistoryRetention() time.Duration {
	days := s.TotalRetentionDays
	if s.HistoryRetentionDays != nil {
		days = *s.HistoryRetentionDays
	}
	return time.Duration(days) * 24 * time.Hour
}

// Validate checks every range of data-model.md.
func (s Settings) Validate() error {
	checks := []struct {
		field    string
		v        int64
		min, max int64
	}{
		{"raw_retention_days", s.RawRetentionDays, 1, 90},
		{"total_retention_days", s.TotalRetentionDays, s.RawRetentionDays, 1825},
		{"default_series_limit", s.DefaultSeriesLimit, 100, 1_000_000},
		{"query_timeout_s", s.QueryTimeoutS, 1, 600},
		{"query_max_samples", s.QueryMaxSamples, 100_000, 1_000_000_000},
		{"query_concurrency", s.QueryConcurrency, 1, 64},
		{"backup_keep", s.BackupKeep, 1, 365},
		{"check_retry_s", s.CheckRetryS, 5, 60},
		{"flap_changes", s.FlapChanges, 2, 50},
		{"flap_window_s", s.FlapWindowS, 60, 86400},
		{"flap_quiet_s", s.FlapQuietS, 60, 86400},
		{"reminder_critical_s", s.ReminderCriticalS, 300, 86400},
		{"reminder_high_s", s.ReminderHighS, 300, 86400},
		{"blip_count", s.BlipCount, 2, 1000},
		{"blip_window_s", s.BlipWindowS, 60, 86400},
		{"knowledge_draft_threshold_s", s.KnowledgeDraftThresholdS, 0, 86400},
		{"heartbeat_interval_s", s.HeartbeatIntervalS, 30, 86400},
		{"remote_write_series_cap", s.RemoteWriteSeriesCap, 100, 1_000_000},
	}
	for _, c := range checks {
		if c.v < c.min || c.v > c.max {
			return &RangeError{Field: c.field, Min: c.min, Max: c.max}
		}
	}
	if s.EscalationCount != 0 && (s.EscalationCount < 2 || s.EscalationCount > 50) {
		return &RangeError{Field: "escalation_count", Min: 2, Max: 50}
	}
	if s.EscalationWindowS < 3600 || s.EscalationWindowS > 2592000 {
		return &RangeError{Field: "escalation_window_s", Min: 3600, Max: 2592000}
	}
	if h := s.HistoryRetentionDays; h != nil && (*h < 30 || *h > 1825) {
		return &RangeError{Field: "history_retention_days", Min: 30, Max: 1825}
	}
	switch s.BackupFrequency {
	case "hourly", "daily", "weekly":
	default:
		return &ChoiceError{Field: "backup_frequency", Allowed: []string{"hourly", "daily", "weekly"}}
	}
	if !filepath.IsAbs(s.BackupDir) {
		return &ChoiceError{Field: "backup_dir", Allowed: []string{"an absolute path"}}
	}
	if s.PublicURL != "" {
		u, err := url.Parse(s.PublicURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
			return &ChoiceError{Field: "public_url", Allowed: []string{"an http:// or https:// address", "empty"}}
		}
	}
	if s.HeartbeatURL != "" {
		u, err := url.Parse(s.HeartbeatURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
			return &ChoiceError{Field: "heartbeat_url", Allowed: []string{"an http:// or https:// address with no user or password", "empty"}}
		}
	}
	if s.HeartbeatEnabled && s.HeartbeatURL == "" {
		return &ChoiceError{Field: "heartbeat_url", Allowed: []string{"an http:// or https:// address, required while the heartbeat is on"}}
	}
	if s.AgentURL != "" {
		u, err := url.Parse(s.AgentURL)
		if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery ||
			u.Fragment != "" || (u.Path != "" && u.Path != "/") {
			return &ChoiceError{Field: "agent_url", Allowed: []string{"an https:// address with no path, such as https://10.0.0.5:8443", "empty"}}
		}
	}
	if err := validateVantage(s.VantageHosts); err != nil {
		return err
	}
	switch s.SelfProfile {
	case "standard", "small":
	default:
		return &ChoiceError{Field: "self_profile", Allowed: []string{"standard", "small"}}
	}
	if s.Timezone != "" {
		if _, err := time.LoadLocation(s.Timezone); err != nil {
			return &ChoiceError{Field: "timezone", Allowed: []string{"an IANA time zone name, such as America/Sao_Paulo", "empty"}}
		}
	}
	switch s.BlipSeverity {
	case "critical", "high", "medium", "info":
	default:
		return &ChoiceError{Field: "blip_severity", Allowed: []string{"critical", "high", "medium", "info"}}
	}
	return nil
}

// MaxVantageHosts is how many hosts can be Epiak's path to the network.
const MaxVantageHosts = 8

// vantagePattern is a host name as the inventory allows it (internal/inventory namePattern).
var vantagePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,62}$`)

func validateVantage(hosts []string) error {
	allowed := []string{fmt.Sprintf("up to %d host names, each as in the host list", MaxVantageHosts), "empty"}
	if len(hosts) > MaxVantageHosts {
		return &ChoiceError{Field: "vantage_hosts", Allowed: allowed}
	}
	seen := map[string]bool{}
	for _, h := range hosts {
		if !vantagePattern.MatchString(h) || seen[h] {
			return &ChoiceError{Field: "vantage_hosts", Allowed: allowed}
		}
		seen[h] = true
	}
	return nil
}

func joinVantage(hosts []string) string { return strings.Join(hosts, ",") }

func splitVantage(s string) []string {
	if s == "" {
		return []string{}
	}
	return strings.Split(s, ",")
}

// Store reads and writes the settings row.
type Store struct {
	db        *db.DB
	clock     clock.Clock
	sealer    *secrets.Sealer
	defaultBk string // default backup directory, <data>/backups
	// OnZoneChange, when set, runs in the transaction that saves a different time zone, after it
	// is saved: what keeps a slot of a schedule must follow the zone.
	OnZoneChange func(ctx context.Context, tx *sql.Tx) error
}

// New returns a Store. defaultBackupDir is used while backup_dir is unset.
func New(database *db.DB, clk clock.Clock, sealer *secrets.Sealer, defaultBackupDir string) *Store {
	return &Store{db: database, clock: clk, sealer: sealer, defaultBk: defaultBackupDir}
}

// Get returns the current settings.
func (st *Store) Get(ctx context.Context) (Settings, error) {
	var s Settings
	var hist sql.NullInt64
	var dir sql.NullString
	var vantage string
	var hbSealed []byte
	err := st.db.Read().QueryRowContext(ctx, `SELECT raw_retention_days, total_retention_days, history_retention_days,
		default_series_limit, query_timeout_s, query_max_samples, query_concurrency, backup_enabled, backup_frequency,
		backup_keep, backup_dir, public_url, timezone, check_retry_s, flap_changes, flap_window_s, flap_quiet_s,
		reminder_critical_s, reminder_high_s, blip_count, blip_window_s, blip_severity, agent_auto_update,
		knowledge_draft_threshold_s, mcp_enabled, agent_url, vantage_hosts, self_profile, escalation_count,
		escalation_window_s, heartbeat_enabled,
		heartbeat_url, heartbeat_url_sealed, heartbeat_interval_s, remote_write_enabled, remote_write_series_cap, telegram_ack_linked_only, ports_probe, version
		FROM settings WHERE id = 1`).Scan(
		&s.RawRetentionDays, &s.TotalRetentionDays, &hist, &s.DefaultSeriesLimit, &s.QueryTimeoutS, &s.QueryMaxSamples,
		&s.QueryConcurrency, &s.BackupEnabled, &s.BackupFrequency, &s.BackupKeep, &dir, &s.PublicURL, &s.Timezone,
		&s.CheckRetryS, &s.FlapChanges, &s.FlapWindowS, &s.FlapQuietS, &s.ReminderCriticalS, &s.ReminderHighS,
		&s.BlipCount, &s.BlipWindowS, &s.BlipSeverity, &s.AgentAutoUpdate, &s.KnowledgeDraftThresholdS, &s.MCPEnabled, &s.AgentURL, &vantage, &s.SelfProfile,
		&s.EscalationCount, &s.EscalationWindowS,
		&s.HeartbeatEnabled, &s.HeartbeatURL, &hbSealed, &s.HeartbeatIntervalS, &s.RemoteWriteEnabled, &s.RemoteWriteSeriesCap, &s.TelegramAckLinkedOnly, &s.PortsProbe, &s.Version)
	if err != nil {
		return s, fmt.Errorf("settings: read: %w", err)
	}
	if len(hbSealed) > 0 { // the clear column holds an address only until SealHeartbeatURL moved it
		plain, err := st.sealer.Open(hbSealed, HeartbeatURLAD)
		if err != nil {
			return s, fmt.Errorf("settings: heartbeat address: %w", err)
		}
		s.HeartbeatURL = string(plain)
	}
	s.HasHeartbeatURL, s.HeartbeatHost = s.HeartbeatURL != "", hostOf(s.HeartbeatURL)
	s.VantageHosts = splitVantage(vantage)
	if hist.Valid {
		s.HistoryRetentionDays = &hist.Int64
	}
	s.BackupDir = st.defaultBk
	if dir.Valid && dir.String != "" {
		s.BackupDir = dir.String
	}
	return s, nil
}

// Update replaces the settings if their version is still next.Version, after validation.
func (st *Store) Update(ctx context.Context, next Settings) (Settings, error) {
	if err := st.db.Write(ctx, func(tx *sql.Tx) error { return st.UpdateTx(ctx, tx, next) }); err != nil {
		return Settings{}, err
	}
	return st.Get(ctx)
}

// UpdateTx is Update inside the caller's transaction, for imports that apply all or nothing.
func (st *Store) UpdateTx(ctx context.Context, tx *sql.Tx, next Settings) error {
	if err := next.Validate(); err != nil {
		return err
	}
	var dir any = next.BackupDir
	if next.BackupDir == st.defaultBk {
		dir = nil // keep following the data directory if it moves
	}
	var hist any
	if next.HistoryRetentionDays != nil {
		hist = *next.HistoryRetentionDays
	}
	hbSealed, err := st.sealHeartbeat(next.HeartbeatURL)
	if err != nil {
		return err
	}
	var zone string
	_ = tx.QueryRowContext(ctx, `SELECT timezone FROM settings WHERE id = 1`).Scan(&zone)
	res, err := tx.ExecContext(ctx, `UPDATE settings SET raw_retention_days = ?, total_retention_days = ?,
		history_retention_days = ?, default_series_limit = ?, query_timeout_s = ?, query_max_samples = ?,
		query_concurrency = ?, backup_enabled = ?, backup_frequency = ?, backup_keep = ?, backup_dir = ?,
		public_url = ?, timezone = ?, check_retry_s = ?, flap_changes = ?, flap_window_s = ?, flap_quiet_s = ?,
		reminder_critical_s = ?, reminder_high_s = ?, blip_count = ?, blip_window_s = ?, blip_severity = ?,
		agent_auto_update = ?, knowledge_draft_threshold_s = ?, mcp_enabled = ?, agent_url = ?, vantage_hosts = ?, self_profile = ?,
		escalation_count = ?, escalation_window_s = ?, heartbeat_enabled = ?, heartbeat_url = '', heartbeat_url_sealed = ?, heartbeat_interval_s = ?, remote_write_enabled = ?, remote_write_series_cap = ?, telegram_ack_linked_only = ?, ports_probe = ?, version = version + 1, updated_at = ?
		WHERE id = 1 AND version = ?`,
		next.RawRetentionDays, next.TotalRetentionDays, hist, next.DefaultSeriesLimit, next.QueryTimeoutS,
		next.QueryMaxSamples, next.QueryConcurrency, next.BackupEnabled, next.BackupFrequency, next.BackupKeep,
		dir, next.PublicURL, next.Timezone, next.CheckRetryS, next.FlapChanges, next.FlapWindowS, next.FlapQuietS,
		next.ReminderCriticalS, next.ReminderHighS, next.BlipCount, next.BlipWindowS, next.BlipSeverity,
		next.AgentAutoUpdate, next.KnowledgeDraftThresholdS, next.MCPEnabled, next.AgentURL, joinVantage(next.VantageHosts), next.SelfProfile,
		next.EscalationCount, next.EscalationWindowS, next.HeartbeatEnabled, hbSealed, next.HeartbeatIntervalS, next.RemoteWriteEnabled, next.RemoteWriteSeriesCap, next.TelegramAckLinkedOnly, next.PortsProbe, db.FormatTime(st.clock.Now()), next.Version)
	if err != nil {
		return fmt.Errorf("settings: update: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrVersionConflict
	}
	if zone != next.Timezone && st.OnZoneChange != nil {
		return st.OnZoneChange(ctx, tx)
	}
	return nil
}

// HeartbeatURLAD binds the sealed heartbeat address to its column (spec 082, E4).
var HeartbeatURLAD = []byte("settings/heartbeat_url")

// sealHeartbeat is the stored form of a heartbeat address: nil for none.
func (st *Store) sealHeartbeat(u string) ([]byte, error) {
	if u == "" {
		return nil, nil
	}
	return st.sealer.Seal([]byte(u), HeartbeatURLAD)
}

// SealHeartbeatURL moves a heartbeat address saved in clear by an older version (or restored from
// its backup) into the sealed column. The server calls it at every start; once moved, it does
// nothing.
func (st *Store) SealHeartbeatURL(ctx context.Context) error {
	return st.db.Write(ctx, func(tx *sql.Tx) error {
		var plain string
		if err := tx.QueryRowContext(ctx, `SELECT heartbeat_url FROM settings WHERE id = 1`).Scan(&plain); err != nil {
			return fmt.Errorf("settings: heartbeat address: %w", err)
		}
		if plain == "" {
			return nil
		}
		sealed, err := st.sealHeartbeat(plain)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE settings SET heartbeat_url = '', heartbeat_url_sealed = ? WHERE id = 1`, sealed)
		return err
	})
}

// hostOf is the scheme and host of an address, what answers show of the heartbeat's.
func hostOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || raw == "" {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

// BackupPasswordAD binds the sealed backup password to its column. Backups read it from a
// database copy before migrations, so it is exported.
var BackupPasswordAD = []byte("settings/backup_password")

// EnsureBackupPassword sets the automatic-backup password at first start: given (an unattended
// install), it is stored and never shown; otherwise a random one is generated, to be shown once.
// Once a password exists, it does nothing.
func (st *Store) EnsureBackupPassword(ctx context.Context, given string) error {
	return st.db.Write(ctx, func(tx *sql.Tx) error {
		var cur []byte
		if err := tx.QueryRowContext(ctx, `SELECT backup_password FROM settings WHERE id = 1`).Scan(&cur); err != nil {
			return fmt.Errorf("settings: backup password: %w", err)
		}
		if cur != nil {
			return nil
		}
		pw, shown := given, true
		if pw == "" {
			var err error
			if pw, err = generatePassword(); err != nil {
				return err
			}
			shown = false
		}
		sealed, err := st.sealer.Seal([]byte(pw), BackupPasswordAD)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE settings SET backup_password = ?, backup_password_shown = ? WHERE id = 1`, sealed, shown)
		return err
	})
}

// TakeBackupPasswordOnce returns the generated backup password the first time it is called and
// "" ever after (FR-022, constitution 1.0.1).
func (st *Store) TakeBackupPasswordOnce(ctx context.Context) (string, error) {
	var pw string
	err := st.db.Write(ctx, func(tx *sql.Tx) error {
		var sealed []byte
		var shown bool
		if err := tx.QueryRowContext(ctx, `SELECT backup_password, backup_password_shown FROM settings WHERE id = 1`).Scan(&sealed, &shown); err != nil {
			return err
		}
		if shown || sealed == nil {
			return nil
		}
		plain, err := st.sealer.Open(sealed, BackupPasswordAD)
		if err != nil {
			return err
		}
		pw = string(plain)
		_, err = tx.ExecContext(ctx, `UPDATE settings SET backup_password_shown = 1 WHERE id = 1`)
		return err
	})
	if err != nil {
		return "", fmt.Errorf("settings: backup password: %w", err)
	}
	return pw, nil
}

// SetBackupPassword replaces the automatic-backup password. It is never returned.
func (st *Store) SetBackupPassword(ctx context.Context, pw string) error {
	sealed, err := st.sealer.Seal([]byte(pw), BackupPasswordAD)
	if err != nil {
		return err
	}
	return st.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE settings SET backup_password = ?, backup_password_shown = 1,
			updated_at = ? WHERE id = 1`, sealed, db.FormatTime(st.clock.Now()))
		return err
	})
}

// BackupPassword returns the automatic-backup password, for the backup job only.
func (st *Store) BackupPassword(ctx context.Context) (string, error) {
	var sealed []byte
	if err := st.db.Read().QueryRowContext(ctx, `SELECT backup_password FROM settings WHERE id = 1`).Scan(&sealed); err != nil {
		return "", fmt.Errorf("settings: backup password: %w", err)
	}
	if sealed == nil {
		return "", errors.New("settings: no backup password set")
	}
	plain, err := st.sealer.Open(sealed, BackupPasswordAD)
	if err != nil {
		return "", fmt.Errorf("settings: backup password: %w", err)
	}
	return string(plain), nil
}

// generatePassword returns 24 random bytes as URL-safe text: 32 characters, easy to copy.
func generatePassword() (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("settings: generate password: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}
