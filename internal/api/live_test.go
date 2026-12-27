// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bufio"
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/cause"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/events"
	"github.com/rbferreira/epiak/internal/incident"
	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/query"
	tsstore "github.com/rbferreira/epiak/internal/store"
)

// liveEnv is an env with an event hub fed by the engine, as cmd/epiak wires it, and a logged-in
// administrator.
func liveEnv(t *testing.T) (*env, *client, *incident.Engine) {
	t.Helper()
	e := newEnv(t, "")
	e.api.Events = events.NewHub(4)
	eng := e.api.Engine.(*incident.Engine)
	eng.Observe(e.api.Events.Publish)
	admin := e.client()
	e.expect(admin.login(auth.DefaultAdminName, e.oneTime), 200, "")
	e.expect(admin.do("POST", "/auth/password", map[string]string{"current_password": e.oneTime, "new_password": newPassword}), 200, "")
	return e, admin, eng
}

// stream opens GET /events and returns its lines as they arrive.
func stream(t *testing.T, e *env, c *client) <-chan string {
	t.Helper()
	lines, cancel := openStream(t, e, c)
	t.Cleanup(cancel)
	return lines
}

// openStream is stream, with the cancel that ends it.
func openStream(t *testing.T, e *env, c *client) (<-chan string, context.CancelFunc) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, e.ts.URL+Prefix+"/events", nil)
	res, err := c.http.Do(req)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = res.Body.Close() })
	if res.StatusCode != http.StatusOK || !strings.HasPrefix(res.Header.Get("Content-Type"), "text/event-stream") {
		cancel()
		t.Fatalf("GET /events: %d %s", res.StatusCode, res.Header.Get("Content-Type"))
	}
	lines := make(chan string, 64)
	go func() {
		s := bufio.NewScanner(res.Body)
		for s.Scan() {
			lines <- s.Text()
		}
		close(lines)
	}()
	return lines, cancel
}

// streamStatus opens GET /events, reads its status and closes it at once.
func streamStatus(t *testing.T, e *env, c *client) int {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, e.ts.URL+Prefix+"/events", nil)
	res, err := c.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	return res.StatusCode
}

// next returns the data line of the next event of type typ.
func next(t *testing.T, lines <-chan string, typ string) string {
	t.Helper()
	timeout := time.After(5 * time.Second)
	want := "event: " + typ
	for {
		select {
		case l, ok := <-lines:
			if !ok {
				t.Fatalf("stream closed before %s", typ)
			}
			if l == want {
				return strings.TrimPrefix(<-lines, "data: ")
			}
		case <-timeout:
			t.Fatalf("no %s event", typ)
		}
	}
}

// TestEventsStream: a change of the configuration and of an object's state reach an open stream.
func TestEventsStream(t *testing.T) {
	e, admin, eng := liveEnv(t)
	lines := stream(t, e, admin)
	e.expect(admin.do("POST", "/hosts", map[string]any{"name": "web1", "address": "192.0.2.10"}), 201, "")
	if d := next(t, lines, "config"); !strings.Contains(d, `"monitoring"`) {
		t.Errorf("config event: %s", d)
	}
	eng.Report("host:web1", false, "", e.clock.Now())
	if d := next(t, lines, "state"); !strings.Contains(d, `"key":"host:web1"`) || !strings.Contains(d, `"state":"up"`) {
		t.Errorf("state event: %s", d)
	}
}

// TestEventsLimit: past the hub's limit, a stream is refused with 503 and the UI polls instead.
func TestEventsLimit(t *testing.T) {
	e, admin, _ := liveEnv(t)
	for range 4 {
		stream(t, e, admin)
	}
	e.expect(admin.do("GET", "/events", nil), 503, "too_many_streams")
}

