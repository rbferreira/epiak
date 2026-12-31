// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/cause"
	"github.com/rbferreira/epiak/internal/checks"
	"github.com/rbferreira/epiak/internal/incident"
	"github.com/rbferreira/epiak/internal/insights"
	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/notify"
	"github.com/rbferreira/epiak/internal/packages"
	"github.com/rbferreira/epiak/internal/server"
	"github.com/rbferreira/epiak/internal/watch"
)

// CheckStatuses gives a check's last result: the check scheduler.
type CheckStatuses interface {
	Status(id int64) checks.Status
	// Landings gives, by check id, the address the server's runs of a check connect to (spec 116).
	Landings() map[int64]string
}

// Incidents is the part of the incident engine the API drives.
type Incidents interface {
	State(key string, at time.Time) string
	Objects(at time.Time) map[string]incident.ObjectState
	Acknowledge(ctx context.Context, id int64, by string) (incident.Snapshot, error)
	// DisabledBy tells the engine who disabled a host, for the closing line of its incidents
	// (spec 020). Call it before the change is applied.
	DisabledBy(host, by string)
	// RemovedBy tells the engine who removed objects, for the closing sentence of their incidents
	// (spec 099). Call it after the removal is stored and before the reload.
	RemovedBy(keys []string, by string)
	// OnDemandBy tells the engine who marked a host On demand, for the closing line of the
	// incidents that closes (spec 099). Call it before the change is applied.
	OnDemandBy(host, by string)
	// OpenOfHost lists the open incidents that disabling a host closes.
	OpenOfHost(host string) []incident.Snapshot
	// HostRenamed rekeys the engine's memory after a host's incident rows were moved (spec 036).
	HostRenamed(ctx context.Context, from, to string)
	// Graph lists the objects and what each depends on: a container's rules hang on its object.
	Graph() []inventory.Node
	// Settling says whether Epiak waits for things to come up after an outage (spec 101).
	Settling() (incident.SettlingState, bool)
	// Restarting lists the open restart windows: hosts whose agent said the machine is shutting down
	// (spec 116, FR-020).
	Restarting() []incident.RestartState
}

func (a *API) registerMonitoring() {
	a.handle("GET", "/hosts", access{perm: auth.PermRead}, a.listHosts)
	a.handle("POST", "/hosts", access{perm: auth.PermAdmin}, a.createHost)
	a.handle("GET", "/hosts/{name}", access{perm: auth.PermRead}, a.getHost)
	a.handle("PATCH", "/hosts/{name}", access{perm: auth.PermAdmin}, a.updateHost)
	a.handle("GET", "/hosts/{name}/package-preview", access{perm: auth.PermAdmin}, a.packagePreview)
	a.handle("GET", "/hosts/{name}/rename-preview", access{perm: auth.PermAdmin}, a.renamePreview) // spec 036
	a.handle("DELETE", "/hosts/{name}", access{perm: auth.PermAdmin}, a.deleteHost)
	a.handle("GET", "/checks", access{perm: auth.PermRead}, a.listChecks)
	a.handle("GET", "/dependencies/candidates", access{perm: auth.PermRead}, a.dependencyCandidates)
	a.handle("POST", "/checks", access{perm: auth.PermAdmin}, a.createCheck)
	a.handle("POST", "/checks/test", access{perm: auth.PermAdmin}, a.testCheck) // spec 088
	a.handle("GET", "/checks/{id}", access{perm: auth.PermRead}, a.getCheck)
	a.handle("PATCH", "/checks/{id}", access{perm: auth.PermAdmin}, a.updateCheck)
	a.handle("DELETE", "/checks/{id}", access{perm: auth.PermAdmin}, a.deleteCheck)
	a.handle("POST", "/bulk", access{perm: auth.PermAdmin}, a.bulk) // spec 017
	a.handle("GET", "/incidents", access{perm: auth.PermRead}, a.listIncidents)
	a.handle("GET", "/incidents/{id}", access{perm: auth.PermRead, panel: true}, a.getIncident)
	a.handle("POST", "/incidents/{id}/ack", access{perm: auth.PermOperate}, a.ackIncident)
	a.handle("GET", "/maintenance", access{perm: auth.PermRead}, a.listMaintenance)
	a.handle("POST", "/maintenance", access{perm: auth.PermOperate}, a.createMaintenance)
	a.handle("POST", "/maintenance/preview", access{perm: auth.PermOperate}, a.previewMaintenance)
	a.handle("PATCH", "/maintenance/{id}", access{perm: auth.PermOperate}, a.updateMaintenance)
	a.handle("DELETE", "/maintenance/{id}", access{perm: auth.PermOperate}, a.deleteMaintenance)
}

// changed applies a configuration change to the running parts (scheduler, engine, notifier).
func (a *API) changed(ctx context.Context) {
	if a.Changed != nil {
		a.Changed(ctx)
	}
	a.configChanged("monitoring")
}

type hostView struct {
	inventory.Host
	State  string           `json:"state"`
	Charts []packages.Chart `json:"charts,omitempty"` // GET /hosts/{name}, and GET /hosts?charts=1
	// GET /hosts/{name} only (spec 005): the known services its agent found running, and what the
	// host page suggests: add_proxmox_cluster on a Proxmox VE node no cluster reads, update_agent
	// when its agent is behind the server.
	Services   []string `json:"services,omitempty"`
	Suggestion *string  `json:"suggestion,omitempty"`
	// GET /hosts/{name} only (spec 013): the machines the host runs on, nearest first, so its page
	// can show the temperature of the physical machine under it.
	HostedOn []string `json:"hosted_on,omitempty"`
	// GET /hosts/{name} only (spec 111): Epiak runs on this host's machine.
	EpiakRunsHere bool `json:"epiak_runs_here,omitempty"`
}

