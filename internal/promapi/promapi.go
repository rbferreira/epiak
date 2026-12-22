// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package promapi serves the Prometheus-compatible query API under /prometheus
// (contracts/prometheus-api.md, ADR-0010), so Grafana and other tools use Epiak as if it were
// Prometheus. It handles HTTP only; queries run in internal/query.
package promapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/prometheus/common/model"

	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/collect"
	"github.com/rbferreira/epiak/internal/query"
	"github.com/rbferreira/epiak/internal/version"
)

// Prefix is where the API is mounted; Grafana's data source URL is https://<host>/prometheus.
const Prefix = "/prometheus"

// defaultLimit is the most series, label names or label values a list answers when the client
// sends no limit or 0 (spec 033): over five years of data, an unbounded answer is a mistake, not
// a query. The client can ask for less, or for more with a positive limit.
const defaultLimit = 10000

// API serves the endpoints.
type API struct {
	Engine       *query.Engine
	Authenticate func(*http.Request) (auth.Principal, error)
	Metadata     func() map[string][]collect.Metadata
	// PanelMay says whether a panel session may run a query: the expressions of its own board
	// (spec 024). Nil refuses every panel.
	PanelMay func(ctx context.Context, p auth.Principal, expr string) bool
	// DefaultLimit is the limit of a list answer the client leaves unset; 0 is defaultLimit.
	DefaultLimit int
	Clock        clock.Clock
	Log          *slog.Logger
}

// Register adds the routes. Queries are read-only, so POST needs no CSRF token; it exists because
// long queries do not fit in a URL.
func (a *API) Register(handle func(pattern string, h http.Handler)) {
	for _, r := range []struct {
		path    string
		methods []string
		fn      func(*http.Request) (any, *query.Result, error)
		panel   bool // a panel session may call it, for the expressions of its board
	}{
		{"/api/v1/query", []string{"GET", "POST"}, a.instant, true},
		{"/api/v1/query_range", []string{"GET", "POST"}, a.rangeQuery, true},
		{"/api/v1/series", []string{"GET", "POST"}, a.series, false},
		{"/api/v1/labels", []string{"GET", "POST"}, a.labels, false},
		{"/api/v1/label/{name}/values", []string{"GET"}, a.labelValues, false},
		{"/api/v1/metadata", []string{"GET"}, a.metadata, false},
		{"/api/v1/status/buildinfo", []string{"GET"}, a.buildinfo, false},
	} {
		for _, m := range r.methods {
			handle(m+" "+Prefix+r.path, a.wrap(r.fn, r.panel))
		}
	}
	handle(Prefix+"/api/v1/", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusNotFound, "not_supported", "this endpoint is not part of Epiak's Prometheus-compatible API")
	}))
}

type envelope struct {
	Status    string   `json:"status"`
	Data      any      `json:"data,omitempty"`
	ErrorType string   `json:"errorType,omitempty"`
	Error     string   `json:"error,omitempty"`
	Warnings  []string `json:"warnings,omitempty"`
	Infos     []string `json:"infos,omitempty"`
	Epiak     *extra   `json:"epiak,omitempty"`
}

// extra is Epiak's addition to query responses: which resolution answered each part of the range
// (ADR-0003, ADR-0010). Standard clients ignore it.
type extra struct {
	Resolutions []resolution `json:"resolutions"`
}

type resolution struct {
	Start      time.Time `json:"start"`
	End        time.Time `json:"end"`
	Resolution string    `json:"resolution"`
}

func writeJSON(w http.ResponseWriter, status int, v envelope) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, errType, msg string) {
	writeJSON(w, status, envelope{Status: "error", ErrorType: errType, Error: msg})
}

// badData is a parameter error, reported as errorType bad_data.
type badData struct{ msg string }

func (e badData) Error() string { return e.msg }

