// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package configio

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/notify"
	"github.com/rbferreira/epiak/internal/secrets"
	"github.com/rbferreira/epiak/internal/thresholds"
)

// Spec 002 configuration in the file: hosts with their checks, standalone checks, threshold
// adjustments, maintenance windows and notification channels. Secrets are placeholders, as for
// targets (Principle VI).

// FileHost is a host and its checks.
type FileHost struct {
	Address   string                `yaml:"address"`
	Labels    map[string]string     `yaml:"labels,omitempty"`
	DependsOn []string              `yaml:"depends_on,omitempty"`
	HostCheck string                `yaml:"host_check,omitempty"`
	Checks    map[string]*FileCheck `yaml:"checks"` // always written: absent means the default ping (FR-002)
	// Package is an administrator's choice (spec 005, research R13): a package's id, or "none".
	// Absent, Epiak chooses.
	Package string `yaml:"package,omitempty"`
	// Spec 020: the host is not monitored; its guest is expected to be off.
	Disabled      bool `yaml:"disabled,omitempty"`
	StoppedNormal bool `yaml:"stopped_normal,omitempty"`
}

// FileCheck is a check, on a host or standalone.
type FileCheck struct {
	Type         string           `yaml:"type"`
	Params       inventory.Params `yaml:"params,omitempty"`
	Secret       Secret           `yaml:"secret,omitempty"`
	IntervalS    int64            `yaml:"interval_s,omitempty"`
	TimeoutS     int64            `yaml:"timeout_s,omitempty"`
	ConfirmS     *int64           `yaml:"confirm_s,omitempty"`
	RecoverS     int64            `yaml:"recover_s,omitempty"`
	Severity     string           `yaml:"severity,omitempty"`
	Flapping     *bool            `yaml:"flapping,omitempty"`
	MicroOutages *bool            `yaml:"micro_outages,omitempty"`
	Reminders    *bool            `yaml:"reminders,omitempty"`
	DependsOn    []string         `yaml:"depends_on,omitempty"`
	Enabled      *bool            `yaml:"enabled,omitempty"`
	// Spec 092: where it runs from ("server", "agent:<host>") and the rule; absent: the server alone.
	Vantages    []string `yaml:"vantages,omitempty"`
	VantageRule string   `yaml:"vantage_rule,omitempty"`
}

// FileThreshold adjusts a threshold shipped by a package, keyed "package/name".
type FileThreshold struct {
	Value    *float64 `yaml:"value,omitempty"`
	ForS     *int64   `yaml:"for_s,omitempty"`
	Margin   *float64 `yaml:"margin,omitempty"`
	Severity string   `yaml:"severity,omitempty"`
	Enabled  *bool    `yaml:"enabled,omitempty"`
	// Hosts are hosts' own values (spec 005, FR-005), by host name. For a threshold in the file,
	// they are all of its hosts' values: a host left out goes back to the threshold's.
	Hosts map[string]*FileOverride `yaml:"hosts,omitempty"`
}

// FileOverride is a host's own values for a threshold; absent fields keep the threshold's.
type FileOverride struct {
	Value    *float64 `yaml:"value,omitempty"`
	ForS     *int64   `yaml:"for_s,omitempty"`
	Margin   *float64 `yaml:"margin,omitempty"`
	Severity string   `yaml:"severity,omitempty"`
	Enabled  *bool    `yaml:"enabled,omitempty"`
}

// FileWindow is a maintenance window. Object names a host (host:<name>) or a check by its host
// and name (check:<host>/<name>, or check:<name> when standalone), since ids differ between
// installations.
type FileWindow struct {
	Object     string     `yaml:"object"`
	Kind       string     `yaml:"kind"`
	StartsAt   *time.Time `yaml:"starts_at,omitempty"`
	EndsAt     *time.Time `yaml:"ends_at,omitempty"`
	Weekdays   []string   `yaml:"weekdays,omitempty"`
	MonthDay   int        `yaml:"month_day,omitempty"`
	MonthWeek  int        `yaml:"month_week,omitempty"`
	MonthWday  string     `yaml:"month_weekday,omitempty"`
	Cron       string     `yaml:"cron,omitempty"`
	LocalStart string     `yaml:"local_start,omitempty"`
	DurationS  int64      `yaml:"duration_s,omitempty"`
	Note       string     `yaml:"note,omitempty"`
}

// FileChannel is a notification channel. A webhook's secret is never in the file: a new webhook
// gets a generated one, which the administrator reads by regenerating it.
type FileChannel struct {
	Kind      string            `yaml:"kind"`
	Language  string            `yaml:"language,omitempty"`
	ChatID    string            `yaml:"chat_id,omitempty"`
	URL       string            `yaml:"url,omitempty"`
	Host      string            `yaml:"host,omitempty"`
	Port      int               `yaml:"port,omitempty"`
	Security  string            `yaml:"security,omitempty"`
	Username  string            `yaml:"username,omitempty"`
	From      string            `yaml:"from,omitempty"`
	To        []string          `yaml:"to,omitempty"`
	Topic     string            `yaml:"topic,omitempty"`
	Secret    Secret            `yaml:"secret,omitempty"`
	Templates map[string]string `yaml:"templates,omitempty"`
	Enabled   *bool             `yaml:"enabled,omitempty"`
	// QuietHours is spec 080's block: the incident messages below a severity wait for the digest.
	QuietHours *notify.Quiet `yaml:"quiet_hours,omitempty"`
}

