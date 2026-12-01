// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/checks"
	"github.com/rbferreira/epiak/internal/incident"
	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/query"
	"github.com/rbferreira/epiak/internal/sla"
)

// Spec 076: GET /health-score. The formula is tested in internal/healthscore (with real series in
// data_test.go); this is the route: who is scored, that the state is read at every request, and what
// a reader may call it.
func scoreView(t *testing.T, e *env, a *client) (map[string]any, map[string]map[string]any) {
	t.Helper()
	r := a.do("GET", "/health-score", nil)
	e.expect(r, 200, "")
	hosts := map[string]map[string]any{}
	for _, h := range r.body["hosts"].([]any) {
		m := h.(map[string]any)
		hosts[m["host"].(string)] = m
	}
	return r.body["network"].(map[string]any), hosts
}

func TestHealthScore(t *testing.T) {
	e, a, _ := bulkFixture(t)

	// Nothing has reported yet: no host has a state, so none has a score.
	net, hosts := scoreView(t, e, a)
	if len(hosts) != 3 || net["score"] != nil || hosts["web1"]["score"] != nil || hosts["web1"]["excluded"] != "unknown" {
		t.Fatalf("before any report: %v %v", net, hosts)
	}

	eng := e.api.Engine.(reporter)
	for _, h := range []string{"router", "web1", "db1"} {
		eng.Report("host:"+h, false, "", e.clock.Now())
	}
	net, hosts = scoreView(t, e, a)
	if net["score"] != float64(100) || hosts["web1"]["score"] != float64(100) || net["scored"] != float64(3) {
		t.Fatalf("all up: %v %v", net, hosts)
	}
	if p := a.do("GET", "/health-score", nil).body["partial"].([]any); len(p) != 0 {
		// nothing in the store: the temperature and the latency read as "no data", not as a failure
		t.Errorf("partial = %v", p)
	}

	// A host that goes down scores 0 at once, within the minute the series figures are kept (the
	// state is read at every request), and costs the network.
	eng.Report("host:web1", true, "no answer", e.clock.Now())
	net, hosts = scoreView(t, e, a)
	losses := hosts["web1"]["losses"].([]any)
	if hosts["web1"]["score"] != float64(0) || len(losses) != 1 || losses[0].(map[string]any)["kind"] != "down" {
		t.Fatalf("web1 down: %v", hosts["web1"])
	}
	// Three hosts of the same weight, one at 0: 66.7, floored.
	worst := net["worst"].([]any)
	if net["score"] != float64(66) || len(worst) == 0 || worst[0].(map[string]any)["host"] != "web1" {
		t.Errorf("network: %v", net)
	}
	eng.Report("host:web1", false, "", e.clock.Now())

	// A disabled host is left out, not scored.
	db := a.do("GET", "/hosts/db1", nil)
	e.expect(a.do("PATCH", "/hosts/db1", map[string]any{"disabled": true}, "If-Match", versionOf(db)), 200, "")
	net, hosts = scoreView(t, e, a)
	if hosts["db1"]["score"] != nil || hosts["db1"]["excluded"] != "disabled" || net["excluded"] != float64(1) {
		t.Errorf("disabled: %v %v", net, hosts["db1"])
	}

	// A viewer reads it; nobody signed out does.
	e.expect(a.do("POST", "/users", map[string]any{"username": "viewer", "password": newPassword, "role": "viewer"}), 201, "")
	c := e.client()
	e.expect(c.login("viewer", newPassword), 200, "")
	e.expect(c.do("GET", "/health-score", nil), 200, "")
	e.expect(e.client().do("GET", "/health-score", nil), 401, "")
}

