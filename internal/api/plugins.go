// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"

	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/plugin"
	"github.com/rbferreira/epiak/internal/pluginsign"
	"github.com/rbferreira/epiak/internal/server"
)

// PluginReaders are the running plugin readers (spec 067): their state.
type PluginReaders interface {
	Status(name string) plugin.Status
}

// maxTestObjects bounds the objects a Test answers with, so a plugin that found ten thousand does
// not fill the screen.
const maxTestObjects = 200

func (a *API) registerPlugins() {
	// Administrator only, reads included: a plugin's settings name what it reaches.
	a.handle("GET", "/plugins", access{perm: auth.PermAdmin}, a.listPlugins)
	a.handle("POST", "/plugins", access{perm: auth.PermAdmin, sessionOnly: true, reauth: reauthAlways, maxBody: plugin.MaxModuleBytes + 1<<10}, a.uploadPlugin)
	a.handle("POST", "/plugins/rescan", access{perm: auth.PermAdmin}, a.rescanPlugins)
	a.handle("GET", "/plugins/{name}", access{perm: auth.PermAdmin}, a.getPlugin)
	a.handle("PATCH", "/plugins/{name}", access{perm: auth.PermAdmin, sessionOnly: true, reauth: reauthAlways}, a.updatePlugin)
	a.handle("DELETE", "/plugins/{name}", access{perm: auth.PermAdmin}, a.deletePlugin)
	a.handle("POST", "/plugins/{name}/test", access{perm: auth.PermAdmin}, a.testPlugin)
}

// pluginError turns the plugin package's errors into API errors.
func pluginError(err error) (error, bool) {
	var fe *plugin.FieldError
	var re *plugin.RefusedError
	switch {
	case errors.As(err, &fe):
		return fieldError(fe.Field, fe.Code, fe.Params), true
	case errors.As(err, &re):
		return server.Errorf(http.StatusUnprocessableEntity, re.Code, map[string]any{"reason": re.Reason}), true
	case errors.Is(err, plugin.ErrNotFound):
		return server.Errorf(http.StatusNotFound, "not_found", nil), true
	case errors.Is(err, plugin.ErrNameTaken):
		return server.Errorf(http.StatusConflict, "name_taken", nil), true
	case errors.Is(err, plugin.ErrVersionConflict):
		return server.Errorf(http.StatusConflict, "version_conflict", nil), true
	}
	return nil, false
}

type pluginSettingView struct {
	Key      string `json:"key"`
	Type     string `json:"type"`
	Label    string `json:"label"`
	Required bool   `json:"required"`
	Value    any    `json:"value,omitempty"` // never a secret's
	HasValue bool   `json:"has_value"`
}

type pluginHostView struct {
	Host     string `json:"host"`
	Approved bool   `json:"approved"`
}

// pluginView is a plugin as the API shows it: what it is, what it asks for, how it is set up.
type pluginView struct {
	plugin.Config
	Settings    []pluginSettingView `json:"settings"`
	Hosts       []pluginHostView    `json:"hosts"`
	Credentials []string            `json:"credentials"`
	// DisclaimerRequired is true for every unofficial plugin: it is someone else's code that the
	// project did not review. No setting turns it off.
	DisclaimerRequired bool          `json:"disclaimer_required"`
	Status             plugin.Status `json:"status"`
	// Provides is "agent" for the agent plugin, which finds no objects; "" for a discovery one.
	Provides string `json:"provides,omitempty"`
}

func (a *API) pluginView(r *http.Request, c plugin.Config) pluginView {
	v := pluginView{Config: c, DisclaimerRequired: !c.Official, Credentials: nonNil(c.Credentials()),
		Settings: []pluginSettingView{}, Hosts: []pluginHostView{}, Provides: c.Describe.Provides}
	for _, def := range c.Describe.Settings {
		s := pluginSettingView{Key: def.Key, Type: def.Type, Label: def.Label, Required: def.Required}
		if def.Type == plugin.TypeSecret {
			s.HasValue = slices.Contains(c.SecretsSet, def.Key)
		} else if val, ok := c.Settings[def.Key]; ok {
			s.Value, s.HasValue = val, true
		}
		v.Settings = append(v.Settings, s)
	}
	for _, h := range c.Hosts() {
		v.Hosts = append(v.Hosts, pluginHostView{Host: h, Approved: slices.Contains(c.ApprovedHosts, h)})
	}
	if a.PluginReaders != nil {
		v.Status = a.PluginReaders.Status(c.Name)
	} else {
		v.Status = plugin.Status{Health: "unknown"}
	}
	v.Status.LastErrorCode = codeOf(v.Status.LastError)
	v.Status.LastError = a.reasonText(r, v.Status.LastError)
	return v
}

