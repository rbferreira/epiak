// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/discovery"
	"github.com/rbferreira/epiak/internal/packages"
	"github.com/rbferreira/epiak/internal/server"
)

// Network discovery, part 1 (spec 065, contracts/rest-api.yaml). Administrators only: the ranges
// and what was found describe the network. Nothing here scans by itself; a scan starts from
// POST /discovery/ranges/{id}/scan or an enabled schedule.
func (a *API) registerDiscovery() {
	admin := access{perm: auth.PermAdmin}
	a.handle("GET", "/settings/discovery", admin, a.getDiscoverySettings)
	a.handle("PUT", "/settings/discovery", admin, a.putDiscoverySettings)
	a.handle("GET", "/discovery/estimate", admin, a.discoveryEstimate)
	a.handle("GET", "/discovery/status", admin, a.discoveryStatus)
	a.handle("GET", "/discovery/ranges", admin, a.listDiscoveryRanges)
	a.handle("POST", "/discovery/ranges", admin, a.createDiscoveryRange)
	a.handle("PATCH", "/discovery/ranges/{id}", admin, a.updateDiscoveryRange)
	a.handle("DELETE", "/discovery/ranges/{id}", admin, a.deleteDiscoveryRange)
	a.handle("POST", "/discovery/ranges/{id}/scan", admin, a.scanDiscoveryRange)
	a.handle("GET", "/discovery/agents", admin, a.discoveryAgents) // spec 070
	a.handle("GET", "/discovery/devices", admin, a.listDiscoveryDevices)
	a.handle("PATCH", "/discovery/devices/{id}", admin, a.markDiscoveryDevice)
	a.handle("POST", "/discovery/devices/hosts", admin, a.adoptDiscoveryDevices)
	// Spec 066: identification, rules, new devices.
	a.handle("GET", "/discovery/new-devices", admin, a.newDiscoveryDevices)
	a.handle("GET", "/discovery/rules", admin, a.listDiscoveryRules)
	a.handle("POST", "/discovery/rules", admin, a.createDiscoveryRule)
	a.handle("PATCH", "/discovery/rules/{id}", admin, a.updateDiscoveryRule)
	a.handle("DELETE", "/discovery/rules/{id}", admin, a.deleteDiscoveryRule)
	// Spec 106: the addresses never scanned.
	a.handle("GET", "/discovery/exclusions", admin, a.listDiscoveryExclusions)
	a.handle("POST", "/discovery/exclusions", admin, a.createDiscoveryExclusion)
	a.handle("PATCH", "/discovery/exclusions/{id}", admin, a.updateDiscoveryExclusion)
	a.handle("DELETE", "/discovery/exclusions/{id}", admin, a.deleteDiscoveryExclusion)
}

func (a *API) discoveryStore() *discovery.Store { return a.Discovery.Store }

// discoverySettingsView is the settings with what they mean: how many ports a scan connects to and
// how fast it probes.
type discoverySettingsView struct {
	discovery.Settings
	PortCount int `json:"port_count"`
	Rate      int `json:"rate"`
	WaitS     int `json:"wait_s"`
	// Spec 066: whether this server can listen to neighbor notifications, and how the vendor
	// registry download is going.
	PassiveSupported bool      `json:"passive_supported"`
	OUI              ouiStatus `json:"oui"`
}

// ouiStatus is the state of the IEEE registry: when it was last downloaded, how many vendors it
// holds, and why the last attempt failed, if it did.
type ouiStatus struct {
	URL       string     `json:"url"`
	UpdatedAt *time.Time `json:"updated_at"`
	Entries   int        `json:"entries"`
	Error     string     `json:"error,omitempty" i18n:"external"`
	ErrorAt   *time.Time `json:"error_at"`
}

