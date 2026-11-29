// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/server"
	"github.com/rbferreira/epiak/internal/views"
)

// Saved views belong to their user, whatever the role (spec 047, FR-002 and FR-004).
func (a *API) registerViews() {
	a.handle("GET", "/me/views", access{perm: auth.PermRead}, a.listViews)
	a.handle("POST", "/me/views", access{perm: auth.PermRead}, a.createView)
	a.handle("PATCH", "/me/views/{id}", access{perm: auth.PermRead}, a.renameView)
	a.handle("DELETE", "/me/views/{id}", access{perm: auth.PermRead}, a.deleteView)
}

func (a *API) viewError(err error) error {
	var bad *views.InvalidError
	switch {
	case errors.As(err, &bad):
		return fieldError(bad.Field, "invalid_input", nil)
	case errors.Is(err, views.ErrTooMany):
		return server.Errorf(http.StatusConflict, "too_many_views", map[string]any{"limit": views.Limit})
	case errors.Is(err, views.ErrNameTaken):
		return server.Errorf(http.StatusConflict, "view_name_taken", map[string]any{"field": "name"})
	case errors.Is(err, views.ErrNotFound):
		return server.Errorf(http.StatusNotFound, "not_found", nil)
	case errors.Is(err, views.ErrVersionConflict):
		return server.Errorf(http.StatusPreconditionFailed, "version_conflict", nil)
	}
	return err
}

func (a *API) listViews(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	vs, err := a.Views.List(r.Context(), p.User.ID)
	if err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusOK, vs)
	return nil
}

func (a *API) createView(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	if err := writable(p); err != nil {
		return err
	}
	var in views.View
	if err := decode(r, &in); err != nil {
		return err
	}
	v, err := a.Views.Create(r.Context(), p.User.ID, in)
	if err != nil {
		return a.viewError(err)
	}
	w.Header().Set("ETag", strconv.FormatInt(v.Version, 10))
	server.WriteJSON(w, http.StatusCreated, v)
	return nil
}

func (a *API) renameView(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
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
		Name string `json:"name"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	v, err := a.Views.Rename(r.Context(), p.User.ID, id, version, in.Name)
	if err != nil {
		return a.viewError(err)
	}
	w.Header().Set("ETag", strconv.FormatInt(v.Version, 10))
	server.WriteJSON(w, http.StatusOK, v)
	return nil
}

func (a *API) deleteView(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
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
	if err := a.Views.Delete(r.Context(), p.User.ID, id, version); err != nil {
		return a.viewError(err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
