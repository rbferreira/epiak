// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package selfmon holds Epiak's own metrics. They are collected through the same path as any
// target (the built-in "epiak" target), so Epiak's health shows up in its own charts.
package selfmon

import (
	"net/http"
	"strconv"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"

	"github.com/rbferreira/epiak/internal/version"
)

// Metrics is Epiak's own registry and the instruments other packages use.
type Metrics struct {
	Registry *prometheus.Registry

	httpRequests *prometheus.CounterVec
	httpDuration *prometheus.HistogramVec
	schedulerLag prometheus.Histogram
	queryTime    prometheus.Histogram
}

// lagBuckets and queryBuckets are in seconds; the lag of a healthy scheduler is under a second.
var (
	lagBuckets   = []float64{.01, .05, .25, 1, 5, 15, 60}
	queryBuckets = []float64{.005, .01, .025, .05, .1, .25, .5, 1, 2.5, 5, 10, 30}
)

// New registers the build info, Go runtime and process collectors, and the HTTP instruments.
func New() *Metrics {
	reg := prometheus.NewRegistry()
	m := &Metrics{
		Registry: reg,
		httpRequests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "epiak_http_requests_total",
			Help: "HTTP requests answered, by method and status code.",
		}, []string{"method", "code"}),
		httpDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "epiak_http_request_duration_seconds",
			Help:    "Time to answer HTTP requests, by method.",
			Buckets: []float64{.005, .01, .025, .05, .1, .25, .5, 1, 2.5, 5, 10, 30},
		}, []string{"method"}),
		schedulerLag: prometheus.NewHistogram(prometheus.HistogramOpts{
			Name:    "epiak_check_scheduler_lag_seconds",
			Help:    "How long after its due time a scheduled check started.",
			Buckets: lagBuckets,
		}),
		queryTime: prometheus.NewHistogram(prometheus.HistogramOpts{
			Name:    "epiak_query_duration_seconds",
			Help:    "Time a query waited for a slot and ran.",
			Buckets: queryBuckets,
		}),
	}
	buildInfo := prometheus.NewGauge(prometheus.GaugeOpts{
		Name:        "epiak_build_info",
		Help:        "Always 1; the labels carry the version and revision of the running Epiak.",
		ConstLabels: prometheus.Labels{"version": version.Version, "revision": version.Revision},
	})
	buildInfo.Set(1)
	reg.MustRegister(
		buildInfo,
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
		m.httpRequests,
		m.httpDuration,
		m.schedulerLag,
		m.queryTime,
	)
	return m
}

// ObserveSchedulerLag records how late a scheduled check started.
func (m *Metrics) ObserveSchedulerLag(d time.Duration) { m.schedulerLag.Observe(d.Seconds()) }

// ObserveQuery records how long a query took, from asking for a slot to its result.
func (m *Metrics) ObserveQuery(d time.Duration) { m.queryTime.Observe(d.Seconds()) }

// statusWriter remembers the status code for the request counter.
type statusWriter struct {
	http.ResponseWriter
	code int
}

func (w *statusWriter) WriteHeader(code int) {
	w.code = code
	w.ResponseWriter.WriteHeader(code)
}

// Unwrap lets http.ResponseController reach the underlying writer.
func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// label is the method as a metric label: the server accepts any token as a method, and a client
// that sends a new one each time would add series for as long as the process runs.
func label(method string) string {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete,
		http.MethodOptions, http.MethodConnect, http.MethodTrace:
		return method
	}
	return "OTHER"
}

// Instrument counts and times every request that next answers. Labels avoid the path, whose
// values (target names, ids) would create unbounded series.
func (m *Metrics) Instrument(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, code: http.StatusOK}
		next.ServeHTTP(sw, r)
		verb := label(r.Method)
		m.httpRequests.WithLabelValues(verb, strconv.Itoa(sw.code)).Inc()
		m.httpDuration.WithLabelValues(verb).Observe(time.Since(start).Seconds())
	})
}