// scanPlugins reads the plugins folder and audits what it installed or found replaced.
func (a *API) scanPlugins(ctx context.Context, r *http.Request, p auth.Principal) (plugin.ScanResult, error) {
	res, err := a.Plugins.Scan(ctx)
	if err != nil {
		return res, err
	}
	for _, n := range res.Installed {
		a.record(ctx, r, p, "plugin.install", "plugin:"+n, map[string]any{"source": plugin.SourceFolder})
	}
	for _, n := range res.Changed {
		a.record(ctx, r, p, "plugin.module_changed", "plugin:"+n, map[string]any{"source": plugin.SourceFolder})
	}
	if len(res.Installed)+len(res.Changed) > 0 {
		a.changed(ctx)
	}
	return res, nil
}

func (a *API) listPlugins(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	if _, err := a.scanPlugins(r.Context(), r, p); err != nil {
		return err
	}
	cs, err := a.Plugins.List(r.Context())
	if err != nil {
		return err
	}
	out := make([]pluginView, len(cs))
	for i, c := range cs {
		out[i] = a.pluginView(r, c)
	}
	server.WriteJSON(w, http.StatusOK, map[string]any{"plugins": out, "refused": nonNil(a.Plugins.Refused())})
	return nil
}

func (a *API) rescanPlugins(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	res, err := a.scanPlugins(r.Context(), r, p)
	if err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusOK, map[string]any{"installed": nonNil(res.Installed), "changed": nonNil(res.Changed),
		"refused": nonNil(a.Plugins.Refused())})
	return nil
}

func (a *API) getPlugin(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	c, err := a.Plugins.Get(r.Context(), r.PathValue("name"))
	if err != nil {
		return err
	}
	w.Header().Set("ETag", strconv.FormatInt(c.Version, 10))
	server.WriteJSON(w, http.StatusOK, a.pluginView(r, c))
	return nil
}

// uploadPlugin installs the module in the body, inactive. The query names it (`name`, default the
// name it describes) and may carry its detached signature (`signature`, base64).
func (a *API) uploadPlugin(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	wasm, err := io.ReadAll(r.Body)
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			return server.Errorf(http.StatusUnprocessableEntity, plugin.CodeTooLarge,
				map[string]any{"reason": "the module is larger than " + strconv.Itoa(plugin.MaxModuleBytes>>20) + " MiB"})
		}
		return server.Errorf(http.StatusBadRequest, "invalid_input", nil)
	}
	var sig []byte
	if s := r.URL.Query().Get("signature"); s != "" {
		if sig, err = pluginsign.ParseSignature([]byte(s)); err != nil {
			return fieldError("signature", "plugin_invalid_value", nil)
		}
	}
	c, err := a.Plugins.Install(r.Context(), wasm, sig, r.URL.Query().Get("name"), plugin.SourceUpload)
	if err != nil {
		return err
	}
	a.record(r.Context(), r, p, "plugin.install", "plugin:"+c.Name,
		map[string]any{"source": plugin.SourceUpload, "version": c.ModuleVersion, "official": c.Official, "sha256": c.SHA256})
	a.changed(r.Context())
	w.Header().Set("ETag", strconv.FormatInt(c.Version, 10))
	server.WriteJSON(w, http.StatusCreated, a.pluginView(r, c))
	return nil
}

