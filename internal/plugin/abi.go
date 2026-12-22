// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package plugin runs discovery plugins as sandboxed WebAssembly modules on wazero (ADR-0017,
// spec 067). It is the only package that imports the runtime, a boundary a test enforces.
//
// The interface a module implements is epiak.plugin/v1: exports epiak_abi, epiak_alloc, describe,
// discover and, optionally, test; imports epiak.http and epiak.log. Its JSON shapes are in
// docs/plugins/epiak.plugin.v1.schema.json. This file holds the shapes and their validation.
package plugin

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"regexp"
	"slices"
	"strings"

	"github.com/rbferreira/epiak/internal/agentapi"
)

// ABI is the interface version of describe's answer.
const ABI = "epiak.plugin/v1"

// ProvidesAgent is the one kind of plugin besides a discovery one: it also exports agent_turn
// (epiak.agent/v1, spec 109).
const ProvidesAgent = "agent"

// Setting types a plugin may ask for.
const (
	TypeString      = "string"
	TypeSecret      = "secret"
	TypeURL         = "url"
	TypeFingerprint = "fingerprint"
	TypeInt         = "int"
	TypeBool        = "bool"
)

// Object kinds and states.
const (
	KindNode        = "node"
	KindGuest       = "guest"
	KindContainer   = "container"
	KindApplication = "application"
	KindService     = "service"
	KindDevice      = "device"

	StateUp      = "up"
	StateDown    = "down"
	StateStopped = "stopped"
	StateUnknown = "unknown"
)

