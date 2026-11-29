// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package views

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
	return New(d, clock.NewFake(time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC)))
}

func invalid(err error, field string) bool {
	var bad *InvalidError
	return errors.As(err, &bad) && bad.Field == field
}

func TestCheck(t *testing.T) {
	long := strings.Repeat("n", 61)
	cases := []struct {
		name  string
		view  View
		field string // "" when valid
	}{
		{"search only", View{Name: "prod", Search: "db"}, ""},
		{"label only", View{Name: "team", Label: "team=ops"}, ""},
		{"both", View{Name: "x", Search: "db", Label: "env=prod"}, ""},
		{"empty name", View{Name: "  ", Search: "db"}, "name"},
		{"long name", View{Name: long, Search: "db"}, "name"},
		{"no filter", View{Name: "x"}, "search"},
		{"long search", View{Name: "x", Search: strings.Repeat("s", 201)}, "search"},
		{"label without key", View{Name: "x", Label: "=prod"}, "label"},
		{"label without equals", View{Name: "x", Label: "prod"}, "label"},
		{"long label", View{Name: "x", Label: "k=" + strings.Repeat("v", 200)}, "label"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := Check(c.view)
			switch {
			case c.field == "" && err != nil:
				t.Fatalf("refused: %v", err)
			case c.field != "" && !invalid(err, c.field):
				t.Fatalf("want invalid %s, got %v", c.field, err)
			}
		})
	}
}

func TestCreateListAndOwnership(t *testing.T) {
	s := newStore(t)
	a, err := s.Create(ctx, 1, View{Name: " prod databases ", Search: "db", Label: "env=prod"})
	if err != nil {
		t.Fatal(err)
	}
	if a.Name != "prod databases" || a.Version != 1 {
		t.Fatalf("saved %+v", a)
	}
	if _, err := s.Create(ctx, 1, View{Name: "team", Label: "team=ops"}); err != nil {
		t.Fatal(err)
	}
	mine, _ := s.List(ctx, 1)
	if len(mine) != 2 || mine[0].ID != a.ID {
		t.Fatalf("list in creation order: %+v", mine)
	}
	if theirs, _ := s.List(ctx, 2); len(theirs) != 0 {
		t.Errorf("bia sees ana's views: %+v", theirs)
	}
	if _, err := s.Get(ctx, 2, a.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("bia reads ana's view: %v", err)
	}
}

func TestNameUniquePerUser(t *testing.T) {
	s := newStore(t)
	a, _ := s.Create(ctx, 1, View{Name: "prod", Search: "db"})
	if _, err := s.Create(ctx, 1, View{Name: "prod", Label: "env=prod"}); !errors.Is(err, ErrNameTaken) {
		t.Errorf("same name twice: %v", err)
	}
	if _, err := s.Create(ctx, 2, View{Name: "prod", Search: "db"}); err != nil {
		t.Errorf("another user's same name refused: %v", err)
	}
	b, _ := s.Create(ctx, 1, View{Name: "lab", Search: "lab"})
	if _, err := s.Rename(ctx, 1, b.ID, b.Version, "prod"); !errors.Is(err, ErrNameTaken) {
		t.Errorf("rename onto a used name: %v", err)
	}
	if got, _ := s.Get(ctx, 1, b.ID); got.Name != "lab" {
		t.Errorf("failed rename changed the name to %q", got.Name)
	}
	if r, err := s.Rename(ctx, 1, a.ID, a.Version, "prod"); err != nil || r.Name != "prod" {
		t.Errorf("renaming to its own name: %+v %v", r, err)
	}
}

func TestLimit(t *testing.T) {
	s := newStore(t)
	for i := range Limit {
		if _, err := s.Create(ctx, 1, View{Name: "v" + string(rune('a'+i)), Search: "x"}); err != nil {
			t.Fatalf("view %d: %v", i, err)
		}
	}
	if _, err := s.Create(ctx, 1, View{Name: "one more", Search: "x"}); !errors.Is(err, ErrTooMany) {
		t.Errorf("past the limit: %v", err)
	}
	if _, err := s.Create(ctx, 2, View{Name: "bia", Search: "x"}); err != nil {
		t.Errorf("the limit is per user: %v", err)
	}
}

func TestRenameAndDeleteNeedCurrentVersion(t *testing.T) {
	s := newStore(t)
	v, _ := s.Create(ctx, 1, View{Name: "prod", Search: "db", Label: "env=prod"})
	r, err := s.Rename(ctx, 1, v.ID, v.Version, "production")
	if err != nil || r.Name != "production" || r.Version != 2 || r.Search != "db" || r.Label != "env=prod" {
		t.Fatalf("rename: %+v %v", r, err)
	}
	if _, err := s.Rename(ctx, 1, v.ID, v.Version, "again"); !errors.Is(err, ErrVersionConflict) {
		t.Errorf("stale rename: %v", err)
	}
	if err := s.Delete(ctx, 1, v.ID, v.Version); !errors.Is(err, ErrVersionConflict) {
		t.Errorf("stale delete: %v", err)
	}
	if err := s.Delete(ctx, 2, v.ID, r.Version); !errors.Is(err, ErrNotFound) {
		t.Errorf("another user's delete: %v", err)
	}
	if err := s.Delete(ctx, 1, v.ID, r.Version); err != nil {
		t.Fatal(err)
	}
	if left, _ := s.List(ctx, 1); len(left) != 0 {
		t.Errorf("after delete: %+v", left)
	}
}