func checkPlaceholder(host, name string) string {
	if host == "" {
		return "checks/" + name + "/auth"
	}
	return "checks/" + host + "/" + name + "/auth"
}

func channelPlaceholder(name string) string { return "channels/" + name + "/token" }

func boolPtr(b bool) *bool { return &b }

// fromCheck is the file form of a stored check; defaults are left out.
func fromCheck(c inventory.Check) *FileCheck {
	fc := &FileCheck{Type: c.Type, Params: c.Params, DependsOn: c.DependsOn}
	if c.HasSecret {
		fc.Secret = Secret{Placeholder: checkPlaceholder(c.Host, c.Name)}
	}
	defInterval, defTimeout := int64(30), int64(10)
	if c.Type == inventory.TypeSpeed {
		defInterval, defTimeout = inventory.SpeedDefaultIntervalS, inventory.SpeedDefaultTimeoutS
	}
	if c.IntervalS != defInterval {
		fc.IntervalS = c.IntervalS
	}
	if c.TimeoutS != min(defTimeout, c.IntervalS) {
		fc.TimeoutS = c.TimeoutS
	}
	if c.ConfirmS != inventory.DefaultConfirmS {
		v := c.ConfirmS
		fc.ConfirmS = &v
	}
	fc.RecoverS = c.RecoverS
	fc.Severity = c.Severity
	if !c.Flapping {
		fc.Flapping = boolPtr(false)
	}
	if !c.MicroOutages {
		fc.MicroOutages = boolPtr(false)
	}
	if !c.Reminders {
		fc.Reminders = boolPtr(false)
	}
	if !c.Enabled {
		fc.Enabled = boolPtr(false)
	}
	if c.Vantages != nil && !slices.Equal(c.Vantages, []string{inventory.VantageServer}) {
		fc.Vantages = c.Vantages
	}
	if c.VantageRule != "" && c.VantageRule != inventory.RuleAll {
		fc.VantageRule = c.VantageRule
	}
	return fc
}

// toCheck builds the check a file entry describes.
func toCheck(host, name string, fc *FileCheck) inventory.Check {
	c := inventory.Check{Host: host, Name: name, Type: fc.Type, Params: fc.Params, IntervalS: fc.IntervalS,
		TimeoutS: fc.TimeoutS, ConfirmS: inventory.DefaultConfirmS, RecoverS: fc.RecoverS, Severity: fc.Severity, Flapping: true,
		MicroOutages: true, Reminders: true, DependsOn: fc.DependsOn, Enabled: true, Vantages: fc.Vantages, VantageRule: fc.VantageRule}
	if fc.ConfirmS != nil {
		c.ConfirmS = *fc.ConfirmS
	}
	for _, b := range []struct {
		src *bool
		dst *bool
	}{{fc.Flapping, &c.Flapping}, {fc.MicroOutages, &c.MicroOutages}, {fc.Reminders, &c.Reminders}, {fc.Enabled, &c.Enabled}} {
		if b.src != nil {
			*b.dst = *b.src
		}
	}
	return c
}

// windowObject turns a stored object key into its file form, using check names.
func windowObject(object string, checkNames map[string]string) string {
	if name, ok := checkNames[object]; ok {
		return "check:" + name
	}
	return object
}

func (s *Service) monitoringEnabled() bool {
	return s.Inventory != nil && s.Windows != nil && s.Thresholds != nil && s.Channels != nil
}

