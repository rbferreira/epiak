// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/checks"
	"github.com/rbferreira/epiak/internal/healthscore"
	"github.com/rbferreira/epiak/internal/incident"
	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/query"
	"github.com/rbferreira/epiak/internal/sla"
	"github.com/rbferreira/epiak/internal/thresholds"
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

// Spec 100 (#328): an open incident on a host lowers its score, by its severity, and is listed among
// its losses with its name; a host that is down stays at 0 with one line, and an incident on an object
// in maintenance costs nothing. The network follows.
func TestHealthScoreCountsOpenIncidents(t *testing.T) {
	e, a, ids := bulkFixture(t)
	eng := e.api.Engine.(reporter)
	for _, h := range []string{"router", "web1", "db1"} {
		eng.Report("host:"+h, false, "", e.clock.Now())
	}
	siteKey := openSiteIncident(e, ids)
	r := a.do("GET", "/incidents?state=open", nil)
	if len(r.list) != 1 {
		t.Fatalf("open incidents: %v", r.list)
	}
	site := r.list[0].(map[string]any)
	points := healthscore.IncidentPoints(site["severity"].(string))
	if points == 0 {
		t.Fatalf("the site's incident is %v: it should cost points", site["severity"])
	}

	net, hosts := scoreView(t, e, a)
	web := hosts["web1"]
	losses := web["losses"].([]any)
	if web["score"] != float64(100-points) || len(losses) != 1 || fmt.Sprint(web["open"]) != fmt.Sprint([]any{site["id"]}) {
		t.Fatalf("web1 with its site down: %v", web)
	}
	l := losses[0].(map[string]any)
	if l["kind"] != "incident" || l["points"] != float64(points) || l["incident"] != site["id"] || l["severity"] != site["severity"] ||
		l["title"] != site["title"] || l["title"] == "" || l["title"] == site["root_name"] { // the title sentence (spec 099), not the bare name
		t.Errorf("the incident's loss: %v (incident %v)", l, site)
	}
	if hosts["db1"]["score"] != float64(100) || fmt.Sprint(hosts["db1"]["open"]) != "[]" {
		t.Errorf("db1 has nothing open: %v", hosts["db1"])
	}
	worst := net["worst"].([]any)
	if len(worst) != 1 || worst[0].(map[string]any)["host"] != "web1" || worst[0].(map[string]any)["top"].(map[string]any)["kind"] != "incident" {
		t.Errorf("network: %v", net)
	}
	// Three hosts of the same weight: the mean of 100, 100 - points and 100, rounded down.
	if want := (300 - points) / 3; net["score"] != float64(want) {
		t.Errorf("network score %v, want %d", net["score"], want)
	}

	// Down (not confirmed yet), it scores 0 with the one line "down now": nothing is counted twice.
	eng.Report("host:web1", true, "no answer", e.clock.Now())
	_, hosts = scoreView(t, e, a)
	if hosts["web1"]["score"] != float64(0) || len(hosts["web1"]["losses"].([]any)) != 1 || fmt.Sprint(hosts["web1"]["open"]) != "[]" {
		t.Errorf("web1 down: %v", hosts["web1"])
	}
	eng.Report("host:web1", false, "", e.clock.Now())

	// The site put in maintenance: planned work costs nothing.
	e.expect(a.do("POST", "/maintenance", map[string]any{"object": siteKey, "kind": "switch", "active": true}), 201, "")
	_, hosts = scoreView(t, e, a)
	if hosts["web1"]["score"] != float64(100) || fmt.Sprint(hosts["web1"]["open"]) != "[]" {
		t.Errorf("web1 with its site in maintenance: %v", hosts["web1"])
	}
}