// pluginInput is the change a PATCH asks for. Absent fields keep their value; an empty secret
// keeps the stored one.
type pluginInput struct {
	Settings              map[string]any `json:"settings"`
	ApprovedHosts         *[]string      `json:"approved_hosts"`
	MemoryMiB             *int           `json:"memory_mib"`
	TimeoutS              *int           `json:"timeout_s"`
	IntervalS             *int           `json:"interval_s"`
	HTTPCapMiB            *int           `json:"http_cap_mib"`
	Active                *bool          `json:"active"`
	AcknowledgeUnofficial *bool          `json:"acknowledge_unofficial"`
}

func (a *API) updatePlugin(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	version, err := ifMatch(r)
	if err != nil {
		return err
	}
	name := r.PathValue("name")
	var in pluginInput
	if err := decode(r, &in); err != nil {
		return err
	}
	cur, err := a.Plugins.Get(r.Context(), name)
	if err != nil {
		return err
	}
	c := cur
	c.Version = version
	c.Settings = map[string]any{}
	for k, v := range cur.Settings {
		c.Settings[k] = v
	}
	newSecrets := map[string]string{}
	var fields []string
	for key, v := range in.Settings {
		def, ok := c.Describe.Setting(key)
		if !ok {
			return fieldError("settings."+key, "plugin_unknown_setting", nil)
		}
		fields = append(fields, key)
		if def.Type == plugin.TypeSecret {
			s, isString := v.(string)
			if !isString && v != nil {
				return fieldError("settings."+key, "plugin_invalid_value", nil)
			}
			if s != "" {
				newSecrets[key] = s
			}
			continue
		}
		c.Settings[key] = v
	}
	slices.Sort(fields)
	set := func(dst *int, src *int, field string) {
		if src != nil {
			*dst = *src
			fields = append(fields, field)
		}
	}
	set(&c.Limits.MemoryMiB, in.MemoryMiB, "memory_mib")
	set(&c.Limits.TimeoutS, in.TimeoutS, "timeout_s")
	set(&c.Limits.IntervalS, in.IntervalS, "interval_s")
	set(&c.Limits.HTTPCapMiB, in.HTTPCapMiB, "http_cap_mib")
	if in.ApprovedHosts != nil {
		c.ApprovedHosts = *in.ApprovedHosts
	}
	acknowledging := in.AcknowledgeUnofficial != nil && *in.AcknowledgeUnofficial && !c.Acknowledged
	if in.AcknowledgeUnofficial != nil {
		c.Acknowledged = c.Acknowledged || *in.AcknowledgeUnofficial
	}
	if in.Active != nil {
		c.Active = *in.Active
	}
	// Validate first, so the checks below see normalized values.
	check := c
	check.SecretsSet = slices.Clone(cur.SecretsSet)
	for k := range newSecrets {
		if !slices.Contains(check.SecretsSet, k) {
			check.SecretsSet = append(check.SecretsSet, k)
		}
	}
	if err := check.Validate(newSecrets); err != nil {
		return err
	}
	if c.Active {
		if err := activatable(check); err != nil {
			return err
		}
	}
	updated, err := a.Plugins.Update(r.Context(), c, newSecrets)
	if err != nil {
		return err
	}
	obj := "plugin:" + name
	if acknowledging {
		a.record(r.Context(), r, p, "plugin.acknowledge", obj, map[string]any{"official": cur.Official, "sha256": cur.SHA256})
	}
	if in.ApprovedHosts != nil && !slices.Equal(cur.ApprovedHosts, updated.ApprovedHosts) {
		a.record(r.Context(), r, p, "plugin.approve_hosts", obj, map[string]any{"hosts": updated.ApprovedHosts})
	}
	switch {
	case cur.Active != updated.Active && updated.Active:
		a.record(r.Context(), r, p, "plugin.activate", obj, map[string]any{"hosts": updated.Hosts()})
	case cur.Active != updated.Active:
		a.record(r.Context(), r, p, "plugin.deactivate", obj, nil)
	}
	if len(fields) > 0 {
		a.record(r.Context(), r, p, "plugin.update", obj, map[string]any{"fields": fields})
	}
	a.changed(r.Context())
	w.Header().Set("ETag", strconv.FormatInt(updated.Version, 10))
	server.WriteJSON(w, http.StatusOK, a.pluginView(r, updated))
	return nil
}