// suggest fills a host page's services and suggestion from its agent, when it has one.
func (a *API) suggest(ctx context.Context, v *hostView) {
	if a.Agents == nil {
		return
	}
	ag, err := a.Agents.Get(ctx, v.Name)
	if err != nil {
		return
	}
	v.Services = ag.Services
	var s string
	switch {
	case slices.Contains(ag.Services, "pveproxy") && v.Proxmox == nil:
		s = "add_proxmox_cluster"
	case ag.Behind:
		s = "update_agent"
	default:
		return
	}
	v.Suggestion = &s
}

func (a *API) hostView(h inventory.Host) hostView {
	return hostView{Host: h, State: a.Engine.State(h.Key(), a.Clock.Now())}
}

// hostCharts are the charts of the host's package and, when a Proxmox VE cluster reads it, of
// the cluster's, with the host filled (spec 005, research R1 and R8).
func (a *API) hostCharts(h inventory.Host) []packages.Chart {
	if a.Packages == nil {
		return []packages.Chart{}
	}
	proxmoxID := ""
	if h.Proxmox != nil {
		proxmoxID = h.Proxmox.ID
	}
	charts := a.Packages.ChartsFor(h.Name, h.Package, h.Proxmox != nil, proxmoxID)
	if h.Coolify != nil {
		charts = append(charts, a.Packages.CoolifyCharts(h.Name, h.Coolify.ID)...)
	}
	if h.Plugin != nil {
		charts = append(charts, a.Packages.PluginCharts(h.Name, h.Plugin.Plugin, h.Plugin.ID)...)
	}
	return charts
}

func (a *API) listHosts(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	hs, err := a.Inventory.ListHosts(r.Context())
	if err != nil {
		return err
	}
	withCharts := r.URL.Query().Get("charts") == "1" // the chart picker reads every host's charts in one answer (spec 028)
	out := make([]hostView, len(hs))
	for i, h := range hs {
		out[i] = a.hostView(h)
		if withCharts {
			out[i].Charts = a.hostCharts(h)
		}
	}
	server.WriteJSON(w, http.StatusOK, out)
	return nil
}

func (a *API) getHost(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	h, err := a.Inventory.GetHost(r.Context(), r.PathValue("name"))
	if err != nil {
		return err
	}
	w.Header().Set("ETag", strconv.FormatInt(h.Version, 10))
	v := a.hostView(h)
	v.Charts = a.hostCharts(h)
	if v.HostedOn, err = a.Inventory.HostedOn(r.Context(), h.Name); err != nil {
		return err
	}
	own, err := a.ownHost(r.Context())
	if err != nil {
		return err
	}
	v.EpiakRunsHere = own == h.Name
	a.suggest(r.Context(), &v)
	server.WriteJSON(w, http.StatusOK, v)
	return nil
}

type hostInput struct {
	Name      *string            `json:"name"`
	Address   *string            `json:"address"`
	Labels    *map[string]string `json:"labels"`
	DependsOn *[]string          `json:"depends_on"`
	HostCheck optional[*string]  `json:"host_check"`
	Ping      *bool              `json:"ping"`
	Package   optional[*string]  `json:"package"` // a package id, null for none, "auto" for Epiak's choice
	// Spec 020: the host is not monitored; its guest is expected to be off.
	Disabled      *bool `json:"disabled"`
	StoppedNormal *bool `json:"stopped_normal"`
}

// onlyName says the request carries nothing but a name: a rename (spec 036).
func (in hostInput) onlyName() bool {
	return in.Address == nil && in.Labels == nil && in.DependsOn == nil && !in.HostCheck.set && in.Ping == nil &&
		!in.Package.set && in.Disabled == nil && in.StoppedNormal == nil
}

func (in hostInput) apply(h *inventory.Host) (fields []string) {
	set := func(name string, present bool, fn func()) {
		if present {
			fn()
			fields = append(fields, name)
		}
	}
	set("address", in.Address != nil, func() { h.Address = *in.Address })
	set("labels", in.Labels != nil, func() { h.Labels = *in.Labels })
	set("depends_on", in.DependsOn != nil, func() { h.DependsOn = *in.DependsOn })
	set("host_check", in.HostCheck.set, func() { h.HostCheck = in.HostCheck.value })
	set("disabled", in.Disabled != nil, func() { h.Disabled = *in.Disabled })
	set("stopped_normal", in.StoppedNormal != nil, func() { h.StoppedNormal = *in.StoppedNormal })
	return fields
}

func (a *API) createHost(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	var in hostInput
	if err := decode(r, &in); err != nil {
		return err
	}
	if in.Name == nil || in.Address == nil {
		return server.Errorf(http.StatusBadRequest, "invalid_input", nil)
	}
	// A host check names a check of the host, and a new host has none yet (its ping is the default).
	if in.HostCheck.set && in.HostCheck.value != nil {
		return server.Errorf(http.StatusBadRequest, "invalid_input", map[string]any{"field": "host_check"})
	}
	pkg, auto, err := a.packageChoice(in.Package)
	if err != nil {
		return err
	}
	h := inventory.Host{Name: *in.Name}
	in.apply(&h)
	ping := in.Ping == nil || *in.Ping
	// One change: a host whose package is refused is not created.
	err = a.DB.Write(r.Context(), func(tx *sql.Tx) error {
		if err := a.Inventory.CreateHostTx(r.Context(), tx, h, ping); err != nil {
			return err
		}
		if in.Package.set {
			return a.Inventory.SetPackageTx(r.Context(), tx, h.Name, pkg, auto)
		}
		return nil
	})
	if err != nil {
		return err
	}
	created, err := a.Inventory.GetHost(r.Context(), h.Name)
	if err != nil {
		return err
	}
	if in.Package.set && a.PackageChanged != nil {
		a.PackageChanged(context.WithoutCancel(r.Context()), h.Name)
	}
	a.record(r.Context(), r, p, "host.create", created.Key(), nil)
	a.changed(r.Context())
	w.Header().Set("ETag", strconv.FormatInt(created.Version, 10))
	server.WriteJSON(w, http.StatusCreated, a.hostView(created))
	return nil
}