// Spec 100: something that happened (an occurrence of spec 099, such as a new port reachable) costs
// nothing, even before the evaluator has seen its series again after a restart: the package says it.
// A condition of the same host does cost.
func TestHealthScoreLeavesOutWhatIsOnlyNoted(t *testing.T) {
	e, admin, eng := liveEnv(t)
	e.expect(admin.do("POST", "/hosts", map[string]any{"name": "web1", "address": "192.0.2.10"}), 201, "")
	sqlExec(e, `INSERT INTO thresholds (id, package, name, expr, op, unit, value, for_s, severity, default_value, default_for_s, default_severity)
		VALUES (41, 'linux', 'port_exposed', 'x', '>', '', 0, 0, 'medium', 0, 0, 'medium'),
		       (42, 'linux', 'memory_available', 'x', '<', '', 5, 0, 'medium', 5, 0, 'medium')`)
	port, memory := "threshold:41/aa", "threshold:42/bb"
	for _, k := range []string{port, memory} {
		eng.Ensure(inventory.Node{Key: k, Name: k, Parents: []string{"host:web1"}, Host: "web1", Severity: inventory.Medium, Quiet: true})
	}
	now := e.clock.Now()
	eng.Report("host:web1", false, "", now)
	for range 2 {
		eng.Report(port, true, "1", e.clock.Now())
		eng.Report(memory, true, "1", e.clock.Now())
		e.clock.Advance(10 * time.Minute)
	}
	eng.Report("host:web1", false, "", e.clock.Now())
	if n := len(admin.do("GET", "/incidents?state=open", nil).list); n != 2 {
		t.Fatalf("open incidents: %d, want 2", n)
	}
	_, hosts := scoreView(t, e, admin)
	web := hosts["web1"]
	losses := web["losses"].([]any)
	if web["score"] != float64(90) || len(losses) != 1 || len(web["open"].([]any)) != 1 {
		t.Fatalf("web1 with a new port and low memory: %v", web)
	}
}

// thresholdIncidents makes web1, db1 and cache1, the thresholds 41 (a new port, an occurrence) and
// 42 (low memory), and opens one incident per key given, on the host it maps to, all hosts up.
func thresholdIncidents(t *testing.T, e *env, admin *client, eng *incident.Engine, keys map[string]string) {
	t.Helper()
	for i, h := range []string{"web1", "db1", "cache1"} {
		e.expect(admin.do("POST", "/hosts", map[string]any{"name": h, "address": fmt.Sprintf("192.0.2.%d", 10+i)}), 201, "")
		eng.Report("host:"+h, false, "", e.clock.Now())
	}
	sqlExec(e, `INSERT INTO thresholds (id, package, name, expr, op, unit, value, for_s, severity, default_value, default_for_s, default_severity)
		VALUES (41, 'linux', 'port_exposed', 'x', '>', '', 0, 0, 'medium', 0, 0, 'medium'),
		       (42, 'linux', 'memory_available', 'x', '<', '', 5, 0, 'medium', 5, 0, 'medium')`)
	for k, host := range keys {
		eng.Ensure(inventory.Node{Key: k, Name: k, Parents: []string{"host:" + host}, Host: host, Severity: inventory.Medium, Quiet: true})
	}
	for range 2 {
		for k := range keys {
			eng.Report(k, true, "1", e.clock.Now())
		}
		e.clock.Advance(10 * time.Minute)
	}
	if n := len(admin.do("GET", "/incidents?state=open", nil).list); n != len(keys) {
		t.Fatalf("open incidents: %d, want %d", n, len(keys))
	}
}

// Spec 100, review: an incident whose threshold cannot be read (a failing read, a row gone with a
// package change) is not charged, and partial says some incidents were not counted.
func TestHealthScoreDoesNotChargeWhatItCannotRead(t *testing.T) {
	e, admin, eng := liveEnv(t)
	thresholdIncidents(t, e, admin, eng, map[string]string{"threshold:42/aa": "web1"})
	view := func() (map[string]any, []any) {
		r := admin.do("GET", "/health-score", nil)
		e.expect(r, 200, "")
		for _, h := range r.body["hosts"].([]any) {
			if m := h.(map[string]any); m["host"] == "web1" {
				return m, r.body["partial"].([]any)
			}
		}
		t.Fatal("no web1")
		return nil, nil
	}
	if web, partial := view(); web["score"] != float64(90) || len(partial) != 0 {
		t.Fatalf("readable: %v %v", web, partial)
	}

	e.api.scores.threshold = func(context.Context, int64) (thresholds.Threshold, error) {
		return thresholds.Threshold{}, errors.New("database is locked")
	}
	if web, partial := view(); web["score"] != float64(100) || fmt.Sprint(web["open"]) != "[]" || fmt.Sprint(partial) != "[incidents]" {
		t.Errorf("a failing read: %v %v", web, partial)
	}

	e.api.scores.threshold = nil
	sqlExec(e, `DELETE FROM thresholds WHERE id = 42`)
	if web, partial := view(); web["score"] != float64(100) || fmt.Sprint(web["open"]) != "[]" || fmt.Sprint(partial) != "[incidents]" {
		t.Errorf("a row gone: %v %v", web, partial)
	}
}