// currentMonitoring adds the spec 002 configuration to f.
func (s *Service) currentMonitoring(ctx context.Context, f *File) error {
	if !s.monitoringEnabled() {
		return nil
	}
	hosts, err := s.Inventory.ListHosts(ctx)
	if err != nil {
		return err
	}
	cs, err := s.Inventory.ListChecks(ctx, "")
	if err != nil {
		return err
	}
	f.Hosts, f.Checks = map[string]*FileHost{}, map[string]*FileCheck{}
	checkNames := map[string]string{}
	for _, h := range hosts {
		fh := &FileHost{Address: h.Address, DependsOn: h.DependsOn, Checks: map[string]*FileCheck{},
			Disabled: h.Disabled, StoppedNormal: h.StoppedNormal}
		if len(h.Labels) > 0 {
			fh.Labels = h.Labels
		}
		if h.HostCheck != nil {
			fh.HostCheck = *h.HostCheck
		}
		if h.PackageChosenBy == inventory.ChosenAdmin {
			fh.Package = "none"
			if h.Package != nil {
				fh.Package = *h.Package
			}
		}
		f.Hosts[h.Name] = fh
	}
	for _, c := range cs {
		checkNames[c.Key()] = c.DisplayName()
		if c.Type == inventory.TypeLocal {
			continue // defined in a file on its host, not here (spec 003, FR-016)
		}
		if c.Host == "" {
			f.Checks[c.Name] = fromCheck(c)
			continue
		}
		f.Hosts[c.Host].Checks[c.Name] = fromCheck(c)
	}
	for _, fh := range f.Hosts {
		fh.DependsOn = fileDeps(fh.DependsOn, checkNames)
		for _, fc := range fh.Checks {
			fc.DependsOn = fileDeps(fc.DependsOn, checkNames)
		}
	}
	for _, fc := range f.Checks {
		fc.DependsOn = fileDeps(fc.DependsOn, checkNames)
	}
	ts, err := s.Thresholds.List(ctx)
	if err != nil {
		return err
	}
	overrides, err := s.Thresholds.Overrides(ctx)
	if err != nil {
		return err
	}
	f.Thresholds = map[string]*FileThreshold{}
	for _, t := range ts {
		ft := &FileThreshold{}
		changed := false
		for host, o := range overrides[t.ID] {
			if ft.Hosts == nil {
				ft.Hosts = map[string]*FileOverride{}
			}
			ft.Hosts[host], changed = fromOverride(o), true
		}
		if t.Value != t.Defaults.Value {
			v := t.Value
			ft.Value, changed = &v, true
		}
		if t.ForS != t.Defaults.ForS {
			v := t.ForS
			ft.ForS, changed = &v, true
		}
		if t.Margin != nil {
			ft.Margin, changed = t.Margin, true
		}
		if t.Severity != t.Defaults.Severity {
			ft.Severity, changed = t.Severity, true
		}
		if !t.Enabled {
			ft.Enabled, changed = boolPtr(false), true
		}
		if changed {
			f.Thresholds[t.Package+"/"+t.Name] = ft
		}
	}
	ws, err := s.Windows.List(ctx)
	if err != nil {
		return err
	}
	f.Maintenance = []FileWindow{}
	for _, w := range ws {
		f.Maintenance = append(f.Maintenance, FileWindow{Object: windowObject(w.Object, checkNames), Kind: w.Kind,
			StartsAt: utc(w.StartsAt), EndsAt: utc(w.EndsAt), Weekdays: w.Weekdays, MonthDay: w.MonthDay,
			MonthWeek: w.MonthWeek, MonthWday: w.MonthWday, Cron: w.Cron, LocalStart: w.LocalStart,
			DurationS: w.DurationS, Note: w.Note})
	}
	chans, err := s.Channels.List(ctx)
	if err != nil {
		return err
	}
	f.Channels = map[string]*FileChannel{}
	for _, c := range chans {
		fc := &FileChannel{Kind: c.Kind, Language: c.Language, ChatID: c.ChatID, URL: redactedURL(c.URL), Host: c.Host, Port: c.Port,
			Security: c.Security, Username: c.Username, From: c.From, To: c.To, Topic: c.Topic, QuietHours: c.QuietHours}
		if c.Kind != notify.Webhook && c.HasSecret { // a webhook's is generated; the others are written by hand
			fc.Secret = Secret{Placeholder: channelPlaceholder(c.Name)}
		}
		if len(c.Templates) > 0 {
			fc.Templates = c.Templates
		}
		if !c.Enabled {
			fc.Enabled = boolPtr(false)
		}
		f.Channels[c.Name] = fc
	}
	colors, err := s.Inventory.LabelColors(ctx)
	if err != nil {
		return err
	}
	if len(colors) > 0 {
		f.LabelColors = map[string]string{}
		for _, c := range colors {
			f.LabelColors[c.Key+"="+c.Value] = c.Color
		}
	}
	rt, err := s.Channels.Routing(ctx)
	if err != nil {
		return err
	}
	f.Routing = fileRouting(rt)
	return nil
}

// fileRouting is the file form of a routing: nil when there is none, so a server that never used
// it exports nothing new.
func fileRouting(rt notify.Routing) *FileRouting {
	if len(rt.Rules)+len(rt.Schedules) == 0 {
		return nil
	}
	out := &FileRouting{Rules: rt.Rules}
	if len(rt.Schedules) > 0 {
		out.Schedules = map[string]*notify.Schedule{}
		for i := range rt.Schedules {
			sc := rt.Schedules[i]
			out.Schedules[sc.Name] = &sc
		}
	}
	return out
}

// routingOf is the stored form of a file's routing: schedules named from their keys.
func routingOf(fr *FileRouting) notify.Routing {
	rt := notify.Routing{Rules: []notify.Rule{}, Schedules: []notify.Schedule{}}
	if fr == nil {
		return rt
	}
	for _, r := range fr.Rules {
		if r.Labels == nil {
			r.Labels = map[string]string{}
		}
		if r.Severities == nil {
			r.Severities = []string{}
		}
		if r.Channels == nil {
			r.Channels = []string{}
		}
		if r.OnCall == nil {
			r.OnCall = []string{}
		}
		rt.Rules = append(rt.Rules, r)
	}
	for _, name := range sortedKeys(fr.Schedules) {
		if fr.Schedules[name] == nil {
			continue
		}
		sc := *fr.Schedules[name]
		sc.Name = name
		rt.Schedules = append(rt.Schedules, sc)
	}
	return rt
}

func utc(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}

// op is one write of an import, run in order inside the import's transaction.
type op func(ctx context.Context, tx *sql.Tx, ids map[string]int64) error