func (a *API) wrap(fn func(*http.Request) (any, *query.Result, error), panelOK bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, err := a.Authenticate(r)
		if err != nil {
			writeError(w, http.StatusUnauthorized, "unauthorized", "authentication required: send an API token as a bearer token")
			return
		}
		if p.User.MustChangePassword || p.MustSetUp || !p.Allows(auth.PermRead) {
			writeError(w, http.StatusForbidden, "unauthorized", "this account cannot read yet")
			return
		}
		if p.Panel != 0 && (!panelOK || a.PanelMay == nil) {
			writeError(w, http.StatusForbidden, "unauthorized", "a wall panel cannot read metrics")
			return
		}
		if err := r.ParseForm(); err != nil {
			writeError(w, http.StatusBadRequest, "bad_data", err.Error())
			return
		}
		// Form.Get is what the engine reads too, so what is checked is what runs.
		if p.Panel != 0 && !a.PanelMay(r.Context(), p, r.Form.Get("query")) {
			writeError(w, http.StatusForbidden, "unauthorized", "a wall panel reads only the charts of its board")
			return
		}
		if t := r.Form.Get("timeout"); t != "" {
			d, err := parseDuration(t)
			if err != nil {
				writeError(w, http.StatusBadRequest, "bad_data", "invalid timeout: "+err.Error())
				return
			}
			ctx, cancel := context.WithTimeout(r.Context(), d)
			defer cancel()
			r = r.WithContext(ctx)
		}
		data, res, err := fn(r)
		if err != nil {
			a.fail(w, err)
			return
		}
		env := envelope{Status: "success", Data: data}
		if res != nil {
			if data == nil { // a query: its result is the data
				env.Data = res
				env.Epiak = a.resolutions(res)
			}
			env.Warnings, env.Infos = res.Warnings, res.Infos
		}
		writeJSON(w, http.StatusOK, env)
	})
}

// resolutions reports which data answered each part of the range; a range newer than any data
// reports raw.
func (a *API) resolutions(res *query.Result) *extra {
	out := &extra{Resolutions: []resolution{}}
	for _, r := range res.Resolutions {
		out.Resolutions = append(out.Resolutions, resolution{Start: r.Start, End: r.End, Resolution: r.Resolution})
	}
	return out
}

func (a *API) fail(w http.ResponseWriter, err error) {
	var bd badData
	var qe *query.Error
	switch {
	case errors.As(err, &bd):
		writeError(w, http.StatusBadRequest, "bad_data", bd.msg)
	case errors.As(err, &qe):
		status := map[string]int{
			query.KindBadData: http.StatusBadRequest, query.KindTimeout: http.StatusServiceUnavailable,
			query.KindExecution: http.StatusUnprocessableEntity, query.KindUnavailable: http.StatusServiceUnavailable,
		}[qe.Kind]
		if status == 0 {
			a.Log.Error("query failed", "err", err)
			writeError(w, http.StatusInternalServerError, "internal", "internal error; see the server log")
			return
		}
		writeError(w, status, qe.Kind, qe.Error())
	default:
		a.Log.Error("query failed", "err", err)
		writeError(w, http.StatusInternalServerError, "internal", "internal error; see the server log")
	}
}

func (a *API) instant(r *http.Request) (any, *query.Result, error) {
	ts, err := parseTime(r.Form.Get("time"), a.Clock.Now())
	if err != nil {
		return nil, nil, badData{"invalid time: " + err.Error()}
	}
	res, err := a.Engine.Instant(r.Context(), r.Form.Get("query"), ts)
	if err != nil {
		return nil, nil, err
	}
	return nil, &res, nil
}

func (a *API) rangeQuery(r *http.Request) (any, *query.Result, error) {
	now := a.Clock.Now()
	start, err := parseTime(r.Form.Get("start"), time.Time{})
	if err != nil || start.IsZero() {
		return nil, nil, badData{"invalid or missing start"}
	}
	end, err := parseTime(r.Form.Get("end"), now)
	if err != nil {
		return nil, nil, badData{"invalid end: " + err.Error()}
	}
	step, err := parseDuration(r.Form.Get("step"))
	if err != nil {
		return nil, nil, badData{"invalid step: " + err.Error()}
	}
	res, err := a.Engine.Range(r.Context(), r.Form.Get("query"), start, end, step)
	if err != nil {
		return nil, nil, err
	}
	return nil, &res, nil
}

// window reads start and end, defaulting to the last six hours, like Grafana's default range.
func (a *API) window(r *http.Request) (time.Time, time.Time, int, error) {
	now := a.Clock.Now()
	start, err := parseTime(r.Form.Get("start"), now.Add(-6*time.Hour))
	if err != nil {
		return time.Time{}, time.Time{}, 0, badData{"invalid start: " + err.Error()}
	}
	end, err := parseTime(r.Form.Get("end"), now)
	if err != nil {
		return time.Time{}, time.Time{}, 0, badData{"invalid end: " + err.Error()}
	}
	limit := 0
	if l := r.Form.Get("limit"); l != "" {
		if limit, err = strconv.Atoi(l); err != nil || limit < 0 {
			return time.Time{}, time.Time{}, 0, badData{"invalid limit"}
		}
	}
	if limit == 0 {
		limit = a.DefaultLimit
		if limit <= 0 {
			limit = defaultLimit
		}
	}
	return start, end, limit, nil
}

