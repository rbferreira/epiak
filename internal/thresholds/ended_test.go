// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package thresholds

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/incident"
	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/packages"
	"github.com/rbferreira/epiak/internal/query"
	"github.com/rbferreira/epiak/internal/store"
)

// failedService is the set-up of the tests below: a unit_failed rule whose series are "failed", whose
// remnants (the source reported since, without them) are "remnant" and whose proof that the source
// could answer is "proof". The service has failed for a minute and its incident is open.
func failedService(t *testing.T, abs Absence) (*Evaluator, *fakeQuery, *fakeEngine, *clock.Fake, map[string]string) {
	t.Helper()
	ev, q, eng, clk := newEnv(t)
	if err := ev.Store.Define(ctx, Definition{Package: "linux", Name: "unit_failed", Expr: "failed", Op: ">", Value: 0,
		ForS: 60, Severity: inventory.High}); err != nil {
		t.Fatal(err)
	}
	ev.Describe = func(string, string) []string { return []string{"unit"} }
	ev.PackageOf = func(context.Context) map[string][]string { return map[string][]string{"web1": {"linux"}} }
	ev.Absent = func(string, string) Absence { return abs }
	labels := map[string]string{"host": "web1", "unit": "chronyd.service"}
	q.set("failed", query.Sample{Labels: labels, Value: 1})
	step(ev, clk, 90*time.Second)
	if eng.state(Key(3, labels)) != "failing" {
		t.Fatalf("not failing: %v", eng.reports)
	}
	return ev, q, eng, clk, labels
}

func failingReports(eng *fakeEngine, key string) int {
	n := 0
	for _, r := range eng.reports {
		if r.key == key && r.failing {
			n++
		}
	}
	return n
}

// A series that exists only while its condition holds (a failed service) is not "missing data" when
// its source keeps reporting without it: the condition ended, and the incident closes as
// recovered, after two evaluations in a row. When the source went quiet nothing says it ended
// (issue 326).
func TestASeriesThatEndsWithItsConditionRecovers(t *testing.T) {
	host := map[string]string{"host": "web1", "instance": "web1", "job": "node", "unit": "chronyd.service"}
	other := map[string]string{"host": "web2", "instance": "web2", "job": "node", "unit": "chronyd.service"}
	both := Absence{EndedWhen: "remnant", EndedProof: "proof"}
	for _, c := range []struct {
		name           string
		absent         Absence
		failed         bool           // the look-back still shows the series
		remnant, proof []query.Sample // what the two queries return
		want           string         // the resolution it is forgotten with after the wait, "" for recovered by the rounds
	}{
		{"the host reports and the series is gone", both, true,
			[]query.Sample{{Labels: host}}, []query.Sample{{Labels: host}}, incident.Recovered},
		{"the same, gone from the look-back too", both, false,
			[]query.Sample{{Labels: host}}, []query.Sample{{Labels: host}}, incident.Recovered},
		{"back after an outage longer than the look-back: no remnant left, and the host reports", both, false,
			nil, []query.Sample{{Labels: host}}, incident.Recovered},
		{"the host is silent: only the wait, then no data", both, false, nil, nil, incident.NoData},
		{"another host reports: it says nothing of this one", both, false,
			[]query.Sample{{Labels: other}}, []query.Sample{{Labels: other}}, incident.NoData},
		{"the source could not answer: a remnant, but not proof", both, false,
			[]query.Sample{{Labels: host}}, nil, incident.NoData},
		{"a package without the flag keeps no data", Absence{}, false,
			[]query.Sample{{Labels: host}}, []query.Sample{{Labels: host}}, incident.NoData},
		{"an occurrence is not ended by it, even with both set", Absence{Occurrence: true, EndedWhen: "remnant", EndedProof: "proof"}, false,
			[]query.Sample{{Labels: host}}, []query.Sample{{Labels: host}}, incident.NoData},
	} {
		t.Run(c.name, func(t *testing.T) {
			ev, q, eng, clk, labels := failedService(t, c.absent)
			key := Key(3, labels)
			if c.failed {
				q.set("failed", query.Sample{Labels: labels, Value: 1})
			} else {
				q.set("failed")
			}
			q.set("remnant", c.remnant...)
			q.set("proof", c.proof...)
			step(ev, clk, 30*time.Second) // the first evaluation that sees it
			if _, gone := eng.forgot[key]; gone {
				t.Fatalf("closed at the first evaluation: %v", eng.forgot)
			}
			step(ev, clk, 30*time.Second) // the second
			if c.want == incident.Recovered {
				if eng.forgot[key] != incident.Recovered {
					t.Fatalf("not recovered at the second evaluation: %v", eng.forgot)
				}
				return
			}
			step(ev, clk, 90*time.Second)
			if eng.forgot[key] != c.want {
				t.Errorf("after the wait: %q, want %q", eng.forgot[key], c.want)
			}
		})
	}
}

