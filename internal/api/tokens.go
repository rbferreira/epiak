// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"
	"strconv"
	"time"

	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/server"
)

func (a *API) registerTokens() {
	a.handle("GET", "/tokens", access{perm: auth.PermRead}, a.listTokens)
	// A token cannot mint tokens: creating one needs a logged-in session.
	a.handle("POST", "/tokens", access{perm: auth.PermRead, sessionOnly: true, reauth: reauthAlways}, a.createToken)
	a.handle("DELETE", "/tokens/{id}", access{perm: auth.PermRead, sessionOnly: true}, a.revokeToken)
}

// listTokens returns the caller's tokens; an administrator may pass ?all=true for everyone's.
func (a *API) listTokens(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	owner := p.User.ID
	if r.URL.Query().Get("all") == "true" {
		if !p.Allows(auth.PermAdmin) {
			return server.Errorf(http.StatusForbidden, "forbidden", nil)
		}
		owner = 0
	}
	tokens, err := a.Auth.ListTokens(r.Context(), owner)
	if err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusOK, nonNil(tokens))
	return nil
}

func (a *API) createToken(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	var in struct {
		Name      string     `json:"name"`
		Scope     auth.Scope `json:"scope"`
		ExpiresAt *time.Time `json:"expires_at"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	value, t, err := a.Auth.CreateToken(r.Context(), p.User.ID, in.Name, in.Scope, in.ExpiresAt)
	if err != nil {
		return err
	}
	a.record(r.Context(), r, p, "token.create", "token "+t.Name, map[string]any{"scope": t.Scope})
	server.WriteJSON(w, http.StatusCreated, struct {
		auth.Token
		ValueOnce string `json:"value_once"`
	}{t, value})
	return nil
}

// revokeToken deletes one of the caller's tokens; an administrator may delete anyone's.
func (a *API) revokeToken(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	owner := p.User.ID
	if p.Allows(auth.PermAdmin) {
		owner = 0
	}
	if err := a.Auth.RevokeToken(r.Context(), id, owner); err != nil {
		return err
	}
	a.record(r.Context(), r, p, "token.revoke", "token "+strconv.FormatInt(id, 10), nil)
	w.WriteHeader(http.StatusNoContent)
	return nil
}