// A host in maintenance, and an on-demand host that is off, have no score (#259): neither is a
// problem, and neither is charged.
func TestHealthScoreLeavesOutMaintenanceAndOffOnDemand(t *testing.T) {
	e, a, _ := bulkFixture(t)
	eng := e.api.Engine.(reporter)
	for _, h := range []string{"router", "web1", "db1"} {
		eng.Report("host:"+h, false, "", e.clock.Now())
	}

	e.expect(a.do("POST", "/maintenance", map[string]any{"object": "host:web1", "kind": "switch", "active": true}), 201, "")
	db := a.do("GET", "/hosts/db1", nil)
	e.expect(a.do("PATCH", "/hosts/db1", map[string]any{"stopped_normal": true}, "If-Match", versionOf(db)), 200, "")
	eng.Report("host:db1", true, "no answer", e.clock.Now()) // off

	net, hosts := scoreView(t, e, a)
	if hosts["web1"]["score"] != nil || hosts["web1"]["excluded"] != "maintenance" {
		t.Errorf("maintenance: %v", hosts["web1"])
	}
	if hosts["db1"]["score"] != nil || hosts["db1"]["excluded"] != "maintenance" {
		t.Errorf("on-demand off: %v", hosts["db1"])
	}
	if net["scored"] != float64(1) || net["excluded"] != float64(2) || net["score"] != float64(100) {
		t.Errorf("network: %v", net)
	}

	// On again, it is scored; and if it does not answer then, it is a real problem.
	eng.Report("host:db1", false, "", e.clock.Now())
	_, hosts = scoreView(t, e, a)
	if hosts["db1"]["score"] != float64(100) {
		t.Errorf("on-demand on: %v", hosts["db1"])
	}
}

// A panel shows only what its content says, and the score is not part of any.
func TestHealthScoreIsNotForAPanel(t *testing.T) {
	e, _, tv, _ := boardEnv(t)
	e.expect(tv.do("GET", "/health-score", nil), 403, "panel_read_only")
}

// countingQuerier counts the queries that reach the series.
type countingQuerier struct {
	inner sla.Querier
	n     *atomic.Int64
}

func (c countingQuerier) Vector(ctx context.Context, expr string, ts time.Time) ([]query.Sample, error) {
	c.n.Add(1)
	return c.inner.Vector(ctx, expr, ts)
}

// The figures read from the series are kept for a minute: a request within it reads nothing, one
// after it reads again.
func TestHealthScoreKeepsTheSeriesFiguresForAMinute(t *testing.T) {
	e, a, _ := bulkFixture(t)
	var n atomic.Int64
	e.api.Query = countingQuerier{inner: e.api.Query, n: &n}
	scoreView(t, e, a)
	first := n.Load()
	if first == 0 {
		t.Fatal("the first request read nothing")
	}
	e.clock.Advance(30 * time.Second)
	scoreView(t, e, a)
	if n.Load() != first {
		t.Errorf("a request within the minute read the series again: %d queries, was %d", n.Load(), first)
	}
	e.clock.Advance(31 * time.Second)
	scoreView(t, e, a)
	if n.Load() == first {
		t.Error("a request after the minute did not read the series again")
	}
}

type noSource struct{}

func (noSource) Enabled(context.Context) ([]inventory.Resolved, error) { return nil, nil }

// #259: what an on-demand host does while it is off is written as maintenance, by the same code
// that writes every result (Record, the path of local checks, shares its label with the check
// loop), against the real engine; so availability, and the score with it, leaves it out. On again,
// it counts.
func TestOnDemandOffIsWrittenAsMaintenance(t *testing.T) {
	e, a, ids := bulkFixture(t)
	ctx := context.Background()
	eng := e.api.Engine.(checks.Reporter)
	sched := checks.New(noSource{}, e.series, eng, e.clock, slog.New(slog.NewTextHandler(io.Discard, nil)),
		func(context.Context) time.Duration { return time.Minute })
	check, err := e.api.Inventory.GetCheck(ctx, ids["site"])
	if err != nil {
		t.Fatal(err)
	}
	web := a.do("GET", "/hosts/web1", nil)
	e.expect(a.do("PATCH", "/hosts/web1", map[string]any{"stopped_normal": true}, "If-Match", versionOf(web)), 200, "")

	record := func(up bool) {
		e.clock.Advance(time.Second)
		sched.Record(ctx, check, up, "no answer", time.Millisecond, nil, e.clock.Now())
	}
	count := func(maintenance string) float64 {
		s, err := e.api.Query.Vector(ctx, `sum(count_over_time(epiak_check_seconds{host="web1",check="site",maintenance="`+maintenance+`"}[10m]))`, e.clock.Now())
		if err != nil {
			t.Fatal(err)
		}
		if len(s) == 0 {
			return 0
		}
		return s[0].Value
	}

	eng.Report("host:web1", false, "", e.clock.Now())
	record(true) // on and answering: counts
	eng.Report("host:web1", true, "no answer", e.clock.Now())
	record(false) // off: not counted
	record(false)
	if count("true") != 2 || count("false") != 1 {
		t.Errorf("off runs written as maintenance: %v, as counted: %v (want 2 and 1)", count("true"), count("false"))
	}
	eng.Report("host:web1", false, "", e.clock.Now())
	record(true) // on again
	if count("false") != 2 {
		t.Errorf("a run after it came on again is not counted: %v", count("false"))
	}
}