// One evaluation that sees a series as ended may be a view that is only half there; a service
// that is still failing shows again, and nothing has closed.
func TestOneEvaluationDoesNotCloseAndAReturnResets(t *testing.T) {
	ev, q, eng, clk, labels := failedService(t, Absence{EndedWhen: "remnant", EndedProof: "proof"})
	key := Key(3, labels)
	id := query.Sample{Labels: map[string]string{"host": "web1", "instance": "web1", "job": "node", "unit": "chronyd.service"}}
	for range 3 {
		q.set("remnant", id)
		q.set("proof", id)
		step(ev, clk, 30*time.Second) // seen as ended once...
		q.set("remnant")              // ...and complete again: still failing
		step(ev, clk, 30*time.Second)
	}
	if _, gone := eng.forgot[key]; gone {
		t.Fatalf("closed on single evaluations: %v", eng.forgot)
	}
}

// After the close the last failed sample is still in the look-back. However the companion flips
// meanwhile (could not answer, then answered again), the remnant opens nothing.
func TestARemnantAfterTheCloseOpensNothing(t *testing.T) {
	ev, q, eng, clk, labels := failedService(t, Absence{EndedWhen: "remnant", EndedProof: "proof"})
	key := Key(3, labels)
	id := query.Sample{Labels: map[string]string{"host": "web1", "instance": "web1", "job": "node", "unit": "chronyd.service"}}
	q.set("remnant", id) // the look-back still returns the failed sample, as a remnant
	q.set("proof", id)
	step(ev, clk, 60*time.Second)
	if eng.forgot[key] != incident.Recovered {
		t.Fatalf("not recovered: %v", eng.forgot)
	}
	reports := failingReports(eng, key)
	q.set("proof") // systemd could not be asked
	step(ev, clk, 90*time.Second)
	q.set("proof", id) // and answers again
	step(ev, clk, 90*time.Second)
	if n := failingReports(eng, key); n != reports {
		t.Errorf("the remnant reported %d times more", n-reports)
	}
}

// A series that vanishes before its delay elapsed never opened anything: it closes nothing, and
// no incident and no resolved message come of it.
func TestAPendingSeriesThatEndsOpensNothing(t *testing.T) {
	ev, q, eng, clk := newEnv(t)
	if err := ev.Store.Define(ctx, Definition{Package: "linux", Name: "unit_failed", Expr: "failed", Op: ">", Value: 0,
		ForS: 300, Severity: inventory.High}); err != nil {
		t.Fatal(err)
	}
	ev.Describe = func(string, string) []string { return []string{"unit"} }
	ev.PackageOf = func(context.Context) map[string][]string { return map[string][]string{"web1": {"linux"}} }
	ev.Absent = func(string, string) Absence { return Absence{EndedWhen: "remnant", EndedProof: "proof"} }
	labels := map[string]string{"host": "web1", "unit": "chronyd.service"}
	id := query.Sample{Labels: map[string]string{"host": "web1", "instance": "web1", "job": "node", "unit": "chronyd.service"}}
	q.set("failed", query.Sample{Labels: labels, Value: 1})
	step(ev, clk, 60*time.Second) // pending, not yet failing
	q.set("remnant", id)
	q.set("proof", id)
	step(ev, clk, 120*time.Second)
	key := Key(3, labels)
	if n := failingReports(eng, key); n != 0 {
		t.Errorf("reported failing %d times: %v", n, eng.reports)
	}
	if r, gone := eng.forgot[key]; gone && r != incident.Recovered {
		t.Errorf("forgotten as %q", r)
	}
	if _, ok := ev.series[key]; ok {
		t.Error("still remembered")
	}
}

