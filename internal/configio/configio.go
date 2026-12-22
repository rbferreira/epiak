// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package configio exports the configuration as a YAML file and imports one, showing the
// difference first and applying it all or nothing (ADR-0007, spec 001 Story 5; research R13).
// The database stays the source of truth; the file is a snapshot.
package configio

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"

	"go.yaml.in/yaml/v3"

	"github.com/rbferreira/epiak/internal/ai"
	"github.com/rbferreira/epiak/internal/coolify"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/discovery"
	"github.com/rbferreira/epiak/internal/healthreport"
	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/notify"
	"github.com/rbferreira/epiak/internal/offsite"
	"github.com/rbferreira/epiak/internal/plugin"
	"github.com/rbferreira/epiak/internal/proxmox"
	"github.com/rbferreira/epiak/internal/settings"
	"github.com/rbferreira/epiak/internal/statuspages"
	"github.com/rbferreira/epiak/internal/study"
	"github.com/rbferreira/epiak/internal/targets"
	"github.com/rbferreira/epiak/internal/thresholds"
)

// File header values.
const (
	APIVersion = "epiak/v1"
	Kind       = "Configuration"
)

// Errors for the API layer.
var (
	ErrBadFile    = errors.New("configio: not a valid Epiak configuration file")
	ErrStaleDiff  = errors.New("configio: the configuration changed since the preview")
	ErrNoSecret   = errors.New("configio: a new target needs its secret")
	ErrValidation = errors.New("configio: invalid object")
)

// File is the YAML document.
type File struct {
	APIVersion string             `yaml:"apiVersion"`
	Kind       string             `yaml:"kind"`
	Settings   *FileSettings      `yaml:"settings,omitempty"`
	Targets    map[string]*Target `yaml:"targets"`

	// Spec 002.
	Hosts       map[string]*FileHost      `yaml:"hosts,omitempty"`
	Checks      map[string]*FileCheck     `yaml:"checks,omitempty"` // standalone checks
	Thresholds  map[string]*FileThreshold `yaml:"thresholds,omitempty"`
	Maintenance []FileWindow              `yaml:"maintenance,omitempty"`
	Channels    map[string]*FileChannel   `yaml:"channels,omitempty"`

	// Spec 062: alert rules written in PromQL, by name.
	Rules map[string]*FileRule `yaml:"rules,omitempty"`

	// Spec 005.
	ProxmoxClusters map[string]*FileCluster `yaml:"proxmox_clusters,omitempty"`
	// Spec 012: Coolify instances. The token is a placeholder, as the Proxmox VE token is.
	CoolifyInstances map[string]*FileCoolify `yaml:"coolify_instances,omitempty"`

	// Spec 067: the configuration of installed plugins. Modules are not in the file; secrets are placeholders.
	Plugins map[string]*FilePlugin `yaml:"plugins,omitempty"`

	// Spec 010.
	AI *FileAI `yaml:"ai,omitempty"`

	// Spec 040: where finished backups are copied; the secret is a placeholder.
	BackupOffsite *FileOffsite `yaml:"backup_offsite,omitempty"`

	// Spec 065: network discovery, the settings and the registered ranges.
	Discovery *FileDiscovery `yaml:"discovery,omitempty"`
	// Spec 055: public status pages, keyed by name; no link secret is ever in the file.
	StatusPages map[string]*FileStatusPage `yaml:"status_pages,omitempty"`

	// Spec 021: the colour of a label, keyed "key=value"; the value is a palette name.
	LabelColors map[string]string `yaml:"label_colors,omitempty"`

	// Spec 044: the health report and the weekly check-up; left out while both are off.
	HealthReport *FileHealthReport `yaml:"health_report,omitempty"`
	// Spec 115: the agent's learning mode; left out while it is as a new installation has it.
	AgentLearning *FileLearning `yaml:"agent_learning,omitempty"`
	// Spec 060: routing rules (in order) and on-call schedules (by name).
	Routing *FileRouting `yaml:"routing,omitempty"`
}

