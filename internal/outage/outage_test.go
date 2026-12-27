// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package outage

import (
	"context"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"

	"github.com/rbferreira/epiak/internal/absence"
	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/query"
	"github.com/rbferreira/epiak/internal/store"
)

var ctx = context.Background()

// The case of 2026-12-26 with invented names: Epiak last alive at 17:38, back at 17:48.
var (
	stop = time.Date(2026, 12, 26, 20, 38, 33, 0, time.UTC)
	back = time.Date(2026, 12, 26, 20, 48, 22, 0, time.UTC)
	old  = stop.Add(-7 * 24 * time.Hour)
)

type env struct {
	t   *testing.T
	s   *Service
	tsd *store.Store
	clk *clock.Fake
}

func newEnv(t *testing.T, hosts ...string) *env {
	t.Helper()
	d, err := db.Open(ctx, filepath.Join(t.TempDir(), "epiak.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	clk := clock.NewFake(back)
	inv := inventory.New(d, clk, nil)
	for _, h := range hosts {
		if _, err := inv.CreateHost(ctx, inventory.Host{Name: h, Address: h + ".example.com"}, false); err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	tsd, err := store.Open(store.Config{RawDir: filepath.Join(dir, "tsdb"), ArchiveDir: filepath.Join(dir, "rollups"), Clock: clk})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tsd.Close() })
	q := query.New(tsd.Queryable(), func(context.Context) (query.Limits, error) {
		return query.Limits{Timeout: time.Minute, MaxSamples: 1_000_000, Concurrency: 2}, nil
	}, slog.New(slog.DiscardHandler))
	return &env{t: t, tsd: tsd, clk: clk, s: &Service{DB: d, Query: q, Clock: clk, Log: slog.New(slog.DiscardHandler)}}
}

// say stores one sample of a series at a moment.
func (e *env) say(at time.Time, name, host string, v float64, kv ...string) {
	e.t.Helper()
	app := e.tsd.Appender(ctx)
	if _, err := app.Append(0, labels.FromStrings(append([]string{"__name__", name, "host", host}, kv...)...), at.UnixMilli(), v); err != nil {
		e.t.Fatal(err)
	}
	if err := app.Commit(); err != nil {
		e.t.Fatal(err)
	}
}

// agent is what a host's agent says at a moment: when it started, and whether it stopped cleanly
// ("clean", "unclean", or "" for a container's, which cannot tell).
func (e *env) agent(at time.Time, host string, boot time.Time, how string) {
	e.say(at, "node_boot_time_seconds", host, float64(boot.Unix()))
	if how != "" {
		e.say(at, "epiak_last_shutdown_clean", host, map[string]float64{"clean": 1}[how])
	}
}

// guest is what the cluster says of a guest at a moment; it is stopped when boot is zero.
func (e *env) guest(at time.Time, host, node string, boot time.Time) {
	up := 0.0
	if !boot.IsZero() {
		up = at.Sub(boot).Seconds()
	}
	e.say(at, "pve_uptime_seconds", host, up, "id", "lxc/"+host, "cluster", "lab")
	e.say(at, "pve_guest_info", host, 1, "id", "lxc/"+host, "cluster", "lab", "node", node)
}

func (e *env) node(at time.Time, host string) {
	e.say(at, "pve_node_info", host, 1, "id", "node/"+host, "cluster", "lab", "name", host)
}

func (e *env) look(at time.Time) []Outage {
	e.t.Helper()
	e.clk.Advance(at.Sub(e.clk.Now()))
	if err := e.s.Look(ctx); err != nil {
		e.t.Fatal(err)
	}
	list, err := List(ctx, e.s.DB, old, at, 10)
	if err != nil {
		e.t.Fatal(err)
	}
	return list
}

// words writes an outage's hosts one by one: "web1 on pve1 unclean 17:46".
func words(o Outage) string {
	var out []string
	for _, h := range o.Hosts {
		w := h.Host
		if h.Machine != "" {
			w += " on " + h.Machine
		}
		if h.Unclean {
			w += " unclean"
		}
		if h.BackAt == nil {
			w += " out"
		} else {
			w += " " + h.BackAt.Format("15:04")
		}
		out = append(out, w)
	}
	return strings.Join(out, "; ")
}

func (e *env) watch() {
	e.t.Helper()
	if err := e.s.Watch(ctx, stop, back); err != nil {
		e.t.Fatal(err)
	}
}

func TestThePowerCutOf20261226(t *testing.T) {
	e := newEnv(t, "pve1", "pve2", "vm1", "ct1", "ct2", "pi1", "pi2", "desk", "laptop", "lab")
	before := stop.Add(-20 * time.Second)
	for _, h := range []string{"pve1", "pve2"} {
		e.agent(before, h, old, "clean")
		e.node(before, h)
	}
	e.agent(before, "vm1", old, "clean")
	e.guest(before, "vm1", "pve1", old)
	e.agent(before, "ct1", old, "")
	e.guest(before, "ct1", "pve1", old)
	e.guest(before, "ct2", "pve2", old) // no agent: only the cluster knows it
	e.guest(before, "lab", "pve2", old) // does not start at boot
	for _, h := range []string{"pi1", "pi2", "desk", "laptop"} {
		e.agent(before, h, old, "clean")
	}
	e.watch()

	// Twenty seconds after the return only one machine has said anything: no outage yet.
	at := func(d time.Duration) time.Time { return back.Add(d) }
	e.agent(at(15*time.Second), "pve2", stop.Add(6*time.Minute), "unclean")
	if got := e.look(at(20 * time.Second)); len(got) != 0 {
		t.Fatalf("one machine made an outage: %s", words(got[0]))
	}
	// A minute later the rest is up. The container's agent reads its node's start; the cluster its own.
	now := at(time.Minute)
	e.agent(now, "pve1", stop.Add(5*time.Minute), "unclean")
	e.agent(now, "vm1", stop.Add(8*time.Minute), "unclean")
	e.guest(now, "vm1", "pve1", stop.Add(8*time.Minute))
	e.agent(now, "ct1", stop.Add(5*time.Minute), "")
	e.guest(now, "ct1", "pve1", stop.Add(7*time.Minute))
	e.guest(now, "ct2", "pve2", stop.Add(9*time.Minute))
	e.guest(now, "lab", "pve2", time.Time{})
	e.agent(now, "pi1", stop.Add(3*time.Minute), "unclean")
	got := e.look(at(70 * time.Second))
	want := "pi1 unclean 20:41; pve1 unclean 20:43; pve2 unclean 20:44; desk out; laptop out; pi2 out; " +
		"ct1 on pve1 20:45; vm1 on pve1 unclean 20:46; ct2 on pve2 20:47; lab on pve2 out"
	if len(got) != 1 || words(got[0]) != want || !got[0].StartedAt.Equal(stop) || !got[0].EndedAt.Equal(back) {
		t.Fatalf("outage: %+v\n%s\nwant\n%s", got, words(got[0]), want)
	}
	if c := e.s.Current(); c == nil || c.HostsBack != 6 || strings.Join(c.Machines, " ") != "pi1 pve1 pve2" {
		t.Errorf("current: %+v", c)
	}

	// The laptop's agent connects again: it was on its battery and never stopped, so it is not in it.
	e.agent(at(90*time.Second), "laptop", old, "clean")
	if got = e.look(at(100 * time.Second)); strings.Contains(words(got[0]), "laptop") {
		t.Errorf("the laptop stayed on: %s", words(got[0]))
	}
	for host, covered := range map[string]bool{"pve1": true, "desk": true, "pi2": true, "laptop": false, "other": false} {
		if e.s.Covers(host, e.clk.Now()) != covered {
			t.Errorf("%s covered: %v", host, !covered)
		}
	}

	// The desktop is turned on at minute 19.
	e.agent(at(20*time.Minute), "desk", at(19*time.Minute), "unclean")
	if got = e.look(at(20*time.Minute + 5*time.Second)); !strings.Contains(words(got[0]), "desk unclean 21:07") {
		t.Errorf("the desktop: %s", words(got[0]))
	}
	if !e.s.Covers("desk", e.clk.Now()) {
		t.Error("the desktop's return is not covered")
	}

	// Epiak restarts for a release: what was kept still answers.
	s := &Service{DB: e.s.DB, Query: e.s.Query, Clock: e.clk, Log: e.s.Log}
	if err := s.Load(ctx); err != nil || !s.Covers("pve1", e.clk.Now()) || s.Current() != nil {
		t.Errorf("after a restart: %v covers %v current %+v", err, s.Covers("pve1", e.clk.Now()), s.Current())
	}

	// pve1 restarts again at minute 40: the outage keeps its time and no longer covers it.
	e.agent(at(42*time.Minute), "pve1", at(40*time.Minute), "unclean")
	if got = e.look(at(42*time.Minute + 5*time.Second)); !strings.Contains(words(got[0]), "pve1 unclean 20:43") {
		t.Errorf("pve1 again: %s", words(got[0]))
	}
	if e.s.Covers("pve1", e.clk.Now()) || !e.s.Covers("desk", e.clk.Now()) {
		t.Error("a second restart is covered, or the desktop is not any more")
	}

	// The next day pi2 is back.
	day := at(20 * time.Hour)
	e.agent(day, "pi2", day.Add(-time.Minute), "unclean")
	e.clk.Advance(day.Sub(e.clk.Now()))
	if !e.s.due() {
		t.Error("nobody looks for pi2 any more")
	}
	if got = e.look(day); !strings.Contains(words(got[0]), "pi2 unclean 16:47") {
		t.Errorf("pi2: %s", words(got[0]))
	}
}

// One node that crashes takes its guests down with it: every one restarted without a clean shutdown,
// and it is one machine.
func TestOneNodeIsOneMachine(t *testing.T) {
	e := newEnv(t, "pve1", "vm1", "vm2", "pve2", "vm3")
	before := stop.Add(-20 * time.Second)
	for h, node := range map[string]string{"vm1": "pve1", "vm2": "pve1", "vm3": "pve2"} {
		e.agent(before, h, old, "clean")
		e.guest(before, h, node, old)
	}
	for _, h := range []string{"pve1", "pve2"} {
		e.agent(before, h, old, "clean")
		e.node(before, h)
	}
	e.watch()
	now := back.Add(time.Minute)
	for _, h := range []string{"pve1", "vm1", "vm2"} {
		e.agent(now, h, stop.Add(5*time.Minute), "unclean")
	}
	// On the other node, which stayed on, a guest was killed and started again.
	e.agent(now, "pve2", old, "unclean")
	e.agent(now, "vm3", stop.Add(5*time.Minute), "unclean")
	if got := e.look(back.Add(70 * time.Second)); len(got) != 0 {
		t.Errorf("one machine made an outage: %s", words(got[0]))
	}
}

// Power that comes back for two minutes and goes again is one outage, from the first stop.
func TestPowerThatComesAndGoesIsOneOutage(t *testing.T) {
	e := newEnv(t, "pve1", "pi1", "pi2")
	first := stop.Add(-6 * time.Minute)
	for _, h := range []string{"pve1", "pi1", "pi2"} {
		e.agent(first.Add(-20*time.Second), h, old, "clean")
	}
	if err := absence.Record(ctx, e.s.DB, absence.Absence{Start: first, End: stop.Add(-2 * time.Minute), How: absence.Unclean}); err != nil {
		t.Fatal(err)
	}
	e.watch()
	now := back.Add(time.Minute)
	e.agent(now, "pve1", stop.Add(5*time.Minute), "unclean")
	e.agent(now, "pi1", stop.Add(5*time.Minute), "unclean")
	got := e.look(back.Add(70 * time.Second))
	if len(got) != 1 || !got[0].StartedAt.Equal(first) || words(got[0]) != "pi1 unclean 20:43; pve1 unclean 20:43; pi2 out" {
		t.Errorf("outages: %+v", got)
	}
}

// A host that is removed leaves the outage; one that is renamed keeps its place.
func TestTheHostsOfAnOutageFollowTheInventory(t *testing.T) {
	e := newEnv(t, "pi1", "pi2", "pi3")
	for _, h := range []string{"pi1", "pi2", "pi3"} {
		e.agent(stop.Add(-20*time.Second), h, old, "clean")
		e.agent(back.Add(time.Minute), h, stop.Add(5*time.Minute), "unclean")
	}
	e.watch()
	e.look(back.Add(70 * time.Second))
	for _, q := range []string{`UPDATE hosts SET name = 'new' WHERE name = 'pi1'`, `DELETE FROM hosts WHERE name = 'pi2'`} {
		if err := e.s.exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	got := e.look(back.Add(3 * time.Hour))
	names := []string{}
	for _, h := range got[0].Hosts {
		names = append(names, h.Host)
	}
	if !slices.Equal(names, []string{"new", "pi3"}) {
		t.Errorf("hosts: %v", names)
	}
}
