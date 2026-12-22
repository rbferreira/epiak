// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package selfmon

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/testutil"
)

func TestInstrumentCountsByMethodAndCode(t *testing.T) {
	m := New()
	h := m.Instrument(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/missing" {
			http.NotFound(w, r)
		}
	}))
	for _, path := range []string{"/ok", "/ok", "/missing"} {
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", path, nil))
	}
	if got := testutil.ToFloat64(m.httpRequests.WithLabelValues("GET", "200")); got != 2 {
		t.Errorf("GET 200 = %v, want 2", got)
	}
	if got := testutil.ToFloat64(m.httpRequests.WithLabelValues("GET", "404")); got != 1 {
		t.Errorf("GET 404 = %v, want 1", got)
	}
	if n := testutil.CollectAndCount(m.httpDuration); n != 1 {
		t.Errorf("duration series = %d, want 1 (method only, no path)", n)
	}
}

func TestRegistryGathers(t *testing.T) {
	families, err := New().Registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, f := range families {
		names[f.GetName()] = true
	}
	for _, want := range []string{"epiak_build_info", "go_goroutines", "process_resident_memory_bytes"} {
		if !names[want] {
			t.Errorf("missing %s", want)
		}
	}
}

func TestObservedInstrumentsAreRegistered(t *testing.T) {
	m := New()
	m.ObserveSchedulerLag(3 * time.Second)
	m.ObserveQuery(40 * time.Millisecond)
	m.ObserveQuery(time.Second)
	if n := testutil.CollectAndCount(m.schedulerLag); n != 1 {
		t.Errorf("lag series = %d", n)
	}
	families, err := m.Registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]uint64{}
	for _, f := range families {
		if h := f.GetMetric(); len(h) == 1 && h[0].GetHistogram() != nil {
			counts[f.GetName()] = h[0].GetHistogram().GetSampleCount()
		}
	}
	if counts["epiak_check_scheduler_lag_seconds"] != 1 || counts["epiak_query_duration_seconds"] != 2 {
		t.Errorf("counts = %v", counts)
	}
}

// A client that makes up a method each time adds no series: they all count as OTHER.
func TestUnknownMethodsShareOneSeries(t *testing.T) {
	m := New()
	h := m.Instrument(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	for i := range 100 {
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("X"+strconv.Itoa(i), "/ok", nil))
	}
	if got := testutil.ToFloat64(m.httpRequests.WithLabelValues("OTHER", "200")); got != 100 {
		t.Errorf("OTHER 200 = %v, want 100", got)
	}
	if n := testutil.CollectAndCount(m.httpRequests); n != 1 {
		t.Errorf("request series = %d, want 1", n)
	}
}
