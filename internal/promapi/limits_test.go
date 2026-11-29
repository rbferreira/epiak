// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package promapi

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"

	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/query"
	"github.com/rbferreira/epiak/internal/store"
)

// listServer serves the API over a store holding n series of one metric, each with its own id
// label value, with defaultLimit set to def (0 keeps the built-in default).
func listServer(t *testing.T, n, def int) *httptest.Server {
	t.Helper()
	dir := t.TempDir()
	log := slog.New(slog.DiscardHandler)
	clk := clock.NewFake(time.Unix(1767225600+7200, 0))
	s, err := store.Open(store.Config{RawDir: dir + "/raw", ArchiveDir: dir + "/rollups", Log: log, Clock: clk})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	app := s.Appender(context.Background())
	ts := clk.Now().UnixMilli() - 60_000
	for i := range n {
		lbls := labels.FromStrings("__name__", "m", "id", fmt.Sprint(i))
		if _, err := app.Append(0, lbls, ts, 1); err != nil {
			t.Fatal(err)
		}
	}
	if err := app.Commit(); err != nil {
		t.Fatal(err)
	}
	engine := query.New(s.Queryable(), func(context.Context) (query.Limits, error) {
		return query.Limits{Timeout: 10 * time.Second, MaxSamples: 10_000_000, Concurrency: 4}, nil
	}, log)
	api := &API{Engine: engine, Clock: clk, Log: log, DefaultLimit: def,
		Authenticate: func(*http.Request) (auth.Principal, error) {
			return auth.Principal{User: auth.User{Role: auth.RoleViewer}, Scope: auth.ScopeRead}, nil
		},
	}
	mux := http.NewServeMux()
	api.Register(mux.Handle)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

// listAnswer calls path with params and returns the data's length and the warnings.
func listAnswer(t *testing.T, srv *httptest.Server, path string, params url.Values) (int, []string) {
	t.Helper()
	res, err := http.Get(srv.URL + Prefix + path + "?" + params.Encode())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	var env struct {
		Status   string   `json:"status"`
		Data     []any    `json:"data"`
		Warnings []string `json:"warnings"`
	}
	if err := json.NewDecoder(res.Body).Decode(&env); err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != http.StatusOK || env.Status != "success" {
		t.Fatalf("%s: %d %s", path, res.StatusCode, env.Status)
	}
	return len(env.Data), env.Warnings
}

// TestListsDefaultLimitWarns: with no limit, a list answers the server's default and says so when
// it cut the answer (spec 033, #98). An answer of exactly the limit is not cut.
func TestListsDefaultLimitWarns(t *testing.T) {
	srv := listServer(t, 5, 3)
	match := url.Values{"match[]": {"m"}}
	const warn = "results truncated due to limit 3"
	for _, path := range []string{"/api/v1/series", "/api/v1/label/id/values"} {
		n, warns := listAnswer(t, srv, path, match)
		if n != 3 || len(warns) != 1 || warns[0] != warn {
			t.Errorf("%s with no limit: %d items, warnings %q", path, n, warns)
		}
	}
	// labels: __name__ and id, two names, under the limit
	if n, warns := listAnswer(t, srv, "/api/v1/labels", match); n != 2 || len(warns) != 0 {
		t.Errorf("labels: %d names, warnings %q", n, warns)
	}
}

// TestListsZeroIsTheDefault: limit=0 means the same as no limit.
func TestListsZeroIsTheDefault(t *testing.T) {
	srv := listServer(t, 5, 3)
	p := url.Values{"match[]": {"m"}, "limit": {"0"}}
	if n, warns := listAnswer(t, srv, "/api/v1/series", p); n != 3 || len(warns) != 1 {
		t.Errorf("limit=0: %d items, warnings %q", n, warns)
	}
}

// TestListsExplicitLimit: a positive limit from the client is honoured; a cut answer still warns,
// and an answer of exactly the limit does not.
func TestListsExplicitLimit(t *testing.T) {
	srv := listServer(t, 5, 3)
	for _, c := range []struct {
		limit string
		n     int
		warns int
	}{{"2", 2, 1}, {"4", 4, 1}, {"5", 5, 0}, {"50", 5, 0}} {
		p := url.Values{"match[]": {"m"}, "limit": {c.limit}}
		if n, warns := listAnswer(t, srv, "/api/v1/series", p); n != c.n || len(warns) != c.warns {
			t.Errorf("limit=%s: %d items, warnings %q; want %d items, %d warnings", c.limit, n, warns, c.n, c.warns)
		}
	}
}

// TestListDefaultIsTenThousand: the built-in default when the server sets none.
func TestListDefaultIsTenThousand(t *testing.T) {
	a := &API{Clock: clock.NewFake(time.Unix(1767225600, 0))}
	r, _ := http.NewRequest(http.MethodGet, "/api/v1/series", nil)
	_, _, limit, err := a.window(r)
	if err != nil || limit != 10000 {
		t.Fatalf("default limit: %d, %v", limit, err)
	}
	r, _ = http.NewRequest(http.MethodGet, "/api/v1/series?limit=7", nil)
	_ = r.ParseForm()
	if _, _, limit, _ := a.window(r); limit != 7 {
		t.Fatalf("explicit limit: %d", limit)
	}
}