// FileRouting is the notification routing: the rules, first match wins, and the schedules they use.
type FileRouting struct {
	Rules     []notify.Rule               `yaml:"rules,omitempty"`
	Schedules map[string]*notify.Schedule `yaml:"schedules,omitempty"`
}

// FileSettings are the exported settings. The backup directory and password stay out: one is
// specific to the machine, the other a secret.
type FileSettings struct {
	RawRetentionDays     *int64  `yaml:"raw_retention_days,omitempty"`
	TotalRetentionDays   *int64  `yaml:"total_retention_days,omitempty"`
	HistoryRetentionDays *int64  `yaml:"history_retention_days,omitempty"`
	DefaultSeriesLimit   *int64  `yaml:"default_series_limit,omitempty"`
	QueryTimeoutS        *int64  `yaml:"query_timeout_s,omitempty"`
	QueryMaxSamples      *int64  `yaml:"query_max_samples,omitempty"`
	QueryConcurrency     *int64  `yaml:"query_concurrency,omitempty"`
	BackupEnabled        *bool   `yaml:"backup_enabled,omitempty"`
	BackupFrequency      *string `yaml:"backup_frequency,omitempty"`
	BackupKeep           *int64  `yaml:"backup_keep,omitempty"`
	// Spec 002.
	PublicURL         *string `yaml:"public_url,omitempty"`
	AgentURL          *string `yaml:"agent_url,omitempty"` // spec 011
	Timezone          *string `yaml:"timezone,omitempty"`
	CheckRetryS       *int64  `yaml:"check_retry_s,omitempty"`
	FlapChanges       *int64  `yaml:"flap_changes,omitempty"`
	FlapWindowS       *int64  `yaml:"flap_window_s,omitempty"`
	FlapQuietS        *int64  `yaml:"flap_quiet_s,omitempty"`
	ReminderCriticalS *int64  `yaml:"reminder_critical_s,omitempty"`
	ReminderHighS     *int64  `yaml:"reminder_high_s,omitempty"`
	BlipCount         *int64  `yaml:"blip_count,omitempty"`
	BlipWindowS       *int64  `yaml:"blip_window_s,omitempty"`
	BlipSeverity      *string `yaml:"blip_severity,omitempty"`
	// Spec 042.
	EscalationCount   *int64 `yaml:"escalation_count,omitempty"`
	EscalationWindowS *int64 `yaml:"escalation_window_s,omitempty"`
	// Spec 003.
	AgentAutoUpdate *bool `yaml:"agent_auto_update,omitempty"`
	// Spec 009.
	KnowledgeDraftThresholdS *int64 `yaml:"knowledge_draft_threshold_s,omitempty"`
	// Spec 010.
	MCPEnabled *bool `yaml:"mcp_enabled,omitempty"`
	// Spec 019.
	VantageHosts *[]string `yaml:"vantage_hosts,omitempty"`
	// Spec 038.
	SelfProfile *string `yaml:"self_profile,omitempty"`
	// Spec 046: the URL is exported without credentials.
	HeartbeatEnabled   *bool   `yaml:"heartbeat_enabled,omitempty"`
	HeartbeatURL       *Secret `yaml:"heartbeat_url,omitempty"` // a placeholder in an export (spec 082, E4)
	HeartbeatIntervalS *int64  `yaml:"heartbeat_interval_s,omitempty"`
	// Spec 058.
	RemoteWriteEnabled   *bool  `yaml:"remote_write_enabled,omitempty"`
	RemoteWriteSeriesCap *int64 `yaml:"remote_write_series_cap,omitempty"`
	// Spec 061.
	TelegramAckLinkedOnly *bool `yaml:"telegram_ack_linked_only,omitempty"`
	// Spec 087, part 2.
	PortsProbe *bool `yaml:"ports_probe,omitempty"`
}

// Target is one exported target, keyed by name in the file.
type Target struct {
	URL         string            `yaml:"url"`
	IntervalS   int64             `yaml:"interval_s,omitempty"`
	TimeoutS    int64             `yaml:"timeout_s,omitempty"`
	Labels      map[string]string `yaml:"labels,omitempty"`
	SeriesLimit *int64            `yaml:"series_limit,omitempty"`
	Filter      *targets.Filter   `yaml:"filter,omitempty"`
	Auth        *Auth             `yaml:"auth,omitempty"`
	TLS         *targets.TLS      `yaml:"tls,omitempty"`
	Enabled     *bool             `yaml:"enabled,omitempty"`
	Host        string            `yaml:"host,omitempty"`
	ConfirmS    *int64            `yaml:"confirm_s,omitempty"`
}