// packageChoice reads the package of a host request (a package id, null for none, "auto" for
// Epiak's choice) and refuses an id that is not a package, before anything is stored (spec 005, FR-003).
func (a *API) packageChoice(in optional[*string]) (pkg *string, auto bool, err error) {
	if !in.set {
		return nil, false, nil
	}
	pkg, auto = in.value, in.value != nil && *in.value == "auto"
	if !auto && pkg != nil && (a.Packages == nil || a.Packages.Get(*pkg) == nil) {
		return nil, false, server.Errorf(http.StatusUnprocessableEntity, "invalid_choice", map[string]any{"field": "package"})
	}
	return pkg, auto, nil
}

func (a *API) updateHost(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	version, err := ifMatch(r)
	if err != nil {
		return err
	}
	var in hostInput
	if err := decode(r, &in); err != nil {
		return err
	}
	name := r.PathValue("name")
	if in.Name != nil && *in.Name != name && in.onlyName() { // spec 036
		return a.renameHost(w, r, p, name, *in.Name, version)
	}
	if in.Name != nil && *in.Name != name || in.Ping != nil {
		return server.Errorf(http.StatusBadRequest, "invalid_input", nil)
	}
	h, err := a.Inventory.GetHost(r.Context(), name)
	if err != nil {
		return err
	}
	h.Version = version
	wasDisabled, wasOnDemand := h.Disabled, h.StoppedNormal
	pkg, auto, err := a.packageChoice(in.Package)
	if err != nil {
		return err
	}
	fields := in.apply(&h)
	updated := h
	if h.Disabled && !wasDisabled {
		a.Engine.DisabledBy(name, p.User.Username) // before the change, so no apply closes without it
	}
	switch {
	case len(fields) > 0 || !in.Package.set:
		// One change: a package that cannot be stored leaves the other fields as they were.
		err = a.DB.Write(r.Context(), func(tx *sql.Tx) error {
			if err := a.Inventory.UpdateHostTx(r.Context(), tx, h); err != nil {
				return err
			}
			if in.Package.set {
				return a.Inventory.SetPackageTx(r.Context(), tx, name, pkg, auto)
			}
			return nil
		})
		if err == nil {
			updated, err = a.Inventory.GetHost(r.Context(), name)
		}
	default:
		updated, err = a.Inventory.SetPackage(r.Context(), name, pkg, auto, h.Version)
	}
	if err != nil {
		if h.Disabled && !wasDisabled {
			a.Engine.DisabledBy(name, "")
		}
		return err
	}
	if in.Package.set { // spec 005, FR-003
		fields = append(fields, "package")
		if a.PackageChanged != nil {
			a.PackageChanged(context.WithoutCancel(r.Context()), name)
		}
	}
	// Who marked it On demand, for the closings that follow (spec 099): recorded only once the change
	// is stored, and before the reload that applies it; un-marking forgets it.
	switch {
	case updated.StoppedNormal && !wasOnDemand:
		a.Engine.OnDemandBy(name, p.User.Username)
	case !updated.StoppedNormal && wasOnDemand:
		a.Engine.OnDemandBy(name, "")
	}
	detail := map[string]any{"fields": fields}
	if updated.Disabled != wasDisabled {
		detail["disabled"] = updated.Disabled
	}
	a.record(r.Context(), r, p, "host.update", updated.Key(), detail)
	a.changed(r.Context())
	w.Header().Set("ETag", strconv.FormatInt(updated.Version, 10))
	server.WriteJSON(w, http.StatusOK, a.hostView(updated))
	return nil
}

func (a *API) deleteHost(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	version, err := ifMatch(r)
	if err != nil {
		return err
	}
	name := r.PathValue("name")
	// A host a reader (Proxmox VE, Coolify or a plugin) makes comes back at its next read, so it is
	// not removed here: the same refusal as a bulk removal of it (spec 035, #101).
	h, err := a.Inventory.GetHost(r.Context(), name)
	if err != nil {
		return err
	}
	switch h.Owner() {
	case "":
	case "coolify":
		return server.Errorf(http.StatusConflict, "host_coolify_owned", nil)
	case "plugin":
		return server.Errorf(http.StatusConflict, "host_plugin_owned", nil)
	default:
		return server.Errorf(http.StatusConflict, "host_proxmox_owned", nil)
	}
	// Who removes it, recorded with the removal so whichever reload closes its incidents names them
	// (spec 099); forgotten if the removal fails.
	a.Engine.RemovedBy([]string{"host:" + name}, p.User.Username)
	removed, err := a.Inventory.DeleteHost(r.Context(), name, version)
	if err != nil {
		a.Engine.RemovedBy([]string{"host:" + name}, "")
		return err
	}
	a.record(r.Context(), r, p, "host.delete", "host:"+name, nil)
	// Every dependency that went with it is a change of its own (spec 002 edge case).
	for _, h := range removed.Hosts {
		a.record(r.Context(), r, p, "host.update", "host:"+h, map[string]any{"fields": []string{"depends_on"}, "removed": name})
	}
	for _, id := range removed.Checks {
		a.record(r.Context(), r, p, "check.update", fmt.Sprintf("check:%d", id), map[string]any{"fields": []string{"depends_on"}, "removed": name})
	}
	if err := a.Windows.Load(r.Context()); err != nil {
		a.Log.ErrorContext(r.Context(), "reloading maintenance windows failed", "err", err)
	}
	a.changed(r.Context())
	w.WriteHeader(http.StatusNoContent)
	return nil
}

