// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/insights"
	"github.com/rbferreira/epiak/internal/server"
)

const (
	maxInsightsAhead = 48 * time.Hour
	maxInsightsSpan  = 1830 * 24 * time.Hour
)

func (a *API) registerInsights() {
	a.handle("GET", "/insights", access{perm: auth.PermRead}, a.insights)
}

// insights reports how incidents behaved over a period (spec 008). A panel session cannot call it:
// a panel shows only the overview.
func (a *API) insights(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	q := r.URL.Query()
	from, err1 := time.Parse(time.RFC3339, q.Get("from"))
	to, err2 := time.Parse(time.RFC3339, q.Get("to"))
	// Nothing is recorded after now and nothing is kept past five years, so a longer range only
	// asks for millions of empty buckets; two days of slack cover a period that ends today.
	if err1 != nil || err2 != nil || !to.After(from) || to.After(a.Clock.Now().Add(maxInsightsAhead)) || to.Sub(from) > maxInsightsSpan {
		return server.Errorf(http.StatusBadRequest, "invalid_period", nil)
	}
	label := q.Get("label")
	if label != "" && !strings.Contains(label, "=") {
		return server.Errorf(http.StatusBadRequest, "invalid_input", nil)
	}
	s, err := a.Settings.Get(r.Context())
	if err != nil {
		return err
	}
	// Buckets follow the zone the reader sees times in: Epiak's by default, UTC, or the browser's.
	tz, loc := q.Get("tz"), s.Location()
	switch tz {
	case "", "local":
		tz = "local"
	case "utc":
		loc = time.UTC
	default:
		if loc, err = time.LoadLocation(tz); err != nil || tz == "Local" {
			return server.Errorf(http.StatusBadRequest, "invalid_input", nil)
		}
	}
	rep, err := insights.Compute(r.Context(), a.DB, insights.Params{From: from, To: to, Now: a.Clock.Now(),
		Loc: loc, TZ: tz, Retention: s.HistoryRetention(), Search: q.Get("search"), Label: label,
		LabelKey: q.Get("label_key")})
	if err != nil {
		return err
	}
	// Names Epiak writes itself ("@linux_unit_failed|web1|nginx.service") read as words.
	if a.Renderer != nil {
		lang := a.Renderer.Catalog.Negotiate(server.LanguageFrom(r.Context()), r.Header.Get("Accept-Language"))
		for i := range rep.Overview.TopObjects {
			rep.Overview.TopObjects[i].Name = a.Renderer.Name(lang, rep.Overview.TopObjects[i].Name)
		}
		for i := range rep.ByObject {
			rep.ByObject[i].Name = a.Renderer.Name(lang, rep.ByObject[i].Name)
		}
	}
	server.WriteJSON(w, http.StatusOK, rep)
	return nil
}
