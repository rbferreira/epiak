// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package statuspages

import (
	"context"
	"errors"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/incident"
	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/query"
)

var ctx = context.Background()

func newStore(t *testing.T) (*Store, *db.DB, *clock.Fake) {
	t.Helper()
	d, err := db.Open(ctx, filepath.Join(t.TempDir(), "epiak.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	clk := clock.NewFake(time.Date(2026, 11, 15, 12, 30, 0, 0, time.UTC))
	return New(d, clk), d, clk
}

func one(name string) Input {
	return Input{Name: name, Entries: []Entry{{Kind: KindHost, Ref: "h1", DisplayName: "Site"}}}
}

func TestSecretLifecycle(t *testing.T) {
	s, _, _ := newStore(t)
	p, secret, err := s.Create(ctx, one("A"), "admin", true)
	if err != nil || secret == "" || !p.Linked {
		t.Fatalf("create: %+v %v", p, err)
	}
	if got, err := s.BySecret(ctx, secret); err != nil || got.ID != p.ID || len(got.Entries) != 1 {
		t.Fatalf("by secret: %+v %v", got, err)
	}
	for _, bad := range []string{"", "nope", strings.Repeat("x", 500)} {
		if _, err := s.BySecret(ctx, bad); !errors.Is(err, ErrNotFound) {
			t.Errorf("%q: %v", bad, err)
		}
	}
	_, next, err := s.Rotate(ctx, p.ID)
	if err != nil || next == secret {
		t.Fatalf("rotate: %v", err)
	}
	if _, err := s.BySecret(ctx, secret); !errors.Is(err, ErrNotFound) {
		t.Errorf("old secret after rotate: %v", err)
	}
	if _, err := s.Revoke(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.BySecret(ctx, next); !errors.Is(err, ErrNotFound) {
		t.Errorf("revoked: %v", err)
	}
	if _, err := s.Revoke(ctx, p.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("second revoke: %v", err)
	}
}

func TestRules(t *testing.T) {
	s, _, clk := newStore(t)
	open := one("A")
	open.Open = true
	if _, _, err := s.Create(ctx, open, "admin", false); err != nil {
		t.Fatal(err)
	}
	other := one("B")
	other.Open = true
	if _, _, err := s.Create(ctx, other, "admin", true); !errors.Is(err, ErrOpenUsed) {
		t.Errorf("second open: %v", err)
	}
	if _, _, err := s.Create(ctx, one("A"), "admin", true); !errors.Is(err, ErrNameUsed) {
		t.Errorf("same name: %v", err)
	}
	if p, err := s.Open(ctx); err != nil || p.Name != "A" || p.Linked {
		t.Errorf("open page: %+v %v", p, err)
	}
	bads := []Input{
		{Name: "", Entries: one("x").Entries},
		{Name: "x"},
		{Name: "x", Entries: []Entry{{Kind: "host", Ref: "h", DisplayName: ""}}},
		{Name: "x", Entries: []Entry{{Kind: "check", Ref: "abc", DisplayName: "n"}}},
		{Name: "x", Entries: []Entry{{Kind: "label", Ref: "env", DisplayName: "n"}}},
		{Name: "x", Entries: []Entry{{Kind: "other", Ref: "h", DisplayName: "n"}}},
	}
	for i, in := range bads {
		if _, _, err := s.Create(ctx, in, "admin", true); err == nil {
			t.Errorf("bad input %d accepted", i)
		}
	}
	// A revoked page is pruned after 90 days and frees its name.
	ps, _ := s.List(ctx)
	if _, err := s.Revoke(ctx, ps[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Create(ctx, open, "admin", true); err != nil {
		t.Errorf("name and open place free after revoke: %v", err)
	}
	clk.Advance(91 * 24 * time.Hour)
	if err := s.Prune(ctx); err != nil {
		t.Fatal(err)
	}
	if ps, _ := s.List(ctx); len(ps) != 1 {
		t.Errorf("after prune: %d", len(ps))
	}
}

func TestLimiter(t *testing.T) {
	clk := clock.NewFake(time.Now())
	l := &Limiter{Clock: clk}
	for i := 0; i < Limit; i++ {
		if ok, _ := l.Allow("a"); !ok {
			t.Fatalf("request %d refused", i)
		}
	}
	if ok, wait := l.Allow("a"); ok || wait <= 0 || wait > Window {
		t.Errorf("over the limit: %v %v", ok, wait)
	}
	if ok, _ := l.Allow("b"); !ok {
		t.Error("another address shares the budget")
	}
	clk.Advance(Window)
	if ok, _ := l.Allow("a"); !ok {
		t.Error("a new window did not open")
	}
}

// Many addresses in one window do not grow the table past its bound, and the addresses of one IPv6
// /64 share a budget.
func TestLimiterIsBounded(t *testing.T) {
	clk := clock.NewFake(time.Now())
	l := &Limiter{Clock: clk}
	for i := range 2 * maxTracked {
		l.Allow("203.0." + strconv.Itoa(i/250) + "." + strconv.Itoa(i%250))
	}
	if len(l.seen) > maxTracked {
		t.Errorf("%d addresses tracked, the bound is %d", len(l.seen), maxTracked)
	}
	l = &Limiter{Clock: clk}
	for i := range Limit {
		if ok, _ := l.Allow("2001:db8::" + strconv.Itoa(i+1)); !ok {
			t.Fatalf("request %d refused", i)
		}
	}
	if ok, _ := l.Allow("2001:db8::ffff"); ok {
		t.Error("another address of the same /64 had a budget of its own")
	}
	if ok, _ := l.Allow("2001:db8:0:1::1"); !ok {
		t.Error("another /64 shares the budget")
	}
}

func TestCombine(t *testing.T) {
	for _, c := range []struct {
		in   []string
		want string
	}{
		{nil, Unknown},
		{[]string{Unknown}, Unknown},
		{[]string{Operational, Operational}, Operational},
		{[]string{Operational, Down}, Degraded},
		{[]string{Down, Down, Unknown}, Down},
		{[]string{Operational, Degraded}, Degraded},
		{[]string{Maintenance, Maintenance}, Maintenance},
		{[]string{Maintenance, Operational}, Operational},
	} {
		if got := combine(c.in); got != c.want {
			t.Errorf("%v: %s, want %s", c.in, got, c.want)
		}
	}
}

type fakeInv struct{ hosts []inventory.Host }

func (f fakeInv) GetHost(_ context.Context, name string) (inventory.Host, error) {
	for _, h := range f.hosts {
		if h.Name == name {
			return h, nil
		}
	}
	return inventory.Host{}, errors.New("none")
}
func (f fakeInv) GetCheck(context.Context, int64) (inventory.Check, error) {
	return inventory.Check{}, errors.New("none")
}
func (f fakeInv) ListHosts(context.Context) ([]inventory.Host, error) { return f.hosts, nil }

type fakeStates map[string]incident.ObjectState

func (f fakeStates) Objects(time.Time) map[string]incident.ObjectState { return f }

// fakeSeries answers every query with one "up" day of 100 s and one "down" day of 100 s.
type fakeSeries struct{}

func (fakeSeries) Matrix(_ context.Context, _ string, start, _ time.Time, _ time.Duration) ([]query.Series, error) {
	return []query.Series{
		{Labels: map[string]string{"state": "up"}, Times: []int64{start.UnixMilli(), start.Add(24 * time.Hour).UnixMilli()}, Values: []float64{100, 0}},
		{Labels: map[string]string{"state": "down"}, Times: []int64{start.UnixMilli(), start.Add(24 * time.Hour).UnixMilli()}, Values: []float64{100, 50}},
	}, nil
}
func (fakeSeries) Vector(context.Context, string, time.Time) ([]query.Sample, error) {
	return []query.Sample{{Labels: map[string]string{"state": "up"}, Value: 30}}, nil
}

// TestBuildLeaksNothing: names, addresses and labels of the hosts are nowhere in the answer (SC-001).
func TestBuildLeaksNothing(t *testing.T) {
	s, d, clk := newStore(t)
	check := "ping-secret"
	hosts := []inventory.Host{
		{Name: "db-secret", Address: "192.0.2.77", Labels: map[string]string{"zone": "vault"}, HostCheck: &check},
		{Name: "web-secret", Address: "192.0.2.78", Labels: map[string]string{"zone": "vault"}, HostCheck: &check},
	}
	b := &Builder{DB: d, Clock: clk, Inventory: fakeInv{hosts}, Series: fakeSeries{},
		States: fakeStates{"host:db-secret": {State: "down"}, "host:web-secret": {State: "up"}}}
	p, _, err := s.Create(ctx, Input{Name: "Public", Entries: []Entry{
		{Kind: KindHost, Ref: "db-secret", DisplayName: "Database"},
		{Kind: KindLabel, Ref: "zone=vault", DisplayName: "All"},
		{Kind: KindHost, Ref: "gone", DisplayName: "Gone"},
	}}, "admin", true)
	if err != nil {
		t.Fatal(err)
	}
	pub, err := b.Build(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	got := pub.Entries
	if got[0].State != Down || got[1].State != Degraded || got[2].State != Unknown {
		t.Errorf("states: %s %s %s", got[0].State, got[1].State, got[2].State)
	}
	if len(got[0].Days) != Days || got[0].Days[0] == nil || *got[0].Days[0] != 50 || got[0].Days[1] == nil || *got[0].Days[1] != 0 || got[0].Days[2] != nil || got[0].Days[Days-1] == nil {
		t.Errorf("strip: %v", got[0].Days[:3])
	}
	if got[0].UptimePercent == nil || got[2].UptimePercent != nil {
		t.Errorf("uptime: %v %v", got[0].UptimePercent, got[2].UptimePercent)
	}
}

// countingStates counts how many times the page is computed: each computation reads the states once.
type countingStates struct{ n *atomic.Int32 }

func (c countingStates) Objects(time.Time) map[string]incident.ObjectState {
	c.n.Add(1)
	time.Sleep(50 * time.Millisecond) // long enough for the others to arrive
	return map[string]incident.ObjectState{}
}

// Requests that arrive together on a cold cache share one computation.
func TestConcurrentBuildsComputeOnce(t *testing.T) {
	s, d, clk := newStore(t)
	var n atomic.Int32
	b := &Builder{DB: d, Clock: clk, Inventory: fakeInv{}, Series: fakeSeries{}, States: countingStates{&n}}
	p, _, err := s.Create(ctx, Input{Name: "Public", Entries: []Entry{{Kind: KindHost, Ref: "gone", DisplayName: "Gone"}}}, "admin", true)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := b.Build(ctx, p); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if got := n.Load(); got != 1 {
		t.Errorf("the page was computed %d times", got)
	}
}
