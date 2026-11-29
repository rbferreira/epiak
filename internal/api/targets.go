// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"net/http"
	"strconv"

	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/collect"
	"github.com/rbferreira/epiak/internal/secrets"
	"github.com/rbferreira/epiak/internal/server"
	"github.com/rbferreira/epiak/internal/targets"
)

// Collector is the part of collection the API drives: reload after a change, report status.
type Collector interface {
	Reload(ctx context.Context) error
	Status(name string) (collect.Status, bool)
}

func (a *API) registerTargets() {
	a.handle("GET", "/targets", access{perm: auth.PermRead}, a.listTargets)
	a.handle("POST", "/targets", access{perm: auth.PermAdmin}, a.createTarget)
	a.handle("GET", "/targets/{name}", access{perm: auth.PermRead}, a.getTarget)
	a.handle("PATCH", "/targets/{name}", access{perm: auth.PermAdmin}, a.updateTarget)
	a.handle("DELETE", "/targets/{name}", access{perm: auth.PermAdmin}, a.deleteTarget)
}

// targetView is a target with its collection status, as the contract's Target schema.
type targetView struct {
	targets.Target
	Builtin bool           `json:"builtin"`
	Status  collect.Status `json:"status"`
}

// targetFor hides a target's query string from a caller below administrator (spec 082, E5).
func targetFor(p auth.Principal, v targetView) targetView {
	if !p.Allows(auth.PermAdmin) && !v.Builtin {
		v.URL = secrets.HideQuery(v.URL)
	}
	return v
}

func (a *API) view(r *http.Request, t targets.Target) targetView {
	st, _ := a.Collect.Status(t.Name)
	a.translateScrape(r, &st)
	return targetView{Target: t, Status: st}
}

// builtinView describes the built-in target that collects Epiak's own metrics.
func (a *API) builtinView(r *http.Request) targetView {
	st, _ := a.Collect.Status(collect.BuiltinName)
	a.translateScrape(r, &st)
	return targetView{
		Target:  targets.Target{Name: collect.BuiltinName, URL: "internal:selfmon", IntervalS: 60, TimeoutS: 60, Labels: map[string]string{}, Enabled: true},
		Builtin: true, Status: st,
	}
}

// translateScrape words the last failure of a target in the reader's language.
func (a *API) translateScrape(r *http.Request, st *collect.Status) {
	st.LastErrorCode = codeOf(st.LastError)
	st.LastError = a.reasonText(r, st.LastError)
}

func (a *API) listTargets(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	ts, err := a.Targets.List(r.Context())
	if err != nil {
		return err
	}
	out := []targetView{a.builtinView(r)}
	for _, t := range ts {
		out = append(out, targetFor(p, a.view(r, t)))
	}
	server.WriteJSON(w, http.StatusOK, out)
	return nil
}

func (a *API) getTarget(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	name := r.PathValue("name")
	if name == collect.BuiltinName {
		server.WriteJSON(w, http.StatusOK, a.builtinView(r))
		return nil
	}
	t, err := a.Targets.Get(r.Context(), name)
	if err != nil {
		return err
	}
	w.Header().Set("ETag", strconv.FormatInt(t.Version, 10))
	server.WriteJSON(w, http.StatusOK, targetFor(p, a.view(r, t)))
	return nil
}

// targetInput is the contract's TargetInput. Absent fields keep their value on PATCH.
type targetInput struct {
	Name        *string            `json:"name"`
	URL         *string            `json:"url"`
	IntervalS   *int64             `json:"interval_s"`
	TimeoutS    *int64             `json:"timeout_s"`
	Labels      *map[string]string `json:"labels"`
	SeriesLimit optional[*int64]   `json:"series_limit"`
	Filter      *targets.Filter    `json:"filter"`
	Auth        *struct {
		Kind     string `json:"kind"`
		Username string `json:"username"`
		Secret   string `json:"secret"`
	} `json:"auth"`
	TLS      *targets.TLS `json:"tls"`
	Enabled  *bool        `json:"enabled"`
	Host     *string      `json:"host"`
	ConfirmS *int64       `json:"confirm_s"`
}