func settingsView(s discovery.Settings) discoverySettingsView {
	pace, _ := discovery.PaceByName(s.Pace)
	return discoverySettingsView{Settings: s, PortCount: len(discovery.PortList(s.PortList, s.ExtraPorts)), Rate: pace.Rate, WaitS: int(pace.Wait.Seconds()),
		PassiveSupported: discovery.PassiveSupported,
		OUI:              ouiStatus{URL: discovery.OUIURL, UpdatedAt: s.OUIUpdatedAt, Entries: s.OUIEntries, Error: s.OUIError, ErrorAt: s.OUIErrorAt}}
}

func (a *API) getDiscoverySettings(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	s, err := a.discoveryStore().GetSettings(r.Context())
	if err != nil {
		return err
	}
	w.Header().Set("ETag", strconv.FormatInt(s.Version, 10))
	server.WriteJSON(w, http.StatusOK, settingsView(s))
	return nil
}

type discoverySettingsInput struct {
	Pace       *string `json:"pace"`
	PortList   *string `json:"port_list"`
	ExtraPorts *[]int  `json:"extra_ports"`
	// Spec 066, both off by default.
	OUIEnabled     *bool `json:"oui_enabled"`
	PassiveEnabled *bool `json:"passive_enabled"`
}

func (a *API) putDiscoverySettings(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	version, err := ifMatch(r)
	if err != nil {
		return err
	}
	var in discoverySettingsInput
	if err := decode(r, &in); err != nil {
		return err
	}
	cur, err := a.discoveryStore().GetSettings(r.Context())
	if err != nil {
		return err
	}
	if in.Pace != nil {
		cur.Pace = *in.Pace
	}
	if in.PortList != nil {
		cur.PortList = *in.PortList
	}
	if in.ExtraPorts != nil {
		cur.ExtraPorts = *in.ExtraPorts
	}
	if in.OUIEnabled != nil {
		cur.OUIEnabled = *in.OUIEnabled
	}
	if in.PassiveEnabled != nil {
		if *in.PassiveEnabled && !discovery.PassiveSupported {
			return fieldError("passive_enabled", "discovery_passive_unsupported", nil)
		}
		cur.PassiveEnabled = *in.PassiveEnabled
	}
	saved, err := a.discoveryStore().PutSettings(r.Context(), cur, version, p.User.Username)
	if err != nil {
		return err
	}
	a.record(r.Context(), r, p, "discovery.settings", "settings", map[string]any{"pace": saved.Pace, "port_list": saved.PortList, "extra_ports": len(saved.ExtraPorts),
		"oui_enabled": saved.OUIEnabled, "passive_enabled": saved.PassiveEnabled})
	a.Discovery.Wake() // the registry is downloaded or unloaded, the listener started or stopped
	w.Header().Set("ETag", strconv.FormatInt(saved.Version, 10))
	server.WriteJSON(w, http.StatusOK, settingsView(saved))
	return nil
}

// discoveryEstimate says how long a scan of a range would take, before it is saved. The pace and
// port list default to the saved ones; the query may try others.
func (a *API) discoveryEstimate(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	prefix, err := discovery.ParseCIDR(r.URL.Query().Get("cidr"))
	if err != nil {
		return err
	}
	s, err := a.discoveryStore().GetSettings(r.Context())
	if err != nil {
		return err
	}
	if v := r.URL.Query().Get("pace"); v != "" {
		s.Pace = v
	}
	if v := r.URL.Query().Get("port_list"); v != "" {
		s.PortList = v
	}
	if v, ok := r.URL.Query()["extra_ports"]; ok {
		s.ExtraPorts = nil
		for _, f := range strings.FieldsFunc(strings.Join(v, ","), func(r rune) bool { return r == ',' || r == ' ' }) {
			n, err := strconv.Atoi(f)
			if err != nil {
				return fieldError("extra_ports", "out_of_range", map[string]any{"min": 1, "max": 65535})
			}
			s.ExtraPorts = append(s.ExtraPorts, n)
		}
	}
	if err := discovery.ValidateSettings(&s); err != nil {
		return err
	}
	pace, _ := discovery.PaceByName(s.Pace)
	ports := len(discovery.PortList(s.PortList, s.ExtraPorts))
	n := discovery.Count(prefix)
	server.WriteJSON(w, http.StatusOK, map[string]any{"cidr": prefix.String(), "addresses": n, "ports": ports, "seconds": int(discovery.Estimate(n, ports, pace).Seconds())})
	return nil
}