// Auth is a target's authentication. Secret is either a placeholder ({secret: <name>}), which
// keeps the stored value, or the value itself, which replaces it.
type Auth struct {
	Kind     string `yaml:"kind"`
	Username string `yaml:"username,omitempty"`
	Secret   Secret `yaml:"secret,omitempty"`
}

// Secret is a write-only value in the file (Principle VI).
type Secret struct {
	Placeholder string // name of the stored secret it stands for
	Value       string // a new value given in the file
}

// IsZero lets yaml omit an empty secret.
func (s Secret) IsZero() bool { return s.Placeholder == "" && s.Value == "" }

// MarshalYAML writes a placeholder, never a value.
func (s Secret) MarshalYAML() (any, error) {
	if s.Placeholder == "" {
		return nil, nil
	}
	return map[string]string{"secret": s.Placeholder}, nil
}

// UnmarshalYAML accepts {secret: <name>} or a plain string.
func (s *Secret) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode {
		return n.Decode(&s.Value)
	}
	var m map[string]string
	if err := n.Decode(&m); err != nil {
		return err
	}
	s.Placeholder = m["secret"]
	return nil
}

// Service exports and imports. The spec 002 stores are optional: without them, the file has
// only settings and targets.
type Service struct {
	DB       *db.DB
	Targets  *targets.Store
	Settings *settings.Store

	Inventory  *inventory.Store
	Windows    *inventory.Windows
	Thresholds *thresholds.Store
	Channels   *notify.Store

	Proxmox     *proxmox.Store     // spec 005; nil leaves clusters out of the file
	Coolify     *coolify.Store     // spec 012; nil leaves Coolify instances out of the file
	Plugins     *plugin.Store      // spec 067; nil leaves plugins out of the file
	AI          *ai.Store          // spec 010; nil leaves the AI provider out of the file
	Offsite     *offsite.Store     // spec 040; nil leaves the off-site backup target out of the file
	StatusPages *statuspages.Store // spec 055; nil leaves the status pages out of the file
	// HealthReport is the health report's settings (spec 044); nil leaves them out of the file.
	HealthReport *healthreport.Store
	// Learning is the learning mode's settings (spec 115); nil leaves them out of the file.
	Learning *study.LearningStore

	Discovery *discovery.Store // spec 065; nil leaves discovery out of the file
	// HostPackages are the packages a host's own source can be given (spec 005): "linux".
	HostPackages []string
}

func placeholder(name string) string { return "targets/" + name + "/auth" }

// fromTarget is the file form of a stored target.
func fromTarget(t targets.Target) *Target {
	out := &Target{URL: t.URL, IntervalS: t.IntervalS, TimeoutS: t.TimeoutS, SeriesLimit: t.SeriesLimit}
	if len(t.Labels) > 0 {
		out.Labels = t.Labels
	}
	if t.Filter.Mode != "none" {
		f := t.Filter
		out.Filter = &f
	}
	if t.Auth.Kind != "none" {
		out.Auth = &Auth{Kind: t.Auth.Kind, Username: t.Auth.Username}
		if t.Auth.HasSecret {
			out.Auth.Secret = Secret{Placeholder: placeholder(t.Name)}
		}
	}
	if t.TLS.CAPEM != "" || t.TLS.SkipVerify {
		tls := t.TLS
		out.TLS = &tls
	}
	if !t.Enabled {
		disabled := false
		out.Enabled = &disabled
	}
	out.Host = t.Host
	if t.ConfirmS != targets.DefaultConfirmS {
		c := t.ConfirmS
		out.ConfirmS = &c
	}
	return out
}