// activatable says whether a plugin may run: the notice of an unofficial plugin acknowledged,
// every required setting given and every host it will reach approved (ADR-0017).
func activatable(c plugin.Config) error {
	if code, params := c.ActivationProblem(); code != "" {
		return server.Errorf(http.StatusUnprocessableEntity, code, params)
	}
	return nil
}

// deletePlugin removes a plugin and its module: the hosts it created go, their history kept; the
// hosts it adopted stay, unlinked.
func (a *API) deletePlugin(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	version, err := ifMatch(r)
	if err != nil {
		return err
	}
	name := r.PathValue("name")
	c, err := a.Plugins.Get(r.Context(), name)
	if err != nil {
		return err
	}
	if c.Version != version {
		return plugin.ErrVersionConflict
	}
	// One change: a plugin that cannot be removed keeps the hosts it created (#388).
	var ch inventory.PluginChanges
	err = a.Plugins.Delete(r.Context(), name, version, func(tx *sql.Tx) (err error) {
		ch, err = a.Inventory.SyncPluginTx(r.Context(), tx, name, nil)
		return err
	})
	if err != nil && !errors.Is(err, plugin.ErrModuleKept) {
		return err
	}
	keptErr := err // the plugin is gone, so the change is audited and applied; the person still hears of the file
	keys := make([]string, len(ch.Removed))
	for i, h := range ch.Removed {
		keys[i] = "host:" + h
	}
	a.Engine.RemovedBy(keys, p.User.Username) // the reload below closes their incidents
	a.record(r.Context(), r, p, "plugin.remove", "plugin:"+name,
		map[string]any{"hosts_removed": nonNil(ch.Removed), "hosts_unlinked": nonNil(ch.Unlinked)})
	a.changed(r.Context())
	if keptErr != nil {
		return keptErr
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// pluginTest is what a Test found. Objects is always a list, empty too: the result's own field
// is omitted when empty, and an agent plugin never finds any (#413).
type pluginTest struct {
	plugin.TestResult
	Objects      []plugin.Object `json:"objects"`
	ObjectsTotal int             `json:"objects_total"`
}

// testAnswer is the answer to a Test: at most maxTestObjects of the objects, without their metrics
// (up to 1 MiB each, and the screen shows none), and how many there were.
func testAnswer(res plugin.TestResult) pluginTest {
	out := pluginTest{TestResult: res, Objects: res.Objects, ObjectsTotal: len(res.Objects)}
	if len(out.Objects) > maxTestObjects {
		out.Objects = out.Objects[:maxTestObjects]
	}
	out.Objects = slices.Clone(out.Objects)
	if out.Objects == nil {
		out.Objects = []plugin.Object{}
	}
	for i := range out.Objects {
		out.Objects[i].Metrics = ""
	}
	return out
}

// testPlugin runs the plugin's `test`, or `discover` when it has none, with the stored settings
// and approved hosts, and changes nothing.
func (a *API) testPlugin(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	name := r.PathValue("name")
	c, err := a.Plugins.Get(r.Context(), name)
	if err != nil {
		return err
	}
	if !c.Official && !c.Acknowledged {
		return server.Errorf(http.StatusUnprocessableEntity, "plugin_unofficial_unacknowledged", nil)
	}
	if missing := c.MissingRequired(); len(missing) > 0 {
		return server.Errorf(http.StatusUnprocessableEntity, "plugin_settings_missing", map[string]any{"fields": missing})
	}
	_, res, err := a.Plugins.TestOnce(r.Context(), name, a.Log)
	if err != nil {
		var re *plugin.RefusedError
		if errors.As(err, &re) {
			res = plugin.TestResult{Error: &plugin.CallError{Code: re.Code, Message: re.Reason}}
		} else {
			return err
		}
	}
	out := testAnswer(res)
	a.record(r.Context(), r, p, "plugin.test", "plugin:"+name, map[string]any{"ok": res.OK, "used_discover": res.UsedDiscover})
	server.WriteJSON(w, http.StatusOK, out)
	return nil
}
