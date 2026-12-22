// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/query"
	"github.com/rbferreira/epiak/internal/server"
	"github.com/rbferreira/epiak/internal/thresholds"
)

func (a *API) registerThresholds() {
	a.handle("GET", "/thresholds", access{perm: auth.PermRead}, a.listThresholds)
	a.handle("GET", "/thresholds/{id}", access{perm: auth.PermRead}, a.getThreshold)
	a.handle("PATCH", "/thresholds/{id}", access{perm: auth.PermAdmin}, a.updateThreshold)
	a.handle("GET", "/thresholds/{id}/hosts/{name}", access{perm: auth.PermRead}, a.getOverride)
	a.handle("GET", "/hosts/{name}/thresholds", access{perm: auth.PermRead}, a.hostThresholds)
	a.handle("PUT", "/thresholds/{id}/hosts/{name}", access{perm: auth.PermAdmin}, a.putOverride)
	a.handle("DELETE", "/thresholds/{id}/hosts/{name}", access{perm: auth.PermAdmin}, a.deleteOverride)
	a.handle("GET", "/thresholds/{id}/backtest", access{perm: auth.PermRead}, a.backtestThreshold)
}

// ThresholdBacktester estimates the incidents a threshold's values would have opened (spec 053).
type ThresholdBacktester interface {
	Backtest(ctx context.Context, t thresholds.Threshold) (thresholds.Backtest, error)
}

// backtestView is the estimate for one set of values, beside the real count (spec 053).
type backtestView struct {
	ThresholdID        int64     `json:"threshold_id"`
	Value              float64   `json:"value"`
	ForS               int64     `json:"for_s"`
	Margin             float64   `json:"margin"`
	From               time.Time `json:"from"`
	To                 time.Time `json:"to"`
	WindowDays         int       `json:"window_days"`
	StepS              int64     `json:"step_s"`
	EstimatedIncidents int       `json:"estimated_incidents"`
	RealIncidents      int       `json:"real_incidents"`
	Series             int       `json:"series"`
	SeriesTruncated    bool      `json:"series_truncated"`
}

// backtestThreshold answers what the threshold's values in the query would have opened over the
// last 30 days. It writes nothing; the values are not stored.
func (a *API) backtestThreshold(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	t, err := a.Thresholds.Get(r.Context(), id)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	value, err := strconv.ParseFloat(q.Get("value"), 64)
	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
		return thresholds.ErrInvalid
	}
	forS, err := strconv.ParseInt(q.Get("for_s"), 10, 64)
	if err != nil || forS < 0 || forS > 86400 {
		return thresholds.ErrInvalid
	}
	t.Value, t.ForS = value, forS
	if m := q.Get("margin"); m != "" {
		margin, err := strconv.ParseFloat(m, 64)
		if err != nil || math.IsNaN(margin) || math.IsInf(margin, 0) || margin < 0 {
			return thresholds.ErrInvalid
		}
		t.Margin = &margin
	}
	if a.Backtest == nil {
		return server.Errorf(http.StatusServiceUnavailable, "unavailable", nil)
	}
	res, err := a.Backtest.Backtest(r.Context(), t)
	var qe *query.Error
	if errors.As(err, &qe) && (qe.Kind == query.KindTimeout || qe.Kind == query.KindUnavailable) {
		return server.Errorf(http.StatusServiceUnavailable, "unavailable", nil) // the query limits: too slow or too busy
	}
	if err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusOK, backtestView{ThresholdID: id, Value: t.Value, ForS: t.ForS,
		Margin: t.EffectiveMargin(), From: res.From, To: res.To, WindowDays: int(thresholds.BacktestWindow / (24 * time.Hour)),
		StepS: int64(thresholds.BacktestStep / time.Second), EstimatedIncidents: res.Estimated, RealIncidents: res.Real,
		Series: res.Series, SeriesTruncated: res.SeriesTruncated})
	return nil
}

type thresholdView struct {
	thresholds.Threshold
	EffectiveMargin float64 `json:"effective_margin"`
}

func (a *API) listThresholds(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	ts, err := a.Thresholds.List(r.Context())
	if err != nil {
		return err
	}
	out := make([]thresholdView, len(ts))
	for i, t := range ts {
		out[i] = thresholdView{t, t.EffectiveMargin()}
	}
	server.WriteJSON(w, http.StatusOK, out)
	return nil
}

func (a *API) getThreshold(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	t, err := a.Thresholds.Get(r.Context(), id)
	if err != nil {
		return err
	}
	w.Header().Set("ETag", strconv.FormatInt(t.Version, 10))
	server.WriteJSON(w, http.StatusOK, thresholdView{t, t.EffectiveMargin()})
	return nil
}