// Export writes the current configuration as YAML: no users, no history, no secret values.
func (s *Service) Export(ctx context.Context) ([]byte, error) {
	f, err := s.current(ctx)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(f); err != nil {
		return nil, fmt.Errorf("configio: export: %w", err)
	}
	return buf.Bytes(), nil
}

// heartbeatPlaceholder stands for the stored heartbeat address in a file.
const heartbeatPlaceholder = "settings/heartbeat_url"

func (s *Service) current(ctx context.Context) (*File, error) {
	set, err := s.Settings.Get(ctx)
	if err != nil {
		return nil, err
	}
	var hbURL *Secret // the address is a secret: only its placeholder is exported (spec 082, E4)
	if set.HeartbeatURL != "" {
		hbURL = &Secret{Placeholder: heartbeatPlaceholder}
	}
	ts, err := s.Targets.List(ctx)
	if err != nil {
		return nil, err
	}
	f := &File{APIVersion: APIVersion, Kind: Kind, Targets: map[string]*Target{}, Settings: &FileSettings{
		RawRetentionDays: &set.RawRetentionDays, TotalRetentionDays: &set.TotalRetentionDays,
		HistoryRetentionDays: historyDays(set.HistoryRetentionDays), DefaultSeriesLimit: &set.DefaultSeriesLimit,
		QueryTimeoutS: &set.QueryTimeoutS, QueryMaxSamples: &set.QueryMaxSamples, QueryConcurrency: &set.QueryConcurrency,
		BackupEnabled: &set.BackupEnabled, BackupFrequency: &set.BackupFrequency, BackupKeep: &set.BackupKeep,
		PublicURL: &set.PublicURL, AgentURL: &set.AgentURL, Timezone: &set.Timezone, CheckRetryS: &set.CheckRetryS, FlapChanges: &set.FlapChanges,
		FlapWindowS: &set.FlapWindowS, FlapQuietS: &set.FlapQuietS, ReminderCriticalS: &set.ReminderCriticalS,
		ReminderHighS: &set.ReminderHighS, BlipCount: &set.BlipCount, BlipWindowS: &set.BlipWindowS,
		BlipSeverity: &set.BlipSeverity, AgentAutoUpdate: &set.AgentAutoUpdate, MCPEnabled: &set.MCPEnabled,
		KnowledgeDraftThresholdS: &set.KnowledgeDraftThresholdS, VantageHosts: &set.VantageHosts,
		SelfProfile: &set.SelfProfile, EscalationCount: &set.EscalationCount, EscalationWindowS: &set.EscalationWindowS,
		HeartbeatEnabled: &set.HeartbeatEnabled, HeartbeatURL: hbURL, HeartbeatIntervalS: &set.HeartbeatIntervalS,
		RemoteWriteEnabled: &set.RemoteWriteEnabled, RemoteWriteSeriesCap: &set.RemoteWriteSeriesCap,
		TelegramAckLinkedOnly: &set.TelegramAckLinkedOnly, PortsProbe: &set.PortsProbe,
	}}
	for _, t := range ts {
		f.Targets[t.Name] = fromTarget(t)
	}
	if err := s.currentMonitoring(ctx, f); err != nil {
		return nil, err
	}
	if err := s.currentClusters(ctx, f); err != nil {
		return nil, err
	}
	if err := s.currentCoolify(ctx, f); err != nil {
		return nil, err
	}
	if err := s.currentPlugins(ctx, f); err != nil {
		return nil, err
	}
	if err := s.currentRules(ctx, f); err != nil {
		return nil, err
	}
	if err := s.currentAI(ctx, f); err != nil {
		return nil, err
	}
	if err := s.currentOffsite(ctx, f); err != nil {
		return nil, err
	}
	if err := s.currentDiscovery(ctx, f); err != nil {
		return nil, err
	}
	if err := s.currentHealthReport(ctx, f); err != nil {
		return nil, err
	}
	if err := s.currentLearning(ctx, f); err != nil {
		return nil, err
	}
	if err := s.currentStatusPages(ctx, f); err != nil {
		return nil, err
	}
	return f, nil
}

// Change is one object an import adds, changes or removes.
type Change struct {
	Kind   string   `json:"kind"` // settings, target, host, check, threshold, maintenance or channel
	Name   string   `json:"name"`
	Fields []string `json:"fields,omitempty"` // for changes: what differs
}