// planMonitoring adds the spec 002 changes of in to p.
func (s *Service) planMonitoring(ctx context.Context, in, cur *File, p *plan, removeMissing bool) error {
	if !s.monitoringEnabled() {
		if len(in.Hosts)+len(in.Checks)+len(in.Thresholds)+len(in.Maintenance)+len(in.Channels)+len(in.LabelColors) > 0 || in.Routing != nil {
			return fmt.Errorf("%w: this server does not take monitoring configuration", ErrBadFile)
		}
		return nil
	}
	stored, err := s.Inventory.ListHosts(ctx)
	if err != nil {
		return err
	}
	storedChecks, err := s.Inventory.ListChecks(ctx, "")
	if err != nil {
		return err
	}
	hostByName := map[string]inventory.Host{}
	for _, h := range stored {
		hostByName[h.Name] = h
		p.versions["host:"+h.Name] = h.Version
	}
	checkByName := map[string]inventory.Check{}
	for _, c := range storedChecks {
		if c.Type == inventory.TypeLocal {
			continue // an import neither changes nor removes the checks defined on hosts
		}
		checkByName[c.DisplayName()] = c
		p.versions["check:"+c.DisplayName()] = c.Version
	}
	add := func(kind, name string) { p.diff.Added = append(p.diff.Added, Change{Kind: kind, Name: name}) }
	change := func(kind, name string, fields []string) {
		p.diff.Changed = append(p.diff.Changed, Change{Kind: kind, Name: name, Fields: fields})
	}
	remove := func(kind, name string) { p.diff.Removed = append(p.diff.Removed, Change{Kind: kind, Name: name}) }

	// A new host the file gives no checks gets the ping one added through the API would get;
	// `checks: {}` means none (FR-002). Planned as if listed, so the preview shows it.
	for name, fh := range in.Hosts {
		if _, ok := hostByName[name]; !ok && fh.Checks == nil && fh.HostCheck == "" {
			ping := inventory.DefaultPing(name)
			fh.Checks, fh.HostCheck = map[string]*FileCheck{ping.Name: fromCheck(ping)}, ping.Name
		}
	}
	// Pass 1: new hosts, bare, so checks and dependencies can refer to them.
	for _, name := range sortedKeys(in.Hosts) {
		if _, ok := hostByName[name]; ok {
			continue
		}
		fh := in.Hosts[name]
		add("host", name)
		p.ops = append(p.ops, func(ctx context.Context, tx *sql.Tx, _ map[string]int64) error {
			return s.Inventory.CreateHostTx(ctx, tx, inventory.Host{Name: name, Address: fh.Address, Labels: fh.Labels}, false)
		})
	}
	// Pass 2: checks of hosts, then standalone ones.
	planCheck := func(host, name string, fc *FileCheck) error {
		display := name
		if host != "" {
			display = host + "/" + name
		}
		fc.DependsOn = sortedUnique(fc.DependsOn)
		c := toCheck(host, name, fc)
		if c.Severity == "" && host != "" && in.Hosts[host].HostCheck == name {
			c.Severity = inventory.Critical // a host check is critical unless the file says otherwise
		}
		old, exists := checkByName[display]
		secret := fc.Secret.Value
		needsSecret := c.Type == inventory.TypeHTTP && (c.Params.AuthKind == "basic" || c.Params.AuthKind == "bearer")
		// The stored secret goes only to the endpoint it was typed for (spec 082, E3): a check that
		// moves elsewhere needs it again (#683).
		if needsSecret && secret == "" && (!exists || !old.HasSecret || !secrets.SameEndpoint(old.Params.URL, c.Params.URL)) {
			p.diff.MissingSecrets = append(p.diff.MissingSecrets, checkPlaceholder(host, name))
			return nil
		}
		if !exists {
			add("check", display)
			p.ops = append(p.ops, func(ctx context.Context, tx *sql.Tx, _ map[string]int64) error {
				var err error
				if c.DependsOn, err = s.Inventory.StoredRefsTx(ctx, tx, c.DependsOn); err != nil {
					return err
				}
				_, err = s.Inventory.CreateCheckTx(ctx, tx, c, secret)
				return err
			})
			return nil
		}
		var curFC *FileCheck
		if host == "" {
			curFC = cur.Checks[name]
		} else {
			curFC = cur.Hosts[host].Checks[name]
		}
		if fields := diffAny(curFC, fileCheckOf(c, old.HasSecret, host, name), secret != ""); len(fields) > 0 {
			c.ID, c.Version = old.ID, old.Version
			change("check", display, fields)
			p.ops = append(p.ops, func(ctx context.Context, tx *sql.Tx, _ map[string]int64) error {
				var err error
				if c.DependsOn, err = s.Inventory.StoredRefsTx(ctx, tx, c.DependsOn); err != nil {
					return err
				}
				return s.Inventory.UpdateCheckTx(ctx, tx, c, secret)
			})
		}
		return nil
	}
	var entries []fileCheckEntry
	for _, host := range sortedKeys(in.Hosts) {
		for _, name := range sortedKeys(in.Hosts[host].Checks) {
			fc := in.Hosts[host].Checks[name]
			fc.DependsOn = sortedUnique(fc.DependsOn)
			entries = append(entries, fileCheckEntry{host, name, fc})
		}
	}
	for _, name := range sortedKeys(in.Checks) {
		in.Checks[name].DependsOn = sortedUnique(in.Checks[name].DependsOn)
		entries = append(entries, fileCheckEntry{"", name, in.Checks[name]})
	}
	// A check goes after the checks it depends on: a reference is resolved when it is written.
	for _, e := range byDependency(entries) {
		if err := planCheck(e.host, e.name, e.fc); err != nil {
			return err
		}
	}
	// Pass 3: host fields that refer to other hosts or checks, and the package.
	for _, name := range sortedKeys(in.Hosts) {
		fh := in.Hosts[name]
		if fh.Package != "" && fh.Package != "none" && !slices.Contains(s.HostPackages, fh.Package) {
			return fmt.Errorf("%w: host %s: package %q is not one a host can have", ErrValidation, name, fh.Package)
		}
		fh.DependsOn = sortedUnique(fh.DependsOn)
		h := inventory.Host{Name: name, Address: fh.Address, Labels: fh.Labels, DependsOn: fh.DependsOn,
			Disabled: fh.Disabled, StoppedNormal: fh.StoppedNormal}
		if fh.HostCheck != "" {
			hc := fh.HostCheck
			h.HostCheck = &hc
		}
		old, exists := hostByName[name]
		if exists {
			curFH := *cur.Hosts[name]
			curFH.Checks = nil
			newFH := FileHost{Address: fh.Address, Labels: fh.Labels, DependsOn: fh.DependsOn, HostCheck: fh.HostCheck,
				Package: fh.Package, Disabled: fh.Disabled, StoppedNormal: fh.StoppedNormal}
			fields := diffAny(&curFH, &newFH, false)
			if len(fields) == 0 {
				continue
			}
			change("host", name, fields)
		}
		p.ops = append(p.ops, func(ctx context.Context, tx *sql.Tx, _ map[string]int64) error {
			// The version is read inside the transaction: pass 1 may just have created the host.
			var v int64
			if err := tx.QueryRowContext(ctx, `SELECT version FROM hosts WHERE name = ?`, name).Scan(&v); err != nil {
				return err
			}
			if exists && v != old.Version {
				return ErrStaleDiff
			}
			h.Version = v
			var err error
			if h.DependsOn, err = s.Inventory.StoredRefsTx(ctx, tx, h.DependsOn); err != nil {
				return err
			}
			if err := s.Inventory.UpdateHostTx(ctx, tx, h); err != nil {
				return err
			}
			if !exists && fh.Package == "" {
				return nil // a new host's package is Epiak's to choose
			}
			if exists && fh.Package == cur.Hosts[name].Package {
				return nil
			}
			var pkg *string
			if fh.Package != "" && fh.Package != "none" {
				pkg = &fh.Package
			}
			return s.Inventory.SetPackageTx(ctx, tx, name, pkg, fh.Package == "")
		})
	}
	// Thresholds: adjustments only; the packages define them.
	ts, err := s.Thresholds.List(ctx)
	if err != nil {
		return err
	}
	byKey := map[string]thresholds.Threshold{}
	for _, t := range ts {
		byKey[t.Package+"/"+t.Name] = t
		p.versions["threshold:"+t.Package+"/"+t.Name] = t.Version
	}
	for _, key := range sortedKeys(in.Thresholds) {
		t, ok := byKey[key]
		if !ok {
			return fmt.Errorf("%w: threshold %s: no monitoring package ships it", ErrValidation, key)
		}
		ft := in.Thresholds[key]
		next := t
		next.Value, next.ForS, next.Margin, next.Severity, next.Enabled = t.Defaults.Value, t.Defaults.ForS, ft.Margin, t.Defaults.Severity, true
		if ft.Value != nil {
			next.Value = *ft.Value
		}
		if ft.ForS != nil {
			next.ForS = *ft.ForS
		}
		if ft.Severity != "" {
			next.Severity = ft.Severity
		}
		if ft.Enabled != nil {
			next.Enabled = *ft.Enabled
		}
		for host, fo := range ft.Hosts {
			if fo == nil || (fo.Severity != "" && !inventory.ValidSeverity(fo.Severity)) {
				return fmt.Errorf("%w: threshold %s, host %s: invalid values", ErrValidation, key, host)
			}
			if _, known := hostByName[host]; !known && in.Hosts[host] == nil {
				return fmt.Errorf("%w: threshold %s: no host %s", ErrValidation, key, host)
			}
		}
		if fields := diffAny(cur.Thresholds[key], ft, false); len(fields) > 0 {
			change("threshold", key, fields)
			var had map[string]*FileOverride
			if c := cur.Thresholds[key]; c != nil {
				had = c.Hosts
			}
			p.ops = append(p.ops, func(ctx context.Context, tx *sql.Tx, _ map[string]int64) error {
				if err := s.Thresholds.UpdateTx(ctx, tx, next); err != nil {
					return err
				}
				for _, host := range sortedKeys(ft.Hosts) {
					if err := s.Thresholds.PutOverrideTx(ctx, tx, toOverride(next.ID, host, ft.Hosts[host])); err != nil {
						return err
					}
				}
				for host := range had {
					if ft.Hosts[host] == nil {
						if err := s.Thresholds.DropOverrideTx(ctx, tx, next.ID, host); err != nil {
							return err
						}
					}
				}
				return nil
			})
		}
	}
	// Channels.
	chans, err := s.Channels.List(ctx)
	if err != nil {
		return err
	}
	chanByName := map[string]notify.Channel{}
	for _, c := range chans {
		chanByName[c.Name] = c
		p.versions["channel:"+c.Name] = c.Version
	}
	for _, name := range sortedKeys(in.Channels) {
		fc := in.Channels[name]
		c := notify.Channel{Name: name, Kind: fc.Kind, Language: fc.Language, ChatID: fc.ChatID, URL: fc.URL,
			Host: fc.Host, Port: fc.Port, Security: fc.Security, Username: fc.Username, From: fc.From, To: fc.To, Topic: fc.Topic,
			Templates: fc.Templates, Enabled: fc.Enabled == nil || *fc.Enabled, QuietHours: fc.QuietHours}
		old, exists := chanByName[name]
		secret := fc.Secret.Value
		// A new channel needs the secret its kind cannot do without; one whose secret is optional
		// (email, ntfy) needs it only when the file says it had one.
		needsSecret := fc.Kind == notify.Telegram || fc.Kind == notify.Discord || fc.Kind == notify.Slack ||
			((fc.Kind == notify.Email || fc.Kind == notify.Ntfy) && fc.Secret.Placeholder != "")
		if needsSecret && secret == "" && !exists {
			p.diff.MissingSecrets = append(p.diff.MissingSecrets, channelPlaceholder(name))
			continue
		}
		if !exists {
			add("channel", name)
			p.ops = append(p.ops, func(ctx context.Context, tx *sql.Tx, _ map[string]int64) error {
				_, _, err := s.Channels.CreateTx(ctx, tx, c, secret)
				return err
			})
			continue
		}
		curFC := *cur.Channels[name]
		newFC := *fc
		newFC.Secret = curFC.Secret
		if newFC.Kind == notify.Email { // the defaults the store fills in, so a file that leaves them out is no change
			if newFC.Security == "" {
				newFC.Security = notify.SecurityStartTLS
			}
			if newFC.Port == 0 {
				newFC.Port = notify.DefaultSMTPPort(newFC.Security)
			}
		}
		if fields := diffAny(&curFC, &newFC, secret != ""); len(fields) > 0 {
			c.ID, c.Version = old.ID, old.Version
			change("channel", name, fields)
			p.ops = append(p.ops, func(ctx context.Context, tx *sql.Tx, _ map[string]int64) error {
				_, err := s.Channels.UpdateTx(ctx, tx, c, secret, false)
				return err
			})
		}
	}
	// Label colours, keyed "key=value": a missing one goes only when the import removes what the
	// file lacks. A colour on a pair no object carries is still configuration.
	for _, pair := range sortedKeys(in.LabelColors) {
		key, value, _ := strings.Cut(pair, "=")
		c := inventory.LabelColor{Key: key, Value: value, Color: in.LabelColors[pair]}
		if err := inventory.ValidateLabelColor(c); err != nil || c.Color == "" {
			return fmt.Errorf("%w: label color %q must be key=value with a palette color", ErrValidation, pair)
		}
		old, exists := cur.LabelColors[pair]
		if exists && old == c.Color {
			continue
		}
		if exists {
			change("label_color", pair, []string{"color"})
		} else {
			add("label_color", pair)
		}
		p.ops = append(p.ops, func(ctx context.Context, tx *sql.Tx, _ map[string]int64) error {
			return s.Inventory.SetLabelColorTx(ctx, tx, c)
		})
	}
	if removeMissing {
		for _, pair := range sortedKeys(cur.LabelColors) {
			if _, ok := in.LabelColors[pair]; ok {
				continue
			}
			remove("label_color", pair)
			key, value, _ := strings.Cut(pair, "=")
			p.ops = append(p.ops, func(ctx context.Context, tx *sql.Tx, _ map[string]int64) error {
				return s.Inventory.SetLabelColorTx(ctx, tx, inventory.LabelColor{Key: key, Value: value})
			})
		}
	}
	// Routing (spec 060) is one document: it is replaced when the file's differs. A file that leaves
	// it out changes nothing, unless the import removes what the file lacks.
	if in.Routing != nil || removeMissing {
		want, have := routingOf(in.Routing), routingOf(cur.Routing)
		for i := range want.Schedules { // a schedule the file does not date keeps the day it started on
			if want.Schedules[i].StartsOn != "" {
				continue
			}
			for _, h := range have.Schedules {
				if h.Name == want.Schedules[i].Name {
					want.Schedules[i].StartsOn = h.StartsOn
				}
			}
		}
		var fields []string
		if !reflect.DeepEqual(want.Rules, have.Rules) {
			fields = append(fields, "rules")
		}
		if !reflect.DeepEqual(want.Schedules, have.Schedules) {
			fields = append(fields, "schedules")
		}
		if len(fields) > 0 {
			change("routing", "routing", fields)
			p.ops = append(p.ops, func(ctx context.Context, tx *sql.Tx, _ map[string]int64) error {
				if err := s.Channels.SetRoutingTx(ctx, tx, want); err != nil {
					return fmt.Errorf("%w: routing: %w", ErrValidation, err)
				}
				return nil
			})
		}
	}
	// Maintenance windows have no name: a window is the same when every field is.
	ws, err := s.Windows.List(ctx)
	if err != nil {
		return err
	}
	have := slices.Clone(cur.Maintenance)
	for _, fw := range in.Maintenance {
		if i := slices.IndexFunc(have, func(x FileWindow) bool { return sameWindow(x, fw) }); i >= 0 {
			have = slices.Delete(have, i, i+1)
			continue
		}
		add("maintenance", fw.Object)
		p.ops = append(p.ops, func(ctx context.Context, tx *sql.Tx, _ map[string]int64) error {
			object, err := s.objectKey(ctx, tx, fw.Object)
			if err != nil {
				return err
			}
			_, err = s.Windows.CreateTx(ctx, tx, inventory.Window{Object: object, Kind: fw.Kind, StartsAt: fw.StartsAt,
				EndsAt: fw.EndsAt, Weekdays: fw.Weekdays, MonthDay: fw.MonthDay, MonthWeek: fw.MonthWeek, MonthWday: fw.MonthWday,
				Cron: fw.Cron, LocalStart: fw.LocalStart, DurationS: fw.DurationS, Note: fw.Note, CreatedBy: "import"})
			return err
		})
	}
	if !removeMissing {
		p.reload = true
		return nil
	}
	for _, left := range have {
		for i, w := range ws {
			if sameWindow(left, FileWindow{Object: windowObject(w.Object, namesOf(storedChecks)), Kind: w.Kind, StartsAt: utc(w.StartsAt),
				EndsAt: utc(w.EndsAt), Weekdays: w.Weekdays, MonthDay: w.MonthDay, MonthWeek: w.MonthWeek, MonthWday: w.MonthWday,
				Cron: w.Cron, LocalStart: w.LocalStart, DurationS: w.DurationS, Note: w.Note}) {
				remove("maintenance", left.Object)
				id, version := w.ID, w.Version
				p.ops = append(p.ops, func(ctx context.Context, tx *sql.Tx, _ map[string]int64) error {
					_, err := tx.ExecContext(ctx, `DELETE FROM maintenance WHERE id = ? AND version = ?`, id, version)
					return err
				})
				ws = slices.Delete(ws, i, i+1) // matched once: an equal window left over is another one (#684)
				break
			}
		}
	}
	for _, c := range storedChecks {
		if c.Type == inventory.TypeLocal {
			continue
		}
		inFile := false
		if c.Host == "" {
			_, inFile = in.Checks[c.Name]
		} else if fh := in.Hosts[c.Host]; fh != nil {
			_, inFile = fh.Checks[c.Name]
		} else {
			continue // its host goes, and the check with it
		}
		if !inFile {
			remove("check", c.DisplayName())
			id, version := c.ID, c.Version
			p.ops = append(p.ops, func(ctx context.Context, tx *sql.Tx, _ map[string]int64) error {
				return s.Inventory.DeleteCheckTx(ctx, tx, id, version)
			})
		}
	}
	for _, h := range stored {
		if _, ok := in.Hosts[h.Name]; !ok {
			remove("host", h.Name)
			name := h.Name
			p.ops = append(p.ops, func(ctx context.Context, tx *sql.Tx, _ map[string]int64) error {
				var v int64
				if err := tx.QueryRowContext(ctx, `SELECT version FROM hosts WHERE name = ?`, name).Scan(&v); err != nil {
					return err
				}
				_, err := s.Inventory.DeleteHostTx(ctx, tx, name, v)
				return err
			})
		}
	}
	for _, c := range chans {
		if _, ok := in.Channels[c.Name]; !ok {
			remove("channel", c.Name)
			id, version := c.ID, c.Version
			p.ops = append(p.ops, func(ctx context.Context, tx *sql.Tx, _ map[string]int64) error {
				res, err := tx.ExecContext(ctx, `DELETE FROM channels WHERE id = ? AND version = ?`, id, version)
				if err != nil {
					return err
				}
				if n, _ := res.RowsAffected(); n == 0 {
					return ErrStaleDiff
				}
				return nil
			})
		}
	}
	p.reload = true
	return nil
}