var (
	kinds         = []string{KindNode, KindGuest, KindContainer, KindApplication, KindService, KindDevice}
	states        = []string{StateUp, StateDown, StateStopped, StateUnknown}
	settingTypes  = []string{TypeString, TypeSecret, TypeURL, TypeFingerprint, TypeInt, TypeBool}
	namePattern   = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,62}$`)
	keyPattern    = regexp.MustCompile(`^[a-z][a-z0-9_]{0,40}$`)
	plainIdentity = []string{"mac", "machine-id", "hostname"}
)

// Limits of the answers, so a plugin cannot fill the inventory.
const (
	maxObjects     = 10000
	maxSettings    = 40
	maxAddresses   = 16
	maxLabels      = 32
	maxIdentifiers = 16
	maxText        = 200
)

// SettingDef is one value a plugin asks the administrator for.
type SettingDef struct {
	Key      string `json:"key"`
	Type     string `json:"type"`
	Label    string `json:"label"`
	Required bool   `json:"required"`
}

// Describe is a plugin's answer to `describe`: what it is and what it asks for. Provides is ""
// for a discovery plugin and "agent" for one that also holds an agent; Agent is its block, present
// exactly when Provides is "agent" (spec 109).
type Describe struct {
	ABI      string          `json:"abi"`
	Name     string          `json:"name"`
	Version  string          `json:"version"`
	Title    string          `json:"title"`
	Settings []SettingDef    `json:"settings"`
	Hosts    []string        `json:"hosts"` // keys of url settings whose host the plugin reaches
	Provides string          `json:"provides,omitempty"`
	Agent    *agentapi.Agent `json:"agent,omitempty"`
}

// Object is something a plugin found (ADR-0017).
type Object struct {
	ID          string            `json:"id"`
	Kind        string            `json:"kind"`
	Name        string            `json:"name"`
	State       string            `json:"state"`
	Parent      string            `json:"parent,omitempty"`
	Addresses   []string          `json:"addresses,omitempty"`
	Labels      map[string]string `json:"labels,omitempty"`
	Identifiers map[string]string `json:"identifiers,omitempty"`
	Metrics     string            `json:"metrics,omitempty"`
	VLAN        int               `json:"vlan,omitempty"`
	Switch      string            `json:"switch,omitempty"`
	Port        string            `json:"port,omitempty"`
}

// CallError is a failure the plugin itself reported: a short code and a message for the
// administrator.
type CallError struct {
	Code    string `json:"code"`
	Message string `json:"message" i18n:"external"`
}

func (e *CallError) Error() string { return e.Code + ": " + e.Message }

// TestResult is what the Test button shows.
type TestResult struct {
	OK           bool         `json:"ok"`
	Error        *CallError   `json:"error,omitempty" i18n:"external"`
	UsedDiscover bool         `json:"used_discover"`
	DurationMs   int64        `json:"duration_ms"`
	Objects      []Object     `json:"objects,omitempty"`
	Problems     []string     `json:"-"`
	Describe     *Describe    `json:"-"`
	_            struct{}     `json:"-"`
	Limits       *Limits      `json:"-"`
	Calls        *CallSummary `json:"-"`
}

// CallSummary counts what a call did, for the log.
type CallSummary struct{ HTTPRequests int }

// Refusal reasons: the code is an error code of the API (and a message of the catalogs).
const (
	CodeNotAPlugin   = "plugin_not_a_plugin"
	CodeNoABI        = "plugin_no_abi"
	CodeWrongABI     = "plugin_wrong_abi"
	CodeExtism       = "plugin_extism"
	CodeBadDescribe  = "plugin_bad_describe"
	CodeTooLarge     = "plugin_too_large"
	CodeBadImport    = "plugin_bad_import"
	CodeBadSignature = "plugin_bad_signature"
	CodeBadAgent     = "plugin_bad_agent"
)

// RefusedError says why a module was not installed.
type RefusedError struct {
	Code   string
	Reason string
}

func (e *RefusedError) Error() string { return e.Code + ": " + e.Reason }

func refuse(code, format string, args ...any) *RefusedError {
	return &RefusedError{Code: code, Reason: fmt.Sprintf(format, args...)}
}

// ValidName reports whether s can name a plugin.
func ValidName(s string) bool { return namePattern.MatchString(s) }

// reservedName says whether a plugin of this name would write under a metric prefix the agent
// already owns (node_, epiak_): only a module signed by the project may take it. The prefix is the
// name with - and . as _, as in SeriesOf.
func reservedName(s string) bool {
	switch strings.NewReplacer("-", "_", ".", "_").Replace(s) {
	case "node", "epiak":
		return true
	}
	return false
}

// ParseDescribe decodes and validates describe's answer.
func ParseDescribe(raw []byte) (*Describe, error) {
	var env struct {
		Error *CallError `json:"error" i18n:"external"`
	}
	if json.Unmarshal(raw, &env) == nil && env.Error != nil {
		return nil, refuse(CodeBadDescribe, "describe failed: %s", env.Error.Error())
	}
	var d Describe
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	if err := dec.Decode(&d); err != nil {
		return nil, refuse(CodeBadDescribe, "describe did not answer JSON of the right shape: %v", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, refuse(CodeBadDescribe, "describe answered more than one JSON document")
	}
	if err := d.Validate(); err != nil {
		return nil, err
	}
	return &d, nil
}

// Validate checks a Describe against the contract; the error is a *RefusedError.
func (d *Describe) Validate() error {
	bad := func(format string, args ...any) error { return refuse(CodeBadDescribe, format, args...) }
	if d.ABI != ABI {
		return refuse(CodeWrongABI, "describe.abi is %q, this Epiak speaks %q", d.ABI, ABI)
	}
	if !namePattern.MatchString(d.Name) {
		return bad("describe.name %q must be lower-case letters, digits, '.', '_' or '-' (1 to 63, starting with a letter or digit)", d.Name)
	}
	if strings.TrimSpace(d.Version) == "" || len(d.Version) > 64 {
		return bad("describe.version must be 1 to 64 characters")
	}
	if len(d.Title) > 120 {
		return bad("describe.title is longer than 120 characters")
	}
	if len(d.Settings) > maxSettings {
		return bad("describe.settings has more than %d entries", maxSettings)
	}
	byKey := map[string]SettingDef{}
	for i, s := range d.Settings {
		if !keyPattern.MatchString(s.Key) {
			return bad("describe.settings[%d].key %q must be lower-case letters, digits and '_', starting with a letter", i, s.Key)
		}
		if _, dup := byKey[s.Key]; dup {
			return bad("describe.settings[%d].key %q is repeated", i, s.Key)
		}
		if !slices.Contains(settingTypes, s.Type) {
			return bad("describe.settings[%d].type %q must be one of %s", i, s.Type, strings.Join(settingTypes, ", "))
		}
		if len(s.Label) > 120 {
			return bad("describe.settings[%d].label is longer than 120 characters", i)
		}
		byKey[s.Key] = s
	}
	seen := map[string]bool{}
	for i, h := range d.Hosts {
		s, ok := byKey[h]
		switch {
		case !ok:
			return bad("describe.hosts[%d] %q is not the key of a setting", i, h)
		case s.Type != TypeURL:
			return bad("describe.hosts[%d] %q is a %s setting; hosts name url settings", i, h, s.Type)
		case seen[h]:
			return bad("describe.hosts[%d] %q is repeated", i, h)
		}
		seen[h] = true
	}
	switch d.Provides {
	case "", ProvidesAgent:
	default:
		return refuse(CodeBadAgent, "describe.provides %q must be %q or absent", d.Provides, ProvidesAgent)
	}
	if d.Provides == ProvidesAgent {
		if d.Agent == nil {
			return refuse(CodeBadAgent, "describe.provides is %q but there is no agent block", ProvidesAgent)
		}
		if err := d.Agent.Validate(); err != nil {
			return refuse(CodeBadAgent, "describe.agent is not acceptable: %v", err)
		}
	} else if d.Agent != nil {
		return refuse(CodeBadAgent, "describe has an agent block but provides is not %q", ProvidesAgent)
	}
	if d.Settings == nil {
		d.Settings = []SettingDef{}
	}
	if d.Hosts == nil {
		d.Hosts = []string{}
	}
	return nil
}

// Setting returns the definition of key.
func (d *Describe) Setting(key string) (SettingDef, bool) {
	for _, s := range d.Settings {
		if s.Key == key {
			return s, true
		}
	}
	return SettingDef{}, false
}

// ErrBadAnswer is the base of an answer that breaks the contract.
var ErrBadAnswer = errors.New("plugin: the answer breaks the contract")

// ParseObjects decodes and validates discover's answer. A plugin that reports an error gets a
// *CallError back.
func ParseObjects(raw []byte) ([]Object, error) {
	var env struct {
		Objects []Object   `json:"objects"`
		Error   *CallError `json:"error" i18n:"external"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("%w: discover did not answer JSON of the right shape: %w", ErrBadAnswer, err)
	}
	if env.Error != nil {
		return nil, env.Error
	}
	if problems := ValidateObjects(env.Objects); len(problems) > 0 {
		return nil, fmt.Errorf("%w: %s", ErrBadAnswer, strings.Join(first(problems, 5), "; "))
	}
	for i := range env.Objects {
		if env.Objects[i].State == "" {
			env.Objects[i].State = StateUnknown
		}
	}
	if env.Objects == nil {
		env.Objects = []Object{}
	}
	return env.Objects, nil
}