// A value-based threshold (CPU, disk) has no EndedWhen: it recovers through its margin as before and
// is never forgotten while its series is there; a failed EndedWhen query ends nothing.
func TestEndedWhenLeavesOtherThresholdsAlone(t *testing.T) {
	ev, q, eng, clk := newEnv(t)
	if err := ev.Store.Define(ctx, Definition{Package: "linux", Name: "cpu_busy", Expr: "cpu", Op: ">", Unit: Percent,
		Value: 95, ForS: 60, Severity: inventory.Medium}); err != nil {
		t.Fatal(err)
	}
	ev.Absent = func(string, string) Absence { return Absence{} }
	ev.PackageOf = func(context.Context) map[string][]string { return map[string][]string{"web1": {"linux"}} }
	cpu := map[string]string{"host": "web1"}
	key := Key(3, cpu)
	q.set("cpu", query.Sample{Labels: cpu, Value: 99})
	step(ev, clk, 90*time.Second)
	q.set("cpu", query.Sample{Labels: cpu, Value: 10})
	q.set("remnant", query.Sample{Labels: map[string]string{"host": "web1"}}) // never asked for
	step(ev, clk, 30*time.Second)
	if eng.state(key) != "ok" {
		t.Errorf("did not recover by value: %v", eng.reports)
	}
	if _, gone := eng.forgot[key]; gone {
		t.Errorf("forgotten: %v", eng.forgot)
	}
}

type errQuery struct{ fakeQuery }

func (e *errQuery) Vector(c context.Context, expr string, ts time.Time) ([]query.Sample, error) {
	if expr == "remnant" {
		return nil, io.ErrUnexpectedEOF
	}
	return e.fakeQuery.Vector(c, expr, ts)
}

func TestAFailedEndedQueryEndsNothing(t *testing.T) {
	ev, q, eng, clk := newEnv(t)
	if err := ev.Store.Define(ctx, Definition{Package: "linux", Name: "unit_failed", Expr: "failed", Op: ">", Value: 0,
		ForS: 60, Severity: inventory.High}); err != nil {
		t.Fatal(err)
	}
	ev.Query = &errQuery{fakeQuery{values: q.values}}
	ev.Describe = func(string, string) []string { return []string{"unit"} }
	ev.PackageOf = func(context.Context) map[string][]string { return map[string][]string{"web1": {"linux"}} }
	ev.Absent = func(string, string) Absence { return Absence{EndedWhen: "remnant", EndedProof: "proof"} }
	l := map[string]string{"host": "web1", "unit": "chronyd.service"}
	q.set("failed", query.Sample{Labels: l, Value: 1})
	step(ev, clk, 90*time.Second)
	q.set("failed")
	step(ev, clk, 120*time.Second)
	if r, gone := eng.forgot[Key(3, l)]; gone && r == incident.Recovered {
		t.Errorf("a query that failed closed it: %v", eng.forgot)
	}
}

