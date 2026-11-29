// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"

	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/selfmon"
	"github.com/rbferreira/epiak/internal/server"
)

func (a *API) registerInside() {
	a.handle("GET", "/status/inside", access{perm: auth.PermRead}, a.inside)
}

// inside is Epiak's own memory, CPU, series, scheduler lag, query latency, storage and agents,
// each against its budget (spec 018). The budgets are those of the profile in the settings
// (spec 038): standard unless the administrator says Epiak runs on a small machine.
func (a *API) inside(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	var disk func() int64
	if a.Health.Storage != nil {
		disk = func() int64 { return a.Health.Storage().DiskBytes }
	}
	cur, err := a.Settings.Get(r.Context())
	if err != nil {
		return err
	}
	rep, err := selfmon.Report(r.Context(), a.Query, selfmon.Profile(cur.SelfProfile), false, disk, a.Clock.Now())
	if err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusOK, rep)
	return nil
}