func namesOf(cs []inventory.Check) map[string]string {
	out := map[string]string{}
	for _, c := range cs {
		out[c.Key()] = c.DisplayName()
	}
	return out
}

// objectKey resolves a file object (host:<name>, check:<host>/<name>, check:<name>) to its key.
func (s *Service) objectKey(ctx context.Context, tx *sql.Tx, object string) (string, error) {
	name, ok := strings.CutPrefix(object, "check:")
	if !ok {
		return object, nil
	}
	host, check, hasHost := strings.Cut(name, "/")
	var id int64
	var err error
	if hasHost {
		err = tx.QueryRowContext(ctx, `SELECT c.id FROM checks c JOIN hosts h ON h.id = c.host_id WHERE h.name = ? AND c.name = ?`,
			host, check).Scan(&id)
	} else {
		err = tx.QueryRowContext(ctx, `SELECT id FROM checks WHERE host_id IS NULL AND name = ?`, name).Scan(&id)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("%w: unknown check %s", ErrValidation, name)
	}
	return fmt.Sprintf("check:%d", id), err
}

func sameWindow(a, b FileWindow) bool {
	eqTime := func(x, y *time.Time) bool { return x == nil && y == nil || x != nil && y != nil && x.Equal(*y) }
	return a.Object == b.Object && a.Kind == b.Kind && eqTime(a.StartsAt, b.StartsAt) && eqTime(a.EndsAt, b.EndsAt) &&
		slices.Equal(a.Weekdays, b.Weekdays) && a.MonthDay == b.MonthDay && a.MonthWeek == b.MonthWeek &&
		a.MonthWday == b.MonthWday && a.Cron == b.Cron && a.LocalStart == b.LocalStart && a.DurationS == b.DurationS && a.Note == b.Note
}