// updateThreshold adjusts or disables a threshold; restore_default resets value, duration, margin
// and severity to what the package ships (FR-008).
func (a *API) updateThreshold(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	version, err := ifMatch(r)
	if err != nil {
		return err
	}
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var in struct {
		Value          *float64           `json:"value"`
		ForS           *int64             `json:"for_s"`
		Margin         optional[*float64] `json:"margin"`
		Severity       *string            `json:"severity"`
		Enabled        *bool              `json:"enabled"`
		RestoreDefault bool               `json:"restore_default"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	t, err := a.Thresholds.Get(r.Context(), id)
	if err != nil {
		return err
	}
	t.Version = version
	var fields []string
	if in.RestoreDefault {
		t.Value, t.ForS, t.Margin, t.Severity = t.Defaults.Value, t.Defaults.ForS, nil, t.Defaults.Severity
		fields = append(fields, "restore_default")
	}
	if in.Value != nil {
		t.Value, fields = *in.Value, append(fields, "value")
	}
	if in.ForS != nil {
		t.ForS, fields = *in.ForS, append(fields, "for_s")
	}
	if in.Margin.set {
		t.Margin, fields = in.Margin.value, append(fields, "margin")
	}
	if in.Severity != nil {
		t.Severity, fields = *in.Severity, append(fields, "severity")
	}
	if in.Enabled != nil {
		t.Enabled, fields = *in.Enabled, append(fields, "enabled")
	}
	updated, err := a.Thresholds.Update(r.Context(), t)
	if err != nil {
		return err
	}
	a.record(r.Context(), r, p, "threshold.update", "threshold:"+strconv.FormatInt(id, 10), map[string]any{"fields": fields})
	w.Header().Set("ETag", strconv.FormatInt(updated.Version, 10))
	server.WriteJSON(w, http.StatusOK, thresholdView{updated, updated.EffectiveMargin()})
	return nil
}

// overrideView is what a host uses for a threshold (spec 005, contracts/rest-api.yaml): its own
// values when it has some, the threshold's otherwise.
type overrideView struct {
	ThresholdID int64    `json:"threshold_id"`
	Host        string   `json:"host"`
	Own         bool     `json:"own"`
	Value       float64  `json:"value"`
	ForS        int64    `json:"for_s"`
	Margin      *float64 `json:"margin"`
	Severity    string   `json:"severity"`
	Enabled     bool     `json:"enabled"`
	Version     int64    `json:"version"`
}

func (a *API) override(r *http.Request) (thresholds.Threshold, overrideView, error) {
	id, err := pathID(r)
	if err != nil {
		return thresholds.Threshold{}, overrideView{}, err
	}
	t, err := a.Thresholds.Get(r.Context(), id)
	if err != nil {
		return t, overrideView{}, err
	}
	name := r.PathValue("name")
	if _, err := a.Inventory.GetHost(r.Context(), name); err != nil {
		return t, overrideView{}, err
	}
	o, own, err := a.Thresholds.Override(r.Context(), id, name)
	if err != nil {
		return t, overrideView{}, err
	}
	return t, hostUses(t, name, o, own), nil
}

// hostUses is what a host uses for a threshold: its own values when it has some.
func hostUses(t thresholds.Threshold, host string, o thresholds.Override, own bool) overrideView {
	eff := t
	if own {
		eff = o.Apply(t)
	}
	return overrideView{ThresholdID: t.ID, Host: host, Own: own, Value: eff.Value, ForS: eff.ForS, Margin: eff.Margin,
		Severity: eff.Severity, Enabled: eff.Enabled, Version: o.Version}
}

// hostThresholds answers, in one request, what a host uses for every threshold: the host page
// reads it instead of one request per threshold.
func (a *API) hostThresholds(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	name := r.PathValue("name")
	if _, err := a.Inventory.GetHost(r.Context(), name); err != nil {
		return err
	}
	ts, err := a.Thresholds.List(r.Context())
	if err != nil {
		return err
	}
	all, err := a.Thresholds.Overrides(r.Context())
	if err != nil {
		return err
	}
	out := make([]overrideView, len(ts))
	for i, t := range ts {
		o, own := all[t.ID][name]
		out[i] = hostUses(t, name, o, own)
	}
	server.WriteJSON(w, http.StatusOK, out)
	return nil
}

func (a *API) getOverride(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	_, v, err := a.override(r)
	if err != nil {
		return err
	}
	w.Header().Set("ETag", strconv.FormatInt(v.Version, 10))
	server.WriteJSON(w, http.StatusOK, v)
	return nil
}

// putOverride sets a host's own values; a field left out keeps the threshold's. A new override
// is created with If-Match 0.
func (a *API) putOverride(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	version, err := ifMatch(r)
	if err != nil {
		return err
	}
	var in struct {
		Value    *float64 `json:"value"`
		ForS     *int64   `json:"for_s"`
		Margin   *float64 `json:"margin"`
		Severity *string  `json:"severity"`
		Enabled  *bool    `json:"enabled"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if _, _, err := a.override(r); err != nil {
		return err
	}
	id, _ := pathID(r)
	o := thresholds.Override{ThresholdID: id, Host: r.PathValue("name"), Value: in.Value, ForS: in.ForS, Margin: in.Margin,
		Severity: in.Severity, Enabled: in.Enabled == nil || *in.Enabled, Version: version}
	if _, err := a.Thresholds.SetOverride(r.Context(), o); err != nil {
		return err
	}
	a.record(r.Context(), r, p, "threshold.override", fmt.Sprintf("threshold:%d", id), map[string]any{"host": o.Host})
	_, v, err := a.override(r)
	if err != nil {
		return err
	}
	w.Header().Set("ETag", strconv.FormatInt(v.Version, 10))
	server.WriteJSON(w, http.StatusOK, v)
	return nil
}

func (a *API) deleteOverride(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	version, err := ifMatch(r)
	if err != nil {
		return err
	}
	id, err := pathID(r)
	if err != nil {
		return err
	}
	name := r.PathValue("name")
	if err := a.Thresholds.DeleteOverride(r.Context(), id, name, version); err != nil {
		return err
	}
	a.record(r.Context(), r, p, "threshold.override_removed", fmt.Sprintf("threshold:%d", id), map[string]any{"host": name})
	w.WriteHeader(http.StatusNoContent)
	return nil
}
