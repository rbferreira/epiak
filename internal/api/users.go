// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"
	"slices"
	"strconv"

	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/server"
)

func (a *API) registerUsers() {
	a.handle("GET", "/users", access{perm: auth.PermAdmin}, a.listUsers)
	a.handle("POST", "/users", access{perm: auth.PermAdmin, sessionOnly: true, reauth: reauthAlways}, a.createUser)
	a.handle("PATCH", "/users/{id}", access{perm: auth.PermRead, sessionOnly: true, reauth: reauthSome}, a.updateUser)
	// Removing a user, like disabling one, can lock the other administrators out: re-authentication
	// (review of spec 089, finding 4).
	a.handle("DELETE", "/users/{id}", access{perm: auth.PermAdmin, sessionOnly: true, reauth: reauthAlways}, a.deleteUser)
}

func (a *API) listUsers(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	users, err := a.Auth.ListUsers(r.Context())
	if err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusOK, nonNil(users))
	return nil
}

func (a *API) createUser(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	var in struct {
		Username string    `json:"username"`
		Password string    `json:"password"`
		Role     auth.Role `json:"role"`
		Language string    `json:"language"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	u, err := a.Auth.CreateUser(r.Context(), in.Username, in.Password, in.Role, in.Language)
	if err != nil {
		return err
	}
	a.record(r.Context(), r, p, "user.create", "user "+u.Username, map[string]any{"role": u.Role})
	w.Header().Set("ETag", strconv.FormatInt(u.Version, 10))
	server.WriteJSON(w, http.StatusCreated, u)
	return nil
}

// updateUser lets an administrator change anything, and any user change their own preferences:
// language and the UTC switch (spec 004).
// Users change their own password through /auth/password, which checks the current one.
func (a *API) updateUser(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	version, err := ifMatch(r)
	if err != nil {
		return err
	}
	var in struct {
		Role     *auth.Role `json:"role"`
		Language *string    `json:"language"`
		UTC      *bool      `json:"utc"`
		Disabled *bool      `json:"disabled"`
		Password *string    `json:"password"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	isAdmin := p.Allows(auth.PermAdmin)
	selfPreferencesOnly := id == p.User.ID && in.Role == nil && in.Disabled == nil && in.Password == nil
	if !isAdmin && !selfPreferencesOnly {
		return server.Errorf(http.StatusForbidden, "forbidden", nil)
	}
	// A password or a role is a takeover (spec 089); disabling an account (or enabling one back) can
	// lock the other administrators out, or let a stopped one in.
	if in.Password != nil || in.Role != nil || in.Disabled != nil {
		if err := a.requireReauth(p); err != nil {
			return err
		}
	}
	u, err := a.Auth.UpdateUser(r.Context(), id, version, auth.UserUpdate{
		Role: in.Role, Language: in.Language, UTC: in.UTC, Disabled: in.Disabled, Password: in.Password,
	})
	if err != nil {
		return err
	}
	var fields []string
	for name, set := range map[string]bool{"role": in.Role != nil, "language": in.Language != nil, "utc": in.UTC != nil,
		"disabled": in.Disabled != nil, "password": in.Password != nil} {
		if set {
			fields = append(fields, name)
		}
	}
	slices.Sort(fields)
	a.record(r.Context(), r, p, "user.update", "user "+u.Username, map[string]any{"fields": fields})
	w.Header().Set("ETag", strconv.FormatInt(u.Version, 10))
	server.WriteJSON(w, http.StatusOK, u)
	return nil
}

func (a *API) deleteUser(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	version, err := ifMatch(r)
	if err != nil {
		return err
	}
	u, err := a.Auth.GetUser(r.Context(), id)
	if err != nil {
		return err
	}
	if err := a.Auth.DeleteUser(r.Context(), id, version); err != nil {
		return err
	}
	a.record(r.Context(), r, p, "user.delete", "user "+u.Username, nil)
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// nonNil makes an empty list encode as [] rather than null.
func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}