type checkView struct {
	inventory.Check
	checks.Status
	// BelowPlan says a failing speed check measured less than its plan: the link is up and slow,
	// which the screens word apart from a test that could not run (#276).
	BelowPlan bool `json:"below_plan,omitempty"`
	// VantageWarnings are the agents whose scope may not cover the target (spec 092).
	VantageWarnings []inventory.VantageWarning `json:"vantage_warnings,omitempty"`
	// LandsOn is the host whose address the check's runs connect to, when it is not the check's own
	// host (spec 116, FR-030); absent otherwise.
	LandsOn string `json:"lands_on,omitempty"`
}

// landings says, by check key, the host each check lands on (spec 116, FR-030): the same rule as
// the engine's graph, applied to what the check scheduler sees now.
func (a *API) landings(ctx context.Context) map[string]string {
	ips := a.Checks.Landings()
	if len(ips) == 0 {
		return nil
	}
	hosts, err := a.Inventory.ListHosts(ctx)
	if err != nil {
		return nil
	}
	byKey := make(map[string]string, len(ips))
	for id, ip := range ips {
		byKey[fmt.Sprintf("check:%d", id)] = ip
	}
	_, lands := inventory.WithLandings(a.Engine.Graph(), byKey, inventory.HostAddresses(hosts))
	return lands
}

func (a *API) checkView(r *http.Request, c inventory.Check, isHostCheck bool, vi *vantageInputs) checkView {
	st := a.Checks.Status(c.ID)
	below := belowPlan(st.LastError)
	st.LastError = a.reasonText(r, st.LastError)
	key := c.Key()
	if isHostCheck {
		key = "host:" + c.Host
	}
	if state := a.Engine.State(key, a.Clock.Now()); state == "maintenance" || state == "disabled" || state == "restarting" {
		st.State = state // a disabled host's checks do not run (spec 020)
	}
	if !c.Enabled {
		st.State = "unknown"
	}
	if len(st.Vantages) > 0 {
		vs := make([]checks.VantageStatus, len(st.Vantages))
		for i, v := range st.Vantages {
			v.LastError = a.reasonText(r, v.LastError)
			vs[i] = v
		}
		st.Vantages = vs
	}
	return checkView{Check: c, Status: st, BelowPlan: below && st.State == "down", VantageWarnings: a.vantageWarnings(r.Context(), c, vi)}
}

func (a *API) isHostCheck(ctx context.Context, c inventory.Check) bool {
	if c.Host == "" {
		return false
	}
	h, err := a.Inventory.GetHost(ctx, c.Host)
	return err == nil && h.HostCheck != nil && *h.HostCheck == c.Name
}

// forReader hides what the caller may not read of a check: below administrator, who alone can
// edit checks, header values, the body and query strings (spec 082, E5).
func forReader(p auth.Principal, v checkView) checkView {
	if !p.Allows(auth.PermAdmin) {
		v.Params = inventory.ParamsForViewer(v.Params)
	}
	return v
}

func (a *API) listChecks(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	host := r.URL.Query().Get("host")
	cs, err := a.Inventory.ListChecks(r.Context(), host)
	if err != nil {
		return err
	}
	// A host's page asks for one host: read that one, not all of them (spec 073).
	var hosts []inventory.Host
	if host != "" {
		h, err := a.Inventory.GetHost(r.Context(), host)
		switch {
		case err == nil:
			hosts = []inventory.Host{h}
		case !errors.Is(err, inventory.ErrNotFound):
			return err
		}
	} else if hosts, err = a.Inventory.ListHosts(r.Context()); err != nil {
		return err
	}
	hostCheck := map[string]string{}
	for _, h := range hosts {
		if h.HostCheck != nil {
			hostCheck[h.Name] = *h.HostCheck
		}
	}
	lands := a.landings(r.Context())
	vi := &vantageInputs{addr: map[string]string{}} // the policies are read once for the whole list, when a check needs them
	for _, h := range hosts {
		vi.addr[h.Name] = h.Address
	}
	out := make([]checkView, len(cs))
	for i, c := range cs {
		out[i] = forReader(p, a.checkView(r, c, c.Host != "" && hostCheck[c.Host] == c.Name, vi))
		out[i].LandsOn = lands[c.Key()]
	}
	server.WriteJSON(w, http.StatusOK, out)
	return nil
}

func (a *API) getCheck(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	c, err := a.Inventory.GetCheck(r.Context(), id)
	if err != nil {
		return err
	}
	w.Header().Set("ETag", strconv.FormatInt(c.Version, 10))
	v := forReader(p, a.checkView(r, c, a.isHostCheck(r.Context(), c), nil))
	v.LandsOn = a.landings(r.Context())[c.Key()]
	server.WriteJSON(w, http.StatusOK, v)
	return nil
}

