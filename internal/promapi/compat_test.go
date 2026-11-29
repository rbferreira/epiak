// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package promapi

import (
	"bufio"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"

	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/query"
	"github.com/rbferreira/epiak/internal/store"
)

// The fixture: testdata/input.om was loaded into Prometheus 3.15.0 (the release built from the
// module version Epiak pins) with promtool, and testdata/prometheus-3.15.0.json holds its answers
// to a fixed set of calls. Epiak must answer the same calls with the same data (ADR-0010).

type compatCase struct {
	Endpoint string         `json:"endpoint"`
	Params   map[string]any `json:"params"`
	Response map[string]any `json:"response"`
}

// loadOpenMetrics reads the fixture's simple lines: name{labels} value timestamp-in-seconds.
func loadOpenMetrics(t *testing.T, s *store.Store) {
	t.Helper()
	f, err := os.Open("testdata/input.om")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	app := s.Appender(context.Background())
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "#") || line == "" {
			continue
		}
		head, rest, _ := strings.Cut(line, "} ")
		name, lbls, _ := strings.Cut(head, "{")
		fields := strings.Fields(rest)
		v, _ := strconv.ParseFloat(fields[0], 64)
		ts, _ := strconv.ParseInt(fields[1], 10, 64)
		pairs := []string{"__name__", name}
		for _, kv := range strings.Split(lbls, ",") {
			k, val, _ := strings.Cut(kv, "=")
			pairs = append(pairs, k, strings.Trim(val, `"`))
		}
		if _, err := app.Append(0, labels.FromStrings(pairs...), ts*1000, v); err != nil {
			t.Fatal(err)
		}
	}
	if err := app.Commit(); err != nil {
		t.Fatal(err)
	}
}

// canonical sorts what Prometheus leaves in no guaranteed order, so answers compare as data.
func canonical(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := map[string]any{}
		for k, e := range x {
			out[k] = canonical(e)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = canonical(e)
		}
		keyed := true
		for _, e := range out {
			if _, ok := e.(map[string]any); !ok {
				if _, ok := e.(string); !ok {
					keyed = false
				}
			}
		}
		if keyed {
			slices.SortFunc(out, func(a, b any) int {
				ka, _ := json.Marshal(a)
				kb, _ := json.Marshal(b)
				return strings.Compare(string(ka), string(kb))
			})
		}
		return out
	}
	return v
}

func TestCompatibleWithPrometheus(t *testing.T) {
	raw, err := os.ReadFile("testdata/prometheus-3.15.0.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Cases []compatCase `json:"cases"`
	}
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	log := slog.New(slog.DiscardHandler)
	clk := clock.NewFake(time.Unix(1767225600+7200, 0))
	s, err := store.Open(store.Config{RawDir: dir + "/raw", ArchiveDir: dir + "/rollups", Log: log, Clock: clk})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	loadOpenMetrics(t, s)
	engine := query.New(s.Queryable(), func(context.Context) (query.Limits, error) {
		return query.Limits{Timeout: 10 * time.Second, MaxSamples: 10_000_000, Concurrency: 4}, nil
	}, log)
	api := &API{Engine: engine, Clock: clk, Log: log,
		Authenticate: func(*http.Request) (auth.Principal, error) {
			return auth.Principal{User: auth.User{Role: auth.RoleViewer}, Scope: auth.ScopeRead}, nil
		},
	}
	mux := http.NewServeMux()
	api.Register(mux.Handle)
	ts := httptest.NewServer(mux)
	defer ts.Close()

	for _, c := range fixture.Cases {
		params := url.Values{}
		for k, v := range c.Params {
			switch x := v.(type) {
			case string:
				params.Set(k, x)
			case []any:
				for _, e := range x {
					params.Add(k, e.(string))
				}
			}
		}
		res, err := http.Get(ts.URL + Prefix + "/api/v1/" + c.Endpoint + "?" + params.Encode())
		if err != nil {
			t.Fatal(err)
		}
		var got map[string]any
		_ = json.NewDecoder(res.Body).Decode(&got)
		_ = res.Body.Close()
		name := c.Endpoint + " " + params.Get("query")
		if got["status"] != c.Response["status"] {
			t.Errorf("%s: status %v, Prometheus %v (%v)", name, got["status"], c.Response["status"], got["error"])
			continue
		}
		if !reflect.DeepEqual(canonical(got["data"]), canonical(c.Response["data"])) {
			g, _ := json.Marshal(got["data"])
			w, _ := json.Marshal(c.Response["data"])
			t.Errorf("%s: data differs\n epiak:      %.400s\n prometheus: %.400s", name, g, w)
		}
	}
}

