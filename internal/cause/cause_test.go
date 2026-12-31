// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package cause

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/i18n"
	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/packages"
	"github.com/rbferreira/epiak/internal/query"
	"github.com/rbferreira/epiak/locales"
)

var ctx = context.Background()

var opening = time.Date(2026, 10, 28, 2, 14, 0, 0, time.UTC)

func openDB(t *testing.T) *db.DB {
	t.Helper()
	d, err := db.Open(ctx, filepath.Join(t.TempDir(), "epiak.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return d
}

// addIncident inserts an incident opened at at; resolved when resolvedAt is not zero.
func addIncident(t *testing.T, d *db.DB, root, name, reason string, at, resolvedAt time.Time) int64 {
	t.Helper()
	var id int64
	err := d.Write(ctx, func(tx *sql.Tx) error {
		state, resolved := "open", any(nil)
		if !resolvedAt.IsZero() {
			state, resolved = "resolved", db.FormatTime(resolvedAt)
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO incidents (root, root_name, severity, state, reason, opened_at, resolved_at, resolution)
			VALUES (?, ?, 'high', ?, ?, ?, ?, CASE WHEN ? IS NULL THEN NULL ELSE 'recovered' END)`,
			root, name, state, reason, db.FormatTime(at), resolved, resolved)
		if err != nil {
			return err
		}
		id, err = res.LastInsertId()
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func addAudit(t *testing.T, d *db.DB, at time.Time, who, action, object string) {
	t.Helper()
	err := d.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO audit_log (at, actor_kind, actor_name, action, object) VALUES (?, 'user', ?, ?, ?)`,
			db.FormatTime(at), who, action, object)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// The lab of the spec's story 1: wiki's check runs on web-01; db-01 is a host nobody declared.
func labGraph() []inventory.Node {
	return []inventory.Node{
		{Key: "host:pve1", Name: "pve1"},
		{Key: "host:web-01", Name: "web-01", Parents: []string{"host:pve1"}},
		{Key: "host:db-01", Name: "db-01", Parents: []string{"host:pve1"}},
		{Key: "check:7", Name: "wiki", Parents: []string{"host:web-01"}},
		{Key: "check:8", Name: "web-01 ssh", Parents: []string{"host:web-01"}},
		{Key: "host:far", Name: "far"},
	}
}

func finder(d *db.DB) *Finder {
	return &Finder{DB: d, Graph: labGraph}
}

func kinds(cs []Candidate) string {
	var k []string
	for _, c := range cs {
		k = append(k, c.Kind+":"+c.Ref)
	}
	return strings.Join(k, " ")
}

func TestDependencyWindow(t *testing.T) {
	d := openDB(t)
	inside := addIncident(t, d, "host:web-01", "web-01", "@ping_no_reply", opening.Add(-29*time.Minute), opening.Add(-time.Minute))
	addIncident(t, d, "host:pve1", "pve1", "@ping_no_reply", opening.Add(-31*time.Minute), opening.Add(-20*time.Minute))
	self := addIncident(t, d, "check:7", "wiki", "@http_timeout", opening, time.Time{})
	got := finder(d).Find(ctx, Opening{ID: self, Root: "check:7", OpenedAt: opening})
	if want := "dependency:incident:" + itoa(inside); kinds(got) != want {
		t.Fatalf("got %q, want %q (31 minutes ago and resolved is out of the window)", kinds(got), want)
	}
	if got[0].Params["minutes"] != "29" || got[0].Params["name"] != "web-01" {
		t.Errorf("params %v", got[0].Params)
	}
}

func TestOpenDependencyCountsWhateverItsAge(t *testing.T) {
	d := openDB(t)
	old := addIncident(t, d, "host:pve1", "pve1", "@ping_no_reply", opening.Add(-3*time.Hour), time.Time{})
	self := addIncident(t, d, "check:7", "wiki", "@http_timeout", opening, time.Time{})
	got := finder(d).Find(ctx, Opening{ID: self, Root: "check:7", OpenedAt: opening})
	if kinds(got) != "dependency:incident:"+itoa(old) {
		t.Fatalf("got %q", kinds(got))
	}
}

func TestNearestAncestorFirst(t *testing.T) {
	d := openDB(t)
	grand := addIncident(t, d, "host:pve1", "pve1", "", opening.Add(-2*time.Minute), time.Time{})
	parent := addIncident(t, d, "host:web-01", "web-01", "", opening.Add(-10*time.Minute), time.Time{})
	self := addIncident(t, d, "check:7", "wiki", "", opening, time.Time{})
	got := finder(d).Find(ctx, Opening{ID: self, Root: "check:7", OpenedAt: opening})
	if want := "dependency:incident:" + itoa(parent) + " dependency:incident:" + itoa(grand); kinds(got) != want {
		t.Fatalf("got %q, want %q", kinds(got), want)
	}
}

func TestNearbyByGraphDistance(t *testing.T) {
	d := openDB(t)
	addIncident(t, d, "host:far", "far", "", opening.Add(-time.Minute), time.Time{})
	db1 := addIncident(t, d, "host:db-01", "db-01", "@unit_failed", opening.Add(-2*time.Minute), time.Time{})
	ssh := addIncident(t, d, "check:8", "web-01 ssh", "", opening.Add(-3*time.Minute), time.Time{})
	addIncident(t, d, "host:db-01", "db-01", "", opening.Add(-11*time.Minute), opening.Add(-10*time.Minute)) // outside 10 min
	self := addIncident(t, d, "check:7", "wiki", "", opening, time.Time{})
	got := finder(d).Find(ctx, Opening{ID: self, Root: "check:7", OpenedAt: opening})
	// web-01's ssh is beside it on its host, two steps; db-01 is three steps away through pve1, the
	// host they share. far has no relation to it at all, and is not a candidate (spec 096, #314).
	if want := "nearby:incident:" + itoa(ssh) + " nearby:incident:" + itoa(db1); kinds(got) != want {
		t.Fatalf("got %q, want %q", kinds(got), want)
	}
}

// TestNearbyNeedsARelation covers spec 096 (#314): an incident opened shortly before is a candidate
// only when the rules can say how the two are related. The demo's case: a container gone on docker1
// was given the HTTP check of git1 as its cause, the two related only by the hypervisor both run on,
// which answered.
func TestNearbyNeedsARelation(t *testing.T) {
	graph := []inventory.Node{
		{Key: "host:gw", Name: "gw"},
		{Key: "host:pve2", Name: "pve2", Parents: []string{"host:gw"}},
		{Key: "host:docker1", Name: "docker1", Parents: []string{"host:pve2"}, Host: "docker1"},
		{Key: "host:git1", Name: "git1", Parents: []string{"host:pve2"}, Host: "git1"},
		{Key: "container:docker1/ddns", Name: "ddns on docker1", Parents: []string{"host:docker1"}, Host: "docker1"},
		{Key: "threshold:21/a5", Name: "web on docker1 · unhealthy", Parents: []string{"container:docker1/web", "host:docker1"}, Host: "docker1"},
		{Key: "check:18", Name: "git1/http", Parents: []string{"host:git1"}, Host: "git1"},
		{Key: "check:19", Name: "git1/ssh", Parents: []string{"host:git1"}, Host: "git1"},
		{Key: "host:sensor1", Name: "sensor1", Host: "sensor1"},
		{Key: "host:nas1", Name: "nas1", Parents: []string{"host:gw"}, Host: "nas1"},
		{Key: "check:30", Name: "status", Parents: []string{"host:gw"}}, // a check of no host, probed through gw
	}
	for _, tc := range []struct {
		name        string
		root, other string
		related     bool
	}{
		{"two failures inside two machines that both answer", "container:docker1/ddns", "check:18", false},
		{"the same, the other way", "check:18", "container:docker1/ddns", false},
		{"a host with no relation at all", "check:18", "host:sensor1", false},
		{"a check of another host with no relation", "host:sensor1", "check:19", false},
		{"two objects of the same host", "container:docker1/ddns", "threshold:21/a5", true},
		{"two checks of the same host", "check:18", "check:19", true},
		{"its own host", "check:18", "host:git1", true},
		{"a guest that stopped answering, under the same hypervisor", "check:18", "host:docker1", true},
		{"a host that stopped answering, a sibling's check failed first", "host:docker1", "check:18", true},
		{"what runs on it failed first", "host:pve2", "check:18", true},
		{"the hypervisor it runs on", "container:docker1/ddns", "host:pve2", true},
		{"a host behind the same network path", "host:nas1", "host:docker1", true},
		{"a check probed through the same path as a host that stopped answering", "check:30", "host:nas1", true},
		{"an object the graph no longer has", "check:18", "threshold:99/gone", false},
		{"a container of the same host the graph no longer has", "container:docker1/ddns", "container:docker1/pruned", true},
		{"a container of another host the graph no longer has", "container:docker1/ddns", "container:git1/pruned", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := openDB(t)
			// A host that "stopped answering" has an incident that says so (its reason is the ping's or the
			// agent's silence), a failure at the time it opened, whatever its state is now.
			reason := ""
			if isHostKey(tc.other) {
				reason = "@ping_no_reply"
			}
			other := addIncident(t, d, tc.other, tc.other, reason, opening.Add(-8*time.Minute), time.Time{})
			self := addIncident(t, d, tc.root, tc.root, "", opening, time.Time{})
			f := &Finder{DB: d, Graph: func() []inventory.Node { return graph }}
			g := newGraph(graph)
			got, err := f.nearby(ctx, g, Opening{ID: self, Root: tc.root, OpenedAt: opening}, map[int64]bool{self: true})
			if err != nil {
				t.Fatal(err)
			}
			if want := map[bool]string{true: "nearby:incident:" + itoa(other), false: ""}[tc.related]; kinds(got) != want {
				t.Errorf("got %q, want %q", kinds(got), want)
			}
		})
	}
}

func TestChanges(t *testing.T) {
	d := openDB(t)
	addAudit(t, d, opening.Add(-64*time.Minute), "alex", "check.update", "check:7")   // too old
	addAudit(t, d, opening.Add(-50*time.Minute), "alex", "check.update", "check:8")   // beside it on web-01
	addAudit(t, d, opening.Add(-40*time.Minute), "alex", "login", "")                 // never counts
	addAudit(t, d, opening.Add(-30*time.Minute), "ana", "host.update", "host:far")    // elsewhere
	addAudit(t, d, opening.Add(-20*time.Minute), "ana", "settings.update", "")        // server-wide
	addAudit(t, d, opening.Add(-10*time.Minute), "alex", "token.create", "token:3")   // never counts
	addAudit(t, d, opening.Add(-5*time.Minute), "alex", "host.update", "host:web-01") // its host
	self := addIncident(t, d, "check:7", "wiki", "", opening, time.Time{})
	got := finder(d).Find(ctx, Opening{ID: self, Root: "check:7", OpenedAt: opening})
	var acts []string
	for _, c := range got {
		acts = append(acts, c.Params["action"]+"@"+c.Params["object"])
	}
	if want := "host.update@web-01 settings.update@ check.update@web-01 ssh"; strings.Join(acts, " ") != want {
		t.Fatalf("got %q, want %q", strings.Join(acts, " "), want)
	}
}

func TestRankAndCap(t *testing.T) {
	d := openDB(t)
	dep := addIncident(t, d, "host:web-01", "web-01", "", opening.Add(-time.Minute), time.Time{})
	near := addIncident(t, d, "host:db-01", "db-01", "", opening.Add(-2*time.Minute), time.Time{})
	for i := range 5 {
		addAudit(t, d, opening.Add(-time.Duration(i+1)*time.Minute), "alex", "check.update", "check:7")
	}
	self := addIncident(t, d, "check:7", "wiki", "", opening, time.Time{})
	got := finder(d).Find(ctx, Opening{ID: self, Root: "check:7", OpenedAt: opening})
	if len(got) != MaxCandidates || got[0].Ref != "incident:"+itoa(dep) || got[1].Ref != "incident:"+itoa(near) || got[2].Kind != Change {
		t.Fatalf("got %q", kinds(got))
	}
}

// fakeQuery answers every chart series with one series of values made by fn(t).
type fakeQuery struct {
	fn    func(t time.Time) float64
	calls int
}

func (q *fakeQuery) Matrix(_ context.Context, _ string, start, end time.Time, step time.Duration) ([]query.Series, error) {
	q.calls++
	s := query.Series{Labels: map[string]string{"host": "db-01"}}
	for t := start; !t.After(end); t = t.Add(step) {
		s.Times = append(s.Times, t.UnixMilli())
		s.Values = append(s.Values, q.fn(t))
	}
	return []query.Series{s}, nil
}

func memoryChart(context.Context, string) []packages.Chart {
	return []packages.Chart{{ID: "memory", Unit: "bytes", Series: []packages.Series{
		{Expr: `node_memory_used{host="db-01"}`, Label: "used"}, {Expr: `node_memory_total{host="db-01"}`, Label: "total"}}}}
}

func metricFinder(d *db.DB, q *fakeQuery) *Finder {
	return &Finder{DB: d, Graph: labGraph, Query: q, Charts: memoryChart}
}

func TestMetricOutOfRange(t *testing.T) {
	d := openDB(t)
	recent := opening.Add(-time.Hour)
	for _, tc := range []struct {
		name  string
		peak  float64 // last hour's peak; the seven days stay between 40 and 60
		count bool
	}{{"inside", 59, false}, {"3% of the range above", 60.6, false}, {"10% above", 62, true}, {"below", 30, true}} {
		t.Run(tc.name, func(t *testing.T) {
			q := &fakeQuery{fn: func(at time.Time) float64 {
				if !at.Before(recent) {
					return tc.peak
				}
				if at.Hour()%2 == 0 {
					return 40
				}
				return 60
			}}
			got := metricFinder(d, q).metrics(ctx, newGraph(labGraph()), Opening{Root: "host:db-01", OpenedAt: opening})
			if (len(got) == 1) != tc.count {
				t.Fatalf("got %d candidates", len(got))
			}
			if q.calls != 1 {
				t.Errorf("%d queries: the total series must be skipped", q.calls)
			}
			if tc.count && (*got[0].Low != 40 || *got[0].High != 60 || got[0].Params["chart"] != "memory" || got[0].Kind != Metric) {
				t.Errorf("candidate %+v", got[0])
			}
		})
	}
}

func TestMetricNeedsADayOfData(t *testing.T) {
	d := openDB(t)
	start := opening.Add(-13 * time.Hour)
	q := &fakeQuery{fn: func(at time.Time) float64 {
		switch {
		case at.Before(start):
			return 0 / zero()
		case !at.Before(opening.Add(-time.Hour)):
			return 99
		}
		return 50
	}}
	if got := metricFinder(d, q).metrics(ctx, newGraph(labGraph()), Opening{Root: "host:db-01", OpenedAt: opening}); len(got) != 0 {
		t.Fatalf("half a day of data gave %d candidates", len(got))
	}
}

func zero() float64 { return 0 }

func TestMetricOfACheckUsesItsHost(t *testing.T) {
	g := newGraph(labGraph())
	if h := g.hostOf("check:7"); h != "web-01" {
		t.Fatalf("hostOf(check:7) = %q", h)
	}
	if h := g.hostOf("host:db-01/threshold:fs"); h != "db-01" {
		t.Fatalf("hostOf(threshold) = %q", h)
	}
	if h := g.hostOf("check:99"); h != "" {
		t.Fatalf("hostOf(unknown) = %q", h)
	}
}

func TestSaveOnceAndWait(t *testing.T) {
	d := openDB(t)
	clk := clock.NewFake(opening)
	s := &Store{DB: d, Clock: clk}
	id := addIncident(t, d, "check:7", "wiki", "", opening, time.Time{})
	if _, err := s.Wait(ctx, id, opening); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Wait past its deadline: %v", err)
	}
	done := make(chan Cause, 1)
	go func() {
		c, _ := s.Wait(ctx, id, opening.Add(2*time.Second))
		done <- c
	}()
	first := Cause{IncidentID: id, FoundAt: opening, Candidates: []Candidate{{Kind: Change, Ref: "audit:1", Params: map[string]string{}}}}
	for clk.Waiters() == 0 {
		time.Sleep(time.Millisecond)
	}
	if err := s.Save(ctx, first); err != nil {
		t.Fatal(err)
	}
	if c := <-done; len(c.Candidates) != 1 {
		t.Fatalf("Wait got %+v", c)
	}
	if err := s.Save(ctx, Cause{IncidentID: id, FoundAt: opening, Candidates: nil}); err != nil {
		t.Fatal(err)
	}
	if c, _ := s.Get(ctx, id); len(c.Candidates) != 1 || c.Candidates[0].Ref != "audit:1" {
		t.Fatalf("a second Save changed the candidates: %+v", c)
	}
	if err := s.SetModelText(ctx, id, strings.Repeat("Memory ran out on db-01. ", 40), "fake-1"); err != nil {
		t.Fatal(err)
	}
	if c, _ := s.Get(ctx, id); c.ModelText == nil || len([]rune(*c.ModelText)) > MaxModelText || !strings.HasSuffix(*c.ModelText, ".") {
		t.Fatalf("model text %v", c.ModelText)
	}
}

func TestRating(t *testing.T) {
	d := openDB(t)
	s := &Store{DB: d, Clock: clock.NewFake(opening)}
	id := addIncident(t, d, "check:7", "wiki", "", opening, time.Time{})
	if err := s.Rate(ctx, id, Rating{Verdict: "down", Source: "rules", RatedBy: "ana", RatedAt: opening}); err != nil {
		t.Fatal(err)
	}
	if err := s.Rate(ctx, id, Rating{Verdict: "up", Source: "rules", RatedBy: "alex", RatedAt: opening.Add(time.Minute)}); err != nil {
		t.Fatal(err)
	}
	r, err := s.Rating(ctx, id)
	if err != nil || r.Verdict != "up" || r.RatedBy != "alex" {
		t.Fatalf("rating %+v %v", r, err)
	}
	var n int
	_ = d.Read().QueryRow(`SELECT COUNT(*) FROM incident_events WHERE incident_id = ? AND kind = 'cause_rated'`, id).Scan(&n)
	if n != 2 {
		t.Fatalf("%d cause_rated events, want 2", n)
	}
}

func TestWords(t *testing.T) {
	cat, err := i18n.Load(locales.FS)
	if err != nil {
		t.Fatal(err)
	}
	w := Words{Catalog: cat, Reason: func(_, r string) string { return strings.TrimPrefix(r, "@") }}
	dep := Candidate{Kind: Dependency, Params: map[string]string{"name": "db-01", "id": "41", "minutes": "2", "reason": "@unit_failed"}}
	if got := w.Text("en", dep); got != "db-01, which it depends on, opened incident #41 2 min earlier (unit_failed)" {
		t.Errorf("en: %q", got)
	}
	// Another incident whose name is a situation is told by its sentence, never by its code (#457).
	w.Name = func(_, name string) string { return "Port 18470 of " + strings.Split(name, "|")[1] + " is open" }
	port := Candidate{Kind: Nearby, Params: map[string]string{"name": "@linux_port_exposed|lab|tcp|18470", "id": "644", "minutes": "6", "reason": "@threshold|1"}}
	for lang, want := range map[string]string{"en": "incident #644, “Port 18470 of lab is open”, opened 6 min earlier", "pt-BR": "o incidente #644, “Port 18470 of lab is open”, foi aberto 6 min antes"} {
		if got := w.Text(lang, port); got != want {
			t.Errorf("%s: %q", lang, got)
		}
	}
	if got := w.Text("pt-BR", dep); !strings.Contains(got, "abriu o incidente #41 2 min antes") {
		t.Errorf("pt-BR: %q", got)
	}
	m := Candidate{Kind: Metric, Params: map[string]string{"chart": "memory", "series": "used", "host": "db-01", "unit": "ratio",
		"value": "0.99", "low": "0.4", "high": "0.6"}}
	if got := w.Text("en", m); got != "memory used on db-01 reached 99%, outside its range of the last 7 days (40% to 60%)" {
		t.Errorf("metric: %q", got)
	}
	free := Candidate{Kind: Metric, Params: map[string]string{"chart": "memory_breakdown", "series": "free", "host": "db-01", "unit": "bytes",
		"value": "66165555", "low": "50541363", "high": "65221836"}}
	if got := w.Text("pt-BR", free); got != "memória livre em db-01 chegou a 63,1 MiB, fora da faixa dos últimos 7 dias (48,2 MiB a 62,2 MiB)" {
		t.Errorf("pt-BR metric: %q", got)
	}
	c := Candidate{Kind: Change, Params: map[string]string{"who": "alex", "action": "settings.update", "object": "", "minutes": "20"}}
	if got := w.Text("en", c); got != "Server settings changed by alex, 20 min earlier" {
		t.Errorf("change: %q", got)
	}
	cpu := Candidate{Kind: Metric, Params: map[string]string{"chart": "pve_cpu", "series": "cpu", "host": "n1", "unit": "ratio", "value": "1", "low": "0", "high": "0.5"}}
	if got := w.Text("en", cpu); !strings.HasPrefix(got, "CPU on n1") {
		t.Errorf("cpu: %q", got)
	}
}

func itoa(i int64) string { return strconv.FormatInt(i, 10) }

// A reboot or an OOM kill on the machine an incident's root runs on, in the hour before it, is a
// candidate; one on another machine, or older, is not (spec 087, FR-012).
func TestHostEventsAreCandidates(t *testing.T) {
	d := openDB(t)
	err := d.Write(ctx, func(tx *sql.Tx) error {
		for _, h := range []string{"web-01", "db-01"} {
			if _, err := tx.ExecContext(ctx, `INSERT INTO hosts (name, address, created_at, updated_at) VALUES (?, '192.0.2.1', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`, h); err != nil {
				return err
			}
		}
		for _, e := range []struct {
			host, kind, key, detail string
			ago                     time.Duration
		}{
			{"web-01", "reboot", "r1", `{"shutdown":"unclean"}`, 6 * time.Minute},
			{"web-01", "oom_kill", "o1", `{"process":"java"}`, 20 * time.Minute},
			{"web-01", "reboot", "r0", `{"shutdown":"clean"}`, 90 * time.Minute}, // too old
			{"db-01", "reboot", "r2", `{"shutdown":"clean"}`, 5 * time.Minute},   // another machine
			{"web-01", "events_dropped", "d1", `{"count":"3"}`, 2 * time.Minute}, // never a cause
			{"web-01", "kernel_fault", "k1", `{"flag":"warning","where":"mm/x.c:12","func":"x_fn","msg":"CPA detected W^X violation","release":"7.0.14"}`, 30 * time.Minute},
			{"web-01", "kernel_fault", "k2", `{"flag":"oops"}`, 40 * time.Minute},
		} {
			if _, err := tx.ExecContext(ctx, `INSERT INTO host_events (host_id, at, kind, dedupe, detail, recorded_at)
				SELECT id, ?, ?, ?, ?, ? FROM hosts WHERE name = ?`,
				db.FormatTime(opening.Add(-e.ago)), e.kind, e.key, e.detail, db.FormatTime(opening), e.host); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	self := addIncident(t, d, "check:7", "wiki", "", opening, time.Time{})
	got := finder(d).Find(ctx, Opening{ID: self, Root: "check:7", OpenedAt: opening})
	if len(got) != 4 || got[0].Kind != Event || got[0].Params["shutdown"] != "unclean" || got[0].Params["minutes"] != "6" || got[1].Params["process"] != "java" ||
		got[2].Params["where"] != "mm/x.c:12" || got[3].Params["flag"] != "oops" {
		t.Fatalf("got %q %+v", kinds(got), got)
	}
	cat, err := i18n.Load(locales.FS)
	if err != nil {
		t.Fatal(err)
	}
	w := Words{Catalog: cat}
	for lang, want := range map[string][4]string{
		"en": {"web-01 restarted 6 min earlier, without a clean shutdown", "the kernel stopped java on web-01 for lack of memory, 20 min earlier",
			"the kernel of web-01 logged CPA detected W^X violation (mm/x.c:12, x_fn), 30 min earlier", "the kernel of web-01 logged a fault, 40 min earlier"},
		"pt-BR": {"o host web-01 reiniciou 6 min antes, sem desligar direito", "o kernel encerrou java no host web-01 por falta de memória, 20 min antes",
			"o kernel do host web-01 registrou CPA detected W^X violation (mm/x.c:12, x_fn), 30 min antes", "o kernel do host web-01 registrou uma falha, 40 min antes"},
	} {
		for i, c := range got {
			if text := w.Text(lang, c); text != want[i] {
				t.Errorf("%s: %q, want %q", lang, text, want[i])
			}
		}
	}
}

// Spec 116, FR-016: a shutdown event recorded in the 15 minutes before an incident opened on a
// host or something belonging to it is ranked first and worded with its time and kind.
func TestShutdownEventIsProbableCause(t *testing.T) {
	cat, err := i18n.Load(locales.FS)
	if err != nil {
		t.Fatal(err)
	}
	w := Words{Catalog: cat}
	for _, tc := range []struct {
		name      string
		root      string
		eventHost string
		detail    string
		ago       time.Duration
		wantEN    string
		wantPT    string
		back      time.Duration // the machine started again this long after the shutdown; 0: it did not
	}{
		{"host reboot", "host:web-01", "web-01", `{"kind":"reboot"}`, 5 * time.Minute,
			"web-01 was shut down by a command on the machine itself at 02:09 (restart)",
			"o host web-01 foi desligado por um comando na própria máquina às 02:09 (reinício)", 0},
		{"host poweroff", "host:web-01", "web-01", `{"kind":"poweroff"}`, 5 * time.Minute,
			"web-01 was shut down by a command on the machine itself at 02:09 (power off)",
			"o host web-01 foi desligado por um comando na própria máquina às 02:09 (desligamento)", 0},
		{"host halt", "host:web-01", "web-01", `{"kind":"halt"}`, 5 * time.Minute,
			"web-01 was shut down by a command on the machine itself at 02:09 (halt)",
			"o host web-01 foi desligado por um comando na própria máquina às 02:09 (parada)", 0},
		{"host kexec", "host:web-01", "web-01", `{"kind":"kexec"}`, 5 * time.Minute,
			"web-01 was shut down by a command on the machine itself at 02:09 (kexec)",
			"o host web-01 foi desligado por um comando na própria máquina às 02:09 (kexec)", 0},
		{"host unknown kind has no parenthesis", "host:web-01", "web-01", `{"kind":"unknown"}`, 5 * time.Minute,
			"web-01 was shut down by a command on the machine itself at 02:09",
			"o host web-01 foi desligado por um comando na própria máquina às 02:09", 0},
		{"empty detail is unknown", "host:web-01", "web-01", `{}`, 5 * time.Minute,
			"web-01 was shut down by a command on the machine itself at 02:09",
			"o host web-01 foi desligado por um comando na própria máquina às 02:09", 0},
		{"check belonging to the host", "check:7", "web-01", `{"kind":"reboot"}`, 15 * time.Minute,
			"web-01 was shut down by a command on the machine itself at 01:59 (restart)",
			"o host web-01 foi desligado por um comando na própria máquina às 01:59 (reinício)", 0},
		{"outside 15 minute window", "host:web-01", "web-01", `{"kind":"reboot"}`, 16 * time.Minute, "", "", 0},
		{"the machine started again since: its shutdown is not why", "check:7", "web-01", `{"kind":"reboot"}`, 12 * time.Minute, "", "", 4 * time.Minute},
		{"shutdown on another host", "host:web-01", "db-01", `{"kind":"reboot"}`, 5 * time.Minute, "", "", 0},
		{"shutdown after incident opened", "host:web-01", "web-01", `{"kind":"reboot"}`, -time.Minute, "", "", 0},
		{"object with no host", "proxmox:lab", "web-01", `{"kind":"reboot"}`, 5 * time.Minute, "", "", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := openDB(t)
			if err := d.Write(ctx, func(tx *sql.Tx) error {
				for _, h := range []string{"web-01", "db-01"} {
					if _, err := tx.ExecContext(ctx, `INSERT INTO hosts (name, address, created_at, updated_at) VALUES (?, '192.0.2.1', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`, h); err != nil {
						return err
					}
				}
				_, err := tx.ExecContext(ctx, `INSERT INTO host_events (host_id, at, kind, dedupe, detail, recorded_at)
					SELECT id, ?, ?, 's1', ?, ? FROM hosts WHERE name = ?`,
					db.FormatTime(opening.Add(-tc.ago)), agentproto.EventShutdown, tc.detail, db.FormatTime(opening), tc.eventHost)
				if err != nil || tc.back == 0 {
					return err
				}
				_, err = tx.ExecContext(ctx, `INSERT INTO host_events (host_id, at, kind, dedupe, detail, recorded_at)
					SELECT id, ?, ?, 'r1', '{"shutdown":"clean"}', ? FROM hosts WHERE name = ?`,
					db.FormatTime(opening.Add(-tc.ago+tc.back)), agentproto.EventReboot, db.FormatTime(opening), tc.eventHost)
				return err
			}); err != nil {
				t.Fatal(err)
			}
			self := addIncident(t, d, tc.root, tc.root, "", opening, time.Time{})
			got := finder(d).Find(ctx, Opening{ID: self, Root: tc.root, OpenedAt: opening})
			if tc.wantEN == "" {
				for _, c := range got { // the restart that followed may be offered; the shutdown is not
					if c.Params["event"] == agentproto.EventShutdown {
						t.Fatalf("got %+v, want no shutdown among the candidates", got)
					}
				}
				return
			}
			if len(got) != 1 || got[0].Kind != Event || got[0].Params["event"] != agentproto.EventShutdown {
				t.Fatalf("got %+v", got)
			}
			if text := w.Text("en", got[0]); text != tc.wantEN {
				t.Errorf("en: %q, want %q", text, tc.wantEN)
			}
			if text := w.Text("pt-BR", got[0]); text != tc.wantPT {
				t.Errorf("pt-BR: %q, want %q", text, tc.wantPT)
			}
		})
	}

	// Ranking: shutdown comes before dependency, nearby, change and other host events.
	d := openDB(t)
	if err := d.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO hosts (name, address, created_at, updated_at) VALUES ('web-01', '192.0.2.1', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO host_events (host_id, at, kind, dedupe, detail, recorded_at)
			SELECT id, ?, ?, 's1', '{"kind":"poweroff"}', ? FROM hosts WHERE name = 'web-01'`,
			db.FormatTime(opening.Add(-4*time.Minute)), agentproto.EventShutdown, db.FormatTime(opening)); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO host_events (host_id, at, kind, dedupe, detail, recorded_at)
			SELECT id, ?, 'oom_kill', 'o1', '{"process":"java"}', ? FROM hosts WHERE name = 'web-01'`,
			db.FormatTime(opening.Add(-10*time.Minute)), db.FormatTime(opening))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	addIncident(t, d, "host:pve1", "pve1", "@ping_no_reply", opening.Add(-2*time.Minute), time.Time{})
	addIncident(t, d, "host:db-01", "db-01", "@ping_no_reply", opening.Add(-3*time.Minute), time.Time{})
	addAudit(t, d, opening.Add(-5*time.Minute), "alex", "host.update", "host:web-01")
	self := addIncident(t, d, "host:web-01", "web-01", "@ping_no_reply", opening, time.Time{})
	got := finder(d).Find(ctx, Opening{ID: self, Root: "host:web-01", OpenedAt: opening})
	if len(got) < 4 || got[0].Kind != Event || got[0].Params["event"] != agentproto.EventShutdown || got[1].Kind != Dependency {
		t.Fatalf("rank order: %q %+v", kinds(got), got)
	}

	// Time is formatted in Words.Location when set.
	if sp, err := time.LoadLocation("America/Sao_Paulo"); err == nil {
		wLoc := Words{Catalog: cat, Location: func() *time.Location { return sp }}
		if text := wLoc.Text("pt-BR", got[0]); text != "o host web-01 foi desligado por um comando na própria máquina às 23:10 (desligamento)" {
			t.Errorf("zone pt-BR: %q", text)
		}
	}
}

// Spec 081: what a host's containers did is a candidate for an incident on the host, and, for an
// incident of a container (here its rule's series, held by the container object), only that
// container's. The host is the container's own, not the Coolify resource it is linked to.
func TestContainerEventsAreCandidates(t *testing.T) {
	d := openDB(t)
	err := d.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO hosts (name, address, created_at, updated_at) VALUES ('web-01', '192.0.2.1', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`); err != nil {
			return err
		}
		for _, e := range []struct {
			kind, key, detail string
			ago               time.Duration
		}{
			{"container_image_changed", "c1", `{"container":"web","image":"nginx:2"}`, 4 * time.Minute},
			{"container_exited", "c2", `{"container":"db","exit_code":"1"}`, 8 * time.Minute},
		} {
			if _, err := tx.ExecContext(ctx, `INSERT INTO host_events (host_id, at, kind, dedupe, detail, recorded_at)
				SELECT id, ?, ?, ?, ?, ? FROM hosts WHERE name = 'web-01'`,
				db.FormatTime(opening.Add(-e.ago)), e.kind, e.key, e.detail, db.FormatTime(opening)); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	graph := func() []inventory.Node {
		return append(labGraph(),
			inventory.Node{Key: "docker:web-01", Parents: []string{"host:web-01"}, Host: "web-01"},
			inventory.Node{Key: "container:web-01/web", Parents: []string{"docker:web-01", "host:app"}, Host: "web-01", Quiet: true},
			inventory.Node{Key: "host:app", Name: "app"},
			inventory.Node{Key: "threshold:9/abc", Parents: []string{"container:web-01/web", "host:web-01"}, Host: "web-01", Quiet: true})
	}
	f := &Finder{DB: d, Graph: graph}
	self := addIncident(t, d, "threshold:9/abc", "web", "", opening, time.Time{})
	got := f.Find(ctx, Opening{ID: self, Root: "threshold:9/abc", OpenedAt: opening})
	if len(got) != 1 || got[0].Params["container"] != "web" || got[0].Params["event"] != "container_image_changed" {
		t.Fatalf("container incident: %+v", got)
	}
	cat, err := i18n.Load(locales.FS)
	if err != nil {
		t.Fatal(err)
	}
	if text := (Words{Catalog: cat}).Text("en", got[0]); text != "the container web on the host web-01 started from a new image 4 min earlier" {
		t.Errorf("text: %q", text)
	}
	other := addIncident(t, d, "check:7", "wiki", "", opening, time.Time{})
	n := 0
	for _, c := range f.Find(ctx, Opening{ID: other, Root: "check:7", OpenedAt: opening}) {
		if c.Kind == Event {
			n++
		}
	}
	if n != 2 {
		t.Errorf("an incident of the host sees %d container events, want 2", n)
	}
}

// TestRatingsPerAuthor (spec 090, FR-012): the rules and the model are rated apart; the rating of
// what is shown first is the model's once it has one.
func TestRatingsPerAuthor(t *testing.T) {
	d := openDB(t)
	s := &Store{DB: d, Clock: clock.NewFake(opening)}
	id := addIncident(t, d, "check:7", "wiki", "", opening, time.Time{})
	if err := s.Rate(ctx, id, Rating{Of: OfRules, Verdict: "up", Source: "rules", RatedBy: "ana", RatedAt: opening}); err != nil {
		t.Fatal(err)
	}
	if r, err := s.Rating(ctx, id); err != nil || r.Of != OfRules {
		t.Fatalf("first: %+v %v", r, err)
	}
	if err := s.Rate(ctx, id, Rating{Of: OfModel, Verdict: "down", Source: "fake-1", RatedBy: "alex", RatedAt: opening}); err != nil {
		t.Fatal(err)
	}
	all, err := s.Ratings(ctx, id)
	if err != nil || len(all) != 2 || all[OfRules].Verdict != "up" || all[OfModel].Verdict != "down" || all[OfModel].Source != "fake-1" {
		t.Fatalf("ratings %+v %v", all, err)
	}
	if r, _ := s.Rating(ctx, id); r.Of != OfModel {
		t.Errorf("shown first: %+v", r)
	}
}

// TestModelAnswer (spec 090): the cited answer is kept whole, its summary as the model's text, and
// a skipped mark from before is cleared.
func TestModelAnswer(t *testing.T) {
	d := openDB(t)
	s := &Store{DB: d, Clock: clock.NewFake(opening)}
	id := addIncident(t, d, "check:7", "wiki", "", opening, time.Time{})
	if err := s.Save(ctx, Cause{IncidentID: id, FoundAt: opening}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetModelSkipped(ctx, id, "bad_answer"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetModelAnswer(ctx, id, "The disk filled.", []byte(`{"summary":"The disk filled."}`), "fake-1"); err != nil {
		t.Fatal(err)
	}
	c, err := s.Get(ctx, id)
	if err != nil || c.ModelText == nil || *c.ModelText != "The disk filled." || c.ModelSkipped != nil || string(c.ModelAnswer) != `{"summary":"The disk filled."}` {
		t.Fatalf("cause %+v %v", c, err)
	}
	if err := s.SetModelAnswer(ctx, 999, "x", nil, "m"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown incident: %v", err)
	}
}

// On a busy host, other containers' events newer than this container's own do not fill the ten
// rows read: the container's own event is still found (review of spec 081, finding 2).
func TestContainerEventFoundOnABusyHost(t *testing.T) {
	d := openDB(t)
	err := d.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO hosts (name, address, created_at, updated_at) VALUES ('web-01', '192.0.2.1', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`); err != nil {
			return err
		}
		add := func(kind, key, detail string, ago time.Duration) error {
			_, err := tx.ExecContext(ctx, `INSERT INTO host_events (host_id, at, kind, dedupe, detail, recorded_at)
				SELECT id, ?, ?, ?, ?, ? FROM hosts WHERE name = 'web-01'`,
				db.FormatTime(opening.Add(-ago)), kind, key, detail, db.FormatTime(opening))
			return err
		}
		if err := add("container_image_changed", "own", `{"container":"web","image":"nginx:2"}`, 40*time.Minute); err != nil {
			return err
		}
		for i := 0; i < 12; i++ {
			if err := add("container_exited", fmt.Sprintf("o%d", i), fmt.Sprintf(`{"container":"job-%d","exit_code":"1"}`, i), time.Duration(i+1)*time.Minute); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	graph := func() []inventory.Node {
		return append(labGraph(),
			inventory.Node{Key: "docker:web-01", Parents: []string{"host:web-01"}, Host: "web-01"},
			inventory.Node{Key: "container:web-01/web", Parents: []string{"docker:web-01"}, Host: "web-01", Quiet: true},
			inventory.Node{Key: "threshold:9/abc", Parents: []string{"container:web-01/web", "host:web-01"}, Host: "web-01", Quiet: true})
	}
	f := &Finder{DB: d, Graph: graph}
	self := addIncident(t, d, "threshold:9/abc", "web", "", opening, time.Time{})
	got := f.Find(ctx, Opening{ID: self, Root: "threshold:9/abc", OpenedAt: opening})
	if len(got) != 1 || got[0].Params["container"] != "web" || got[0].Params["event"] != "container_image_changed" {
		t.Fatalf("the container's own event behind twelve others: %+v", got)
	}
}

// A hypervisor that restarts takes its guests down: their incidents alone are five candidates. The
// machine's own restart is still found, and ranks before them.
func TestRestartIsNotCutByNearbyIncidents(t *testing.T) {
	d := openDB(t)
	nodes := []inventory.Node{
		{Key: "host:pve2", Name: "pve2"},
		{Key: "agent:pve2", Name: "pve2 agent", Parents: []string{"host:pve2"}},
		{Key: "threshold:27/abc", Name: "pve2 kernel", Parents: []string{"host:pve2"}},
	}
	addIncident(t, d, "agent:pve2", "pve2", "@agent_silent", opening.Add(-150*time.Second), time.Time{})
	for i, guest := range []string{"vm-a", "vm-b", "vm-c", "vm-d", "vm-e"} {
		nodes = append(nodes, inventory.Node{Key: "host:" + guest, Name: guest, Parents: []string{"host:pve2"}})
		addIncident(t, d, "host:"+guest, guest, "@ping_no_reply", opening.Add(-time.Duration(120+i)*time.Second), time.Time{})
	}
	err := d.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO hosts (name, address, created_at, updated_at) VALUES ('pve2', '192.0.2.2', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`); err != nil {
			return err
		}
		for _, e := range []struct {
			kind, key, detail string
			ago               time.Duration
		}{
			{"reboot", "r1", `{"shutdown":"clean"}`, time.Minute},
			{"port_closed", "p1", `{"proto":"tcp","port":"8006"}`, 30 * time.Second}, // not a machine event: no seat kept
		} {
			if _, err := tx.ExecContext(ctx, `INSERT INTO host_events (host_id, at, kind, dedupe, detail, recorded_at)
				SELECT id, ?, ?, ?, ?, ? FROM hosts WHERE name = 'pve2'`,
				db.FormatTime(opening.Add(-e.ago)), e.kind, e.key, e.detail, db.FormatTime(opening)); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	self := addIncident(t, d, "threshold:27/abc", "pve2 kernel", "", opening, time.Time{})
	f := &Finder{DB: d, Graph: func() []inventory.Node { return nodes }}
	got := f.Find(ctx, Opening{ID: self, Root: "threshold:27/abc", OpenedAt: opening})
	if len(got) != MaxCandidates || got[0].Kind != Event || got[0].Params["event"] != "reboot" || got[0].Params["shutdown"] != "clean" {
		t.Fatalf("got %q, want the restart first", kinds(got))
	}
	for _, c := range got[1:] {
		if c.Kind != Nearby {
			t.Fatalf("got %q, want the nearby incidents after the restart", kinds(got))
		}
	}
}
