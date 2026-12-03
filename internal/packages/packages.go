// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package packages loads the monitoring packages shipped with Epiak (spec 005, research R2): one
// YAML file each, embedded in the binary, naming the collectors an agent runs, the series kept,
// the charts of a host and the thresholds with their defaults.
package packages

import (
	"bytes"
	"embed"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/rbferreira/epiak/internal/keep"
)

//go:embed defs/*.yaml
var defs embed.FS

// Sources of a package (research R1).
const (
	SourceHost    = "host"    // a host's own agent or exporter
	SourceProxmox = "proxmox" // a Proxmox VE cluster's reader
	SourceCoolify = "coolify" // a Coolify instance's reader (spec 012)
	SourcePlugin  = "plugin"  // a plugin's series (spec 074): the package names the plugin
)

// Collectors an agent can run: node_exporter's Essential set, its hardware sensors and textfile
// collectors, node_exporter's vmstat (its OOM kill counter) and timex (clock state), Epiak's failed
// units, its containers (spec 081), its system signals and its pending updates (spec 087). The server sends each agent only
// those it announces (agentproto.Package.For).
var Collectors = []string{"cpu", "meminfo", "filesystem", "diskstats", "netdev", "loadavg", "stat", "pressure", "hwmon", "textfile", "systemd_failed", "docker", "vmstat", "timex", "system", "updates", "listeners", "firewall"}

// Groups are the sections of a host page, in the order they are drawn (spec 031).
var Groups = []string{"overview", "storage", "network", "pressure"}

// Units a chart can use; the UI formats each (spec 004).
var Units = []string{"none", "ratio", "percent", "bytes", "bytes_per_second", "seconds", "celsius"}

// Package is one monitoring package.
type Package struct {
	ID         string      `yaml:"id" json:"id"`
	Version    int         `yaml:"version" json:"version"`
	Source     string      `yaml:"source" json:"source"`
	Plugin     string      `yaml:"plugin" json:"plugin,omitempty"` // the plugin of a plugin package
	Collectors []string    `yaml:"collectors" json:"collectors,omitempty"`
	Keep       []keep.Rule `yaml:"keep" json:"keep,omitempty"`
	Charts     []Chart     `yaml:"charts" json:"charts"`
	Thresholds []Threshold `yaml:"thresholds" json:"thresholds"`

	keep *keep.Set
}

// Chart is one chart of a host page.
type Chart struct {
	ID string `yaml:"id" json:"id"`
	// For limits a proxmox package's chart to one kind of member: "node" or "guest"; "" is both.
	// In a plugin package it is the prefix of the object's id ("switch" for "switch/…").
	For string `yaml:"for" json:"-"`
	// Group is the section of the host page the chart is drawn in (spec 031); "" is "overview".
	Group  string   `yaml:"group" json:"group,omitempty"`
	Unit   string   `yaml:"unit" json:"unit"`
	Series []Series `yaml:"series" json:"series"`
}

// Kinds of Proxmox VE member a chart can be for.
const (
	ForNode  = "node"
	ForGuest = "guest"
)

// ForContainer limits a host package's chart to one container (spec 081): its series are written
// with "$container" as well as "$host", and the host's own page leaves it out.
const ForContainer = "container"

// Kinds of Coolify member a chart can be for.
const (
	ForServer   = "server"
	ForResource = "resource"
)

// Series is one line of a chart: PromQL with $host and $window to fill, and a catalog label.
type Series struct {
	Expr  string `yaml:"expr" json:"expr"`
	Label string `yaml:"label" json:"label,omitempty"`
}

// Threshold is a package's threshold with its defaults (spec 002's thresholds store keeps the
// user's adjustments).
type Threshold struct {
	Name     string   `yaml:"name" json:"name"`
	Expr     string   `yaml:"expr" json:"expr"`
	Op       string   `yaml:"op" json:"op"`
	Unit     string   `yaml:"unit" json:"unit"`
	Value    float64  `yaml:"value" json:"value"`
	ForS     int64    `yaml:"for_s" json:"for_s"`
	Severity string   `yaml:"severity" json:"severity"`
	Labels   []string `yaml:"labels" json:"labels,omitempty"` // what names an incident besides the host
	// What a missing series means (spec 081, FR-022): Missing closes its incident as no_data (the
	// default), recovered or removed; HeldWhile is PromQL that, while it returns the series' host
	// (or any labels the series carries), holds it open instead.
	Missing   string `yaml:"missing" json:"missing,omitempty"`
	HeldWhile string `yaml:"held_while" json:"held_while,omitempty"`
	// EndedWhen and EndedProof say when a series that exists only while its condition holds has
	// ended rather than gone quiet (spec 099, issue 326). EndedWhen is PromQL naming the series
	// the source stopped sending while it kept reporting: older than a companion series of the same
	// push. EndedProof is PromQL for the companion's own word that the source could answer. Both
	// match on the agent's whole identity (host, instance, job). Together they close the incident
	// as recovered after two evaluations; neither is allowed on an occurrence.
	EndedWhen  string `yaml:"ended_when" json:"ended_when,omitempty"`
	EndedProof string `yaml:"ended_proof" json:"ended_proof,omitempty"`
	// Occurrence says the threshold describes something that happened, kept open for a window,
	// not a condition that ends (spec 099): its incident closes as "noted".
	Occurrence bool `yaml:"occurrence" json:"occurrence,omitempty"`
}