func first(s []string, n int) []string {
	if len(s) > n {
		return append(slices.Clone(s[:n]), fmt.Sprintf("and %d more", len(s)-n))
	}
	return s
}

// ValidateObjects returns what is wrong with objects, one line each with the path of the field.
// An unresolvable parent is not an error here (the sync ignores it); see ParentProblems.
func ValidateObjects(objs []Object) []string {
	var out []string
	if len(objs) > maxObjects {
		return []string{fmt.Sprintf("discover.objects has %d entries; at most %d", len(objs), maxObjects)}
	}
	ids := map[string]bool{}
	for i, o := range objs {
		at := func(f string) string { return fmt.Sprintf("discover.objects[%d].%s", i, f) }
		if o.ID == "" || len(o.ID) > maxText {
			out = append(out, at("id")+" must be 1 to 200 characters")
		} else if ids[o.ID] {
			out = append(out, at("id")+fmt.Sprintf(" %q is repeated; ids are unique in one answer", o.ID))
		}
		ids[o.ID] = true
		if !slices.Contains(kinds, o.Kind) {
			out = append(out, at("kind")+fmt.Sprintf(" %q must be one of %s", o.Kind, strings.Join(kinds, ", ")))
		}
		if strings.TrimSpace(o.Name) == "" || len(o.Name) > maxText {
			out = append(out, at("name")+" must be 1 to 200 characters")
		}
		if o.State != "" && !slices.Contains(states, o.State) {
			out = append(out, at("state")+fmt.Sprintf(" %q must be one of %s", o.State, strings.Join(states, ", ")))
		}
		if len(o.Parent) > maxText {
			out = append(out, at("parent")+" is longer than 200 characters")
		}
		if len(o.Addresses) > maxAddresses {
			out = append(out, at("addresses")+fmt.Sprintf(" has more than %d entries", maxAddresses))
		}
		for j, a := range o.Addresses {
			if net.ParseIP(a) == nil && !validHostname(a) {
				out = append(out, at(fmt.Sprintf("addresses[%d]", j))+fmt.Sprintf(" %q is neither an IP address nor a host name", a))
			}
		}
		if len(o.Labels) > maxLabels {
			out = append(out, at("labels")+fmt.Sprintf(" has more than %d entries", maxLabels))
		}
		if len(o.Identifiers) > maxIdentifiers {
			out = append(out, at("identifiers")+fmt.Sprintf(" has more than %d entries", maxIdentifiers))
		}
		for k := range o.Identifiers {
			if !slices.Contains(plainIdentity, k) && !strings.Contains(k, ".") {
				out = append(out, at("identifiers")+fmt.Sprintf(" key %q must be mac, machine-id, hostname or namespaced such as proxmox.vmid", k))
			}
		}
		if o.VLAN < 0 || o.VLAN > 4094 {
			out = append(out, at("vlan")+" must be 0 to 4094")
		}
		if len(o.Metrics) > 1<<20 {
			out = append(out, at("metrics")+" is larger than 1 MiB")
		}
	}
	return out
}

// ParentProblems lists the objects whose parent is not the id of another object of the answer.
func ParentProblems(objs []Object) []string {
	ids := map[string]bool{}
	for _, o := range objs {
		ids[o.ID] = true
	}
	var out []string
	for i, o := range objs {
		if o.Parent != "" && !ids[o.Parent] {
			out = append(out, fmt.Sprintf("discover.objects[%d].parent %q is not the id of any object in the answer", i, o.Parent))
		}
	}
	return out
}

var hostPattern = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?)*$`)

func validHostname(s string) bool { return len(s) <= 253 && hostPattern.MatchString(s) }