func (a *API) discoveryStatus(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	server.WriteJSON(w, http.StatusOK, a.Discovery.Status(r.Context()))
	return nil
}

func (a *API) listDiscoveryRanges(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	rs, err := a.discoveryStore().ListRanges(r.Context())
	if err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusOK, map[string]any{"ranges": rs})
	return nil
}

type discoveryRangeInput struct {
	Name            *string `json:"name"`
	CIDR            *string `json:"cidr"`
	ScheduleEnabled *bool   `json:"schedule_enabled"`
	IntervalS       *int64  `json:"interval_s"`
	// Spec 070: who scans the range: "server" (default) or "agent", with the host of the agent.
	ScanFrom *string `json:"scan_from"`
	Agent    *string `json:"agent"`
}

func (a *API) createDiscoveryRange(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	var in discoveryRangeInput
	if err := decode(r, &in); err != nil {
		return err
	}
	if in.Name == nil || in.CIDR == nil {
		return server.Errorf(http.StatusBadRequest, "invalid_input", nil)
	}
	rg := discovery.Range{Name: *in.Name, CIDR: *in.CIDR}
	if in.ScheduleEnabled != nil {
		rg.ScheduleEnabled = *in.ScheduleEnabled
	}
	if in.IntervalS != nil {
		rg.IntervalS = *in.IntervalS
	}
	if in.ScanFrom != nil {
		rg.ScanFrom = *in.ScanFrom
	}
	if in.Agent != nil {
		rg.Agent = *in.Agent
	}
	created, err := a.discoveryStore().CreateRange(r.Context(), rg)
	if err != nil {
		return err
	}
	a.record(r.Context(), r, p, "discovery.range_create", "discovery_range:"+created.Name, map[string]any{"cidr": created.CIDR, "schedule": created.ScheduleEnabled, "scan_from": created.ScanFrom, "agent": created.Agent})
	w.Header().Set("ETag", strconv.FormatInt(created.Version, 10))
	server.WriteJSON(w, http.StatusCreated, created)
	return nil
}

func (a *API) updateDiscoveryRange(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	version, err := ifMatch(r)
	if err != nil {
		return err
	}
	var in discoveryRangeInput
	if err := decode(r, &in); err != nil {
		return err
	}
	cur, err := a.discoveryStore().GetRange(r.Context(), id)
	if err != nil {
		return err
	}
	next := cur
	next.Version = version
	var fields []string
	if in.Name != nil && *in.Name != cur.Name {
		next.Name = *in.Name
		fields = append(fields, "name")
	}
	if in.CIDR != nil && *in.CIDR != cur.CIDR {
		next.CIDR = *in.CIDR
		fields = append(fields, "cidr")
	}
	if in.IntervalS != nil && *in.IntervalS != cur.IntervalS {
		next.IntervalS = *in.IntervalS
		fields = append(fields, "interval_s")
	}
	if in.ScanFrom != nil && *in.ScanFrom != cur.ScanFrom {
		next.ScanFrom = *in.ScanFrom
		fields = append(fields, "scan_from")
	}
	if in.Agent != nil && *in.Agent != cur.Agent {
		next.Agent = *in.Agent
		fields = append(fields, "agent")
	}
	scheduleChanged := in.ScheduleEnabled != nil && *in.ScheduleEnabled != cur.ScheduleEnabled
	if scheduleChanged {
		next.ScheduleEnabled = *in.ScheduleEnabled
	}
	saved, err := a.discoveryStore().UpdateRange(r.Context(), next)
	if err != nil {
		return err
	}
	if len(fields) > 0 {
		a.record(r.Context(), r, p, "discovery.range_update", "discovery_range:"+saved.Name, map[string]any{"fields": fields})
	}
	if scheduleChanged {
		a.record(r.Context(), r, p, "discovery.schedule", "discovery_range:"+saved.Name, map[string]any{"enabled": saved.ScheduleEnabled, "interval_s": saved.IntervalS})
	}
	w.Header().Set("ETag", strconv.FormatInt(saved.Version, 10))
	server.WriteJSON(w, http.StatusOK, saved)
	return nil
}