// Values of Threshold.Missing.
const (
	MissingNoData    = "no_data"
	MissingRecovered = "recovered"
	MissingRemoved   = "removed"
)

// Keeps reports whether the package keeps a series; a package with no rules keeps nothing, and no
// package (nil) keeps everything.
func (p *Package) Keeps(name string, label func(string) string) bool {
	if p == nil {
		return true
	}
	return p.keep != nil && p.keep.Keep(name, label)
}

// KeepSet is the package's compiled keep rules.
func (p *Package) KeepSet() *keep.Set { return p.keep }

// promString is v as a PromQL string literal.
func promString(v string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(v) + `"`
}

// HostCharts returns the package's charts with $host filled for host; $window stays for the
// client, which knows the step. kind ("node", "guest") leaves out the charts for the other kind of
// Proxmox VE member; "" keeps them all.
func (p *Package) HostCharts(host, kind string) []Chart {
	quoted := promString(host)
	out := make([]Chart, 0, len(p.Charts))
	for _, c := range p.Charts {
		if kind != "" && c.For != "" && c.For != kind {
			continue
		}
		// A container's charts belong to the container's page, never to the host's.
		if c.For == ForContainer && kind != ForContainer {
			continue
		}
		c.Series = slices.Clone(c.Series)
		for j := range c.Series {
			c.Series[j].Expr = strings.ReplaceAll(c.Series[j].Expr, `"$host"`, quoted)
		}
		out = append(out, c)
	}
	return out
}

// ContainerCharts returns the package's charts for one container of a host: those whose for is
// container, with $host and $container filled (spec 081, T030).
func (p *Package) ContainerCharts(host, container string) []Chart {
	quote := promString
	out := []Chart{}
	for _, c := range p.Charts {
		if c.For != ForContainer {
			continue
		}
		c.Series = slices.Clone(c.Series)
		for j := range c.Series {
			e := strings.ReplaceAll(c.Series[j].Expr, `"$host"`, quote(host))
			c.Series[j].Expr = strings.ReplaceAll(e, `"$container"`, quote(container))
		}
		out = append(out, c)
	}
	return out
}

// ContainerCharts returns the charts of one container of a host whose package is pkg (nil for none).
func (s *Set) ContainerCharts(host, container string, pkg *string) []Chart {
	if pkg != nil {
		if p := s.Get(*pkg); p != nil {
			return p.ContainerCharts(host, container)
		}
	}
	return []Chart{}
}

// ChartsFor returns a host's charts: those of its package (pkg, nil for none) and, when a Proxmox VE
// cluster reads it (proxmoxID "node/..." for a node, anything else for a guest), the cluster's, with
// the host filled (spec 005, research R1 and R8).
func (s *Set) ChartsFor(host string, pkg *string, proxmox bool, proxmoxID string) []Chart {
	out := []Chart{}
	if pkg != nil {
		if p := s.Get(*pkg); p != nil {
			out = append(out, p.HostCharts(host, "")...)
		}
	}
	if proxmox {
		if p := s.Get("proxmox"); p != nil {
			kind := ForGuest
			if strings.HasPrefix(proxmoxID, "node/") {
				kind = ForNode
			}
			out = append(out, p.HostCharts(host, kind)...)
		}
	}
	return out
}

// CoolifyCharts returns the charts of the coolify package for a host a Coolify instance reads
// (coolifyID "server/<uuid>" for a server, anything else for a resource), with the host filled.
func (s *Set) CoolifyCharts(host, coolifyID string) []Chart {
	p := s.Get("coolify")
	if p == nil {
		return nil
	}
	kind := ForResource
	if strings.HasPrefix(coolifyID, "server/") {
		kind = ForServer
	}
	return p.HostCharts(host, kind)
}