// apply merges in onto t and returns the new secret, if any. It also lists the changed fields
// for the audit log; secret values are never listed.
func (in targetInput) apply(t *targets.Target) (secret string, fields []string) {
	set := func(name string, present bool, fn func()) {
		if present {
			fn()
			fields = append(fields, name)
		}
	}
	set("url", in.URL != nil, func() { t.URL = *in.URL })
	set("interval_s", in.IntervalS != nil, func() { t.IntervalS = *in.IntervalS })
	set("timeout_s", in.TimeoutS != nil, func() { t.TimeoutS = *in.TimeoutS })
	set("labels", in.Labels != nil, func() { t.Labels = *in.Labels })
	set("series_limit", in.SeriesLimit.set, func() { t.SeriesLimit = in.SeriesLimit.value })
	set("filter", in.Filter != nil, func() { t.Filter = *in.Filter })
	set("auth", in.Auth != nil, func() {
		t.Auth = targets.Auth{Kind: in.Auth.Kind, Username: in.Auth.Username}
		secret = in.Auth.Secret
	})
	set("tls", in.TLS != nil, func() { t.TLS = *in.TLS })
	set("enabled", in.Enabled != nil, func() { t.Enabled = *in.Enabled })
	set("host", in.Host != nil, func() { t.Host = *in.Host })
	set("confirm_s", in.ConfirmS != nil, func() { t.ConfirmS = *in.ConfirmS })
	return secret, fields
}

func (a *API) createTarget(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	var in targetInput
	if err := decode(r, &in); err != nil {
		return err
	}
	if in.Name == nil || in.URL == nil {
		return server.Errorf(http.StatusBadRequest, "invalid_input", nil)
	}
	if *in.Name == collect.BuiltinName {
		return server.Errorf(http.StatusConflict, "name_taken", nil)
	}
	t := targets.Target{Name: *in.Name, Enabled: true, ConfirmS: targets.DefaultConfirmS}
	secret, _ := in.apply(&t)
	created, err := a.Targets.Create(r.Context(), t, secret)
	if err != nil {
		return err
	}
	a.record(r.Context(), r, p, "target.create", "target "+created.Name, nil)
	a.reloadCollection(r.Context())
	a.changed(r.Context())
	w.Header().Set("ETag", strconv.FormatInt(created.Version, 10))
	server.WriteJSON(w, http.StatusCreated, a.view(r, created))
	return nil
}

func (a *API) updateTarget(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	version, err := ifMatch(r)
	if err != nil {
		return err
	}
	name := r.PathValue("name")
	if name == collect.BuiltinName {
		return server.Errorf(http.StatusForbidden, "builtin_target", nil)
	}
	var in targetInput
	if err := decode(r, &in); err != nil {
		return err
	}
	if in.Name != nil && *in.Name != name {
		return server.Errorf(http.StatusBadRequest, "target_rename", nil)
	}
	t, err := a.Targets.Get(r.Context(), name)
	if err != nil {
		return err
	}
	t.Version = version
	secret, fields := in.apply(&t)
	updated, err := a.Targets.Update(r.Context(), t, secret)
	if err != nil {
		return err
	}
	a.record(r.Context(), r, p, "target.update", "target "+name, map[string]any{"fields": fields})
	a.reloadCollection(r.Context())
	a.changed(r.Context())
	w.Header().Set("ETag", strconv.FormatInt(updated.Version, 10))
	server.WriteJSON(w, http.StatusOK, a.view(r, updated))
	return nil
}

func (a *API) deleteTarget(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	version, err := ifMatch(r)
	if err != nil {
		return err
	}
	name := r.PathValue("name")
	if name == collect.BuiltinName {
		return server.Errorf(http.StatusForbidden, "builtin_target", nil)
	}
	if err := a.Targets.Delete(r.Context(), name, version); err != nil {
		return err
	}
	if a.Inventory != nil { // without monitoring configuration nothing can depend on a target
		if _, err := a.Inventory.DropTargetRefs(r.Context(), name); err != nil {
			a.Log.Warn("dropping the references to a removed target failed", "target", name, "err", err)
		}
	}
	a.record(r.Context(), r, p, "target.delete", "target "+name, nil)
	a.reloadCollection(r.Context())
	a.changed(r.Context())
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// reloadCollection applies a target change at once. A failure is logged: the change is stored,
// and the next reload picks it up.
func (a *API) reloadCollection(ctx context.Context) {
	if err := a.Collect.Reload(ctx); err != nil {
		a.Log.ErrorContext(ctx, "reloading collection failed", "err", err)
	}
}
