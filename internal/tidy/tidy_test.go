// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package tidy

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/ai"
	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/knowledge"
	"github.com/rbferreira/epiak/internal/plans"
)

var ctx = context.Background()

// routes lets operators do what they may; nothing here runs a plan.
type routes struct{}

func (routes) Allows(role, method, _ string) bool {
	return role != "viewer" || method == http.MethodGet
}
func (routes) Reauth(string, string) bool { return false }
func (routes) Call(context.Context, plans.Person, string, string, string, url.Values, any, string) (int, []byte, error) {
	return http.StatusNotFound, nil, nil
}

type quiet struct{}

func (quiet) Item(int64, plans.Item) {}
func (quiet) Done(plans.Plan)        {}

type fixture struct {
	*Service
	asked []string
	fail  error
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	d, err := db.Open(ctx, filepath.Join(t.TempDir(), "epiak.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	clk := clock.NewFake(time.Date(2026, 12, 20, 6, 0, 0, 0, time.UTC))
	f := &fixture{Service: &Service{Knowledge: &knowledge.Store{DB: d, Clock: clk}, Plans: plans.New(d, clk, routes{}, quiet{}), Who: "auto:study",
		Agent: func(context.Context) string { return "Epibot" }, Log: slog.New(slog.DiscardHandler)}}
	f.Rewrite = func(_ context.Context, who string, e knowledge.Entry) (ai.Proposal, error) {
		f.asked = append(f.asked, who+" "+e.Title)
		if f.fail != nil {
			return ai.Proposal{}, f.fail
		}
		return ai.Proposal{ID: "r" + fmt.Sprint(e.ID), Title: e.Title + " (clear)", Body: e.Body, Fields: e.Fields}, nil
	}
	if err := d.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO hosts (id, name, address, created_at, updated_at) VALUES (1, 'web1', 'a', 'x', 'x')`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *fixture) entry(t *testing.T, title, status, fix string, subjects ...string) knowledge.Entry {
	t.Helper()
	e, err := f.Knowledge.Create(ctx, knowledge.Actor{Name: "ana"}, knowledge.Input{Type: knowledge.Resolution, Title: title, Status: status,
		Fields: map[string]string{"symptom": "s", "cause": "c", "fix": fix}, Subjects: subjects})
	if err != nil {
		t.Fatal(err)
	}
	return e
}

var ana = plans.Person{ID: 1, Name: "ana", Role: "operator"}

// A draft that could be confirmed is rewritten and shown before and after; one without its fix waits
// for a person and costs no call. An entry is archived only when all it is about is gone. While a
// card waits, no other of its kind is made.
func TestOneCardOfEachKind(t *testing.T) {
	f := newFixture(t)
	f.entry(t, "web1 503", knowledge.Draft, "waited for the migration", "host:web1")
	f.entry(t, "nobody knows", knowledge.Draft, "", "host:web1")
	f.entry(t, "old1 disk", knowledge.Confirmed, "cleaned", "host:old1")
	f.entry(t, "old1 and web1", knowledge.Confirmed, "cabled", "host:old1", "host:web1")
	f.entry(t, "about a label", knowledge.Confirmed, "wrote it down", "label:role=web")

	made, err := f.Run(ctx)
	if err != nil || made != 2 {
		t.Fatalf("made %d: %v", made, err)
	}
	if strings.Join(f.asked, ",") != "auto:study web1 503" {
		t.Errorf("asked the model about %v", f.asked)
	}
	list, err := f.Plans.Proposals(ctx, ana, 10)
	if err != nil || len(list) != 2 || list[0].Action != plans.ArchiveEntries || list[1].Action != plans.AcceptRewrites || list[0].State != plans.Waiting {
		t.Fatalf("proposals: %+v %v", list, err)
	}
	re, err := f.Plans.Get(ctx, ana, list[1].ID)
	if err != nil || re.UserID() != 0 || len(re.Items) != 1 || re.Items[0].Name != "web1 503" || len(re.Items[0].Changes) != 1 || re.Items[0].Changes[0].After != "web1 503 (clear)" {
		t.Errorf("the rewriting: %+v %v", re, err)
	}
	if ar, err := f.Plans.Get(ctx, ana, list[0].ID); err != nil || len(ar.Items) != 1 || ar.Items[0].Name != "old1 disk" {
		t.Errorf("the archiving: %+v %v", ar, err)
	}
	if _, err := f.Plans.Proposals(ctx, plans.Person{ID: 2, Role: "viewer"}, 10); !errors.Is(err, plans.ErrForbidden) {
		t.Errorf("a viewer: %v", err)
	}

	if made, err := f.Run(ctx); err != nil || made != 0 || len(f.asked) != 1 {
		t.Errorf("while they wait: %d cards, %d calls, %v", made, len(f.asked), err)
	}
	if err := f.Plans.Decide(ctx, ana, plans.Interface, list[1].ID, plans.Decision{}); err != nil {
		t.Fatal(err)
	}
	if made, err := f.Run(ctx); err != nil || made != 1 {
		t.Errorf("once declined, the next week: %d %v", made, err)
	}
}

// The model down, or the month's cap reached, stops the rewriting: no card, no error, no more calls.
func TestTheModelDownOrCapped(t *testing.T) {
	f := newFixture(t)
	for i := range 6 {
		f.entry(t, fmt.Sprint("d", i), knowledge.Draft, "fixed", "host:web1")
	}
	f.fail = errors.New("503")
	if made, err := f.Run(ctx); err != nil || made != 0 || len(f.asked) != maxFailures {
		t.Errorf("down: %d cards, %d calls, %v", made, len(f.asked), err)
	}
	f.asked, f.fail = nil, ai.ErrFeatureOff
	if made, err := f.Run(ctx); err != nil || made != 0 || len(f.asked) != 1 {
		t.Errorf("off: %d cards, %d calls, %v", made, len(f.asked), err)
	}
	f.asked, f.fail = nil, nil
	f.CapReached = func(context.Context) bool { return len(f.asked) == 2 }
	if made, err := f.Run(ctx); err != nil || made != 1 || len(f.asked) != 2 {
		t.Errorf("capped: %d cards, %d calls, %v", made, len(f.asked), err)
	}
}
