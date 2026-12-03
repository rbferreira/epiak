// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package configio

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"sort"

	"github.com/rbferreira/epiak/internal/discovery"
	"github.com/rbferreira/epiak/internal/netscan"
)

// FileDiscovery is network discovery (spec 065): the server-wide choices and the ranges. What the
// scans found is data, not configuration, and is not in the file. A file without the block leaves
// the settings as they are; with it, what is left out takes the default.
type FileDiscovery struct {
	Pace       string                `yaml:"pace,omitempty"`  // quiet, normal (default) or fast
	Ports      string                `yaml:"ports,omitempty"` // short (default) or long
	ExtraPorts []int                 `yaml:"extra_ports,omitempty"`
	Ranges     map[string]*FileRange `yaml:"ranges,omitempty"`
	// Spec 066: both off by default. VendorRegistry downloads the IEEE registry; Passive listens to
	// neighbor notifications.
	VendorRegistry bool                          `yaml:"vendor_registry,omitempty"`
	Passive        bool                          `yaml:"passive,omitempty"`
	Rules          map[string]*FileDiscoveryRule `yaml:"rules,omitempty"`
	// Spec 106: the addresses never scanned, keyed by the entry: an address, first-last, or a network.
	Exclude map[string]*FileExclusion `yaml:"exclude,omitempty"`
}

// FileExclusion is an entry of the list of addresses discovery never scans, with the reason.
type FileExclusion struct {
	Note string `yaml:"note,omitempty"`
}

// FileDiscoveryRule is a rule, keyed by name: a match on range (by name), open ports and vendor, and
// the host to create with a package and labels.
type FileDiscoveryRule struct {
	Range    string            `yaml:"range,omitempty"`
	Ports    []int             `yaml:"ports,omitempty"`
	Vendor   string            `yaml:"vendor,omitempty"`
	Package  string            `yaml:"package,omitempty"`
	Labels   map[string]string `yaml:"labels,omitempty"`
	Disabled bool              `yaml:"disabled,omitempty"`
}

// FileRange is a registered range, keyed by name.
type FileRange struct {
	CIDR      string `yaml:"cidr"`
	Schedule  bool   `yaml:"schedule,omitempty"`
	IntervalS int64  `yaml:"interval_s,omitempty"` // default 3600
	// Spec 070: scan_from is "agent" for a range an agent scans (default: the server), with the host of
	// that agent. A range whose agent's host is gone keeps scan_from: agent, so it is never taken over by
	// the server on an import.
	ScanFrom string `yaml:"scan_from,omitempty"`
	Agent    string `yaml:"agent,omitempty"`
}

func fromDiscovery(s discovery.Settings, rs []discovery.Range, rules []discovery.Rule, ex []discovery.Exclusion) *FileDiscovery {
	fd := &FileDiscovery{ExtraPorts: s.ExtraPorts, VendorRegistry: s.OUIEnabled, Passive: s.PassiveEnabled}
	if len(rules) > 0 {
		fd.Rules = map[string]*FileDiscoveryRule{}
	}
	for _, r := range rules {
		fd.Rules[r.Name] = fromDiscoveryRule(r)
	}
	if len(ex) > 0 {
		fd.Exclude = map[string]*FileExclusion{}
	}
	for _, e := range ex {
		fd.Exclude[e.Entry] = &FileExclusion{Note: e.Note}
	}
	if s.Pace != discovery.Normal.Name {
		fd.Pace = s.Pace
	}
	if s.PortList != discovery.ListShort {
		fd.Ports = s.PortList
	}
	if len(rs) > 0 {
		fd.Ranges = map[string]*FileRange{}
	}
	for _, r := range rs {
		fd.Ranges[r.Name] = fromRange(r)
	}
	return fd
}

func fromDiscoveryRule(r discovery.Rule) *FileDiscoveryRule {
	fr := &FileDiscoveryRule{Range: r.Range, Ports: r.Ports, Vendor: r.Vendor, Package: r.Package, Labels: r.Labels, Disabled: !r.Enabled}
	if len(fr.Ports) == 0 {
		fr.Ports = nil
	}
	if len(fr.Labels) == 0 {
		fr.Labels = nil
	}
	return fr
}

func fromRange(r discovery.Range) *FileRange {
	fr := &FileRange{CIDR: r.CIDR, Schedule: r.ScheduleEnabled}
	if r.IntervalS != discovery.DefaultIntervalS {
		fr.IntervalS = r.IntervalS
	}
	if r.ScanFrom == discovery.ScanFromAgent {
		fr.ScanFrom, fr.Agent = r.ScanFrom, r.Agent
	}
	return fr
}

