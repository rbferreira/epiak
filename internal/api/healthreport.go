// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/healthreport"
	"github.com/rbferreira/epiak/internal/server"
)

// The health report and the weekly check-up (spec 044, contracts/rest-api.yaml). The settings and
// building one now are for administrators; reading the kept pages is for everyone signed in.
func (a *API) registerHealthReport() {
	admin := access{perm: auth.PermAdmin}
	a.handle("GET", "/settings/health-report", admin, a.getHealthReportSettings)
	a.handle("PUT", "/settings/health-report", admin, a.putHealthReportSettings)
	a.handle("GET", "/health-reports", access{perm: auth.PermRead}, a.listHealthReports)
	a.handle("GET", "/health-reports/{id}", access{perm: auth.PermRead}, a.getHealthReport)
	a.handle("POST", "/health-reports", admin, a.buildHealthReport)
}

func (a *API) getHealthReportSettings(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	s, err := a.HealthReports.Store.Get(r.Context())
	if err != nil {
		return err
	}
	w.Header().Set("ETag", strconv.FormatInt(s.Version, 10))
	server.WriteJSON(w, http.StatusOK, s)
	return nil
}

func (a *API) putHealthReportSettings(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	version, err := ifMatch(r)
	if err != nil {
		return err
	}
	var in healthreport.Settings
	if err := decode(r, &in); err != nil {
		return err
	}
	saved, err := a.HealthReports.Store.Put(r.Context(), in, version)
	if err != nil {
		return err
	}
	a.record(r.Context(), r, p, "settings.health_report", "settings", map[string]any{
		"report": saved.Report.Enabled, "period": saved.Report.Period, "checkup": saved.Checkup.Enabled})
	w.Header().Set("ETag", strconv.FormatInt(saved.Version, 10))
	server.WriteJSON(w, http.StatusOK, saved)
	return nil
}

func (a *API) listHealthReports(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	kind := r.URL.Query().Get("kind")
	if kind != "" && kind != healthreport.KindReport && kind != healthreport.KindCheckup {
		return fieldError("kind", "invalid_choice", map[string]any{"allowed": "report, checkup"})
	}
	items, err := a.HealthReports.Store.List(r.Context(), kind, 100)
	if err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusOK, items)
	return nil
}

func (a *API) getHealthReport(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	pg, err := a.HealthReports.Store.Page(r.Context(), id)
	if err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusOK, pg)
	return nil
}

// buildHealthReport builds a page now, for the last full period. It is kept like the others and is
// sent to the kind's channel only when asked.
func (a *API) buildHealthReport(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	var in struct {
		Kind string `json:"kind"`
		Send bool   `json:"send"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if in.Kind != healthreport.KindReport && in.Kind != healthreport.KindCheckup {
		return fieldError("kind", "invalid_choice", map[string]any{"allowed": "report, checkup"})
	}
	pg, err := a.HealthReports.Generate(r.Context(), in.Kind, in.Send)
	if err != nil {
		return err
	}
	a.record(r.Context(), r, p, "health_report.build", "health_report:"+strconv.FormatInt(pg.ID, 10), map[string]any{"kind": in.Kind, "sent_to": pg.SentTo})
	server.WriteJSON(w, http.StatusCreated, pg)
	return nil
}

// healthReportError maps the healthreport package's errors (mapError calls it).
func healthReportError(err error) (error, bool) {
	var fe *healthreport.FieldError
	switch {
	case errors.As(err, &fe):
		return fieldError(fe.Field, fe.Code, fe.Params), true
	case errors.Is(err, healthreport.ErrVersionConflict):
		return server.Errorf(http.StatusConflict, "version_conflict", nil), true
	case errors.Is(err, healthreport.ErrNotFound):
		return server.Errorf(http.StatusNotFound, "report_not_found", nil), true
	}
	return nil, false
}