// Diff is what an import would do. Hash identifies it, so applying checks that nothing changed
// in between.
type Diff struct {
	Added          []Change `json:"added"`
	Changed        []Change `json:"changed"`
	Removed        []Change `json:"removed"`
	MissingSecrets []string `json:"missing_secrets"`
	Hash           string   `json:"diff_hash"`
}

// parse reads a file strictly: unknown fields are errors, so typos are reported, not ignored.
func parse(raw []byte) (*File, error) {
	var f File
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	if err := dec.Decode(&f); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrBadFile, err)
	}
	if f.APIVersion != APIVersion || f.Kind != Kind {
		return nil, fmt.Errorf("%w: expected apiVersion %s and kind %s", ErrBadFile, APIVersion, Kind)
	}
	if f.Targets == nil {
		f.Targets = map[string]*Target{}
	}
	return &f, nil
}

// plan is a validated import: the diff, and the writes that carry it out.
type plan struct {
	diff     Diff
	settings *settings.Settings
	creates  []targetWrite
	updates  []targetWrite
	deletes  []targets.Target

	ops      []op             // spec 002 writes, in order
	versions map[string]int64 // versions the plan was computed against, for the hash
	reload   bool             // the monitoring configuration changes
}

type targetWrite struct {
	t      targets.Target
	secret string
}

// Preview computes what importing raw would do. Nothing changes.
func (s *Service) Preview(ctx context.Context, raw []byte, removeMissing bool) (Diff, error) {
	p, err := s.plan(ctx, raw, removeMissing)
	if err != nil {
		return Diff{}, err
	}
	return p.diff, nil
}

func (s *Service) plan(ctx context.Context, raw []byte, removeMissing bool) (*plan, error) {
	in, err := parse(raw)
	if err != nil {
		return nil, err
	}
	cur, err := s.current(ctx)
	if err != nil {
		return nil, err
	}
	stored, err := s.Targets.List(ctx)
	if err != nil {
		return nil, err
	}
	byName := map[string]targets.Target{}
	for _, t := range stored {
		byName[t.Name] = t
	}
	p := &plan{diff: Diff{Added: []Change{}, Changed: []Change{}, Removed: []Change{}, MissingSecrets: []string{}},
		versions: map[string]int64{}}
	for _, t := range stored {
		p.versions["target:"+t.Name] = t.Version
	}

	if in.Settings != nil {
		set, err := s.Settings.Get(ctx)
		if err != nil {
			return nil, err
		}
		next, fields := applySettings(set, *in.Settings)
		if len(fields) > 0 {
			if err := next.Validate(); err != nil {
				return nil, err
			}
			p.settings = &next
			p.diff.Changed = append(p.diff.Changed, Change{Kind: "settings", Name: "settings", Fields: fields})
		}
	}

	names := sortedKeys(in.Targets)
	for _, name := range names {
		ft := in.Targets[name]
		old, exists := byName[name]
		t := toTarget(name, ft, old, exists)
		secret := ""
		if ft.Auth != nil {
			secret = ft.Auth.Secret.Value
		}
		if err := targets.Validate(&t, secret, exists && old.Auth.HasSecret); err != nil {
			var fe *targets.FieldError
			if errors.As(err, &fe) && fe.Code == "auth_incomplete" {
				p.diff.MissingSecrets = append(p.diff.MissingSecrets, placeholder(name))
				continue
			}
			return nil, fmt.Errorf("%w: target %s: %w", ErrValidation, name, err)
		}
		if !exists {
			p.creates = append(p.creates, targetWrite{t, secret})
			p.diff.Added = append(p.diff.Added, Change{Kind: "target", Name: name})
			continue
		}
		fields := diffFields(cur.Targets[name], fromTarget(t), secret != "")
		if len(fields) > 0 {
			t.Version = old.Version
			p.updates = append(p.updates, targetWrite{t, secret})
			p.diff.Changed = append(p.diff.Changed, Change{Kind: "target", Name: name, Fields: fields})
		}
	}
	if removeMissing {
		for _, t := range stored {
			if _, ok := in.Targets[t.Name]; !ok {
				p.deletes = append(p.deletes, t)
				p.diff.Removed = append(p.diff.Removed, Change{Kind: "target", Name: t.Name})
			}
		}
	}
	if err := s.planClusters(ctx, in, cur, p, removeMissing); err != nil {
		return nil, err
	}
	if err := s.planCoolify(ctx, in, cur, p, removeMissing); err != nil {
		return nil, err
	}
	if err := s.planPlugins(ctx, in, cur, p); err != nil {
		return nil, err
	}
	if err := s.planRules(ctx, in, cur, p, removeMissing); err != nil {
		return nil, err
	}
	if err := s.planAI(ctx, in, cur, p, removeMissing); err != nil {
		return nil, err
	}
	if err := s.planOffsite(ctx, in, cur, p, removeMissing); err != nil {
		return nil, err
	}
	if err := s.planDiscovery(ctx, in, cur, p, removeMissing); err != nil {
		return nil, err
	}
	if err := s.planMonitoring(ctx, in, cur, p, removeMissing); err != nil {
		var fe *inventory.FieldError
		var ce *inventory.CycleError
		if errors.As(err, &fe) || errors.As(err, &ce) {
			return nil, fmt.Errorf("%w: %w", ErrValidation, err)
		}
		return nil, err
	}
	if err := s.planHealthReport(ctx, in, cur, p, removeMissing); err != nil { // after the channels it may name
		return nil, err
	}
	if err := s.planStatusPages(ctx, in, cur, p, removeMissing); err != nil { // after the checks it may name
		return nil, err
	}
	if err := s.planLearning(ctx, in, p, removeMissing); err != nil {
		return nil, err
	}
	p.diff.Hash = hashDiff(p.diff, p.versions)
	return p, nil
}