// TestPanelCannotReadMetrics: a wall panel reads the overview only, never the metrics API (FR-019).
func TestPanelCannotReadMetrics(t *testing.T) {
	dir := t.TempDir()
	log := slog.New(slog.DiscardHandler)
	clk := clock.NewFake(time.Unix(1767225600+7200, 0))
	s, err := store.Open(store.Config{RawDir: dir + "/raw", ArchiveDir: dir + "/rollups", Log: log, Clock: clk})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	engine := query.New(s.Queryable(), func(context.Context) (query.Limits, error) {
		return query.Limits{Timeout: 10 * time.Second, MaxSamples: 1000, Concurrency: 1}, nil
	}, log)
	api := &API{Engine: engine, Clock: clk, Log: log,
		Authenticate: func(*http.Request) (auth.Principal, error) {
			return auth.Principal{User: auth.User{Role: auth.RoleViewer}, Scope: auth.ScopeRead, Panel: 7}, nil
		},
	}
	mux := http.NewServeMux()
	api.Register(mux.Handle)
	ts := httptest.NewServer(mux)
	defer ts.Close()
	res, err := http.Get(ts.URL + Prefix + "/api/v1/query?query=up")
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusForbidden {
		t.Errorf("panel query: %d, want 403", res.StatusCode)
	}
}

// TestPanelReadsOnlyItsBoard: with a board, a panel may run the two query endpoints for the
// expressions the hook allows and nothing else (spec 024, FR-006).
func TestPanelReadsOnlyItsBoard(t *testing.T) {
	dir := t.TempDir()
	log := slog.New(slog.DiscardHandler)
	clk := clock.NewFake(time.Unix(1767225600+7200, 0))
	s, err := store.Open(store.Config{RawDir: dir + "/raw", ArchiveDir: dir + "/rollups", Log: log, Clock: clk})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	engine := query.New(s.Queryable(), func(context.Context) (query.Limits, error) {
		return query.Limits{Timeout: 10 * time.Second, MaxSamples: 1000, Concurrency: 1}, nil
	}, log)
	api := &API{Engine: engine, Clock: clk, Log: log,
		Authenticate: func(*http.Request) (auth.Principal, error) {
			return auth.Principal{User: auth.User{Role: auth.RoleViewer}, Scope: auth.ScopeRead, Panel: 7, PanelContent: "charts"}, nil
		},
		PanelMay: func(_ context.Context, p auth.Principal, expr string) bool { return p.Panel == 7 && expr == "up" },
	}
	mux := http.NewServeMux()
	api.Register(mux.Handle)
	ts := httptest.NewServer(mux)
	defer ts.Close()
	start := strconv.FormatInt(clk.Now().Add(-time.Hour).Unix(), 10)
	for _, c := range []struct {
		path string
		want int
	}{
		{"/api/v1/query?query=up", http.StatusOK},
		{"/api/v1/query_range?query=up&step=60&start=" + start, http.StatusOK},
		{"/api/v1/query?query=" + url.QueryEscape("up or vector(1)"), http.StatusForbidden},
		{"/api/v1/query?query=", http.StatusForbidden},
		{"/api/v1/series?match[]=up", http.StatusForbidden},
		{"/api/v1/labels", http.StatusForbidden},
		{"/api/v1/label/job/values", http.StatusForbidden},
		{"/api/v1/metadata", http.StatusForbidden},
	} {
		res, err := http.Get(ts.URL + Prefix + c.path)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		if res.StatusCode != c.want {
			t.Errorf("%s: %d, want %d", c.path, res.StatusCode, c.want)
		}
	}
	// The query in the body is the one checked: a second one in the URL cannot ride along.
	res, err := http.Post(ts.URL+Prefix+"/api/v1/query?query=up", "application/x-www-form-urlencoded", strings.NewReader("query="+url.QueryEscape("node_load1")))
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusForbidden {
		t.Errorf("a query in the body next to an allowed one in the URL: %d, want 403", res.StatusCode)
	}
}