type checkInput struct {
	Host         *string           `json:"host"`
	Name         *string           `json:"name"`
	Type         *string           `json:"type"`
	Params       *inventory.Params `json:"params"`
	Secret       *string           `json:"secret"`
	IntervalS    *int64            `json:"interval_s"`
	TimeoutS     *int64            `json:"timeout_s"`
	ConfirmS     *int64            `json:"confirm_s"`
	RecoverS     *int64            `json:"recover_s"`
	Severity     *string           `json:"severity"`
	Flapping     *bool             `json:"flapping"`
	MicroOutages *bool             `json:"micro_outages"`
	Reminders    *bool             `json:"reminders"`
	DependsOn    *[]string         `json:"depends_on"`
	Enabled      *bool             `json:"enabled"`
	Vantages     *[]string         `json:"vantages"`     // spec 092
	VantageRule  *string           `json:"vantage_rule"` // spec 092
}

// apply merges in onto c and returns the new secret and the changed fields (never the secret).
func (in checkInput) apply(c *inventory.Check) (secret string, fields []string) {
	set := func(name string, present bool, fn func()) {
		if present {
			fn()
			fields = append(fields, name)
		}
	}
	set("name", in.Name != nil, func() { c.Name = *in.Name })
	set("type", in.Type != nil, func() { c.Type = *in.Type })
	set("params", in.Params != nil, func() { c.Params = *in.Params })
	set("secret", in.Secret != nil, func() { secret = *in.Secret })
	set("interval_s", in.IntervalS != nil, func() { c.IntervalS = *in.IntervalS })
	set("timeout_s", in.TimeoutS != nil, func() { c.TimeoutS = *in.TimeoutS })
	set("confirm_s", in.ConfirmS != nil, func() { c.ConfirmS = *in.ConfirmS })
	set("recover_s", in.RecoverS != nil, func() { c.RecoverS = *in.RecoverS })
	set("severity", in.Severity != nil, func() { c.Severity = *in.Severity })
	set("flapping", in.Flapping != nil, func() { c.Flapping = *in.Flapping })
	set("micro_outages", in.MicroOutages != nil, func() { c.MicroOutages = *in.MicroOutages })
	set("reminders", in.Reminders != nil, func() { c.Reminders = *in.Reminders })
	set("depends_on", in.DependsOn != nil, func() { c.DependsOn = *in.DependsOn })
	set("enabled", in.Enabled != nil, func() { c.Enabled = *in.Enabled })
	set("vantages", in.Vantages != nil, func() { c.Vantages = *in.Vantages })
	set("vantage_rule", in.VantageRule != nil, func() { c.VantageRule = *in.VantageRule })
	return secret, fields
}

func (a *API) createCheck(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	var in checkInput
	if err := decode(r, &in); err != nil {
		return err
	}
	if in.Name == nil || in.Type == nil {
		return server.Errorf(http.StatusBadRequest, "invalid_input", nil)
	}
	c := inventory.Check{ConfirmS: inventory.DefaultConfirmS, Flapping: true, MicroOutages: true, Reminders: true, Enabled: true}
	if in.Host != nil {
		c.Host = *in.Host
	}
	secret, _ := in.apply(&c)
	created, err := a.Inventory.CreateCheck(r.Context(), c, secret)
	if err != nil {
		return err
	}
	a.record(r.Context(), r, p, "check.create", created.Key(), map[string]any{"name": created.DisplayName()})
	a.changed(r.Context())
	w.Header().Set("ETag", strconv.FormatInt(created.Version, 10))
	v := a.checkView(r, created, false, nil)
	v.LandsOn = a.landings(r.Context())[created.Key()]
	server.WriteJSON(w, http.StatusCreated, v)
	return nil
}

func (a *API) updateCheck(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	version, err := ifMatch(r)
	if err != nil {
		return err
	}
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var in checkInput
	if err := decode(r, &in); err != nil {
		return err
	}
	c, err := a.Inventory.GetCheck(r.Context(), id)
	if err != nil {
		return err
	}
	if in.Host != nil && *in.Host != c.Host {
		return server.Errorf(http.StatusBadRequest, "invalid_input", nil)
	}
	c.Version = version
	secret, fields := in.apply(&c)
	updated, err := a.Inventory.UpdateCheck(r.Context(), c, secret)
	if err != nil {
		return err
	}
	a.record(r.Context(), r, p, "check.update", updated.Key(), map[string]any{"fields": fields})
	a.changed(r.Context())
	w.Header().Set("ETag", strconv.FormatInt(updated.Version, 10))
	v := a.checkView(r, updated, a.isHostCheck(r.Context(), updated), nil)
	v.LandsOn = a.landings(r.Context())[updated.Key()]
	server.WriteJSON(w, http.StatusOK, v)
	return nil
}