// PluginCharts returns the charts of the packages of plugin for a host it reads, objectID being the
// host's object: a chart whose for is set is drawn only for objects whose id starts with it and
// "/" (spec 074).
func (s *Set) PluginCharts(host, plugin, objectID string) []Chart {
	kind, _, ok := strings.Cut(objectID, "/")
	if !ok {
		kind = "-" // no kind: only the charts for every object
	}
	var out []Chart
	for _, id := range s.ids {
		if p := s.byID[id]; p.Source == SourcePlugin && p.Plugin == plugin {
			out = append(out, p.HostCharts(host, kind)...)
		}
	}
	return out
}

// Set is every package, by id.
type Set struct {
	byID map[string]*Package
	ids  []string
}

// Get returns a package, or nil.
func (s *Set) Get(id string) *Package { return s.byID[id] }

// All returns the packages in id order.
func (s *Set) All() []*Package {
	out := make([]*Package, 0, len(s.ids))
	for _, id := range s.ids {
		out = append(out, s.byID[id])
	}
	return out
}

// Load reads and checks the embedded packages; validate parses PromQL (query.Parse).
func Load(validate func(string) error) (*Set, error) {
	return load(defs, "defs", validate)
}

func load(fsys fs.FS, dir string, validate func(string) error) (*Set, error) {
	names, err := fs.Glob(fsys, path.Join(dir, "*.yaml"))
	if err != nil {
		return nil, err
	}
	s := &Set{byID: map[string]*Package{}}
	for _, name := range names {
		b, err := fs.ReadFile(fsys, name)
		if err != nil {
			return nil, err
		}
		p, err := parse(b, validate)
		if err != nil {
			return nil, fmt.Errorf("packages: %s: %w", path.Base(name), err)
		}
		if s.byID[p.ID] != nil {
			return nil, fmt.Errorf("packages: %s: id %q used twice", path.Base(name), p.ID)
		}
		for _, c := range p.Charts { // a host page shows several packages' charts, titled by id
			for _, other := range s.byID {
				// A host has one host package, so those may share ids: the Windows package's
				// charts are the Linux package's, for the same meaning (spec 022).
				if p.Source == SourceHost && other.Source == SourceHost {
					continue
				}
				if slices.ContainsFunc(other.Charts, func(o Chart) bool { return o.ID == c.ID }) {
					return nil, fmt.Errorf("packages: %s: chart id %q is also %s's", path.Base(name), c.ID, other.ID)
				}
			}
		}
		s.byID[p.ID] = p
		s.ids = append(s.ids, p.ID)
	}
	sort.Strings(s.ids)
	return s, nil
}

// chartKindFits reports whether a chart can be for kind in a package of source: container in a host
// package, node or guest in a proxmox package, server or resource in a coolify one.
func chartKindFits(source, kind string) bool {
	switch source {
	case SourceHost:
		return kind == ForContainer
	case SourceProxmox:
		return kind == ForNode || kind == ForGuest
	case SourceCoolify:
		return kind == ForServer || kind == ForResource
	case SourcePlugin:
		return idRe.MatchString(kind)
	}
	return false
}

var idRe = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

