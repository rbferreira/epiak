// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"

	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/forecast"
	"github.com/rbferreira/epiak/internal/server"
)

func (a *API) registerForecasts() {
	a.handle("GET", "/forecasts", access{perm: auth.PermRead, panel: true}, a.forecasts)
}

// forecasts lists the imminent predictions of spec 056, nearest first. Read-only: a prediction
// opens and notifies nothing.
func (a *API) forecasts(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	out := []forecast.Forecast{}
	if a.Forecasts != nil {
		out = a.Forecasts.List(r.URL.Query().Get("host"))
	}
	server.WriteJSON(w, http.StatusOK, out)
	return nil
}
