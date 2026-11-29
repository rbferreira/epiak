// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"

	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/server"
	"github.com/rbferreira/epiak/internal/tuning"
)

func (a *API) registerTuning() {
	a.handle("GET", "/insights/tuning", access{perm: auth.PermRead}, a.tuning)
}

// tuning suggests confirmation times and threshold settings from the last 30 days of incidents
// (spec 057). Read-only, no AI: it changes nothing and a panel session cannot call it, as for
// /insights.
func (a *API) tuning(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	rep, err := tuning.Compute(r.Context(), a.DB, a.Clock.Now())
	if err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusOK, rep)
	return nil
}