// Apply imports raw if its difference still has hash: all of it in one transaction, or nothing.
func (s *Service) Apply(ctx context.Context, raw []byte, removeMissing bool, hash string) (Diff, error) {
	p, err := s.plan(ctx, raw, removeMissing)
	if err != nil {
		return Diff{}, err
	}
	if p.diff.Hash != hash {
		return Diff{}, ErrStaleDiff
	}
	if len(p.diff.MissingSecrets) > 0 {
		return Diff{}, ErrNoSecret
	}
	err = s.DB.Write(ctx, func(tx *sql.Tx) error {
		if p.settings != nil {
			if err := s.Settings.UpdateTx(ctx, tx, *p.settings); err != nil {
				return err
			}
		}
		// Hosts and checks first: targets may be attached to hosts the file adds.
		ids := map[string]int64{}
		for _, o := range p.ops {
			if err := o(ctx, tx, ids); err != nil {
				var fe *inventory.FieldError
				var ce *inventory.CycleError
				var ne *notify.FieldError
				if errors.As(err, &fe) || errors.As(err, &ce) || errors.As(err, &ne) {
					return fmt.Errorf("%w: %w", ErrValidation, err)
				}
				return err
			}
		}
		for _, w := range p.creates {
			if err := s.Targets.CreateTx(ctx, tx, w.t, w.secret); err != nil {
				return err
			}
		}
		for _, w := range p.updates {
			if err := s.Targets.UpdateTx(ctx, tx, w.t, w.secret); err != nil {
				return err
			}
		}
		for _, t := range p.deletes {
			if err := s.Targets.DeleteTx(ctx, tx, t.Name, t.Version); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return Diff{}, err
	}
	if s.Discovery != nil {
		_ = s.Discovery.RefreshExclusions(ctx) // the scans that run read the list as it is now
	}
	if p.reload && s.Windows != nil {
		if err := s.Windows.Load(ctx); err != nil {
			return p.diff, err
		}
	}
	return p.diff, nil
}

// toTarget builds the target a file entry describes, keeping the stored secret's presence.
func toTarget(name string, ft *Target, old targets.Target, exists bool) targets.Target {
	t := targets.Target{Name: name, URL: ft.URL, IntervalS: ft.IntervalS, TimeoutS: ft.TimeoutS,
		Labels: ft.Labels, SeriesLimit: ft.SeriesLimit, Enabled: true}
	if ft.Filter != nil {
		t.Filter = *ft.Filter
	}
	if ft.Auth != nil {
		t.Auth = targets.Auth{Kind: ft.Auth.Kind, Username: ft.Auth.Username, HasSecret: exists && old.Auth.HasSecret}
	}
	if ft.TLS != nil {
		t.TLS = *ft.TLS
	}
	if ft.Enabled != nil {
		t.Enabled = *ft.Enabled
	}
	t.Host, t.ConfirmS = ft.Host, targets.DefaultConfirmS
	if ft.ConfirmS != nil {
		t.ConfirmS = *ft.ConfirmS
	}
	return t
}

// historyDays is the history retention as the file writes it: 0 for "follow the total retention",
// so an export always says it and an import tells it from a file that leaves it out (#371).
func historyDays(v *int64) *int64 {
	if v == nil {
		zero := int64(0)
		return &zero
	}
	return v
}

func applySettings(cur settings.Settings, f FileSettings) (settings.Settings, []string) {
	var fields []string
	setInt := func(name string, dst *int64, src *int64) {
		if src != nil && *src != *dst {
			*dst = *src
			fields = append(fields, name)
		}
	}
	setInt("raw_retention_days", &cur.RawRetentionDays, f.RawRetentionDays)
	setInt("total_retention_days", &cur.TotalRetentionDays, f.TotalRetentionDays)
	setInt("default_series_limit", &cur.DefaultSeriesLimit, f.DefaultSeriesLimit)
	setInt("query_timeout_s", &cur.QueryTimeoutS, f.QueryTimeoutS)
	setInt("query_max_samples", &cur.QueryMaxSamples, f.QueryMaxSamples)
	setInt("query_concurrency", &cur.QueryConcurrency, f.QueryConcurrency)
	setInt("backup_keep", &cur.BackupKeep, f.BackupKeep)
	setInt("check_retry_s", &cur.CheckRetryS, f.CheckRetryS)
	setInt("flap_changes", &cur.FlapChanges, f.FlapChanges)
	setInt("flap_window_s", &cur.FlapWindowS, f.FlapWindowS)
	setInt("flap_quiet_s", &cur.FlapQuietS, f.FlapQuietS)
	setInt("reminder_critical_s", &cur.ReminderCriticalS, f.ReminderCriticalS)
	setInt("reminder_high_s", &cur.ReminderHighS, f.ReminderHighS)
	setInt("blip_count", &cur.BlipCount, f.BlipCount)
	setInt("blip_window_s", &cur.BlipWindowS, f.BlipWindowS)
	setInt("escalation_count", &cur.EscalationCount, f.EscalationCount)
	setInt("escalation_window_s", &cur.EscalationWindowS, f.EscalationWindowS)
	setInt("knowledge_draft_threshold_s", &cur.KnowledgeDraftThresholdS, f.KnowledgeDraftThresholdS)
	setInt("remote_write_series_cap", &cur.RemoteWriteSeriesCap, f.RemoteWriteSeriesCap)
	setString := func(name string, dst *string, src *string) {
		if src != nil && *src != *dst {
			*dst = *src
			fields = append(fields, name)
		}
	}
	setString("public_url", &cur.PublicURL, f.PublicURL)
	setString("agent_url", &cur.AgentURL, f.AgentURL)
	setString("timezone", &cur.Timezone, f.Timezone)
	setString("blip_severity", &cur.BlipSeverity, f.BlipSeverity)
	setString("self_profile", &cur.SelfProfile, f.SelfProfile)
	if f.HeartbeatURL != nil && f.HeartbeatURL.Placeholder == "" && f.HeartbeatURL.Value != cur.HeartbeatURL {
		cur.HeartbeatURL = f.HeartbeatURL.Value // a placeholder keeps the stored address
		fields = append(fields, "heartbeat_url")
	}
	setInt("heartbeat_interval_s", &cur.HeartbeatIntervalS, f.HeartbeatIntervalS)
	if f.HeartbeatEnabled != nil && *f.HeartbeatEnabled != cur.HeartbeatEnabled {
		cur.HeartbeatEnabled = *f.HeartbeatEnabled
		fields = append(fields, "heartbeat_enabled")
	}
	if f.VantageHosts != nil && !slices.Equal(*f.VantageHosts, cur.VantageHosts) {
		cur.VantageHosts = *f.VantageHosts
		fields = append(fields, "vantage_hosts")
	}
	// Missing changes nothing, as every other setting; 0 is "follow the total retention" (#371).
	if f.HistoryRetentionDays != nil {
		var next *int64
		if v := *f.HistoryRetentionDays; v != 0 {
			next = &v
		}
		if !reflect.DeepEqual(cur.HistoryRetentionDays, next) {
			cur.HistoryRetentionDays = next
			fields = append(fields, "history_retention_days")
		}
	}
	if f.BackupEnabled != nil && *f.BackupEnabled != cur.BackupEnabled {
		cur.BackupEnabled = *f.BackupEnabled
		fields = append(fields, "backup_enabled")
	}
	if f.AgentAutoUpdate != nil && *f.AgentAutoUpdate != cur.AgentAutoUpdate {
		cur.AgentAutoUpdate = *f.AgentAutoUpdate
		fields = append(fields, "agent_auto_update")
	}
	if f.MCPEnabled != nil && *f.MCPEnabled != cur.MCPEnabled {
		cur.MCPEnabled = *f.MCPEnabled
		fields = append(fields, "mcp_enabled")
	}
	if f.RemoteWriteEnabled != nil && *f.RemoteWriteEnabled != cur.RemoteWriteEnabled {
		cur.RemoteWriteEnabled = *f.RemoteWriteEnabled
		fields = append(fields, "remote_write_enabled")
	}
	if f.TelegramAckLinkedOnly != nil && *f.TelegramAckLinkedOnly != cur.TelegramAckLinkedOnly {
		cur.TelegramAckLinkedOnly = *f.TelegramAckLinkedOnly
		fields = append(fields, "telegram_ack_linked_only")
	}
	if f.PortsProbe != nil && *f.PortsProbe != cur.PortsProbe {
		cur.PortsProbe = *f.PortsProbe
		fields = append(fields, "ports_probe")
	}
	if f.BackupFrequency != nil && *f.BackupFrequency != cur.BackupFrequency {
		cur.BackupFrequency = *f.BackupFrequency
		fields = append(fields, "backup_frequency")
	}
	return cur, fields
}

// diffFields lists the fields of a target that differ, in a fixed order. A new secret value
// counts as a change of auth.
func diffFields(a, b *Target, newSecret bool) []string {
	var out []string
	cmp := []struct {
		name string
		x, y any
	}{
		{"url", a.URL, b.URL}, {"interval_s", a.IntervalS, b.IntervalS}, {"timeout_s", a.TimeoutS, b.TimeoutS},
		{"labels", a.Labels, b.Labels}, {"series_limit", a.SeriesLimit, b.SeriesLimit}, {"filter", a.Filter, b.Filter},
		{"auth", authShape(a.Auth), authShape(b.Auth)}, {"tls", a.TLS, b.TLS}, {"enabled", a.Enabled, b.Enabled},
		{"host", a.Host, b.Host}, {"confirm_s", a.ConfirmS, b.ConfirmS},
	}
	for _, c := range cmp {
		if !reflect.DeepEqual(c.x, c.y) {
			out = append(out, c.name)
		}
	}
	if newSecret && !slices.Contains(out, "auth") {
		out = append(out, "auth")
	}
	return out
}

// authShape compares authentication without the secret, which the file never carries.
func authShape(a *Auth) [2]string {
	if a == nil {
		return [2]string{"none", ""}
	}
	return [2]string{a.Kind, a.Username}
}

// hashDiff fingerprints the difference and the versions it was computed against.
func hashDiff(d Diff, versions map[string]int64) string {
	raw, _ := json.Marshal(struct {
		Added, Changed, Removed []Change
		Missing                 []string
		Versions                map[string]int64
	}{d.Added, d.Changed, d.Removed, d.MissingSecrets, versions})
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