func parse(b []byte, validate func(string) error) (*Package, error) {
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	var p Package
	if err := dec.Decode(&p); err != nil {
		return nil, err
	}
	switch {
	case !idRe.MatchString(p.ID):
		return nil, fmt.Errorf("id %q: lowercase letters, digits and _", p.ID)
	case p.Version < 1:
		return nil, fmt.Errorf("version must be 1 or more")
	case p.Source != SourceHost && p.Source != SourceProxmox && p.Source != SourceCoolify && p.Source != SourcePlugin:
		return nil, fmt.Errorf("source %q: host, proxmox, coolify or plugin", p.Source)
	case (p.Source == SourcePlugin) != (p.Plugin != ""), p.Plugin != "" && !idRe.MatchString(p.Plugin):
		return nil, fmt.Errorf("plugin %q: a plugin package names its plugin, and only it does", p.Plugin)
	case p.Source != SourceHost && (len(p.Collectors) > 0 || len(p.Keep) > 0):
		return nil, fmt.Errorf("a %s package names no collectors or keep rules", p.Source)
	}
	for _, c := range p.Collectors {
		if !slices.Contains(Collectors, c) {
			return nil, fmt.Errorf("collector %q unknown", c)
		}
	}
	set, err := keep.Compile(p.Keep)
	if err != nil {
		return nil, err
	}
	p.keep = set
	charts := map[string]bool{}
	for _, c := range p.Charts {
		if !idRe.MatchString(c.ID) || charts[c.ID] {
			return nil, fmt.Errorf("chart id %q: invalid or used twice", c.ID)
		}
		charts[c.ID] = true
		if !slices.Contains(Units, c.Unit) {
			return nil, fmt.Errorf("chart %s: unit %q unknown", c.ID, c.Unit)
		}
		if c.For != "" && !chartKindFits(p.Source, c.For) {
			return nil, fmt.Errorf("chart %s: for %q: container in a host package, node or guest in a proxmox one, server or resource in a coolify one, an id prefix in a plugin one", c.ID, c.For)
		}
		if len(c.Series) == 0 {
			return nil, fmt.Errorf("chart %s: no series", c.ID)
		}
		for _, sr := range c.Series {
			q := strings.NewReplacer(`"$host"`, `"x"`, `"$container"`, `"x"`, "$window", "5m").Replace(sr.Expr)
			if err := validate(q); err != nil {
				return nil, fmt.Errorf("chart %s: %w", c.ID, err)
			}
		}
	}
	names := map[string]bool{}
	for _, t := range p.Thresholds {
		switch {
		case !idRe.MatchString(t.Name) || names[t.Name]:
			return nil, fmt.Errorf("threshold %q: invalid or used twice", t.Name)
		case t.Op != ">" && t.Op != "<":
			return nil, fmt.Errorf("threshold %s: op %q: > or <", t.Name, t.Op)
		case !slices.Contains([]string{"critical", "high", "medium", "info"}, t.Severity):
			return nil, fmt.Errorf("threshold %s: severity %q", t.Name, t.Severity)
		case t.ForS < 0:
			return nil, fmt.Errorf("threshold %s: for_s below 0", t.Name)
		case t.Missing != "" && t.Missing != MissingNoData && t.Missing != MissingRecovered && t.Missing != MissingRemoved:
			return nil, fmt.Errorf("threshold %s: missing %q: no_data, recovered or removed", t.Name, t.Missing)
		}
		if t.HeldWhile != "" {
			if err := validate(t.HeldWhile); err != nil {
				return nil, fmt.Errorf("threshold %s: held_while: %w", t.Name, err)
			}
		}
		if (t.EndedWhen == "") != (t.EndedProof == "") {
			return nil, fmt.Errorf("threshold %s: ended_when and ended_proof go together", t.Name)
		}
		if t.EndedWhen != "" {
			if t.Occurrence {
				return nil, fmt.Errorf("threshold %s: an occurrence ends by its window, not by ended_when", t.Name)
			}
			for _, q := range []string{t.EndedWhen, t.EndedProof} {
				if err := validate(q); err != nil {
					return nil, fmt.Errorf("threshold %s: ended_when: %w", t.Name, err)
				}
			}
		}
		names[t.Name] = true
		if err := validate(t.Expr); err != nil {
			return nil, fmt.Errorf("threshold %s: %w", t.Name, err)
		}
	}
	return &p, nil
}

// labVMSeries is the lab VM's whole set of series with no package (research R3), the base of the
// estimates of a package's cost.
//
//go:embed testdata/lab-vm.prom
var labVMSeries string

var labLine = regexp.MustCompile(`([a-zA-Z_][a-zA-Z0-9_]*)="([^"]*)"`)

// labLines calls fn with each of the lab VM's series: its line, name and labels.
func labLines(fn func(line, name string, labels map[string]string)) {
	for _, line := range strings.Split(labVMSeries, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line[0] == '#' {
			continue
		}
		name, rest, _ := strings.Cut(line, "{")
		labels := map[string]string{}
		for _, m := range labLine.FindAllStringSubmatch(rest, -1) {
			labels[m[1]] = m[2]
		}
		fn(line, name, labels)
	}
}

// UnfilteredRatio is how many series an agent sends with no package for each one p keeps,
// measured on the lab VM (research R3: 349 for about 90 with the Linux package). 1 for a package
// with no keep rules.
func (p *Package) UnfilteredRatio() float64 {
	if p == nil || p.keep == nil {
		return 1
	}
	all, kept := 0, 0
	labLines(func(_, name string, labels map[string]string) {
		all++
		if p.Keeps(name, func(k string) string { return labels[k] }) {
			kept++
		}
	})
	if kept == 0 {
		return 1
	}
	return float64(all) / float64(kept)
}

// LabSeries returns the lab VM's series that p keeps, as name{labels} lines: what an agent with p
// sends for a host like it. The benchmark's agents send these (research R12).
func (p *Package) LabSeries() []string {
	var out []string
	labLines(func(line, name string, labels map[string]string) {
		if p.Keeps(name, func(k string) string { return labels[k] }) {
			out = append(out, line)
		}
	})
	return out
}
