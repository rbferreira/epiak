// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"net/http"
	"time"

	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/chartevents"
	"github.com/rbferreira/epiak/internal/server"
)

func (a *API) registerChartEvents() {
	a.handle("GET", "/chart-events", access{perm: auth.PermRead}, a.chartEvents)
}

// chartEvents answers what happened to one object in a range (spec 043). The audit log is the
// administrators', so the entries that come from it are for them only.
func (a *API) chartEvents(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	q := r.URL.Query()
	var from, to time.Time
	for field, dst := range map[string]*time.Time{"from": &from, "to": &to} {
		t, err := time.Parse(time.RFC3339Nano, q.Get(field))
		if err != nil {
			return fieldError(field, "invalid_input", nil)
		}
		*dst = t
	}
	if !to.After(from) {
		return fieldError("to", "invalid_input", nil)
	}
	if to.Sub(from) > chartevents.MaxRange {
		return server.Errorf(http.StatusBadRequest, "out_of_range", map[string]any{"field": "range_days", "min": 1, "max": int(chartevents.MaxRange.Hours() / 24)})
	}
	c := chartevents.Collector{DB: a.DB, Windows: a.Windows}
	es, err := c.Collect(r.Context(), q.Get("object"), from, to, p.Allows(auth.PermAdmin))
	if errors.Is(err, chartevents.ErrObject) {
		return fieldError("object", "invalid_input", nil)
	}
	if err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusOK, nonNil(es))
	return nil
}