func (a *API) deleteCheck(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	version, err := ifMatch(r)
	if err != nil {
		return err
	}
	id, err := pathID(r)
	if err != nil {
		return err
	}
	a.Engine.RemovedBy([]string{fmt.Sprintf("check:%d", id)}, p.User.Username) // before: see deleteHost
	if err := a.Inventory.DeleteCheck(r.Context(), id, version); err != nil {
		a.Engine.RemovedBy([]string{fmt.Sprintf("check:%d", id)}, "")
		return err
	}
	a.record(r.Context(), r, p, "check.delete", fmt.Sprintf("check:%d", id), nil)
	if err := a.Windows.Load(r.Context()); err != nil {
		a.Log.ErrorContext(r.Context(), "reloading maintenance windows failed", "err", err)
	}
	a.changed(r.Context())
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (a *API) listIncidents(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	q := r.URL.Query()
	f := incident.Filter{State: q.Get("state"), Object: q.Get("object"), Host: q.Get("host")}
	if f.Host != "" && a.Engine != nil {
		for _, n := range a.Engine.Graph() {
			if n.Host == f.Host {
				f.On = append(f.On, n.Key)
			}
		}
	}
	switch f.State {
	case "", "open", "resolved", "all":
	default:
		return server.Errorf(http.StatusBadRequest, "invalid_choice", map[string]any{"field": "state", "allowed": "open, resolved, all"})
	}
	if s := q.Get("since"); s != "" {
		t, err := time.Parse(time.RFC3339Nano, s)
		if err != nil {
			return server.Errorf(http.StatusBadRequest, "invalid_input", nil)
		}
		f.Since = t
	}
	if s := q.Get("until"); s != "" {
		t, err := time.Parse(time.RFC3339Nano, s)
		if err != nil {
			return server.Errorf(http.StatusBadRequest, "invalid_input", nil)
		}
		f.Until = t
	}
	if l := q.Get("limit"); l != "" {
		n, err := strconv.Atoi(l)
		if err != nil || n < 1 {
			return server.Errorf(http.StatusBadRequest, "invalid_input", nil)
		}
		f.Limit = n
	}
	switch q.Get("sort") {
	case "", "opened":
	case "resolved":
		f.ByResolved = true
	default:
		return server.Errorf(http.StatusBadRequest, "invalid_choice", map[string]any{"field": "sort", "allowed": "opened, resolved"})
	}
	out, err := incident.List(r.Context(), a.DB, f)
	if err != nil {
		return err
	}
	for i := range out {
		a.translateReason(r, &out[i])
	}
	server.WriteJSON(w, http.StatusOK, out)
	return nil
}

// translateReason replaces an incident's coded reason ("@backup|…") with its text in the
// reader's language.
func (a *API) translateReason(r *http.Request, s *incident.Snapshot) {
	if a.Renderer == nil {
		return
	}
	lang := a.Renderer.Catalog.Negotiate(server.LanguageFrom(r.Context()), r.Header.Get("Accept-Language"))
	title, reason := a.Renderer.Words(lang, *s)
	// MESSAGES.md: the situation, a host row's short name, and how it ended (spec 099).
	s.Title, s.Part, s.Subject = a.Renderer.Situation(lang, *s), a.Renderer.Part(lang, *s), a.Renderer.Subject(lang, *s)
	if s.ResolvedAt != nil {
		s.Closing, s.ClosingTail = a.Renderer.Closing(lang, *s)
	}
	if s.Reason != "" {
		s.Reason = reason
	}
	if strings.HasPrefix(s.RootName, "@") {
		s.RootName = title
	}
}

// belowPlan says a check's reason is a speed under its plan, not a test that could not run (#276).
func belowPlan(reason string) bool {
	code := codeOf(reason)
	return code == "speed_down_below" || code == "speed_up_below"
}

// codeOf is the code of a coded reason ("@ping_no_reply|…" is "ping_no_reply"), or "" for any
// other text.
func codeOf(reason string) string {
	rest, ok := strings.CutPrefix(reason, "@")
	if !ok {
		return ""
	}
	code, _, _ := strings.Cut(rest, "|")
	return code
}

// reasonText is a coded reason ("@ping_no_reply") in the reader's language; any other text is
// returned as it is.
func (a *API) reasonText(r *http.Request, reason string) string {
	if a.Renderer == nil || reason == "" {
		return reason
	}
	lang := a.Renderer.Catalog.Negotiate(server.LanguageFrom(r.Context()), r.Header.Get("Accept-Language"))
	return a.Renderer.Reason(lang, reason)
}

func (a *API) getIncident(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	if err := panelShows(p); err != nil {
		return err
	}
	id, err := pathID(r)
	if err != nil {
		return err
	}
	d, err := incident.Get(r.Context(), a.DB, id)
	if err != nil {
		return err
	}
	if p.Panel != 0 && d.State == "resolved" {
		return server.Errorf(http.StatusNotFound, "not_found", nil) // a panel sees the overview's incidents only
	}
	coded := d.RootName // before it is put in words
	a.translateReason(r, &d.Snapshot)
	if a.Renderer != nil { // what it affected, by the names a person knows (spec 099)
		lang := a.Renderer.Catalog.Negotiate(server.LanguageFrom(r.Context()), r.Header.Get("Accept-Language"))
		for i := range d.Impacted {
			d.Impacted[i].Name = a.Renderer.Name(lang, d.Impacted[i].Name)
		}
	}
	out := incidentView{Detail: d, Notifications: []notify.Delivery{}, Host: a.hostOfIncident(r.Context(), d.Root, d.RootName)}
	if d.MergedInto != nil { // the incident it became part of, by its title (spec 099)
		if into, err := incident.Get(r.Context(), a.DB, *d.MergedInto); err == nil {
			a.translateReason(r, &into.Snapshot)
			out.MergedIntoTitle = into.Title
		}
	}
	if out.ProbableCause, out.CauseRating, err = a.incidentCause(r.Context(), r, id); err != nil {
		return err
	}
	if out.CauseRatings, err = a.incidentRatings(r.Context(), id); err != nil {
		return err
	}
	if out.KernelFault, err = a.kernelFault(r.Context(), coded); err != nil {
		return err
	}
	if a.Watch != nil { // spec 090
		v, err := a.Watch.Of(r.Context(), id, a.language(r))
		if err != nil {
			return err
		}
		out.Watch = &v
		a.Watch.Reword(r.Context(), id, a.language(r), out.Timeline)
	}
	// Which channel each notice went to, for people; a panel has no use for the channel names.
	if a.Notify != nil && p.Panel == 0 {
		if out.Notifications, err = a.Notify.ForIncident(r.Context(), id); err != nil {
			return err
		}
		a.translateDeliveries(r, out.Notifications)
	}
	server.WriteJSON(w, http.StatusOK, out)
	return nil
}

// incidentView is an incident with the notices sent about it.
type incidentView struct {
	incident.Detail
	Notifications []notify.Delivery `json:"notifications"`
	ProbableCause *causeView        `json:"probable_cause"` // spec 010
	CauseRating   *cause.Rating     `json:"cause_rating"`
	CauseRatings  causeRatings      `json:"cause_ratings"` // spec 090: one per author
	Watch         *watch.View       `json:"watch"`         // spec 090; null without the watcher
	// MergedIntoTitle is the title of the incident this one became part of (spec 099).
	MergedIntoTitle string `json:"merged_into_title,omitempty"`
	// Host is the host the incident is about, whatever its object (#424); empty only when none can
	// be told.
	Host string `json:"host,omitempty"`
	// KernelFault is, for a kernel fault incident, what the kernel logs now and whether someone
	// accepted it as known (spec 121); null for any other incident.
	KernelFault *kernelFaultView `json:"kernel_fault"`
}

// hostOfIncident is the host an incident is about (#424): every object belongs to one. The object
// graph says it for what Epiak still watches, as for the probable cause; a key that names its host
// ("container:web1/db") says it for what is gone; and a limit on a series that is gone says it in
// its coded name ("@linux_port_exposed|web1|tcp|22"), taken only when that host exists.
func (a *API) hostOfIncident(ctx context.Context, root, rootName string) string {
	if a.Engine != nil {
		nodes := a.Engine.Graph()
		if h := cause.HostOf(nodes, root); h != "" {
			return h
		}
		for _, n := range nodes { // a series that depends on nothing still knows whose it is
			if n.Key == root && n.Host != "" {
				return n.Host
			}
		}
	}
	if named, coded := insights.HostNamed(root, rootName); coded && a.Inventory != nil {
		if h, err := a.Inventory.GetHost(ctx, named); err == nil {
			return h.Name
		}
	}
	return ""
}

func (a *API) ackIncident(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	snap, err := a.Engine.Acknowledge(r.Context(), id, p.User.Username)
	if err != nil {
		return err
	}
	if snap.AcknowledgedBy != nil && *snap.AcknowledgedBy == p.User.Username {
		a.record(r.Context(), r, p, "incident.acknowledge", "incident:"+strconv.FormatInt(id, 10), nil)
	}
	a.translateReason(r, &snap)
	server.WriteJSON(w, http.StatusOK, snap)
	return nil
}

type maintenanceView struct {
	inventory.Window
	ActiveNow bool       `json:"active_now"`
	NextStart *time.Time `json:"next_start"`
}

func (a *API) maintenanceView(m inventory.Window) maintenanceView {
	now, loc := a.Clock.Now(), a.Windows.Location()
	return maintenanceView{Window: m, ActiveNow: m.Active(now, loc), NextStart: m.NextStart(now, loc)}
}

func (a *API) listMaintenance(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	ms, err := a.Windows.List(r.Context())
	if err != nil {
		return err
	}
	out := make([]maintenanceView, len(ms))
	for i, m := range ms {
		out[i] = a.maintenanceView(m)
	}
	server.WriteJSON(w, http.StatusOK, out)
	return nil
}

type maintenanceInput struct {
	Object     *string    `json:"object"`
	Kind       *string    `json:"kind"`
	Active     *bool      `json:"active"`
	StartsAt   *time.Time `json:"starts_at"`
	EndsAt     *time.Time `json:"ends_at"`
	Weekdays   *[]string  `json:"weekdays"`
	MonthDay   *int       `json:"month_day"`
	MonthWeek  *int       `json:"month_week"`
	MonthWday  *string    `json:"month_weekday"`
	Cron       *string    `json:"cron"`
	LocalStart *string    `json:"local_start"`
	DurationS  *int64     `json:"duration_s"`
	Note       *string    `json:"note"`
}

func (in maintenanceInput) apply(m *inventory.Window, now time.Time) {
	if in.Kind != nil {
		m.Kind = *in.Kind
	}
	if in.StartsAt != nil {
		m.StartsAt = in.StartsAt
	}
	if in.EndsAt != nil {
		m.EndsAt = in.EndsAt
	}
	if in.Weekdays != nil {
		m.Weekdays = *in.Weekdays
	}
	if in.MonthDay != nil {
		m.MonthDay = *in.MonthDay
	}
	if in.MonthWeek != nil {
		m.MonthWeek = *in.MonthWeek
	}
	if in.MonthWday != nil {
		m.MonthWday = *in.MonthWday
	}
	if in.Cron != nil {
		m.Cron = *in.Cron
	}
	if in.LocalStart != nil {
		m.LocalStart = *in.LocalStart
	}
	if in.DurationS != nil {
		m.DurationS = *in.DurationS
	}
	if in.Note != nil {
		m.Note = *in.Note
	}
	// A switch is turned off by ending it now, and on again by clearing its end. A one-off window
	// is ended now the same way (spec 032): it keeps its start, so the time it covered stays on
	// record; only a window not started yet has nothing to end, and the check of its dates says so.
	if in.Active != nil {
		switch {
		case m.Kind == inventory.MaintSwitch && *in.Active:
			m.EndsAt = nil
			if m.StartsAt == nil || m.StartsAt.After(now) {
				m.StartsAt = &now
			}
		case (m.Kind == inventory.MaintSwitch || m.Kind == inventory.MaintOnce) && !*in.Active:
			m.EndsAt = &now
		}
	}
}

// previewMaintenance answers the next five runs of a window that is not saved (spec 006, R9).
func (a *API) previewMaintenance(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	var in maintenanceInput
	if err := decode(r, &in); err != nil {
		return err
	}
	if in.Object == nil || in.Kind == nil {
		return server.Errorf(http.StatusBadRequest, "invalid_input", nil)
	}
	m := inventory.Window{Object: *in.Object}
	in.apply(&m, a.Clock.Now())
	runs, err := a.Windows.Preview(r.Context(), m, 5)
	if err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusOK, map[string]any{"runs": runs})
	return nil
}

