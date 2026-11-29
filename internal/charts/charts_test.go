// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package charts

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
)

var ctx = context.Background()

func newStore(t *testing.T) *Store {
	t.Helper()
	d, err := db.Open(ctx, filepath.Join(t.TempDir(), "epiak.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	err = d.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO users (id, username, password_hash, role, created_at, updated_at)
			VALUES (1, 'ana', 'x', 'viewer', 'x', 'x'), (2, 'bia', 'x', 'viewer', 'x', 'x')`)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	// Syntax check stand-in: the query engine's in production.
	validate := func(expr string) error {
		if strings.Contains(expr, "((") {
			return errors.New("syntax")
		}
		return nil
	}
	return New(d, clock.NewFake(time.Date(2026, 10, 16, 12, 0, 0, 0, time.UTC)), validate)
}

func TestPinAndOrder(t *testing.T) {
	s := newStore(t)
	mem, err := s.Create(ctx, 1, Chart{Title: "web1 memory", Kind: "host", Host: "web1", ChartID: "memory", Period: "24h"})
	if err != nil || mem.Position != 0 {
		t.Fatalf("host chart: %+v %v", mem, err)
	}
	load, err := s.Create(ctx, 1, Chart{Title: "load", Kind: "query", Expr: "node_load1", Unit: "none", Period: "7d"})
	if err != nil || load.Position != 1 {
		t.Fatalf("query chart: %+v %v", load, err)
	}
	if err := s.Reorder(ctx, 1, []int64{load.ID, mem.ID}); err != nil {
		t.Fatal(err)
	}
	list, _ := s.List(ctx, 1)
	if len(list) != 2 || list[0].ID != load.ID || list[1].ID != mem.ID {
		t.Fatalf("order: %+v", list)
	}
	var bad *InvalidError
	if err := s.Reorder(ctx, 1, []int64{load.ID}); !errors.As(err, &bad) {
		t.Errorf("reorder with a missing id: %v", err)
	}
}

func TestPerUser(t *testing.T) {
	s := newStore(t)
	c, _ := s.Create(ctx, 1, Chart{Title: "x", Kind: "query", Expr: "up", Unit: "none", Period: "1h"})
	if _, err := s.Get(ctx, 2, c.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("another user's chart: %v", err)
	}
	if err := s.Delete(ctx, 2, c.ID, c.Version); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleting another user's chart: %v", err)
	}
	if list, _ := s.List(ctx, 2); len(list) != 0 {
		t.Errorf("bia sees %d charts", len(list))
	}
}

func TestRefused(t *testing.T) {
	s := newStore(t)
	for name, c := range map[string]Chart{
		"host with expr":  {Title: "x", Kind: "host", Host: "web1", ChartID: "cpu", Expr: "up", Period: "1h"},
		"bad chart id":    {Title: "x", Kind: "host", Host: "web1", ChartID: "GPU-1", Period: "1h"},
		"query with host": {Title: "x", Kind: "query", Host: "web1", Expr: "up", Unit: "none", Period: "1h"},
		"bad promql":      {Title: "x", Kind: "query", Expr: "sum((up", Unit: "none", Period: "1h"},
		"no title":        {Title: "  ", Kind: "query", Expr: "up", Unit: "none", Period: "1h"},
		"unknown period":  {Title: "x", Kind: "query", Expr: "up", Unit: "none", Period: "2h"},
		"unknown unit":    {Title: "x", Kind: "query", Expr: "up", Unit: "watts", Period: "1h"},
	} {
		var bad *InvalidError
		if _, err := s.Create(ctx, 1, c); !errors.As(err, &bad) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestLimitAndVersions(t *testing.T) {
	s := newStore(t)
	var first Chart
	for i := range Limit {
		c, err := s.Create(ctx, 1, Chart{Title: "c", Kind: "query", Expr: "up", Unit: "none", Period: "1h"})
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			first = c
		}
	}
	if _, err := s.Create(ctx, 1, Chart{Title: "c", Kind: "query", Expr: "up", Unit: "none", Period: "1h"}); !errors.Is(err, ErrTooMany) {
		t.Errorf("past the limit: %v", err)
	}
	title := "renamed"
	up, err := s.Update(ctx, 1, first.ID, first.Version, &title, nil)
	if err != nil || up.Title != "renamed" || up.Version != first.Version+1 {
		t.Fatalf("update: %+v %v", up, err)
	}
	if _, err := s.Update(ctx, 1, first.ID, first.Version, &title, nil); !errors.Is(err, ErrVersionConflict) {
		t.Errorf("stale update: %v", err)
	}
	if err := s.Delete(ctx, 1, first.ID, up.Version); err != nil {
		t.Errorf("delete: %v", err)
	}
}