func (s *Service) currentDiscovery(ctx context.Context, f *File) error {
	if s.Discovery == nil {
		return nil
	}
	set, err := s.Discovery.GetSettings(ctx)
	if err != nil {
		return err
	}
	rs, err := s.Discovery.ListRanges(ctx)
	if err != nil {
		return err
	}
	rules, err := s.Discovery.ListRules(ctx)
	if err != nil {
		return err
	}
	ex, err := s.Discovery.ListExclusions(ctx)
	if err != nil {
		return err
	}
	if fd := fromDiscovery(set, rs, rules, ex); len(ex) > 0 || set.Pace != discovery.Normal.Name || set.PortList != discovery.ListShort || len(set.ExtraPorts) > 0 || len(rs) > 0 ||
		set.OUIEnabled || set.PassiveEnabled || len(rules) > 0 {
		f.Discovery = fd
	}
	return nil
}

// planDiscovery sets the settings and the ranges as the file has them. Nothing is scanned: a
// range imported, schedules included, runs only when its schedule falls due or someone asks.
func (s *Service) planDiscovery(ctx context.Context, in, cur *File, p *plan, removeMissing bool) error {
	if s.Discovery == nil {
		if in.Discovery != nil {
			return fmt.Errorf("%w: this server does not take network discovery", ErrBadFile)
		}
		return nil
	}
	stored, err := s.Discovery.GetSettings(ctx)
	if err != nil {
		return err
	}
	ranges, err := s.Discovery.ListRanges(ctx)
	if err != nil {
		return err
	}
	byName := map[string]discovery.Range{}
	for _, r := range ranges {
		byName[r.Name] = r
		p.versions["discovery_range:"+r.Name] = r.Version
	}
	p.versions["discovery_settings"] = stored.Version
	invalid := func(what string, err error) error {
		var fe *discovery.FieldError
		if errors.As(err, &fe) {
			return fmt.Errorf("%w: %s: %w", ErrValidation, what, err)
		}
		return err
	}
	want := in.Discovery
	if want != nil {
		next := discovery.Settings{Pace: want.Pace, PortList: want.Ports, ExtraPorts: want.ExtraPorts, OUIEnabled: want.VendorRegistry, PassiveEnabled: want.Passive}
		if next.Pace == "" {
			next.Pace = discovery.Normal.Name
		}
		if next.PortList == "" {
			next.PortList = discovery.ListShort
		}
		if err := discovery.ValidateSettings(&next); err != nil {
			return invalid("discovery", err)
		}
		if next.PassiveEnabled && !discovery.PassiveSupported {
			return invalid("discovery", &discovery.FieldError{Field: "passive", Code: "discovery_passive_unsupported"})
		}
		if fields := diffAny(settingsFile(cur), settingsFile(&File{Discovery: fromDiscovery(next, nil, nil, nil)}), false); len(fields) > 0 {
			version := stored.Version
			p.diff.Changed = append(p.diff.Changed, Change{Kind: "discovery_settings", Name: "discovery", Fields: fields})
			p.ops = append(p.ops, func(ctx context.Context, tx *sql.Tx, _ map[string]int64) error {
				return s.Discovery.PutSettingsTx(ctx, tx, next, version, "config.import")
			})
		}
	}
	var wantRanges map[string]*FileRange
	if want != nil {
		wantRanges = want.Ranges
	}
	for _, name := range sortedKeys(wantRanges) {
		fr := wantRanges[name]
		if fr.Agent != "" && fr.ScanFrom == "" { // naming the agent is asking for it
			fr.ScanFrom = discovery.ScanFromAgent
		}
		r := discovery.Range{Name: name, CIDR: fr.CIDR, ScheduleEnabled: fr.Schedule, IntervalS: fr.IntervalS, ScanFrom: fr.ScanFrom, Agent: fr.Agent}
		old, exists := byName[name]
		if !exists {
			p.diff.Added = append(p.diff.Added, Change{Kind: "discovery_range", Name: name})
			p.ops = append(p.ops, func(ctx context.Context, tx *sql.Tx, _ map[string]int64) error {
				_, err := s.Discovery.CreateRangeTx(ctx, tx, r)
				return invalid("discovery range "+name, err)
			})
			// Validate now, so a bad file fails the preview rather than the import.
			probe := r
			if _, err := discovery.ParseCIDR(probe.CIDR); err != nil {
				return invalid("discovery range "+name, err)
			}
			continue
		}
		r.ID, r.Version = old.ID, old.Version
		var curRange *FileRange
		if cur != nil && cur.Discovery != nil {
			curRange = cur.Discovery.Ranges[name]
		}
		if r.IntervalS == 0 {
			r.IntervalS = discovery.DefaultIntervalS
		}
		fields := diffAny(curRange, fromRange(r), false)
		if len(fields) == 0 {
			continue
		}
		p.diff.Changed = append(p.diff.Changed, Change{Kind: "discovery_range", Name: name, Fields: fields})
		p.ops = append(p.ops, func(ctx context.Context, tx *sql.Tx, _ map[string]int64) error {
			return invalid("discovery range "+name, s.Discovery.UpdateRangeTx(ctx, tx, r))
		})
	}
	if err := s.planDiscoveryRules(ctx, in, cur, p, removeMissing, invalid); err != nil {
		return err
	}
	if err := s.planDiscoveryExclusions(ctx, in, cur, p, removeMissing, invalid); err != nil {
		return err
	}
	if removeMissing {
		for _, r := range ranges {
			if _, ok := wantRanges[r.Name]; ok {
				continue
			}
			r := r
			p.diff.Removed = append(p.diff.Removed, Change{Kind: "discovery_range", Name: r.Name})
			p.ops = append(p.ops, func(ctx context.Context, tx *sql.Tx, _ map[string]int64) error {
				return s.Discovery.DeleteRangeTx(ctx, tx, r.ID, r.Version)
			})
		}
	}
	return nil
}

