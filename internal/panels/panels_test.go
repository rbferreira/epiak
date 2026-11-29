// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package panels

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/charts"
	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
)

var ctx = context.Background()

func newStore(t *testing.T) (*Store, *clock.Fake) {
	t.Helper()
	d, err := db.Open(ctx, filepath.Join(t.TempDir(), "epiak.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	clk := clock.NewFake(time.Date(2026, 10, 16, 12, 0, 0, 0, time.UTC))
	return New(d, clk), clk
}

func TestClaimOnce(t *testing.T) {
	s, _ := newStore(t)
	p, code, err := s.Create(ctx, "office TV", "admin", "")
	if err != nil || p.State != "waiting" || code == "" {
		t.Fatalf("create: %+v %v", p, err)
	}
	claimed, token, err := s.Claim(ctx, code)
	if err != nil || claimed.State != "claimed" || token == "" {
		t.Fatalf("claim: %+v %v", claimed, err)
	}
	if _, _, err := s.Claim(ctx, code); !errors.Is(err, ErrRefused) {
		t.Errorf("second claim: %v", err)
	}
	if got, err := s.Session(ctx, token); err != nil || got.ID != p.ID {
		t.Errorf("session: %+v %v", got, err)
	}
	if _, err := s.Session(ctx, "nonsense"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown token: %v", err)
	}
}

func TestCodeExpires(t *testing.T) {
	s, clk := newStore(t)
	_, code, _ := s.Create(ctx, "tv", "admin", "")
	clk.Advance(CodeLifetime)
	if _, _, err := s.Claim(ctx, code); !errors.Is(err, ErrRefused) {
		t.Errorf("claim after 10 minutes: %v", err)
	}
	ps, _ := s.List(ctx)
	if len(ps) != 1 || ps[0].State != "expired" {
		t.Errorf("list: %+v", ps)
	}
}

// TestConcurrentClaims: of many devices opening the same link, exactly one gets the panel.
func TestConcurrentClaims(t *testing.T) {
	s, _ := newStore(t)
	_, code, _ := s.Create(ctx, "tv", "admin", "")
	var wg sync.WaitGroup
	var mu sync.Mutex
	won := 0
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, _, err := s.Claim(ctx, code); err == nil {
				mu.Lock()
				won++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if won != 1 {
		t.Fatalf("%d claims succeeded", won)
	}
}

func TestRevokeAndNames(t *testing.T) {
	s, clk := newStore(t)
	p, code, _ := s.Create(ctx, "tv", "admin", "")
	_, token, _ := s.Claim(ctx, code)
	if _, _, err := s.Create(ctx, "tv", "admin", ""); !errors.Is(err, ErrNameUsed) {
		t.Errorf("second live panel with one name: %v", err)
	}
	if r, err := s.Revoke(ctx, p.ID); err != nil || r.State != "revoked" {
		t.Fatalf("revoke: %+v %v", r, err)
	}
	if _, err := s.Session(ctx, token); !errors.Is(err, ErrNotFound) {
		t.Errorf("session after revoke: %v", err)
	}
	if _, err := s.Revoke(ctx, p.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("revoke twice: %v", err)
	}
	if _, _, err := s.Create(ctx, "tv", "admin", ""); err != nil {
		t.Errorf("the name of a revoked panel is free again: %v", err)
	}
	clk.Advance(91 * 24 * time.Hour)
	if err := s.Prune(ctx); err != nil {
		t.Fatal(err)
	}
	if ps, _ := s.List(ctx); len(ps) != 1 || ps[0].State == "revoked" {
		t.Errorf("after prune: %+v", ps)
	}
}

// TestLastSeenThrottled: a panel's contact is written at most once a minute.
func TestLastSeenThrottled(t *testing.T) {
	s, clk := newStore(t)
	p, code, _ := s.Create(ctx, "tv", "admin", "")
	_, token, _ := s.Claim(ctx, code)
	first, _ := s.Session(ctx, token)
	clk.Advance(30 * time.Second)
	if _, err := s.Session(ctx, token); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Get(ctx, p.ID)
	if got.LastSeenAt == nil || !got.LastSeenAt.Equal(*first.LastSeenAt) {
		t.Errorf("written again within a minute: %v", got.LastSeenAt)
	}
	clk.Advance(31 * time.Second)
	_, _ = s.Session(ctx, token)
	got, _ = s.Get(ctx, p.ID)
	if !got.LastSeenAt.After(*first.LastSeenAt) {
		t.Errorf("not written after a minute: %v", got.LastSeenAt)
	}
}

func hostChart(title, id string) charts.Chart {
	return charts.Chart{Title: title, Kind: "host", Host: "web1", ChartID: id, Period: "24h"}
}

// TestBoard: content defaults to the overview, a board keeps the order it was added in, is
// limited, belongs to a live panel and goes with its panel (spec 024).
func TestBoard(t *testing.T) {
	s, clk := newStore(t)
	p, _, err := s.Create(ctx, "tv", "admin", "")
	if err != nil || p.Content != ContentOverview {
		t.Fatalf("default content: %+v %v", p, err)
	}
	if _, _, err := s.Create(ctx, "bad", "admin", "everything"); !errors.Is(err, ErrContent) {
		t.Errorf("bad content: %v", err)
	}
	if err := s.AddCharts(ctx, p.ID, []charts.Chart{hostChart("CPU", "cpu"), hostChart("Memory", "memory")}); err != nil {
		t.Fatal(err)
	}
	if err := s.AddCharts(ctx, p.ID, []charts.Chart{{Title: "Load", Kind: "query", Expr: "node_load1", Unit: "none", Period: "1h"}}); err != nil {
		t.Fatal(err)
	}
	board, _ := s.Charts(ctx, p.ID)
	if len(board) != 3 || board[0].Title != "CPU" || board[2].Title != "Load" || board[2].Expr != "node_load1" || board[1].Host != "web1" {
		t.Fatalf("board: %+v", board)
	}
	if got, err := s.SetContent(ctx, p.ID, ContentCharts); err != nil || got.Content != ContentCharts {
		t.Errorf("set content: %+v %v", got, err)
	}
	if after, _ := s.Charts(ctx, p.ID); len(after) != 3 {
		t.Error("changing the content touched the board")
	}
	if _, err := s.SetContent(ctx, p.ID, "x"); !errors.Is(err, ErrContent) {
		t.Errorf("set bad content: %v", err)
	}
	if err := s.RemoveChart(ctx, p.ID, board[1].ID); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveChart(ctx, p.ID, board[1].ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("removing twice: %v", err)
	}
	other, _, _ := s.Create(ctx, "other", "admin", "")
	if err := s.RemoveChart(ctx, other.ID, board[0].ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("removing from another panel's board: %v", err)
	}

	// The limit counts the board and the batch; a refused batch adds nothing.
	many := make([]charts.Chart, BoardLimit)
	for i := range many {
		many[i] = hostChart("c", "cpu")
	}
	if err := s.AddCharts(ctx, p.ID, many); !errors.Is(err, ErrFull) {
		t.Errorf("over the limit: %v", err)
	}
	if after, _ := s.Charts(ctx, p.ID); len(after) != 2 {
		t.Errorf("a refused batch left %d charts", len(after))
	}

	// A revoked panel takes nothing, and pruning takes its board.
	if _, err := s.Revoke(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.AddCharts(ctx, p.ID, []charts.Chart{hostChart("CPU", "cpu")}); !errors.Is(err, ErrNotFound) {
		t.Errorf("adding to a revoked panel: %v", err)
	}
	clk.Advance(91 * 24 * time.Hour)
	if err := s.Prune(ctx); err != nil {
		t.Fatal(err)
	}
	if left, _ := s.Charts(ctx, p.ID); len(left) != 0 {
		t.Errorf("board outlived its panel: %d", len(left))
	}
}

// TestReorderCharts: the order is the whole board in a new order; anything else is refused and
// changes nothing (spec 028).
func TestReorderCharts(t *testing.T) {
	s, _ := newStore(t)
	p, _, _ := s.Create(ctx, "tv", "admin", "charts")
	if err := s.AddCharts(ctx, p.ID, []charts.Chart{hostChart("A", "cpu"), hostChart("B", "memory"), hostChart("C", "load")}); err != nil {
		t.Fatal(err)
	}
	board, _ := s.Charts(ctx, p.ID)
	a, b, c := board[0].ID, board[1].ID, board[2].ID
	titles := func() string {
		out := ""
		cs, _ := s.Charts(ctx, p.ID)
		for _, x := range cs {
			out += x.Title
		}
		return out
	}
	if err := s.ReorderCharts(ctx, p.ID, []int64{c, a, b}); err != nil || titles() != "CAB" {
		t.Fatalf("reorder: %v, board %s", err, titles())
	}
	for name, ids := range map[string][]int64{"missing": {a, b}, "extra": {a, b, c, 999}, "repeated": {a, a, b}, "empty": {}} {
		if err := s.ReorderCharts(ctx, p.ID, ids); !errors.Is(err, ErrOrder) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if titles() != "CAB" {
		t.Errorf("a refused order changed the board: %s", titles())
	}
	other, _, _ := s.Create(ctx, "other", "admin", "charts")
	if err := s.ReorderCharts(ctx, other.ID, []int64{a, b, c}); !errors.Is(err, ErrOrder) {
		t.Errorf("another panel's charts: %v", err)
	}
	if _, err := s.Revoke(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.ReorderCharts(ctx, p.ID, []int64{a, b, c}); !errors.Is(err, ErrNotFound) {
		t.Errorf("revoked panel: %v", err)
	}
}