// The package's own expressions against the real query engine and stored samples laid out as an
// agent writes them: one request per round, every series of it at the same timestamp, committed
// together; the server sets job, instance and host. A failed unit has a series only while it is
// failed.
func TestTheLinuxPackagesEndedWhenAgainstRealSamples(t *testing.T) {
	set, err := packages.Load(query.Parse)
	if err != nil {
		t.Fatal(err)
	}
	var th packages.Threshold
	for _, x := range set.Get(packages.Linux).Thresholds {
		if x.Name == "unit_failed" {
			th = x
		}
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	dir := t.TempDir()
	st, err := store.Open(store.Config{RawDir: dir + "/raw", ArchiveDir: dir + "/rollups", Log: log})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	q := query.New(st.Queryable(), func(context.Context) (query.Limits, error) {
		return query.Limits{Timeout: 10 * time.Second, MaxSamples: 1_000_000, Concurrency: 2}, nil
	}, log)
	base := time.Now().Add(-time.Hour).Truncate(time.Minute)
	at := func(s int) time.Time { return base.Add(time.Duration(s) * time.Second) }
	put := func(s int, v float64, name, host string, kv ...string) {
		t.Helper()
		app := st.Appender(ctx)
		l := labels.FromStrings(append([]string{"__name__", name, "job", "node", "instance", host, "host", host}, kv...)...)
		if _, err := app.Append(0, l, at(s).UnixMilli(), v); err != nil {
			t.Fatal(err)
		}
		if err := app.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	const up, failed = "epiak_systemd_up", "epiak_systemd_unit_failed"
	unit := []string{"unit", "chronyd.service"}
	// web1: the service fails at 0 and is started at 90 s; systemd answers every 30 s throughout, and
	// at 150 s could not be asked once. web2: the host goes quiet after 60 s. web3: systemd could not
	// be asked from 90 s. web4: a second, older systemd_up series for the same host (an upgrade that
	// changed a label while both are in the look-back).
	for s := 0; s <= 300; s += 30 {
		v1 := 1.0
		if s == 150 {
			v1 = 0
		}
		put(s, v1, up, "web1")
		if s < 90 {
			put(s, 1, failed, "web1", unit...)
		}
		if s <= 60 {
			put(s, 1, up, "web2")
			put(s, 1, failed, "web2", unit...)
		}
		v3 := 1.0
		if s >= 90 {
			v3 = 0
		}
		put(s, v3, up, "web3")
		if s < 90 {
			put(s, 1, failed, "web3", unit...)
		}
	}
	// The same host again under another instance label, in the look-back.
	put(100, 1, up, "web1", "extra", "old")
	vec := func(expr string, s int) map[string]bool {
		t.Helper()
		out, err := q.Vector(ctx, expr, at(s))
		if err != nil {
			t.Fatalf("%s: %v", expr, err)
		}
		m := map[string]bool{}
		for _, smp := range out {
			m[smp.Labels["host"]+"/"+smp.Labels["unit"]] = true
		}
		return m
	}
	if got := vec(th.EndedWhen, 60); len(got) != 0 {
		t.Errorf("while the service is still failing: %v", got)
	}
	if got := vec(th.EndedWhen, 89); len(got) != 0 {
		t.Errorf("the push before it was started: %v", got)
	}
	got := vec(th.EndedWhen, 120)
	if !got["web1/chronyd.service"] {
		t.Errorf("web1 reported without the unit (and a second companion series on its host must not break it): %v", got)
	}
	if got["web2/chronyd.service"] {
		t.Errorf("web2 is silent, there is nothing newer: %v", got)
	}
	if !got["web3/chronyd.service"] {
		t.Errorf("web3's remnant is a remnant whatever the companion says: %v", got)
	}
	if proof := vec(th.EndedProof, 120); !proof["web1/"] || proof["web3/"] {
		t.Errorf("proof at 120 s: %v", proof)
	}
	if proof := vec(th.EndedProof, 150); proof["web1/"] { // could not be asked at 150 s
		t.Errorf("proof when systemd could not be asked: %v", proof)
	}
	// And through the evaluator with the real expressions: the close takes two evaluations after the
	// first push without the unit, and the remnant opens nothing when the companion flips later.
	clk := clock.NewFake(at(0))
	eng := &fakeEngine{nodes: map[string]inventory.Node{}, forgot: map[string]string{}}
	ev, _, _, _ := newEnv(t)
	ev.Query, ev.Engine, ev.Clock, ev.Log = q, eng, clk, log
	ev.Describe = func(string, string) []string { return []string{"unit"} }
	ev.PackageOf = func(context.Context) map[string][]string {
		return map[string][]string{"web1": {"linux"}, "web2": {"linux"}, "web3": {"linux"}}
	}
	ev.Absent = func(string, string) Absence {
		return Absence{Resolution: th.Missing, HeldWhile: th.HeldWhile, EndedWhen: th.EndedWhen, EndedProof: th.EndedProof}
	}
	if err := ev.Store.Define(ctx, Definition{Package: "linux", Name: "unit_failed", Expr: th.Expr, Op: th.Op, Value: th.Value,
		ForS: th.ForS, Severity: th.Severity}); err != nil {
		t.Fatal(err)
	}
	keyOf := func(host string) string {
		return Key(3, map[string]string{"__name__": failed, "host": host, "job": "node", "instance": host, "unit": "chronyd.service"})
	}
	for range 3 { // 0, 30 and 60 s: the services have failed for a minute
		ev.Once(ctx)
		clk.Advance(30 * time.Second)
	}
	if eng.state(keyOf("web1")) != "failing" {
		t.Fatalf("not failing: %v", eng.reports)
	}
	ev.Once(ctx) // 90 s: the first push without the unit
	if _, gone := eng.forgot[keyOf("web1")]; gone {
		t.Fatalf("closed on the first evaluation: %v", eng.forgot)
	}
	clk.Advance(30 * time.Second)
	ev.Once(ctx) // 120 s
	if eng.forgot[keyOf("web1")] != incident.Recovered {
		t.Errorf("web1: %v", eng.forgot)
	}
	reports := failingReports(eng, keyOf("web1"))
	for range 4 { // 150 s, with systemd unable to answer, to 270 s: the remnant is in the look-back
		clk.Advance(30 * time.Second)
		ev.Once(ctx)
	}
	if n := failingReports(eng, keyOf("web1")); n != reports {
		t.Errorf("the remnant reported failing %d more times", n-reports)
	}
	for _, host := range []string{"web2", "web3"} {
		if r, gone := eng.forgot[keyOf(host)]; gone && r == incident.Recovered {
			t.Errorf("%s closed as recovered", host)
		}
	}
}