// planDiscoveryRules sets the rules as the file has them. It runs after the ranges are created and
// before any is removed, so a rule can name a range the same file adds, and the rules of a removed
// range are gone first.
func (s *Service) planDiscoveryRules(ctx context.Context, in, cur *File, p *plan, removeMissing bool, invalid func(string, error) error) error {
	rules, err := s.Discovery.ListRules(ctx)
	if err != nil {
		return err
	}
	byName := map[string]discovery.Rule{}
	for _, r := range rules {
		byName[r.Name] = r
		p.versions["discovery_rule:"+r.Name] = r.Version
	}
	var want map[string]*FileDiscoveryRule
	if in.Discovery != nil {
		want = in.Discovery.Rules
	}
	for _, name := range sortedKeys(want) {
		fr := want[name]
		if fr == nil {
			fr = &FileDiscoveryRule{}
		}
		if fr.Package != "" && fr.Package != "none" && !slices.Contains(s.HostPackages, fr.Package) {
			return fmt.Errorf("%w: discovery rule %s: package %q is not one a host can have", ErrValidation, name, fr.Package)
		}
		ports := slices.Clone(fr.Ports)
		sort.Ints(ports)
		ports = slices.Compact(ports)
		r := discovery.Rule{Name: name, Range: fr.Range, Ports: ports, Vendor: fr.Vendor, Package: fr.Package, Labels: fr.Labels, Enabled: !fr.Disabled}
		if r.Package == "none" {
			r.Package = ""
		}
		old, exists := byName[name]
		if !exists {
			p.diff.Added = append(p.diff.Added, Change{Kind: "discovery_rule", Name: name})
			p.ops = append(p.ops, func(ctx context.Context, tx *sql.Tx, _ map[string]int64) error {
				_, err := s.Discovery.CreateRuleTx(ctx, tx, r)
				return invalid("discovery rule "+name, err)
			})
			continue
		}
		r.ID, r.Version = old.ID, old.Version
		var curRule *FileDiscoveryRule
		if cur != nil && cur.Discovery != nil {
			curRule = cur.Discovery.Rules[name]
		}
		fields := diffAny(curRule, fromDiscoveryRule(r), false)
		if len(fields) == 0 {
			continue
		}
		p.diff.Changed = append(p.diff.Changed, Change{Kind: "discovery_rule", Name: name, Fields: fields})
		p.ops = append(p.ops, func(ctx context.Context, tx *sql.Tx, _ map[string]int64) error {
			return invalid("discovery rule "+name, s.Discovery.UpdateRuleTx(ctx, tx, r))
		})
	}
	if removeMissing {
		for _, r := range rules {
			if _, ok := want[r.Name]; ok {
				continue
			}
			p.diff.Removed = append(p.diff.Removed, Change{Kind: "discovery_rule", Name: r.Name})
			p.ops = append(p.ops, func(ctx context.Context, tx *sql.Tx, _ map[string]int64) error {
				return s.Discovery.DeleteRuleTx(ctx, tx, r.ID, r.Version)
			})
		}
	}
	return nil
}

