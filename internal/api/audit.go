// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/audit"
	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/server"
)

func (a *API) registerAudit() {
	a.handle("GET", "/audit", access{perm: auth.PermAdmin}, a.listAudit)
	a.handle("GET", "/audit/counts", access{perm: auth.PermAdmin}, a.countAudit)
}

// auditFilter reads the filters both endpoints share: since (RFC 3339), actor, action, view,
// q (a search) and q_actions (the action codes whose words match q in the reader's language).
func auditFilter(r *http.Request) (audit.Filter, error) {
	q := r.URL.Query()
	f := audit.Filter{Actor: q.Get("actor"), Action: q.Get("action"), View: q.Get("view"), Search: q.Get("q")}
	if s := q.Get("q_actions"); s != "" {
		f.SearchActions = strings.Split(s, ",")
	}
	if s := q.Get("since"); s != "" {
		t, err := time.Parse(time.RFC3339Nano, s)
		if err != nil {
			return f, server.Errorf(http.StatusBadRequest, "invalid_input", nil)
		}
		f.Since = t
	}
	return f, nil
}

// listAudit returns audit entries, newest first (FR-009), with the filters of auditFilter and
// limit (default 100, at most 1000).
func (a *API) listAudit(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	f, err := auditFilter(r)
	if err != nil {
		return err
	}
	if l := r.URL.Query().Get("limit"); l != "" {
		n, err := strconv.Atoi(l)
		if err != nil || n < 1 {
			return server.Errorf(http.StatusBadRequest, "invalid_input", nil)
		}
		f.Limit = n
	}
	entries, err := a.Audit.List(r.Context(), f)
	if errors.Is(err, audit.ErrView) {
		return server.Errorf(http.StatusBadRequest, "invalid_input", map[string]any{"field": "view"})
	}
	if err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusOK, nonNil(entries))
	return nil
}

// countAudit is how many entries each view of the audit screen holds for the same filters
// (spec 079): the counters on top.
func (a *API) countAudit(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	f, err := auditFilter(r)
	if err != nil {
		return err
	}
	c, err := a.Audit.Count(r.Context(), f)
	if err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusOK, c)
	return nil
}