// Spec 096 (#313): the score counts availability, latency and temperature, not every incident open
// on the host (spec 076). The answer lists, beside the score, the open incidents it does not count,
// so a host at 100 with something open never reads as "nothing wrong".
func TestHealthScoreSaysWhatIsOpenBeside(t *testing.T) {
	e, a, ids := bulkFixture(t)
	eng := e.api.Engine.(reporter)
	for _, h := range []string{"router", "web1", "db1"} {
		eng.Report("host:"+h, false, "", e.clock.Now())
	}
	openSiteIncident(e, ids)
	r := a.do("GET", "/incidents?state=open", nil)
	if len(r.list) != 1 {
		t.Fatalf("open incidents: %v", r.list)
	}
	site := r.list[0].(map[string]any)["id"]

	_, hosts := scoreView(t, e, a)
	if hosts["web1"]["score"] != float64(100) || fmt.Sprint(hosts["web1"]["open"]) != fmt.Sprint([]any{site}) {
		t.Errorf("web1 with its site down: %v", hosts["web1"])
	}
	if fmt.Sprint(hosts["db1"]["open"]) != "[]" {
		t.Errorf("db1 has nothing open: %v", hosts["db1"])
	}

	// Down (not confirmed yet, so nothing merged into an incident of its own), it scores 0 and the
	// site's incident is still open beside it.
	eng.Report("host:web1", true, "no answer", e.clock.Now())
	_, hosts = scoreView(t, e, a)
	if hosts["web1"]["score"] != float64(0) || fmt.Sprint(hosts["web1"]["open"]) != fmt.Sprint([]any{site}) {
		t.Errorf("web1 down: %v", hosts["web1"])
	}
}

func TestOpenBeside(t *testing.T) {
	id := func(n int64) *int64 { return &n }
	for _, tc := range []struct {
		name   string
		states map[string]incident.ObjectState
		want   string
	}{
		{"nothing open", map[string]incident.ObjectState{"host:web1": {State: "up", Host: "web1"}}, "map[]"},
		{"a threshold, a container and a check", map[string]incident.ObjectState{
			"host:docker1":                {State: "up", Host: "docker1"},
			"threshold:23/f2":             {State: "down", Incident: id(16), Host: "docker1"},
			"container:docker1/ddns":      {State: "down", Incident: id(18), Host: "docker1"},
			"check:3":                     {State: "down", Incident: id(17), Host: "docker1"},
			"threshold:21/a5":             {State: "up", Incident: id(17), Host: "docker1"},
			"check:4":                     {State: "down", Incident: id(15), Host: "git1"},
			"threshold:21/elsewhere-none": {State: "up", Host: "git1"},
		}, "map[docker1:[16 17 18] git1:[15]]"},
		{"down: its own incident is counted, and its checks impacted by it", map[string]incident.ObjectState{
			"host:web1": {State: "down", Incident: id(3), Host: "web1"},
			"check:1":   {State: "impacted", Incident: id(3), Host: "web1"},
			"check:2":   {State: "down", Incident: id(2), Host: "web1"},
		}, "map[web1:[2]]"},
		{"impacted: the incident above it is counted", map[string]incident.ObjectState{
			"host:web1": {State: "impacted", Incident: id(1), Host: "web1"},
			"check:1":   {State: "impacted", Incident: id(1), Host: "web1"},
		}, "map[]"},
		{"down, not confirmed yet: the parent's incident its checks are impacted by explains it", map[string]incident.ObjectState{
			"host:web1": {State: "down", Host: "web1"},
			"check:1":   {State: "impacted", Incident: id(1), Host: "web1"},
			"check:2":   {State: "down", Incident: id(2), Host: "web1"},
		}, "map[web1:[2]]"},
		{"its own incident while it answers is not counted", map[string]incident.ObjectState{
			"host:sensor1": {State: "up", Incident: id(14), Host: "sensor1"},
		}, "map[sensor1:[14]]"},
		{"an object of no host", map[string]incident.ObjectState{"check:9": {State: "down", Incident: id(9)}}, "map[]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := fmt.Sprint(openBeside(tc.states)); got != tc.want {
				t.Errorf("got %s, want %s", got, tc.want)
			}
		})
	}
}