// planDiscoveryExclusions sets the list of addresses never scanned as the file has it. An entry is
// kept as ParseEntry normalizes it, so "192.0.2.5/28" and "192.0.2.0/28" are the same entry. Adding
// one takes the devices already found inside it out of the list, as the screen does.
func (s *Service) planDiscoveryExclusions(ctx context.Context, in, cur *File, p *plan, removeMissing bool, invalid func(string, error) error) error {
	stored, err := s.Discovery.ListExclusions(ctx)
	if err != nil {
		return err
	}
	byEntry := map[string]discovery.Exclusion{}
	for _, e := range stored {
		byEntry[e.Entry] = e
		p.versions["discovery_exclusion:"+e.Entry] = e.Version
	}
	var want map[string]*FileExclusion
	if in.Discovery != nil {
		want = in.Discovery.Exclude
	}
	if len(want) > discovery.MaxExclusions {
		return invalid("discovery exclude", &discovery.FieldError{Field: "exclude", Code: "discovery_exclusion_limit", Params: map[string]any{"max": discovery.MaxExclusions}})
	}
	// What the file keeps, by the form the list keeps it in. The removals are planned before the
	// creations: a list that is full and is replaced by another of the same size must not be refused at
	// the limit by a creation that comes before the removal that makes room for it.
	wanted := map[string]bool{}
	for _, key := range sortedKeys(want) {
		if _, _, entry, err := netscan.ParseEntry(key); err == nil {
			wanted[entry] = true
		}
	}
	removed, added := 0, 0
	if removeMissing {
		for _, e := range stored {
			if wanted[e.Entry] {
				continue
			}
			e := e
			removed++
			p.diff.Removed = append(p.diff.Removed, Change{Kind: "discovery_exclusion", Name: e.Entry})
			p.ops = append(p.ops, func(ctx context.Context, tx *sql.Tx, _ map[string]int64) error {
				return s.Discovery.DeleteExclusionTx(ctx, tx, e.ID, e.Version)
			})
		}
	}
	wanted = map[string]bool{}
	for _, key := range sortedKeys(want) {
		fe := want[key]
		if fe == nil {
			fe = &FileExclusion{}
		}
		e := discovery.Exclusion{Entry: key, Note: fe.Note}
		if _, _, entry, err := netscan.ParseEntry(key); err != nil {
			return invalid("discovery exclude "+key, &discovery.FieldError{Field: "entry", Code: "discovery_exclusion_invalid"})
		} else if wanted[entry] {
			return invalid("discovery exclude "+key, &discovery.FieldError{Field: "entry", Code: "discovery_exclusion_taken"})
		} else {
			wanted[entry] = true
			e.Entry = entry
		}
		old, exists := byEntry[e.Entry]
		if !exists {
			added++
			p.diff.Added = append(p.diff.Added, Change{Kind: "discovery_exclusion", Name: e.Entry})
			p.ops = append(p.ops, func(ctx context.Context, tx *sql.Tx, _ map[string]int64) error {
				_, err := s.Discovery.CreateExclusionTx(ctx, tx, e, "config.import")
				return invalid("discovery exclude "+e.Entry, err)
			})
			if err := entryFieldError(e); err != nil { // validated now, so a bad file fails the preview
				return invalid("discovery exclude "+e.Entry, err)
			}
			continue
		}
		e.ID, e.Version = old.ID, old.Version
		var curEx *FileExclusion
		if cur != nil && cur.Discovery != nil {
			curEx = cur.Discovery.Exclude[e.Entry]
		}
		fields := diffAny(curEx, &FileExclusion{Note: e.Note}, false)
		if len(fields) == 0 {
			continue
		}
		if err := entryFieldError(e); err != nil { // validated now, so a bad file fails the preview and not the apply
			return invalid("discovery exclude "+e.Entry, err)
		}
		p.diff.Changed = append(p.diff.Changed, Change{Kind: "discovery_exclusion", Name: e.Entry, Fields: fields})
		p.ops = append(p.ops, func(ctx context.Context, tx *sql.Tx, _ map[string]int64) error {
			return invalid("discovery exclude "+e.Entry, s.Discovery.UpdateExclusionTx(ctx, tx, e))
		})
	}
	if len(stored)-removed+added > discovery.MaxExclusions { // what is kept and what is added, when the file does not remove the rest
		return invalid("discovery exclude", &discovery.FieldError{Field: "exclude", Code: "discovery_exclusion_limit", Params: map[string]any{"max": discovery.MaxExclusions}})
	}
	return nil
}

// entryFieldError is nil for a note the list accepts.
func entryFieldError(e discovery.Exclusion) error {
	if len([]rune(e.Note)) > 200 {
		return &discovery.FieldError{Field: "note", Code: "discovery_invalid_text", Params: map[string]any{"max": 200}}
	}
	return nil
}

// fileSettings is the settings part of a file, for comparing.
type fileSettings struct {
	Pace           string `yaml:"pace"`
	Ports          string `yaml:"ports"`
	ExtraPorts     []int  `yaml:"extra_ports"`
	VendorRegistry bool   `yaml:"vendor_registry"`
	Passive        bool   `yaml:"passive"`
}

func settingsFile(f *File) *fileSettings {
	out := &fileSettings{}
	if f != nil && f.Discovery != nil {
		out.Pace, out.Ports, out.ExtraPorts = f.Discovery.Pace, f.Discovery.Ports, f.Discovery.ExtraPorts
		out.VendorRegistry, out.Passive = f.Discovery.VendorRegistry, f.Discovery.Passive
	}
	return out
}
