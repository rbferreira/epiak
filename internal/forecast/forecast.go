// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package forecast

import (
	"context"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/query"
)

// Every is how often the forecasts are recomputed (spec 056, FR-001).
const Every = 15 * time.Minute

// MaxForecasts bounds what is kept and served (FR-002).
const MaxForecasts = 200

// Watch is one threshold whose series are forecast: a package's filesystem_used, as the
// configuration gives it now.
type Watch struct {
	Package, Name string
	Expr          string   // the threshold's expression, per series
	Limit         float64  // the threshold's value in percent
	Labels        []string // the labels that name an object of the series (mountpoint, volume)
}

// Forecast is one imminent prediction, as served by GET /forecasts.
type Forecast struct {
	Host        string    `json:"host"`
	Threshold   string    `json:"threshold"`
	Mountpoint  string    `json:"mountpoint"`
	Value       float64   `json:"value"`
	Limit       float64   `json:"limit"`
	SlopePerDay float64   `json:"slope_per_day"`
	R2          float64   `json:"r2"`
	CrossesAt   time.Time `json:"crosses_at"`
	ComputedAt  time.Time `json:"computed_at"`
}

// Querier runs a range query: query.Engine.
type Querier interface {
	Matrix(ctx context.Context, qs string, start, end time.Time, step time.Duration) ([]query.Series, error)
}

// Forecaster computes the forecasts and keeps the last result in memory. It has no way to open an
// incident or to notify: it only holds a list the panel reads.
type Forecaster struct {
	Query Querier
	Clock clock.Clock
	Log   *slog.Logger
	// Watches gives the thresholds to forecast now.
	Watches func(ctx context.Context) ([]Watch, error)
	// Eligible returns, once per run, the test of whether a host's series of a package are
	// forecast: the package applies to it, it is not disabled, and its name is current (not an old
	// name of a renamed host). Once per run, so a run reads the inventory once, not twice a series
	// (#386).
	Eligible func(ctx context.Context) func(pkg, host string) bool
	// HostOf maps a collection target's job to its host, for series without a host label.
	HostOf func(ctx context.Context) map[string]string

	mu   sync.RWMutex
	list []Forecast
}

// Run recomputes every Every until ctx ends.
func (f *Forecaster) Run(ctx context.Context) {
	tick := f.Clock.NewTicker(Every)
	defer tick.Stop()
	for {
		f.Once(ctx)
		select {
		case <-ctx.Done():
			return
		case <-tick.C():
		}
	}
}

// Once recomputes the forecasts now. A watch whose query fails, or a list of watches that cannot
// be read, contributes nothing this time: a stale prediction is worse than none.
func (f *Forecaster) Once(ctx context.Context) {
	now := f.Clock.Now()
	watches, err := f.Watches(ctx)
	if err != nil {
		f.Log.Warn("forecast: thresholds", "err", err)
		f.mu.Lock()
		f.list = nil
		f.mu.Unlock()
		return
	}
	var hostOf map[string]string
	if f.HostOf != nil {
		hostOf = f.HostOf(ctx)
	}
	var out []Forecast
	eligible := func(string, string) bool { return true }
	if f.Eligible != nil {
		eligible = f.Eligible(ctx)
	}
	for _, w := range watches {
		series, err := f.Query.Matrix(ctx, w.Expr, now.Add(-Window), now, Step)
		if err != nil {
			f.Log.Warn("forecast: querying", "threshold", w.Name, "err", err)
			continue
		}
		for _, s := range series {
			host := s.Labels["host"]
			if host == "" {
				host = hostOf[s.Labels["job"]]
			}
			if host == "" || !eligible(w.Package, host) {
				continue
			}
			points := make([]Point, 0, len(s.Times))
			for i, ms := range s.Times {
				points = append(points, Point{T: time.UnixMilli(ms), V: s.Values[i]})
			}
			v, ok := Predict(points, w.Limit, now)
			if !ok {
				continue
			}
			out = append(out, Forecast{
				Host:        host,
				Threshold:   w.Package + " " + w.Name,
				Mountpoint:  label(s.Labels, w.Labels),
				Value:       v.Value,
				Limit:       w.Limit,
				SlopePerDay: v.SlopePerDay,
				R2:          v.R2,
				CrossesAt:   v.Crosses,
				ComputedAt:  now,
			})
		}
	}
	slices.SortFunc(out, func(a, b Forecast) int {
		if c := a.CrossesAt.Compare(b.CrossesAt); c != 0 {
			return c
		}
		return strings.Compare(a.Host+a.Mountpoint, b.Host+b.Mountpoint)
	})
	if len(out) > MaxForecasts {
		out = out[:MaxForecasts]
	}
	f.mu.Lock()
	f.list = out
	f.mu.Unlock()
}

// List returns the current forecasts, nearest first, optionally only those of one host.
func (f *Forecaster) List(host string) []Forecast {
	f.mu.RLock()
	defer f.mu.RUnlock()
	out := []Forecast{}
	for _, fc := range f.list {
		if host == "" || fc.Host == host {
			out = append(out, fc)
		}
	}
	return out
}

// label joins the values of the named labels, the way an object is named elsewhere.
func label(labels map[string]string, names []string) string {
	parts := make([]string, 0, len(names))
	for _, n := range names {
		parts = append(parts, labels[n])
	}
	return strings.Join(parts, " · ")
}