// fileCheckOf is the file form of the check an import would store, for comparison.
func fileCheckOf(c inventory.Check, hasSecret bool, host, name string) *FileCheck {
	// Validation fills defaults the stored form has; compare like with like.
	deps := sortedUnique(c.DependsOn) // in file form: not references the validation knows
	c.DependsOn = nil
	_ = inventory.ValidateCheck(&c, "")
	c.HasSecret = hasSecret
	c.Host, c.Name = host, name
	c.DependsOn = deps
	return fromCheck(c)
}

// sortedUnique is deps without repeats, in order, as the file lists them (nil when empty).
func sortedUnique(deps []string) []string {
	out := slices.Clone(deps)
	slices.Sort(out)
	out = slices.Compact(out)
	if len(out) == 0 {
		return nil
	}
	return out
}

// fileDeps turns stored references into the file form: a check by its host and name, as
// maintenance windows name it; hosts and targets are the same in both.
func fileDeps(refs []string, checkNames map[string]string) []string {
	var out []string
	for _, r := range refs {
		if strings.HasPrefix(r, inventory.CheckRefPrefix) {
			name, ok := checkNames[r]
			if !ok {
				continue
			}
			r = inventory.CheckRefPrefix + name
		}
		out = append(out, r)
	}
	return sortedUnique(out)
}

