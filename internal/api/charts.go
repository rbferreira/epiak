// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/charts"
	"github.com/rbferreira/epiak/internal/server"
)

// Pinned charts belong to their user, whatever the role (spec 004, research R9).
func (a *API) registerCharts() {
	a.handle("GET", "/me/charts", access{perm: auth.PermRead}, a.listCharts)
	a.handle("POST", "/me/charts", access{perm: auth.PermRead}, a.createChart)
	a.handle("PUT", "/me/charts/order", access{perm: auth.PermRead}, a.orderCharts)
	a.handle("PATCH", "/me/charts/{id}", access{perm: auth.PermRead}, a.updateChart)
	a.handle("DELETE", "/me/charts/{id}", access{perm: auth.PermRead}, a.deleteChart)
}

func (a *API) chartError(err error) error {
	var bad *charts.InvalidError
	switch {
	case errors.As(err, &bad):
		return fieldError(bad.Field, "invalid_input", nil)
	case errors.Is(err, charts.ErrTooMany):
		return server.Errorf(http.StatusConflict, "too_many_charts", map[string]any{"limit": charts.Limit})
	case errors.Is(err, charts.ErrNotFound):
		return server.Errorf(http.StatusNotFound, "not_found", nil)
	case errors.Is(err, charts.ErrVersionConflict):
		return server.Errorf(http.StatusConflict, "version_conflict", nil)
	}
	return err
}

// writable refuses changes through a read-only token: a viewer's own charts are theirs to change,
// but a token scoped to reading changes nothing.
func writable(p auth.Principal) error {
	if p.Scope == auth.ScopeRead {
		return server.Errorf(http.StatusForbidden, "forbidden", nil)
	}
	return nil
}

func (a *API) listCharts(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	cs, err := a.Charts.List(r.Context(), p.User.ID)
	if err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusOK, cs)
	return nil
}

func (a *API) createChart(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	if err := writable(p); err != nil {
		return err
	}
	var in charts.Chart
	if err := decode(r, &in); err != nil {
		return err
	}
	c, err := a.Charts.Create(r.Context(), p.User.ID, in)
	if err != nil {
		return a.chartError(err)
	}
	w.Header().Set("ETag", strconv.FormatInt(c.Version, 10))
	server.WriteJSON(w, http.StatusCreated, c)
	return nil
}

func (a *API) orderCharts(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	if err := writable(p); err != nil {
		return err
	}
	var in struct {
		IDs []int64 `json:"ids"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if err := a.Charts.Reorder(r.Context(), p.User.ID, in.IDs); err != nil {
		return a.chartError(err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (a *API) updateChart(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	if err := writable(p); err != nil {
		return err
	}
	id, err := pathID(r)
	if err != nil {
		return err
	}
	version, err := ifMatch(r)
	if err != nil {
		return err
	}
	var in struct {
		Title  *string `json:"title"`
		Period *string `json:"period"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	c, err := a.Charts.Update(r.Context(), p.User.ID, id, version, in.Title, in.Period)
	if err != nil {
		return a.chartError(err)
	}
	w.Header().Set("ETag", strconv.FormatInt(c.Version, 10))
	server.WriteJSON(w, http.StatusOK, c)
	return nil
}

func (a *API) deleteChart(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	if err := writable(p); err != nil {
		return err
	}
	id, err := pathID(r)
	if err != nil {
		return err
	}
	version, err := ifMatch(r)
	if err != nil {
		return err
	}
	if err := a.Charts.Delete(r.Context(), p.User.ID, id, version); err != nil {
		return a.chartError(err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