// probe is the limit to ask the engine for: one more than limit, so an answer of exactly limit is
// not taken for a truncated one.
func probe(limit int) int { return min(limit, math.MaxInt-1) + 1 }

// capList cuts a list answer to limit. A cut answer carries a warning, as Prometheus's do.
func capList[T any](list []T, limit int) ([]T, *query.Result) {
	if len(list) <= limit {
		return list, nil
	}
	return list[:limit], &query.Result{Warnings: []string{"results truncated due to limit " + strconv.Itoa(limit)}}
}

func (a *API) series(r *http.Request) (any, *query.Result, error) {
	start, end, limit, err := a.window(r)
	if err != nil {
		return nil, nil, err
	}
	out, err := a.Engine.Series(r.Context(), r.Form["match[]"], start, end, probe(limit))
	if err != nil {
		return nil, nil, err
	}
	out, res := capList(out, limit)
	return out, res, nil
}

func (a *API) labels(r *http.Request) (any, *query.Result, error) {
	start, end, limit, err := a.window(r)
	if err != nil {
		return nil, nil, err
	}
	out, err := a.Engine.LabelNames(r.Context(), r.Form["match[]"], start, end, probe(limit))
	if err != nil {
		return nil, nil, err
	}
	out, res := capList(out, limit)
	return out, res, nil
}

func (a *API) labelValues(r *http.Request) (any, *query.Result, error) {
	start, end, limit, err := a.window(r)
	if err != nil {
		return nil, nil, err
	}
	name := r.PathValue("name")
	if !labelName.MatchString(name) {
		return nil, nil, badData{"invalid label name: " + name}
	}
	out, err := a.Engine.LabelValues(r.Context(), name, r.Form["match[]"], start, end, probe(limit))
	if err != nil {
		return nil, nil, err
	}
	out, res := capList(out, limit)
	return out, res, nil
}

func (a *API) metadata(r *http.Request) (any, *query.Result, error) {
	all := a.Metadata()
	if m := r.Form.Get("metric"); m != "" {
		if md, ok := all[m]; ok {
			return map[string][]collect.Metadata{m: md}, nil, nil
		}
		return map[string][]collect.Metadata{}, nil, nil
	}
	if l := r.Form.Get("limit"); l != "" {
		n, err := strconv.Atoi(l)
		if err != nil || n < 0 {
			return nil, nil, badData{"invalid limit"}
		}
		if n > 0 && len(all) > n {
			names := make([]string, 0, len(all))
			for k := range all {
				names = append(names, k)
			}
			slices.Sort(names)
			trimmed := map[string][]collect.Metadata{}
			for _, k := range names[:n] {
				trimmed[k] = all[k]
			}
			all = trimmed
		}
	}
	return all, nil, nil
}

func (a *API) buildinfo(*http.Request) (any, *query.Result, error) {
	return map[string]string{
		"version":   version.Version,
		"revision":  version.Revision,
		"branch":    "",
		"buildUser": "",
		"buildDate": "",
		"goVersion": runtime.Version(),
	}, nil, nil
}

// labelName is the classic label name syntax; Epiak stores nothing else.
var labelName = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)

// parseTime accepts Unix seconds (with a fraction) or RFC 3339, as Prometheus does. Empty gives def.
func parseTime(s string, def time.Time) (time.Time, error) {
	if s == "" {
		return def, nil
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil {
		sec, frac := math.Modf(f)
		return time.Unix(int64(sec), int64(math.Round(frac*1e9))).UTC(), nil
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}, errors.New("not a Unix timestamp or RFC 3339 time")
	}
	return t, nil
}

// parseDuration accepts seconds (with a fraction) or a Prometheus duration such as 5m.
func parseDuration(s string) (time.Duration, error) {
	if f, err := strconv.ParseFloat(s, 64); err == nil {
		if f <= 0 || math.IsInf(f, 0) || math.IsNaN(f) {
			return 0, errors.New("must be positive")
		}
		return time.Duration(f * float64(time.Second)), nil
	}
	d, err := model.ParseDuration(strings.TrimSpace(s))
	if err != nil {
		return 0, err
	}
	if d <= 0 {
		return 0, errors.New("must be positive")
	}
	return time.Duration(d), nil
}