// byDependency orders the checks of a file so each comes after the checks it depends on, since
// a reference is resolved when the check is written. Ties keep the sorted order. A cycle is left
// for the store to refuse, with its names.
func byDependency(entries []fileCheckEntry) []fileCheckEntry {
	display := map[string]int{}
	for i, e := range entries {
		display[e.display()] = i
	}
	done := make([]bool, len(entries))
	visiting := make([]bool, len(entries))
	out := make([]fileCheckEntry, 0, len(entries))
	var visit func(i int)
	visit = func(i int) {
		if done[i] || visiting[i] {
			return
		}
		visiting[i] = true
		for _, d := range entries[i].fc.DependsOn {
			if name, ok := strings.CutPrefix(d, inventory.CheckRefPrefix); ok {
				if j, ok := display[name]; ok {
					visit(j)
				}
			}
		}
		visiting[i] = false
		done[i] = true
		out = append(out, entries[i])
	}
	for i := range entries {
		visit(i)
	}
	return out
}

// fileCheckEntry is one check of a file, wherever it is listed.
type fileCheckEntry struct {
	host, name string
	fc         *FileCheck
}

func (e fileCheckEntry) display() string {
	if e.host == "" {
		return e.name
	}
	return e.host + "/" + e.name
}

// diffAny lists the top-level fields of two structs of the same type that differ, by their
// YAML names; a new secret value counts as a change of "secret".
func diffAny(a, b any, newSecret bool) []string {
	va, vb := reflect.ValueOf(a), reflect.ValueOf(b)
	if va.Kind() == reflect.Pointer {
		if va.IsNil() {
			va = reflect.New(vb.Type().Elem())
		}
		va = va.Elem()
	}
	if vb.Kind() == reflect.Pointer {
		vb = vb.Elem()
	}
	var out []string
	for i := range va.NumField() {
		f := va.Type().Field(i)
		name, _, _ := strings.Cut(f.Tag.Get("yaml"), ",")
		if !reflect.DeepEqual(va.Field(i).Interface(), vb.Field(i).Interface()) && (!isEmpty(va.Field(i)) || !isEmpty(vb.Field(i))) {
			out = append(out, name)
		}
	}
	if newSecret && !slices.Contains(out, "secret") {
		out = append(out, "secret")
	}
	return out
}

// isEmpty treats nil and empty maps and slices alike.
func isEmpty(v reflect.Value) bool {
	switch v.Kind() {
	case reflect.Map, reflect.Slice:
		return v.Len() == 0
	}
	return v.IsZero()
}

func fromOverride(o thresholds.Override) *FileOverride {
	fo := &FileOverride{Value: o.Value, ForS: o.ForS, Margin: o.Margin}
	if o.Severity != nil {
		fo.Severity = *o.Severity
	}
	if !o.Enabled {
		fo.Enabled = boolPtr(false)
	}
	return fo
}

func toOverride(id int64, host string, fo *FileOverride) thresholds.Override {
	o := thresholds.Override{ThresholdID: id, Host: host, Value: fo.Value, ForS: fo.ForS, Margin: fo.Margin,
		Enabled: fo.Enabled == nil || *fo.Enabled}
	if fo.Severity != "" {
		sev := fo.Severity
		o.Severity = &sev
	}
	return o
}