// Spec 100, review: only a host that answers is charged for its incidents, so a host down or in
// maintenance costs no threshold read and has an empty open; a threshold is read once per request,
// however many of its series are open.
func TestHealthScoreReadsThresholdsOnlyForHostsThatAnswer(t *testing.T) {
	e, admin, eng := liveEnv(t)
	thresholdIncidents(t, e, admin, eng, map[string]string{
		"threshold:41/db": "db1", "threshold:42/db": "db1", "threshold:42/cache": "cache1"})
	var reads atomic.Int64
	e.api.scores.threshold = func(ctx context.Context, id int64) (thresholds.Threshold, error) {
		reads.Add(1)
		return e.api.Thresholds.Get(ctx, id)
	}
	eng.Report("host:db1", true, "no answer", e.clock.Now())
	e.expect(admin.do("POST", "/maintenance", map[string]any{"object": "host:cache1", "kind": "switch", "active": true}), 201, "")
	if len(eng.OpenOfHost("db1")) != 2 {
		t.Fatalf("db1's incidents: %v", eng.OpenOfHost("db1"))
	}
	_, hosts := scoreView(t, e, admin)
	if n := reads.Load(); n != 0 {
		t.Errorf("%d threshold reads for hosts that are not charged", n)
	}
	if hosts["db1"]["score"] != float64(0) || fmt.Sprint(hosts["db1"]["open"]) != "[]" {
		t.Errorf("db1 down: %v", hosts["db1"])
	}
	if hosts["cache1"]["score"] != nil || fmt.Sprint(hosts["cache1"]["open"]) != "[]" {
		t.Errorf("cache1 in maintenance: %v", hosts["cache1"])
	}

	// Back up: two series of threshold 42 on web1 read it once.
	eng.Report("host:db1", false, "", e.clock.Now())
	_, hosts = scoreView(t, e, admin)
	if n := reads.Load(); n != 2 {
		t.Errorf("threshold reads: %d, want 2 (41 and 42, once each)", n)
	}
	if hosts["db1"]["score"] != float64(90) || len(hosts["db1"]["open"].([]any)) != 1 {
		t.Errorf("db1 back, a new port and low memory: %v", hosts["db1"])
	}
}

// The list of hosts the score walks follows a change of the configuration at once, as the overview
// does: a host just added is on it, a host just removed is not.
func TestHealthScoreListFollowsAChange(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	e.expect(a.do("POST", "/hosts", map[string]any{"name": "web1", "address": "192.0.2.10"}), 201, "")
	if _, hosts := scoreView(t, e, a); hosts["web1"] == nil {
		t.Fatalf("web1 is not scored: %v", hosts)
	}
	e.expect(a.do("POST", "/hosts", map[string]any{"name": "db1", "address": "192.0.2.11"}), 201, "")
	if _, hosts := scoreView(t, e, a); hosts["db1"] == nil {
		t.Errorf("a host just added is not scored: %v", hosts)
	}
	web := a.do("GET", "/hosts/web1", nil)
	e.expect(a.do("DELETE", "/hosts/web1", nil, "If-Match", versionOf(web)), 204, "")
	if _, hosts := scoreView(t, e, a); hosts["web1"] != nil {
		t.Errorf("a host just removed is still scored: %v", hosts)
	}
}