// TestEventsPerOwnerLimit: one account holds at most maxStreamsPerUser streams; the next gets 429
// with a translated message, and a stream that ends gives its slot back (spec 033, #97).
func TestEventsPerOwnerLimit(t *testing.T) {
	e, admin, eng := liveEnv(t)
	e.api.Events = events.NewHub(2 * maxStreamsPerUser)
	eng.Observe(e.api.Events.Publish)
	cancels := make([]context.CancelFunc, 0, maxStreamsPerUser)
	for range maxStreamsPerUser {
		_, cancel := openStream(t, e, admin)
		cancels = append(cancels, cancel)
	}
	r := admin.do("GET", "/events", nil)
	e.expect(r, http.StatusTooManyRequests, "too_many_own_streams")
	if msg, _ := r.body["message"].(string); !strings.Contains(msg, "in 16 screens") {
		t.Errorf("message: %q", msg)
	}
	cancels[0]()
	deadline := time.Now().Add(5 * time.Second)
	for streamStatus(t, e, admin) != http.StatusOK {
		if time.Now().After(deadline) {
			t.Fatal("the slot of an ended stream was not given back")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestOverview: counts, a row per host with the problems under it, and the open incidents.
func TestOverview(t *testing.T) {
	e, admin, eng := liveEnv(t)
	e.expect(admin.do("POST", "/hosts", map[string]any{"name": "web1", "address": "192.0.2.10", "labels": map[string]string{"site": "a"}}), 201, "")
	e.expect(admin.do("POST", "/hosts", map[string]any{"name": "db1", "address": "192.0.2.11"}), 201, "")
	r := admin.do("POST", "/checks", map[string]any{"host": "web1", "name": "site", "type": "http",
		"params": map[string]any{"url": "https://web1.example.com/"}})
	e.expect(r, 201, "")
	svc := "check:" + strconv.FormatInt(int64(r.body["id"].(float64)), 10)
	now := e.clock.Now()
	for _, k := range []string{"host:web1", "host:db1", svc} {
		eng.Report(k, false, "", now)
	}
	eng.Report(svc, true, "refused", now)
	eng.Report("host:db1", true, "timeout", now)
	later := now.Add(10 * time.Minute)
	e.clock.Advance(10 * time.Minute)
	eng.Report(svc, true, "refused", later)
	eng.Report("host:db1", true, "timeout", later)

	r = admin.do("GET", "/overview", nil)
	e.expect(r, 200, "")
	objects := r.body["objects"].([]any)
	if len(objects) != 2 {
		t.Fatalf("objects: %v", objects)
	}
	db1, web1 := objects[0].(map[string]any), objects[1].(map[string]any)
	if db1["name"] != "db1" || db1["state"] != "down" || db1["incident"] == nil {
		t.Errorf("db1: %v", db1)
	}
	if web1["state"] != "up" || web1["problems"] != float64(1) || web1["labels"].(map[string]any)["site"] != "a" {
		t.Errorf("web1: %v", web1)
	}
	counts := r.body["counts"].(map[string]any)
	if counts["down"] != float64(1) || counts["up"] != float64(1) {
		t.Errorf("counts: %v", counts)
	}
	if inc := r.body["incidents"].([]any); len(inc) != 2 {
		t.Errorf("incidents: %v", inc)
	}
	// The overview says how many checks there are in all, the hosts' own and the standalone ones.
	if all := admin.do("GET", "/checks", nil).list; len(all) < 3 || r.body["checks"] != float64(len(all)) {
		t.Errorf("checks = %v, want %d", r.body["checks"], len(all))
	}
	// ...and how many of them are up, so the counter says "ok of all", not "ok of the loose ones":
	// web1's own check is up as web1 is (a host check's state is its host's), db1's is down with
	// db1, and web1/site is down.
	if r.body["checks"] != float64(3) || r.body["checks_up"] != float64(1) {
		t.Errorf("checks_up = %v of %v, want 1 of 3", r.body["checks_up"], r.body["checks"])
	}
}

// TestOverviewHostAlerts covers spec 078: an open incident on a host's threshold series (its swap
// past the limit) is listed on that host's row; the host itself stays up.
func TestOverviewHostAlerts(t *testing.T) {
	e, admin, eng := liveEnv(t)
	e.expect(admin.do("POST", "/hosts", map[string]any{"name": "web1", "address": "192.0.2.10"}), 201, "")
	e.expect(admin.do("POST", "/hosts", map[string]any{"name": "db1", "address": "192.0.2.11"}), 201, "")
	series := "threshold:4/f3588e2e8f915d85"
	eng.Ensure(inventory.Node{Key: series, Name: "swap · web1", Parents: []string{"host:web1"}, Host: "web1",
		Severity: inventory.Medium, Quiet: true})
	now := e.clock.Now()
	for _, k := range []string{"host:web1", "host:db1"} {
		eng.Report(k, false, "", now)
	}
	eng.Report(series, true, "100.0%", now)
	e.clock.Advance(10 * time.Minute)
	eng.Report(series, true, "100.0%", e.clock.Now())

	r := admin.do("GET", "/overview", nil)
	e.expect(r, 200, "")
	rows := map[string]map[string]any{}
	for _, o := range r.body["objects"].([]any) {
		o := o.(map[string]any)
		rows[o["name"].(string)] = o
	}
	incs := r.body["incidents"].([]any)
	if len(incs) != 1 {
		t.Fatalf("incidents: %v", incs)
	}
	id := incs[0].(map[string]any)["id"]
	if web1 := rows["web1"]; web1["state"] != "up" || fmt.Sprint(web1["alerts"]) != fmt.Sprint([]any{id}) {
		t.Errorf("web1: %v (incident %v)", web1, id)
	}
	if _, has := rows["db1"]["alerts"]; has {
		t.Errorf("db1 carries alerts: %v", rows["db1"])
	}
}

// TestOverviewHasHostCheck covers spec 038: a host row says whether the host has a host check, so a
// screen need not ask for the availability of one that has none; other rows carry no such field.
func TestOverviewHasHostCheck(t *testing.T) {
	e, admin, _ := liveEnv(t)
	e.expect(admin.do("POST", "/hosts", map[string]any{"name": "pinged", "address": "192.0.2.10"}), 201, "")
	e.expect(admin.do("POST", "/hosts", map[string]any{"name": "unpinged", "address": "192.0.2.11", "ping": false}), 201, "")
	e.expect(admin.do("POST", "/checks", map[string]any{"name": "standalone", "type": "http",
		"params": map[string]any{"url": "https://example.com/"}}), 201, "")
	has := func() map[string]any {
		t.Helper()
		r := admin.do("GET", "/overview", nil)
		e.expect(r, 200, "")
		out := map[string]any{}
		for _, o := range r.body["objects"].([]any) {
			o := o.(map[string]any)
			out[o["name"].(string)] = o["has_host_check"]
		}
		return out
	}
	got := has()
	if got["pinged"] != true || got["unpinged"] != false {
		t.Errorf("hosts: %v", got)
	}
	if v, present := got["standalone"]; v != nil || !present {
		t.Errorf("a check row carries has_host_check = %v", v)
	}
	// The API's own refusal stays for clients that ask anyway.
	e.expect(admin.do("GET", "/availability?host=unpinged&from=2026-01-01T00:00:00Z&to=2026-01-02T00:00:00Z", nil), 400, "host_without_check")
}

// Nothing opens while its object is in maintenance (spec 032): the object counts as in maintenance,
// not down, and the overview lists no incident for it; the other host's incident is there.
func TestOverviewNoIncidentInMaintenance(t *testing.T) {
	e, admin, eng := liveEnv(t)
	e.expect(admin.do("POST", "/hosts", map[string]any{"name": "web1", "address": "192.0.2.10"}), 201, "")
	e.expect(admin.do("POST", "/hosts", map[string]any{"name": "db1", "address": "192.0.2.11"}), 201, "")
	e.expect(admin.do("POST", "/maintenance", map[string]any{"object": "host:web1", "kind": "switch", "active": true}), 201, "")
	now := e.clock.Now()
	for _, k := range []string{"host:web1", "host:db1"} {
		eng.Report(k, false, "", now)
	}
	eng.Report("host:web1", true, "timeout", now)
	eng.Report("host:db1", true, "timeout", now)
	e.clock.Advance(10 * time.Minute)
	eng.Report("host:web1", true, "timeout", e.clock.Now())
	eng.Report("host:db1", true, "timeout", e.clock.Now())

	r := admin.do("GET", "/overview", nil)
	e.expect(r, 200, "")
	counts := r.body["counts"].(map[string]any)
	if counts["maintenance"] != float64(1) || counts["down"] != float64(1) {
		t.Errorf("counts: %v", counts)
	}
	roots := []string{}
	for _, raw := range r.body["incidents"].([]any) {
		roots = append(roots, raw.(map[string]any)["root"].(string))
	}
	if len(roots) != 1 || roots[0] != "host:db1" {
		t.Errorf("incidents: %v", roots)
	}
}

// TestOverviewKeptBetweenEvents: the overview answer is reused until an event, and rebuilt after.
func TestOverviewKeptBetweenEvents(t *testing.T) {
	e, admin, eng := liveEnv(t)
	e.expect(admin.do("POST", "/hosts", map[string]any{"name": "web1", "address": "192.0.2.10"}), 201, "")
	first := admin.do("GET", "/overview", nil)
	if first.body["objects"].([]any)[0].(map[string]any)["state"] != "unknown" {
		t.Fatalf("before: %v", first.body)
	}
	eng.Report("host:web1", false, "", e.clock.Now()) // publishes a state event
	after := admin.do("GET", "/overview", nil)
	if after.body["objects"].([]any)[0].(map[string]any)["state"] != "up" {
		t.Fatalf("after an event the overview is stale: %v", after.body)
	}
}

// TestStreamSlotsPerKind: a user or token gets maxStreamsPerUser streams and a panel access
// maxStreamsPerPanel, each counted apart (spec 033).
func TestStreamSlotsPerKind(t *testing.T) {
	var s streamSlots
	for _, c := range []struct {
		owner string
		max   int
	}{{"user:1", maxStreamsPerUser}, {"panel:1", maxStreamsPerPanel}} {
		for range c.max {
			if !s.take(c.owner, c.max) {
				t.Fatalf("%s refused before its limit %d", c.owner, c.max)
			}
		}
		if s.take(c.owner, c.max) {
			t.Fatalf("%s got stream %d", c.owner, c.max+1)
		}
	}
	s.release("user:1")
	if !s.take("user:1", maxStreamsPerUser) {
		t.Fatal("released slot not given back")
	}
}

// TestOverviewIncidentCause covers spec 083: an open incident on the overview carries the first
// sentence of its probable cause in the reader's language (the model's text when there is one, else
// the rules' best candidate), and none when it has no cause.
func TestOverviewIncidentCause(t *testing.T) {
	e, admin, eng := liveEnv(t)
	e.expect(admin.do("POST", "/hosts", map[string]any{"name": "pve1", "address": "192.0.2.1"}), 201, "")
	e.expect(admin.do("POST", "/hosts", map[string]any{"name": "pve2", "address": "192.0.2.2"}), 201, "")
	for range 8 {
		e.clock.Advance(10 * time.Second)
		eng.Report("host:pve1", true, "no reply to ping", e.clock.Now())
		eng.Report("host:pve2", true, "no reply to ping", e.clock.Now())
	}
	ids := map[string]int64{}
	for _, in := range admin.do("GET", "/incidents", nil).list {
		in := in.(map[string]any)
		ids[in["root_name"].(string)] = int64(in["id"].(float64))
	}
	if len(ids) != 2 {
		t.Fatalf("incidents: %v", ids)
	}
	if r := admin.do("GET", "/overview", nil); len(r.body["incidents"].([]any)) != 2 || r.body["incidents"].([]any)[0].(map[string]any)["cause"] != nil {
		t.Fatalf("no cause yet: %v", r.body["incidents"])
	}
	now := e.clock.Now()
	save := cause.Cause{IncidentID: ids["pve1"], FoundAt: now, Candidates: []cause.Candidate{{Kind: cause.Change, At: now.Add(-20 * time.Minute),
		Ref: "audit:1", Params: map[string]string{"who": "alex", "action": "host.update", "object": "pve1", "minutes": "20"}}}}
	if err := e.api.Causes.Save(context.Background(), save); err != nil {
		t.Fatal(err)
	}
	e.clock.Advance(20 * time.Second) // past the kept answer
	causeOf := func(lang, name string) any {
		r := admin.do("GET", "/overview", nil, "Accept-Language", lang)
		for _, in := range r.body["incidents"].([]any) {
			if in := in.(map[string]any); in["root_name"] == name {
				return in["cause"]
			}
		}
		t.Fatalf("no incident for %s", name)
		return nil
	}
	if got, _ := causeOf("pt-BR", "pve1").(string); !strings.Contains(got, "pve1 alterado por alex, 20 min antes") {
		t.Errorf("rules cause: %q", got)
	}
	if got := causeOf("pt-BR", "pve2"); got != nil {
		t.Errorf("pve2 has no cause: %v", got)
	}
	// A host that failed right after it was added says nothing by that: the row skips that candidate for
	// the next one (TestMeaningfulCause: and shows nothing when there is none).
	created := cause.Candidate{Kind: cause.Change, At: now.Add(-time.Minute), Ref: "audit:2", Params: map[string]string{"who": "alex", "action": "host.create", "object": "pve2", "minutes": "1"}}
	updated := cause.Candidate{Kind: cause.Change, At: now.Add(-5 * time.Minute), Ref: "audit:3", Params: map[string]string{"who": "alex", "action": "host.update", "object": "pve2", "minutes": "5"}}
	if err := e.api.Causes.Save(context.Background(), cause.Cause{IncidentID: ids["pve2"], FoundAt: now, Candidates: []cause.Candidate{created, updated}}); err != nil {
		t.Fatal(err)
	}
	e.clock.Advance(20 * time.Second)
	if got, _ := causeOf("en", "pve2").(string); !strings.Contains(got, "pve2") || !strings.Contains(got, "by alex, 5 min earlier") {
		t.Errorf("the next candidate after the creation: %q", got)
	}
	if err := e.api.Causes.SetModelText(context.Background(), ids["pve1"], "The disk filled up. Nothing else changed.", "test-model"); err != nil {
		t.Fatal(err)
	}
	e.clock.Advance(20 * time.Second)
	if got := causeOf("en", "pve1"); got != "The disk filled up." {
		t.Errorf("model cause: %v", got)
	}
}

func TestFirstSentence(t *testing.T) {
	long := strings.Repeat("word ", 60)
	for _, c := range []struct{ in, want string }{
		{"", ""},
		{"One. Two.", "One."},
		{"Disk at 2.5 GiB free. More", "Disk at 2.5 GiB free."},
		{"No stop at all", "No stop at all"},
		{"  spaced \n out.  ", "spaced out."},
	} {
		if got := firstSentence(c.in, 160); got != c.want {
			t.Errorf("firstSentence(%q) = %q, want %q", c.in, got, c.want)
		}
	}
	if got := firstSentence(long, 40); len([]rune(got)) > 41 || !strings.HasSuffix(got, "…") {
		t.Errorf("long: %q", got)
	}
}

// TestCheckHeartbeats covers spec 083: the last results of the checks in one answer, oldest first,
// with maintenance and down told apart, bounded by limit, and refused when malformed.
func TestCheckHeartbeats(t *testing.T) {
	e, admin, _ := liveEnv(t)
	e.expect(admin.do("POST", "/hosts", map[string]any{"name": "web1", "address": "192.0.2.10"}), 201, "")
	mk := func(name string) int64 {
		r := admin.do("POST", "/checks", map[string]any{"host": "web1", "name": name, "type": "http", "interval_s": 60,
			"params": map[string]any{"url": "https://web1.example.com/"}})
		e.expect(r, 201, "")
		return int64(r.body["id"].(float64))
	}
	site, other := mk("site"), mk("other")
	now := e.clock.Now()
	app := e.series.Appender(t.Context())
	put := func(name, state, maint string, minAgo int, v float64) {
		ts := now.Add(-time.Duration(minAgo) * time.Minute).UnixMilli()
		l := tsstore.Labels("__name__", "epiak_check_seconds", "check", name, "type", "http", "host", "web1", "maintenance", maint, "state", state)
		if _, err := app.Append(0, l, ts, 60); err != nil {
			t.Fatal(err)
		}
		l = tsstore.Labels("__name__", "epiak_check_latency_seconds", "check", name, "type", "http", "host", "web1")
		if _, err := app.Append(0, l, ts, v); err != nil {
			t.Fatal(err)
		}
	}
	for m := 10; m >= 5; m-- {
		put("site", "up", "false", m, 0.05)
	}
	put("site", "down", "false", 4, 0)
	put("site", "down", "true", 3, 0)
	put("site", "up", "false", 2, 1.25)
	put("ping", "up", "false", 2, 0.01)
	if err := app.Commit(); err != nil {
		t.Fatal(err)
	}

	r := admin.do("GET", "/checks/heartbeats?limit=5", nil)
	e.expect(r, 200, "")
	b, ok := r.body[strconv.FormatInt(site, 10)].(map[string]any)
	if !ok {
		t.Fatalf("no beats for site: %v", r.body)
	}
	if b["state"] != "uudmu" {
		t.Errorf("state = %v", b["state"])
	}
	if ms := b["ms"].([]any); len(ms) != 5 || ms[4] != float64(1250) {
		t.Errorf("ms = %v", ms)
	}
	at := b["at"].([]any)
	for i := 1; i < len(at); i++ {
		if at[i].(float64) <= at[i-1].(float64) {
			t.Errorf("not oldest first: %v", at)
		}
	}
	if b["host"] != nil {
		t.Errorf("site is not web1's host check: %v", b["host"])
	}
	var ping int64
	for _, c := range admin.do("GET", "/checks?host=web1", nil).list {
		if c := c.(map[string]any); c["name"] == "ping" {
			ping = int64(c["id"].(float64))
		}
	}
	if pb, _ := r.body[strconv.FormatInt(ping, 10)].(map[string]any); pb == nil || pb["host"] != "web1" {
		t.Errorf("the host check names its host: %v", r.body[strconv.FormatInt(ping, 10)])
	}
	if _, has := r.body[strconv.FormatInt(other, 10)]; has {
		t.Errorf("a check that never ran has beats: %v", r.body)
	}
	r = admin.do("GET", "/checks/heartbeats?ids="+strconv.FormatInt(other, 10), nil)
	e.expect(r, 200, "")
	if len(r.body) != 0 {
		t.Errorf("ids filter: %v", r.body)
	}
	// More ids than one query takes are read in chunks, not refused; past the call's ceiling they are.
	many := make([]string, 0, 3001)
	for i := int64(1); i <= 301; i++ {
		many = append(many, strconv.FormatInt(1000+i, 10))
	}
	many = append(many, strconv.FormatInt(site, 10))
	r = admin.do("GET", "/checks/heartbeats?ids="+strings.Join(many, ","), nil)
	e.expect(r, 200, "")
	if _, has := r.body[strconv.FormatInt(site, 10)]; !has {
		t.Errorf("302 ids: the one that exists got no beats: %v", r.body)
	}
	for i := int64(1); len(many) <= maxBeatChecks; i++ {
		many = append(many, strconv.FormatInt(5000+i, 10))
	}
	e.expect(admin.do("GET", "/checks/heartbeats?ids="+strings.Join(many, ","), nil), 400, "invalid_input")
	e.expect(admin.do("GET", "/checks/heartbeats?limit=0", nil), 400, "invalid_input")
	e.expect(admin.do("GET", "/checks/heartbeats?ids=x", nil), 400, "invalid_input")
}

// recordingSampler remembers the selectors it was asked for.
type recordingSampler struct{ selectors []string }

func (r *recordingSampler) Samples(_ context.Context, selector string, _ time.Time) ([]query.Series, error) {
	r.selectors = append(r.selectors, selector)
	return nil, nil
}

// The selector names the hosts as well as the checks, so one host's "ping" does not read every
// host's; and however long the interval, the raw samples read are bounded.
func TestHeartbeatSelectorIsBounded(t *testing.T) {
	rec := &recordingSampler{}
	group := []inventory.Check{
		{ID: 1, Host: "web1", Name: "ping"},
		{ID: 2, Host: "web.2", Name: "ping"},
		{ID: 3, Host: "", Name: "internet"}, // standalone: no host label
	}
	if _, err := groupBeats(t.Context(), rec, group, 60, 30, time.Now()); err != nil {
		t.Fatal(err)
	}
	if len(rec.selectors) != 2 {
		t.Fatalf("queries: %v", rec.selectors)
	}
	for _, sel := range rec.selectors {
		if !strings.Contains(sel, `host=~"|web1|web\\.2"`) || !strings.Contains(sel, `check=~"internet|ping"`) || !strings.HasSuffix(sel, "[1920s]") {
			t.Errorf("selector %s", sel)
		}
	}
	rec.selectors = nil
	if _, err := groupBeats(t.Context(), rec, group[:1], 86400, 60, time.Now()); err != nil {
		t.Fatal(err)
	}
	if want := "[" + strconv.Itoa(int(maxBeatWindow.Seconds())) + "s]"; !strings.HasSuffix(rec.selectors[0], want) {
		t.Errorf("a daily check reads %s, want %s", rec.selectors[0], want)
	}
}

// The incident list can be asked in the order incidents ended, as the overview's last incident is.
func TestIncidentListSort(t *testing.T) {
	e, admin, _ := liveEnv(t)
	e.expect(admin.do("GET", "/incidents?state=resolved&sort=resolved&limit=1", nil), 200, "")
	e.expect(admin.do("GET", "/incidents?state=resolved&sort=opened", nil), 200, "")
	e.expect(admin.do("GET", "/incidents?sort=bogus", nil), 400, "invalid_choice")
}

func TestMeaningfulCause(t *testing.T) {
	change := func(action, object string) cause.Candidate {
		return cause.Candidate{Kind: cause.Change, Params: map[string]string{"action": action, "object": object}}
	}
	for _, c := range []struct {
		name string
		cand cause.Candidate
		root string
		want bool
	}{
		{"the check's own creation", change("check.create", "web1/closed"), "web1/closed", false},
		{"a creation named without its host", change("check.create", "closed"), "web1/closed", false},
		{"the host's own creation", change("host.create", "pve2"), "pve2", false},
		{"the creation of the check's own host", change("host.create", "web1"), "web1/closed", false},
		{"another object created", change("check.create", "other"), "web1/closed", true},
		{"an update of the object", change("check.update", "web1/closed"), "web1/closed", true},
		{"a dependency", cause.Candidate{Kind: cause.Dependency}, "web1/closed", true},
		{"a metric", cause.Candidate{Kind: cause.Metric}, "web1/closed", true},
	} {
		if got := meaningful(c.cand, c.root); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

// TestHostAlertsWhileUp covers spec 096 (#315): an incident is on its host's row for as long as it is
// open, whatever the state of its object at this instant. An unstable incident's object answers
// between two failures; the overview lists the incident, so the hosts list must too.
func TestHostAlertsWhileUp(t *testing.T) {
	id := func(n int64) *int64 { return &n }
	for _, tc := range []struct {
		name   string
		states map[string]incident.ObjectState
		want   map[string][]int64
	}{
		{"threshold series past its limit", map[string]incident.ObjectState{
			"threshold:4/a": {State: "down", Incident: id(7), Host: "web1"}}, map[string][]int64{"web1": {7}}},
		{"threshold series back while its incident is still open", map[string]incident.ObjectState{
			"threshold:4/a": {State: "up", Incident: id(7), Host: "web1"}}, map[string][]int64{"web1": {7}}},
		{"the host's own incident while it answers", map[string]incident.ObjectState{
			"host:sensor1": {State: "up", Incident: id(14), Host: "sensor1"}}, map[string][]int64{"sensor1": {14}}},
		{"the host down: its state says it", map[string]incident.ObjectState{
			"host:web1": {State: "down", Incident: id(3), Host: "web1"}}, map[string][]int64{}},
		{"the host impacted: its state says it", map[string]incident.ObjectState{
			"host:web1": {State: "impacted", Incident: id(3), Host: "web1"}}, map[string][]int64{}},
		{"no incident", map[string]incident.ObjectState{
			"host:web1": {State: "up", Host: "web1"}, "threshold:4/a": {State: "up", Host: "web1"}}, map[string][]int64{}},
		{"a check of the host is its parts, not an alert", map[string]incident.ObjectState{
			"check:9": {State: "up", Incident: id(5), Host: "web1"}}, map[string][]int64{}},
		{"several, oldest first, each once", map[string]incident.ObjectState{
			"host:web1": {State: "up", Incident: id(9), Host: "web1"}, "threshold:4/a": {State: "down", Incident: id(2), Host: "web1"},
			"threshold:4/b": {State: "down", Incident: id(2), Host: "web1"}}, map[string][]int64{"web1": {2, 9}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := hostAlerts(tc.states); fmt.Sprint(got) != fmt.Sprint(tc.want) {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}

// TestOverviewUnstableHostOnItsRow is #315 on the real engine: a host that failed twice in a few
// minutes has an unstable incident, still open, and answers between failures. The overview lists
// the incident; the host's row carries it, so the hosts list puts the host among what needs attention.
func TestOverviewUnstableHostOnItsRow(t *testing.T) {
	e, admin, eng := liveEnv(t)
	e.expect(admin.do("POST", "/hosts", map[string]any{"name": "sensor1", "address": "192.0.2.30"}), 201, "")
	for range 2 { // opened, closed, opened, closed: the fourth change makes it unstable
		eng.Report("host:sensor1", true, "no reply", e.clock.Now())
		e.clock.Advance(2 * time.Minute)
		eng.Report("host:sensor1", true, "no reply", e.clock.Now())
		e.clock.Advance(time.Minute)
		eng.Report("host:sensor1", false, "", e.clock.Now())
		e.clock.Advance(time.Minute)
	}
	r := admin.do("GET", "/overview", nil)
	e.expect(r, 200, "")
	incs := r.body["incidents"].([]any)
	if len(incs) != 1 || incs[0].(map[string]any)["state"] != "unstable" {
		t.Fatalf("incidents: %v", incs)
	}
	id := incs[0].(map[string]any)["id"]
	for _, o := range r.body["objects"].([]any) {
		if o := o.(map[string]any); o["name"] == "sensor1" {
			if o["state"] != "up" || fmt.Sprint(o["alerts"]) != fmt.Sprint([]any{id}) {
				t.Errorf("sensor1: %v (incident %v)", o, id)
			}
			return
		}
	}
	t.Fatal("no row for sensor1")
}

// Spec 101, FR-005: while Epiak settles after an outage, the screens say until when and how many
// things are still out; otherwise there is nothing to say.
func TestSettling(t *testing.T) {
	e, admin, eng := liveEnv(t)
	r := admin.do("GET", "/settling", nil)
	e.expect(r, 200, "")
	if r.body["settling"] != false || r.body["until"] != nil {
		t.Fatalf("not settling: %v", r.body)
	}
	e.expect(admin.do("POST", "/hosts", map[string]any{"name": "nas2", "address": "192.0.2.12"}), 201, "")
	start := e.clock.Now()
	eng.Settle(start.Add(-6*time.Minute), true)
	for i := 0; i < 8; i++ {
		eng.Report("host:nas2", true, "timeout", e.clock.Now())
		e.clock.Advance(10 * time.Second)
		eng.Tick(context.Background())
	}
	r = admin.do("GET", "/settling", nil)
	e.expect(r, 200, "")
	if r.body["settling"] != true || r.body["out"] != float64(1) || r.body["until"] != start.Add(incident.SettleMax).UTC().Format(time.RFC3339) {
		t.Errorf("settling: %v", r.body)
	}
	if len(eng.Open()) != 0 {
		t.Errorf("an incident opened while settling: %v", eng.Open())
	}
}

// Spec 119, FR-016: the possible power cuts and their hosts, each back, out, or off when Epiak
// expects it off.
func TestOutages(t *testing.T) {
	e, admin, _ := liveEnv(t)
	for i, h := range []string{"pve1", "ct1", "nas2", "lab1"} {
		e.expect(admin.do("POST", "/hosts", map[string]any{"name": h, "address": fmt.Sprintf("192.0.2.%d", 20+i)}), 201, "")
	}
	now := e.clock.Now()
	from, to := now.Add(-30*time.Minute), now.Add(-20*time.Minute)
	err := e.api.DB.Write(context.Background(), func(tx *sql.Tx) error {
		if _, err := tx.Exec(`UPDATE hosts SET disabled = 1 WHERE name = 'lab1'`); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO outages (id, started_at, ended_at) VALUES (1, ?, ?)`, db.FormatTime(from), db.FormatTime(to)); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO outage_hosts (outage_id, host_id, machine_id, unclean, back_at)
			SELECT 1, id, CASE name WHEN 'ct1' THEN (SELECT id FROM hosts WHERE name = 'pve1') END, name = 'pve1',
				CASE WHEN name IN ('pve1', 'ct1') THEN ? END FROM hosts WHERE name IN ('pve1', 'ct1', 'nas2', 'lab1')`, db.FormatTime(to))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	e.api.Changed(context.Background())
	r := admin.do("GET", "/outages?since="+from.UTC().Format(time.RFC3339), nil)
	e.expect(r, 200, "")
	if len(r.list) != 1 {
		t.Fatalf("outages: %v", r.list)
	}
	got := map[string]string{}
	for _, h := range r.list[0].(map[string]any)["hosts"].([]any) {
		h := h.(map[string]any)
		got[h["host"].(string)] = fmt.Sprint(h["state"], " ", h["machine"], " ", h["back_at"] != nil)
	}
	want := map[string]string{"pve1": "back <nil> true", "ct1": "back pve1 true", "nas2": "out <nil> false", "lab1": "off <nil> false"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("hosts: %v\nwant %v", got, want)
	}
	r = admin.do("GET", "/outages?since="+now.UTC().Format(time.RFC3339), nil)
	e.expect(r, 200, "")
	if len(r.list) != 0 {
		t.Errorf("an outage from before the period: %v", r.list)
	}
	e.expect(admin.do("GET", "/outages?since=yesterday", nil), 400, "invalid_input")
}

// Spec 116, FR-020: while a restart window is open the answer of /settling lists it, and the host
// that fails inside it is "restarting" on the overview: counted on its own, not down, no incident.
func TestRestartingIsSaid(t *testing.T) {
	e, admin, eng := liveEnv(t)
	e.expect(admin.do("POST", "/hosts", map[string]any{"name": "pve1", "address": "192.0.2.13"}), 201, "")
	r := admin.do("GET", "/settling", nil)
	e.expect(r, 200, "")
	if _, ok := r.body["restarting"]; ok {
		t.Fatalf("a window listed with none open: %v", r.body)
	}
	now := e.clock.Now()
	eng.Report("host:pve1", false, "", now)
	if !eng.Leaving("pve1", "reboot", now) {
		t.Fatal("the window did not open")
	}
	eng.Report("host:pve1", true, "timeout", now.Add(5*time.Second))

	r = admin.do("GET", "/settling", nil)
	e.expect(r, 200, "")
	list, _ := r.body["restarting"].([]any)
	if len(list) != 1 {
		t.Fatalf("restarting: %v", r.body)
	}
	w := list[0].(map[string]any)
	if w["host"] != "pve1" || w["kind"] != "reboot" || w["since"] != now.UTC().Format(time.RFC3339) || w["until"] != now.Add(incident.LeaveMax).UTC().Format(time.RFC3339) {
		t.Errorf("window: %v", w)
	}

	r = admin.do("GET", "/overview", nil)
	e.expect(r, 200, "")
	counts := r.body["counts"].(map[string]any)
	if counts["restarting"] != float64(1) || counts["down"] != float64(0) || counts["impacted"] != float64(0) {
		t.Errorf("counts: %v", counts)
	}
	for _, o := range r.body["objects"].([]any) {
		if row := o.(map[string]any); row["name"] == "pve1" && row["state"] != "restarting" {
			t.Errorf("pve1 is %v", row["state"])
		}
	}
	if len(eng.Open()) != 0 {
		t.Errorf("an incident opened inside the window: %v", eng.Open())
	}
}

// Spec 116, FR-020: a row that is restarting says how the machine left, so a screen that has only
// the row does not call a machine shut down by a command "restarting".
func TestRestartingRowSaysHowTheMachineLeft(t *testing.T) {
	e, admin, eng := liveEnv(t)
	e.expect(admin.do("POST", "/hosts", map[string]any{"name": "pve1", "address": "192.0.2.13"}), 201, "")
	e.expect(admin.do("POST", "/hosts", map[string]any{"name": "nas2", "address": "192.0.2.14"}), 201, "")
	now := e.clock.Now()
	for host, kind := range map[string]string{"pve1": "reboot", "nas2": "poweroff"} {
		eng.Report("host:"+host, false, "", now)
		if !eng.Leaving(host, kind, now) {
			t.Fatalf("the window of %s did not open", host)
		}
		eng.Report("host:"+host, true, "timeout", now.Add(5*time.Second))
	}
	r := admin.do("GET", "/overview", nil)
	e.expect(r, 200, "")
	got := map[string]any{}
	for _, o := range r.body["objects"].([]any) {
		row := o.(map[string]any)
		if row["state"] == "restarting" {
			got[row["name"].(string)] = row["restart_kind"]
		}
	}
	if len(got) != 2 || got["pve1"] != "reboot" || got["nas2"] != "poweroff" {
		t.Errorf("restart_kind of the restarting rows: %v", got)
	}
}