func (a *API) createMaintenance(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	var in maintenanceInput
	if err := decode(r, &in); err != nil {
		return err
	}
	if in.Object == nil || in.Kind == nil || in.Active != nil && !*in.Active {
		return server.Errorf(http.StatusBadRequest, "invalid_input", nil)
	}
	m := inventory.Window{Object: *in.Object, CreatedBy: p.User.Username}
	in.apply(&m, a.Clock.Now())
	created, err := a.Windows.Create(r.Context(), m)
	if err != nil {
		return err
	}
	a.record(r.Context(), r, p, "maintenance.create", created.Object, map[string]any{"id": created.ID, "kind": created.Kind})
	w.Header().Set("ETag", strconv.FormatInt(created.Version, 10))
	server.WriteJSON(w, http.StatusCreated, a.maintenanceView(created))
	a.configChanged("maintenance")
	return nil
}

func (a *API) updateMaintenance(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	version, err := ifMatch(r)
	if err != nil {
		return err
	}
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var in maintenanceInput
	if err := decode(r, &in); err != nil {
		return err
	}
	m, err := a.Windows.Get(r.Context(), id)
	if err != nil {
		return err
	}
	if in.Object != nil && *in.Object != m.Object {
		return server.Errorf(http.StatusBadRequest, "invalid_input", nil)
	}
	m.Version = version
	in.apply(&m, a.Clock.Now())
	updated, err := a.Windows.Update(r.Context(), m)
	if err != nil {
		return err
	}
	a.record(r.Context(), r, p, "maintenance.update", updated.Object, map[string]any{"id": updated.ID})
	w.Header().Set("ETag", strconv.FormatInt(updated.Version, 10))
	server.WriteJSON(w, http.StatusOK, a.maintenanceView(updated))
	a.configChanged("maintenance")
	return nil
}