func (a *API) deleteDiscoveryRange(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	version, err := ifMatch(r)
	if err != nil {
		return err
	}
	cur, err := a.discoveryStore().GetRange(r.Context(), id)
	if err != nil {
		return err
	}
	if err := a.discoveryStore().DeleteRange(r.Context(), id, version); err != nil {
		return err
	}
	a.record(r.Context(), r, p, "discovery.range_delete", "discovery_range:"+cur.Name, map[string]any{"cidr": cur.CIDR})
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// scanDiscoveryRange puts a range in the queue; the scan runs when its turn comes. A range already
// running or waiting is not queued again (queued false).
func (a *API) scanDiscoveryRange(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	rg, err := a.discoveryStore().GetRange(r.Context(), id)
	if err != nil {
		return err
	}
	queued, skipped, err := a.Discovery.Request(r.Context(), id)
	if err != nil {
		return err
	}
	if queued {
		detail := map[string]any{"trigger": "manual", "cidr": rg.CIDR}
		if rg.ScanFrom == discovery.ScanFromAgent {
			detail["agent"] = rg.Agent
		}
		a.record(r.Context(), r, p, "discovery.scan", "discovery_range:"+rg.Name, detail)
	}
	body := map[string]any{"queued": queued}
	if skipped != "" { // an agent's range whose agent cannot scan now: shown on the range, not kept in a queue
		body["skipped"] = skipped
	}
	server.WriteJSON(w, http.StatusAccepted, body)
	return nil
}

// discoveryAgents lists the agents that could scan a range: those whose host has an address inside it.
// An agent too old to know the job is listed, not eligible, with the reason (spec 070).
func (a *API) discoveryAgents(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	prefix, err := discovery.ParseCIDR(r.URL.Query().Get("cidr"))
	if err != nil {
		return err
	}
	opts, err := a.discoveryStore().AgentOptions(r.Context(), prefix)
	if err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusOK, map[string]any{"cidr": prefix.String(), "agents": opts})
	return nil
}

func (a *API) listDiscoveryDevices(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	show := r.URL.Query().Get("show")
	if show != discovery.ShowListed && show != discovery.ShowIgnored && show != discovery.ShowAll {
		return fieldError("show", "invalid_choice", map[string]any{"allowed": "ignored, all"})
	}
	ds, err := a.discoveryStore().ListDevices(r.Context(), show)
	if err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusOK, map[string]any{"devices": ds})
	return nil
}

