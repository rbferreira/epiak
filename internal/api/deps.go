// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"
	"strconv"

	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/server"
)

// dependencyCandidates serves the objects a dependency can point to (spec 051), searched on the
// server because a site may have thousands of checks.
func (a *API) dependencyCandidates(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	q := r.URL.Query()
	limit := 20
	if v, err := strconv.Atoi(q.Get("limit")); err == nil && v >= 1 && v <= 100 {
		limit = v
	}
	out, err := a.Inventory.DependencyCandidates(r.Context(), q.Get("q"), q.Get("exclude"), limit)
	if err != nil {
		return err
	}
	if out == nil {
		out = []inventory.Candidate{}
	}
	server.WriteJSON(w, http.StatusOK, out)
	return nil
}