func (a *API) deleteMaintenance(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	version, err := ifMatch(r)
	if err != nil {
		return err
	}
	id, err := pathID(r)
	if err != nil {
		return err
	}
	m, err := a.Windows.Get(r.Context(), id)
	if err != nil {
		return err
	}
	if err := a.Windows.Delete(r.Context(), id, version); err != nil {
		return err
	}
	a.record(r.Context(), r, p, "maintenance.delete", m.Object, map[string]any{"id": id})
	w.WriteHeader(http.StatusNoContent)
	a.configChanged("maintenance")
	return nil
}

// cyclePath formats a dependency cycle for the error message.
func cyclePath(path []string) string { return strings.Join(path, " → ") }

// bytesPerSeries is the disk one series takes over five years: ADR-0011's measure, 16.5 GB for
// about 108,000 series of the Essential package at 500 hosts.
const bytesPerSeries = 16_500_000_000 / 108_000

// packagePreview says what another package would cost a host (spec 005, FR-006, research R11): its
// series now, counted in the storage, and after. With no package the agent sends everything, so a
// package's count is exact, its keep rules applied to those series; from a package, the series the
// agent does not send are estimated with the lab VM's ratio.
func (a *API) packagePreview(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	h, err := a.Inventory.GetHost(r.Context(), r.PathValue("name"))
	if err != nil {
		return err
	}
	var target *packages.Package
	if id := r.URL.Query().Get("package"); id != "none" {
		if target = a.Packages.Get(id); target == nil || target.Source != packages.SourceHost {
			return server.Errorf(http.StatusUnprocessableEntity, "invalid_choice", map[string]any{"field": "package"})
		}
	}
	samples, err := a.Query.Vector(r.Context(), fmt.Sprintf(`{host=%q}`, h.Name), a.Clock.Now())
	if err != nil {
		return err
	}
	now, agent, kept := len(samples), 0, 0
	// Containers (spec 081, FR-032): the series of the host's containers are real and counted, not
	// scaled by the lab VM's ratio, which has no Docker: they are kept or dropped as the rules say.
	containerNow, containerKept := 0, 0
	for _, s := range samples {
		if s.Labels["job"] != "node" { // the agent's; checks, targets and clusters do not change
			continue
		}
		agent++
		keeps := target.Keeps(s.Labels["__name__"], func(k string) string { return s.Labels[k] })
		if keeps {
			kept++
		}
		if name := s.Labels["__name__"]; strings.HasPrefix(name, "epiak_container_") || strings.HasPrefix(name, "epiak_docker_") {
			containerNow++
			if keeps {
				containerKept++
			}
		}
	}
	var current *packages.Package
	if h.Package != nil {
		current = a.Packages.Get(*h.Package)
	}
	after := now
	switch current {
	case target:
	case nil: // the agent sends everything: the target's rules give the exact count
		after = now - agent + kept
	default:
		unfiltered := float64(agent-containerNow) * current.UnfilteredRatio()
		after = now - agent + containerKept + int(math.Round(unfiltered/target.UnfilteredRatio()))
	}
	server.WriteJSON(w, http.StatusOK, map[string]any{
		"series_now": now, "series_after": after, "container_series": containerNow,
		"disk_now_bytes": now * bytesPerSeries, "disk_after_bytes": after * bytesPerSeries,
		"asks_confirmation": after > now,
	})
	return nil
}