// markDiscoveryDevice changes a device: its mark (known, ignored, new again), that someone opened
// it (seen), and what a person wrote on it (vendor, name, type; an empty text clears the edit).
func (a *API) markDiscoveryDevice(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var in struct {
		State  *string `json:"state"`
		Seen   *bool   `json:"seen"`
		Vendor *string `json:"vendor"`
		Name   *string `json:"name"`
		Type   *string `json:"type"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	edits := in.Vendor != nil || in.Name != nil || in.Type != nil
	if in.State == nil && in.Seen == nil && !edits {
		return server.Errorf(http.StatusBadRequest, "invalid_input", nil)
	}
	if in.State != nil {
		if err := discovery.CheckState(*in.State); err != nil { // before any write: an edit is not kept by a request that is then refused
			return err
		}
	}
	st := a.discoveryStore()
	if _, err := st.GetDevice(r.Context(), id); err != nil {
		return err
	}
	var fields []string
	if edits {
		if fields, err = st.Edit(r.Context(), id, discovery.DeviceEdit{Vendor: in.Vendor, Name: in.Name, Type: in.Type}); err != nil {
			return err
		}
	}
	if in.State != nil {
		if err := st.SetState(r.Context(), id, *in.State); err != nil {
			return err
		}
	}
	if in.Seen != nil && *in.Seen {
		if err := st.MarkSeen(r.Context(), id); err != nil {
			return err
		}
	}
	d, err := st.GetDevice(r.Context(), id)
	if err != nil {
		return err
	}
	if in.State != nil {
		a.record(r.Context(), r, p, "discovery.device_mark", "discovery_device:"+d.Address, map[string]any{"state": d.State})
	}
	if len(fields) > 0 { // which fields, not what was written
		a.record(r.Context(), r, p, "discovery.device_edit", "discovery_device:"+d.Address, map[string]any{"fields": fields})
	}
	server.WriteJSON(w, http.StatusOK, d)
	return nil
}

// newDiscoveryDevices lists the devices that were new since a time: the *New device* entries of the
// overview's timeline. Not incidents, and they notify nobody.
func (a *API) newDiscoveryDevices(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	since := a.Clock.Now().Add(-24 * time.Hour)
	if v := r.URL.Query().Get("since"); v != "" {
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			return fieldError("since", "invalid_input", nil)
		}
		since = t
	}
	ds, err := a.discoveryStore().NewDevices(r.Context(), since)
	if err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusOK, map[string]any{"devices": ds})
	return nil
}

func (a *API) listDiscoveryRules(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	rs, err := a.discoveryStore().ListRules(r.Context())
	if err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusOK, map[string]any{"rules": rs})
	return nil
}

type discoveryRuleInput struct {
	Name    *string            `json:"name"`
	RangeID json.RawMessage    `json:"range_id"` // a number, or null for any range
	Ports   *[]int             `json:"ports"`
	Vendor  *string            `json:"vendor"`
	Package *string            `json:"package"`
	Labels  *map[string]string `json:"labels"`
	Enabled *bool              `json:"enabled"`
}

// apply writes the fields sent onto rule and says which they were.
func (in discoveryRuleInput) apply(rule *discovery.Rule) ([]string, error) {
	var fields []string
	if in.Name != nil {
		rule.Name = *in.Name
		fields = append(fields, "name")
	}
	if in.RangeID != nil {
		rule.Range = ""
		if string(in.RangeID) == "null" {
			rule.RangeID = nil
		} else {
			var id int64
			if err := json.Unmarshal(in.RangeID, &id); err != nil {
				return nil, fieldError("range_id", "invalid_input", nil)
			}
			rule.RangeID = &id
		}
		fields = append(fields, "range")
	}
	if in.Ports != nil {
		rule.Ports = *in.Ports
		fields = append(fields, "ports")
	}
	if in.Vendor != nil {
		rule.Vendor = *in.Vendor
		fields = append(fields, "vendor")
	}
	if in.Package != nil {
		rule.Package = *in.Package
		fields = append(fields, "package")
	}
	if in.Labels != nil {
		rule.Labels = *in.Labels
		fields = append(fields, "labels")
	}
	if in.Enabled != nil {
		rule.Enabled = *in.Enabled
		fields = append(fields, "enabled")
	}
	return fields, nil
}

// checkRulePackage refuses a package a host cannot be given: one that does not exist, or one of a
// cluster's reader.
func (a *API) checkRulePackage(id string) error {
	if id == "" || id == "none" {
		return nil
	}
	if a.Packages == nil {
		return fieldError("package", "invalid_choice", nil)
	}
	if p := a.Packages.Get(id); p == nil || p.Source != packages.SourceHost {
		return fieldError("package", "invalid_choice", nil)
	}
	return nil
}

func (a *API) createDiscoveryRule(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	var in discoveryRuleInput
	if err := decode(r, &in); err != nil {
		return err
	}
	if in.Name == nil {
		return server.Errorf(http.StatusBadRequest, "invalid_input", nil)
	}
	rule := discovery.Rule{Enabled: true, Labels: map[string]string{}}
	if _, err := in.apply(&rule); err != nil {
		return err
	}
	if err := a.checkRulePackage(rule.Package); err != nil {
		return err
	}
	created, err := a.discoveryStore().CreateRule(r.Context(), rule)
	if err != nil {
		return err
	}
	a.record(r.Context(), r, p, "discovery.rule_create", "discovery_rule:"+created.Name, map[string]any{"package": created.Package, "enabled": created.Enabled})
	w.Header().Set("ETag", strconv.FormatInt(created.Version, 10))
	server.WriteJSON(w, http.StatusCreated, created)
	return nil
}

func (a *API) updateDiscoveryRule(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	version, err := ifMatch(r)
	if err != nil {
		return err
	}
	var in discoveryRuleInput
	if err := decode(r, &in); err != nil {
		return err
	}
	cur, err := a.discoveryStore().GetRule(r.Context(), id)
	if err != nil {
		return err
	}
	next := cur
	next.Version = version
	next.Range = ""
	fields, err := in.apply(&next)
	if err != nil {
		return err
	}
	if err := a.checkRulePackage(next.Package); err != nil {
		return err
	}
	saved, err := a.discoveryStore().UpdateRule(r.Context(), next)
	if err != nil {
		return err
	}
	a.record(r.Context(), r, p, "discovery.rule_update", "discovery_rule:"+saved.Name, map[string]any{"fields": fields})
	w.Header().Set("ETag", strconv.FormatInt(saved.Version, 10))
	server.WriteJSON(w, http.StatusOK, saved)
	return nil
}

func (a *API) deleteDiscoveryRule(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	version, err := ifMatch(r)
	if err != nil {
		return err
	}
	cur, err := a.discoveryStore().GetRule(r.Context(), id)
	if err != nil {
		return err
	}
	if err := a.discoveryStore().DeleteRule(r.Context(), id, version); err != nil {
		return err
	}
	a.record(r.Context(), r, p, "discovery.rule_delete", "discovery_rule:"+cur.Name, nil)
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// maxAdopt bounds one "add as host" request.
const maxAdopt = 500

func (a *API) adoptDiscoveryDevices(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	var in struct {
		IDs []int64 `json:"ids"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if len(in.IDs) == 0 || len(in.IDs) > maxAdopt {
		return server.Errorf(http.StatusBadRequest, "invalid_input", nil)
	}
	results := a.discoveryStore().Adopt(r.Context(), a.Inventory, in.IDs)
	made := 0
	for _, res := range results {
		if res.Host == "" {
			continue
		}
		made++
		a.record(r.Context(), r, p, "host.create", "host:"+res.Host, map[string]any{"from": "discovery"})
	}
	if made > 0 {
		a.record(r.Context(), r, p, "discovery.devices_adopt", "discovery", map[string]any{"count": made})
		a.changed(r.Context())
	}
	server.WriteJSON(w, http.StatusOK, map[string]any{"results": results})
	return nil
}

// discoveryError maps the discovery package's errors (mapError calls it).
func discoveryError(err error) (error, bool) {
	var fe *discovery.FieldError
	switch {
	case errors.As(err, &fe):
		return fieldError(fe.Field, fe.Code, fe.Params), true
	case errors.Is(err, discovery.ErrNotFound):
		return server.Errorf(http.StatusNotFound, "not_found", nil), true
	case errors.Is(err, discovery.ErrNameTaken):
		return server.Errorf(http.StatusConflict, "name_taken", nil), true
	case errors.Is(err, discovery.ErrVersionConflict):
		return server.Errorf(http.StatusConflict, "version_conflict", nil), true
	}
	return nil, false
}
