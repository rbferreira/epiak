// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package trafficdeps

import (
	"context"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/secrets"
)

var ctx = context.Background()

func newService(t *testing.T) (*Service, *clock.Fake) {
	t.Helper()
	dir := t.TempDir()
	d, err := db.Open(ctx, filepath.Join(dir, "epiak.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	sealer, err := secrets.LoadOrCreate(filepath.Join(dir, "secret.key"))
	if err != nil {
		t.Fatal(err)
	}
	clk := clock.NewFake(time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC))
	inv := inventory.New(d, clk, sealer)
	for _, h := range []inventory.Host{
		{Name: "web-01", Address: "192.0.2.10"},
		{Name: "db-01", Address: "192.0.2.20"},
		{Name: "cache-01", Address: "192.0.2.30"},
		{Name: "twin-a", Address: "192.0.2.40"},
		{Name: "twin-b", Address: "192.0.2.40"},
		{Name: "named", Address: "db.example.com"},
	} {
		if _, err := inv.CreateHost(ctx, h, false); err != nil {
			t.Fatal(err)
		}
	}
	return &Service{DB: d, Inventory: inv, Clock: clk}, clk
}

func conn(addr string, port, max int) agentproto.Connection {
	return agentproto.Connection{Remote: addr, Port: port, Max: max}
}

func targets(t *testing.T, s *Service, host string) []Suggestion {
	t.Helper()
	got, err := s.Suggestions(ctx, host)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestSuggestsKnownHostsOnly(t *testing.T) {
	s, _ := newService(t)
	s.Observe("web-01", []agentproto.Connection{
		conn("192.0.2.20", 5432, 4), conn("192.0.2.20", 6432, 1), conn("192.0.2.30", 6379, 9),
		conn("198.51.100.1", 443, 50), // no host has it
		conn("192.0.2.40", 80, 5),     // two hosts have it
		conn("192.0.2.10", 22, 5),     // itself
		conn("not-an-address", 80, 1), conn("192.0.2.20", 0, 1), conn("192.0.2.20", 80, 0),
	})
	got := targets(t, s, "web-01")
	if len(got) != 2 || got[0].Target != "cache-01" || got[0].Connections != 9 ||
		got[1].Target != "db-01" || got[1].Connections != 5 || !slices.Equal(got[1].Ports, []int{5432, 6432}) {
		t.Fatalf("suggestions: %+v", got)
	}
	if got := targets(t, s, "db-01"); len(got) != 0 {
		t.Errorf("a host that reported nothing: %+v", got)
	}
}

func TestFilters(t *testing.T) {
	s, clk := newService(t)
	s.Observe("web-01", []agentproto.Connection{conn("192.0.2.20", 5432, 1), conn("192.0.2.30", 6379, 1)})

	// An existing dependency is not suggested; neither is one that would make a cycle.
	web, _ := s.Inventory.GetHost(ctx, "web-01")
	web.DependsOn = []string{"cache-01"}
	if _, err := s.Inventory.UpdateHost(ctx, web); err != nil {
		t.Fatal(err)
	}
	if got := targets(t, s, "web-01"); len(got) != 1 || got[0].Target != "db-01" {
		t.Fatalf("after depending on cache-01: %+v", got)
	}
	db01, _ := s.Inventory.GetHost(ctx, "db-01")
	db01.DependsOn = []string{"web-01"}
	db01, err := s.Inventory.UpdateHost(ctx, db01)
	if err != nil {
		t.Fatal(err)
	}
	if got := targets(t, s, "web-01"); len(got) != 0 {
		t.Fatalf("db-01 depends on web-01: %+v", got)
	}

	// A dismissal outlives the observation and is per pair.
	db01.DependsOn = nil
	if _, err := s.Inventory.UpdateHost(ctx, db01); err != nil {
		t.Fatal(err)
	}
	if got := targets(t, s, "web-01"); len(got) != 1 {
		t.Fatalf("back: %+v", got)
	}
	if err := s.Dismiss(ctx, "web-01", "db-01"); err != nil {
		t.Fatal(err)
	}
	if err := s.Dismiss(ctx, "web-01", "db-01"); err != nil {
		t.Fatalf("dismissing twice: %v", err)
	}
	if got := targets(t, s, "web-01"); len(got) != 0 {
		t.Fatalf("dismissed: %+v", got)
	}

	// Observations are forgotten after a day.
	s.Observe("db-01", []agentproto.Connection{conn("192.0.2.30", 6379, 1)})
	if len(targets(t, s, "db-01")) != 1 {
		t.Fatal("db-01 -> cache-01")
	}
	clk.Advance(Memory + time.Minute)
	if got := targets(t, s, "db-01"); len(got) != 0 {
		t.Fatalf("expired: %+v", got)
	}
}

// TestEpiaksOwnPortIsNoDependency: a host talking to Epiak's own host on the port agents reach it
// on is its agent reporting (#409); another port of that host is still a suggestion.
func TestEpiaksOwnPortIsNoDependency(t *testing.T) {
	s, _ := newService(t)
	s.Own = func(context.Context) (string, []int) { return "db-01", []int{8443} }
	s.Observe("web-01", []agentproto.Connection{conn("192.0.2.20", 8443, 3), conn("192.0.2.30", 8443, 1)})
	got := targets(t, s, "web-01")
	if len(got) != 1 || got[0].Target != "cache-01" {
		t.Fatalf("suggestions: %+v", got)
	}
	s.Observe("web-01", []agentproto.Connection{conn("192.0.2.20", 5432, 1)})
	if got := targets(t, s, "web-01"); len(got) != 2 || got[1].Target != "db-01" || !slices.Equal(got[1].Ports, []int{5432}) {
		t.Errorf("another port of Epiak's host: %+v", got)
	}
}

// A host that talks to many peers fills its slots; once those are older than the memory a new peer
// is taken, whether or not anyone read its suggestions meanwhile.
func TestAFullHostLearnsAgainWhenItsOldPairsExpire(t *testing.T) {
	s, clk := newService(t)
	for i := 0; i < maxPerHost; i += 100 { // a report carries a few hundred at most
		var report []agentproto.Connection
		for j := i; j < i+100; j++ {
			report = append(report, conn("198.51.100."+strconv.Itoa(j%250), 1000+j, 1))
		}
		s.Observe("web-01", report)
	}
	clk.Advance(Memory + time.Hour)
	s.Observe("web-01", []agentproto.Connection{conn("192.0.2.20", 5432, 3)})
	if got := targets(t, s, "web-01"); len(got) != 1 || got[0].Target != "db-01" {
		t.Fatalf("suggestions: %+v", got)
	}
}
