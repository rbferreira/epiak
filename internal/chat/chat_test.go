// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package chat

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
)

var ctx = context.Background()

// newStore opens a temporary database with two people, ana (1) and bia (2).
func newStore(t *testing.T) (*Store, *clock.Fake, *db.DB) {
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
	clk := clock.NewFake(time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC))
	return New(d, clk), clk, d
}

// entryRows counts what is stored for a conversation, past the store's own reads.
func entryRows(t *testing.T, d *db.DB, id int64) int {
	t.Helper()
	var n int
	if err := d.Read().QueryRow(`SELECT COUNT(*) FROM conversation_entries WHERE conversation_id = ?`, id).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// lower brings one limit within reach of a test and puts it back afterwards.
func lower(t *testing.T, limit *int, n int) {
	t.Helper()
	old := *limit
	*limit = n
	t.Cleanup(func() { *limit = old })
}

func TestCreateAndAppendInOrder(t *testing.T) {
	s, clk, _ := newStore(t)
	conv, err := s.Create(ctx, 1, "  Check the web1 alert  ", Subject{Incident: 15, Host: "web1"}, "Epibot")
	if err != nil {
		t.Fatal(err)
	}
	if conv.Title != "Check the web1 alert" || conv.Subject.Incident != 15 || conv.Subject.Host != "web1" || conv.Agent != "Epibot" {
		t.Fatalf("created %+v", conv)
	}
	if conv.State != "idle" || conv.WorkingSince != nil || !conv.CreatedAt.Equal(clk.Now()) || !conv.UpdatedAt.Equal(clk.Now()) {
		t.Fatalf("a new conversation: %+v", conv)
	}
	if _, es, err := s.Get(ctx, 1, conv.ID); err != nil || len(es) != 0 {
		t.Fatalf("a new conversation holds %+v, %v", es, err)
	}
	steps := []struct {
		role string
		body any
		want string
	}{
		{"person", map[string]string{"text": "Check the web1 alert"}, `{"text":"Check the web1 alert"}`},
		{"agent", map[string]string{"text": "The disk is full"}, `{"text":"The disk is full"}`},
		{"tool", map[string]any{"name": "incidents", "args": map[string]string{"host": "web1"}}, `{"args":{"host":"web1"},"name":"incidents"}`},
	}
	for i, step := range steps {
		clk.Advance(time.Minute)
		e, err := s.Append(ctx, 1, conv.ID, step.role, step.body, 10*(i+1), i)
		if err != nil {
			t.Fatalf("entry %d: %v", i+1, err)
		}
		if e.Seq != i+1 || e.Role != step.role || string(e.Body) != step.want || e.ID == 0 {
			t.Fatalf("entry %d: %+v", i+1, e)
		}
		if !e.At.Equal(clk.Now()) || e.TokensIn != 10*(i+1) || e.TokensOut != i {
			t.Errorf("entry %d: %+v", i+1, e)
		}
	}
	got, es, err := s.Get(ctx, 1, conv.ID)
	if err != nil || len(es) != len(steps) {
		t.Fatalf("read back %d entries: %v", len(es), err)
	}
	for i, e := range es {
		if e.Seq != i+1 || e.Role != steps[i].role || string(e.Body) != steps[i].want {
			t.Errorf("entry %d: %+v", i+1, e)
		}
	}
	if !got.UpdatedAt.Equal(clk.Now()) || !got.CreatedAt.Equal(clk.Now().Add(-3*time.Minute)) {
		t.Errorf("the last entry did not move updated_at: %+v", got)
	}
}

// TestASubjectMayBeAbsent: a conversation opened from the side bar is about nothing in particular,
// and an absent incident is stored as NULL, not as incident 0.
func TestASubjectMayBeAbsent(t *testing.T) {
	s, _, d := newStore(t)
	conv, err := s.Create(ctx, 1, "What happened this week?", Subject{}, "Epibot")
	if err != nil {
		t.Fatal(err)
	}
	if conv.Subject.Incident != 0 || conv.Subject.Host != "" {
		t.Fatalf("subject %+v", conv.Subject)
	}
	var incident sql.NullInt64
	if err := d.Read().QueryRow(`SELECT subject_incident FROM conversations WHERE id = ?`, conv.ID).Scan(&incident); err != nil {
		t.Fatal(err)
	}
	if incident.Valid {
		t.Errorf("an absent incident stored as %d", incident.Int64)
	}
	byHost, err := s.Create(ctx, 1, "Look into pve1", Subject{Host: " pve1 "}, "Epibot")
	if err != nil || byHost.Subject.Host != "pve1" || byHost.Subject.Incident != 0 {
		t.Errorf("about a host: %+v %v", byHost.Subject, err)
	}
}

// TestAConversationIsPrivate: another person's conversation gives the same answer as one that does
// not exist, and nothing they try changes it (spec 109, US4).
func TestAConversationIsPrivate(t *testing.T) {
	s, _, _ := newStore(t)
	conv, err := s.Create(ctx, 1, "Check the web1 alert", Subject{Host: "web1"}, "Epibot")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Append(ctx, 1, conv.ID, "person", map[string]string{"text": "Check the web1 alert"}, 0, 0); err != nil {
		t.Fatal(err)
	}
	if err := s.SetWorking(ctx, 1, conv.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Get(ctx, 2, conv.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("bia reads ana's conversation: %v", err)
	}
	if _, err := s.Append(ctx, 2, conv.ID, "person", map[string]string{"text": "mine now"}, 0, 0); !errors.Is(err, ErrNotFound) {
		t.Errorf("bia writes in ana's conversation: %v", err)
	}
	if err := s.SetWorking(ctx, 2, conv.ID, false); !errors.Is(err, ErrNotFound) {
		t.Errorf("bia stops ana's step: %v", err)
	}
	if err := s.Delete(ctx, 2, conv.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("bia deletes ana's conversation: %v", err)
	}
	got, es, err := s.Get(ctx, 1, conv.ID)
	if err != nil || len(es) != 1 || got.State != "working" {
		t.Errorf("ana's conversation after bia tried: %+v, %d entries, %v", got, len(es), err)
	}
	if mine, _ := s.List(ctx, 2); len(mine) != 0 {
		t.Errorf("bia's list holds %+v", mine)
	}
	if _, _, err := s.Get(ctx, 1, 999); !errors.Is(err, ErrNotFound) {
		t.Errorf("a conversation that does not exist: %v", err)
	}
	if _, err := s.Append(ctx, 1, 999, "person", map[string]string{"text": "x"}, 0, 0); !errors.Is(err, ErrNotFound) {
		t.Errorf("an entry in a conversation that does not exist: %v", err)
	}
	if err := s.SetWorking(ctx, 1, 999, true); !errors.Is(err, ErrNotFound) {
		t.Errorf("a step in a conversation that does not exist: %v", err)
	}
	if err := s.Delete(ctx, 1, 999); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleting a conversation that does not exist: %v", err)
	}
}

func TestListIsNewestFirstAndOnlyMine(t *testing.T) {
	s, clk, _ := newStore(t)
	first, err := s.Create(ctx, 1, "first", Subject{}, "Epibot")
	if err != nil {
		t.Fatal(err)
	}
	clk.Advance(time.Hour)
	second, _ := s.Create(ctx, 1, "second", Subject{}, "Epibot")
	clk.Advance(time.Hour)
	theirs, _ := s.Create(ctx, 2, "bia's", Subject{}, "Epibot")
	mine, err := s.List(ctx, 1)
	if err != nil || len(mine) != 2 || mine[0].ID != second.ID || mine[1].ID != first.ID {
		t.Fatalf("list: %+v %v", mine, err)
	}
	clk.Advance(time.Hour)
	if _, err := s.Append(ctx, 1, first.ID, "person", map[string]string{"text": "again"}, 0, 0); err != nil {
		t.Fatal(err)
	}
	mine, _ = s.List(ctx, 1)
	if len(mine) != 2 || mine[0].ID != first.ID {
		t.Errorf("an entry did not move the conversation to the top: %+v", mine)
	}
	if list, _ := s.List(ctx, 2); len(list) != 1 || list[0].ID != theirs.ID {
		t.Errorf("bia's list: %+v", list)
	}
}

func TestListIsLimited(t *testing.T) {
	s, clk, _ := newStore(t)
	lower(t, &listLimit, 2)
	var ids []int64
	for range 3 {
		conv, err := s.Create(ctx, 1, "q", Subject{}, "Epibot")
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, conv.ID)
		clk.Advance(time.Minute)
	}
	mine, err := s.List(ctx, 1)
	if err != nil || len(mine) != 2 || mine[0].ID != ids[2] || mine[1].ID != ids[1] {
		t.Fatalf("list past the limit: %+v %v", mine, err)
	}
	if n, err := s.Count(ctx, 1); err != nil || n != 3 {
		t.Errorf("count %d, %v; the list is short, the conversations are kept", n, err)
	}
}

// TestDeletingAUserDeletesTheirConversations: the rows are theirs, and go with them.
func TestDeletingAUserDeletesTheirConversations(t *testing.T) {
	s, _, d := newStore(t)
	mine, err := s.Create(ctx, 1, "mine", Subject{}, "Epibot")
	if err != nil {
		t.Fatal(err)
	}
	theirs, _ := s.Create(ctx, 2, "theirs", Subject{}, "Epibot")
	if _, err := s.Append(ctx, 1, mine.ID, "person", map[string]string{"text": "q"}, 0, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Append(ctx, 2, theirs.ID, "person", map[string]string{"text": "q"}, 0, 0); err != nil {
		t.Fatal(err)
	}
	err = d.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`DELETE FROM users WHERE id = 1`)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Get(ctx, 1, mine.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("the conversation outlived its user: %v", err)
	}
	if n := entryRows(t, d, mine.ID); n != 0 {
		t.Errorf("%d entries outlived their user", n)
	}
	if n, err := s.Count(ctx, 1); err != nil || n != 0 {
		t.Errorf("count after deleting the user: %d %v", n, err)
	}
	if _, es, err := s.Get(ctx, 2, theirs.ID); err != nil || len(es) != 1 {
		t.Errorf("bia's conversation went too: %d entries, %v", len(es), err)
	}
}

func TestDeleteTakesTheEntries(t *testing.T) {
	s, _, d := newStore(t)
	conv, err := s.Create(ctx, 1, "q", Subject{}, "Epibot")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Append(ctx, 1, conv.ID, "person", map[string]string{"text": "q"}, 0, 0); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, 1, conv.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, 1, conv.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleting twice: %v", err)
	}
	if n := entryRows(t, d, conv.ID); n != 0 {
		t.Errorf("%d entries outlived their conversation", n)
	}
	if n, err := s.Count(ctx, 1); err != nil || n != 0 {
		t.Errorf("count after delete: %d %v", n, err)
	}
}

// A conversation whose plan runs is kept: deleting it would take the plan, and the run could no
// longer be stopped or recorded.
func TestDeleteRefusedWhileItsPlanRuns(t *testing.T) {
	s, _, d := newStore(t)
	conv, err := s.Create(ctx, 1, "q", Subject{}, "Epibot")
	if err != nil {
		t.Fatal(err)
	}
	err = d.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO plans (user_id, conversation_id, agent, action, risk, state, created_at, expires_at)
			VALUES (1, ?, 'Epibot', 'PATCH /checks/{id}', 'change', 'running', 'x', 'x')`, conv.ID)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, 1, conv.ID); !errors.Is(err, ErrPlanRuns) {
		t.Fatalf("deleting under a running plan: %v", err)
	}
	if _, _, err := s.Get(ctx, 1, conv.ID); err != nil {
		t.Errorf("the conversation went: %v", err)
	}
	_ = d.Write(ctx, func(tx *sql.Tx) error { _, err := tx.Exec(`UPDATE plans SET state = 'done'`); return err })
	if err := s.Delete(ctx, 1, conv.ID); err != nil {
		t.Errorf("deleting once the plan ended: %v", err)
	}
}

// TestPruneKeepsTheRecent: a conversation goes 30 days after its last entry, so one that was
// answered yesterday stays however old its first question is (spec 109, US4).
func TestPruneKeepsTheRecent(t *testing.T) {
	s, clk, d := newStore(t)
	old, err := s.Create(ctx, 1, "old", Subject{}, "Epibot")
	if err != nil {
		t.Fatal(err)
	}
	answered, _ := s.Create(ctx, 1, "answered", Subject{}, "Epibot")
	if _, err := s.Append(ctx, 1, old.ID, "person", map[string]string{"text": "q"}, 0, 0); err != nil {
		t.Fatal(err)
	}
	clk.Advance(29 * 24 * time.Hour)
	if _, err := s.Append(ctx, 1, answered.ID, "agent", map[string]string{"text": "a"}, 0, 0); err != nil {
		t.Fatal(err)
	}
	clk.Advance(2 * 24 * time.Hour)
	recent, _ := s.Create(ctx, 1, "recent", Subject{}, "Epibot")
	n, err := s.Prune(ctx, 30*24*time.Hour)
	if err != nil || n != 1 {
		t.Fatalf("pruned %d: %v", n, err)
	}
	if _, _, err := s.Get(ctx, 1, old.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("the old conversation stayed: %v", err)
	}
	if rows := entryRows(t, d, old.ID); rows != 0 {
		t.Errorf("%d entries of a pruned conversation stayed", rows)
	}
	if _, es, err := s.Get(ctx, 1, answered.ID); err != nil || len(es) != 1 {
		t.Errorf("an entry yesterday did not keep the conversation: %d entries, %v", len(es), err)
	}
	if _, _, err := s.Get(ctx, 1, recent.ID); err != nil {
		t.Errorf("the recent conversation went: %v", err)
	}
	if n, err := s.Prune(ctx, 30*24*time.Hour); err != nil || n != 0 {
		t.Errorf("a second prune took %d: %v", n, err)
	}
}

func TestSetWorkingRefusesASecondStep(t *testing.T) {
	s, clk, _ := newStore(t)
	conv, err := s.Create(ctx, 1, "q", Subject{}, "Epibot")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetWorking(ctx, 1, conv.ID, true); err != nil {
		t.Fatal(err)
	}
	got, _, err := s.Get(ctx, 1, conv.ID)
	if err != nil || got.State != "working" || got.WorkingSince == nil || !got.WorkingSince.Equal(clk.Now()) {
		t.Fatalf("working: %+v %v", got, err)
	}
	clk.Advance(time.Minute)
	if err := s.SetWorking(ctx, 1, conv.ID, true); !errors.Is(err, ErrBusy) {
		t.Errorf("a second step: %v", err)
	}
	got, _, _ = s.Get(ctx, 1, conv.ID)
	if got.WorkingSince == nil || !got.WorkingSince.Equal(clk.Now().Add(-time.Minute)) {
		t.Errorf("the refused start moved working_since: %+v", got)
	}
	if err := s.SetWorking(ctx, 1, conv.ID, false); err != nil {
		t.Fatal(err)
	}
	got, _, _ = s.Get(ctx, 1, conv.ID)
	if got.State != "idle" || got.WorkingSince != nil {
		t.Errorf("after the step: %+v", got)
	}
	if err := s.SetWorking(ctx, 1, conv.ID, true); err != nil {
		t.Errorf("a finished step frees the conversation: %v", err)
	}
}

// TestClearStaleFreesAStepThatStoppedMidWay: a server that restarted leaves a conversation working
// for ever; only the ones working for longer than the window go back to idle.
func TestClearStaleFreesAStepThatStoppedMidWay(t *testing.T) {
	s, clk, _ := newStore(t)
	stuck, err := s.Create(ctx, 1, "stuck", Subject{}, "Epibot")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetWorking(ctx, 1, stuck.ID, true); err != nil {
		t.Fatal(err)
	}
	clk.Advance(4 * time.Minute)
	fresh, _ := s.Create(ctx, 2, "fresh", Subject{}, "Epibot")
	if err := s.SetWorking(ctx, 2, fresh.ID, true); err != nil {
		t.Fatal(err)
	}
	idle, _ := s.Create(ctx, 1, "idle", Subject{}, "Epibot")
	n, err := s.ClearStale(ctx, 3*time.Minute)
	if err != nil || n != 1 {
		t.Fatalf("cleared %d: %v", n, err)
	}
	got, _, _ := s.Get(ctx, 1, stuck.ID)
	if got.State != "idle" || got.WorkingSince != nil {
		t.Errorf("the stuck conversation: %+v", got)
	}
	if got, _, _ = s.Get(ctx, 2, fresh.ID); got.State != "working" {
		t.Errorf("a step still within the window was cleared: %+v", got)
	}
	if got, _, _ = s.Get(ctx, 1, idle.ID); got.State != "idle" {
		t.Errorf("an idle conversation was touched: %+v", got)
	}
	if n, err := s.ClearStale(ctx, 3*time.Minute); err != nil || n != 0 {
		t.Errorf("a second clear took %d: %v", n, err)
	}
	if err := s.SetWorking(ctx, 1, stuck.ID, true); err != nil {
		t.Errorf("the freed conversation takes a step: %v", err)
	}
}

func TestEveryRoleIsKept(t *testing.T) {
	s, _, _ := newStore(t)
	conv, err := s.Create(ctx, 1, "q", Subject{}, "Epibot")
	if err != nil {
		t.Fatal(err)
	}
	for i, role := range Roles {
		e, err := s.Append(ctx, 1, conv.ID, role, map[string]string{"text": role}, 0, 0)
		if err != nil || e.Seq != i+1 || e.Role != role {
			t.Fatalf("role %s: %+v %v", role, e, err)
		}
	}
	if _, es, err := s.Get(ctx, 1, conv.ID); err != nil || len(es) != len(Roles) {
		t.Errorf("read back %d entries: %v", len(es), err)
	}
}

// TestAppendRefusesWhatItCannotKeep: a refused entry writes nothing and does not move the
// conversation's last entry.
func TestAppendRefusesWhatItCannotKeep(t *testing.T) {
	s, _, d := newStore(t)
	conv, err := s.Create(ctx, 1, "q", Subject{}, "Epibot")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Append(ctx, 1, conv.ID, "person", map[string]string{"text": "q"}, 0, 0); err != nil {
		t.Fatal(err)
	}
	before, _, _ := s.Get(ctx, 1, conv.ID)
	cases := []struct {
		name string
		role string
		body any
		want error
	}{
		{"no role", "", map[string]string{"text": "x"}, ErrBadRole},
		{"a role of the model", "system", map[string]string{"text": "x"}, ErrBadRole},
		{"the wrong case", "Person", map[string]string{"text": "x"}, ErrBadRole},
		{"too large", "person", map[string]string{"text": strings.Repeat("x", maxBody)}, ErrTooLarge},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := s.Append(ctx, 1, conv.ID, c.role, c.body, 0, 0); !errors.Is(err, c.want) {
				t.Fatalf("want %v, got %v", c.want, err)
			}
			if n := entryRows(t, d, conv.ID); n != 1 {
				t.Errorf("a refused entry left %d entries", n)
			}
			got, _, _ := s.Get(ctx, 1, conv.ID)
			if !got.UpdatedAt.Equal(before.UpdatedAt) {
				t.Errorf("a refused entry moved updated_at to %v", got.UpdatedAt)
			}
		})
	}
}

func TestEntryAtTheLimitIsKept(t *testing.T) {
	s, _, _ := newStore(t)
	conv, err := s.Create(ctx, 1, "q", Subject{}, "Epibot")
	if err != nil {
		t.Fatal(err)
	}
	body := map[string]string{"text": strings.Repeat("x", maxBody-len(`{"text":""}`))}
	e, err := s.Append(ctx, 1, conv.ID, "person", body, 0, 0)
	if err != nil || len(e.Body) != maxBody {
		t.Fatalf("an entry of exactly %d bytes: %d, %v", maxBody, len(e.Body), err)
	}
}

func TestAFullConversationRefusesMore(t *testing.T) {
	s, _, d := newStore(t)
	lower(t, &maxEntries, 3)
	conv, err := s.Create(ctx, 1, "q", Subject{}, "Epibot")
	if err != nil {
		t.Fatal(err)
	}
	for i := range 3 {
		if _, err := s.Append(ctx, 1, conv.ID, "person", map[string]string{"text": "q"}, 0, 0); err != nil {
			t.Fatalf("entry %d: %v", i+1, err)
		}
	}
	if _, err := s.Append(ctx, 1, conv.ID, "person", map[string]string{"text": "one more"}, 0, 0); !errors.Is(err, ErrFull) {
		t.Errorf("past the limit: %v", err)
	}
	if n := entryRows(t, d, conv.ID); n != 3 {
		t.Errorf("a refused entry left %d entries", n)
	}
	other, _ := s.Create(ctx, 1, "other", Subject{}, "Epibot")
	if _, err := s.Append(ctx, 1, other.ID, "person", map[string]string{"text": "q"}, 0, 0); err != nil {
		t.Errorf("the limit is per conversation: %v", err)
	}
}

func TestTooManyConversations(t *testing.T) {
	s, _, _ := newStore(t)
	lower(t, &maxPerUser, 2)
	first, err := s.Create(ctx, 1, "a", Subject{}, "Epibot")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create(ctx, 1, "b", Subject{}, "Epibot"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create(ctx, 1, "c", Subject{}, "Epibot"); !errors.Is(err, ErrTooMany) {
		t.Errorf("past the limit: %v", err)
	}
	if n, err := s.Count(ctx, 1); err != nil || n != 2 {
		t.Errorf("count %d, %v", n, err)
	}
	if _, err := s.Create(ctx, 2, "bia's", Subject{}, "Epibot"); err != nil {
		t.Errorf("the limit is per person: %v", err)
	}
	if err := s.Delete(ctx, 1, first.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create(ctx, 1, "c", Subject{}, "Epibot"); err != nil {
		t.Errorf("a deleted conversation frees a place: %v", err)
	}
}

// TestTitleIsCutOnARuneBoundary: the title is the first 120 characters of the question, whole
// characters in any language.
func TestTitleIsCutOnARuneBoundary(t *testing.T) {
	s, _, _ := newStore(t)
	question := "Por que o serviço do pve1 caiu? " + strings.Repeat("ção", 60)
	cases := []struct {
		name  string
		title string
		want  string
	}{
		{"short", "Check the web1 alert", "Check the web1 alert"},
		{"no question yet", "", ""},
		{"at the limit", strings.Repeat("a", 120), strings.Repeat("a", 120)},
		{"past the limit", strings.Repeat("a", 130), strings.Repeat("a", 120)},
		{"accents", strings.Repeat("á", 130), strings.Repeat("á", 120)},
		{"a question", question, string([]rune(question)[:120])},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			conv, err := s.Create(ctx, 1, c.title, Subject{}, "Epibot")
			if err != nil {
				t.Fatal(err)
			}
			if conv.Title != c.want {
				t.Fatalf("title %q, want %q", conv.Title, c.want)
			}
			if !utf8.ValidString(conv.Title) {
				t.Errorf("the cut broke a character: %q", conv.Title)
			}
			got, _, err := s.Get(ctx, 1, conv.ID)
			if err != nil || got.Title != c.want {
				t.Errorf("stored title %q: %v", got.Title, err)
			}
		})
	}
}

// Replace writes over one entry of the owner's conversation, of the role named, and nothing else
// (spec 113): another person's conversation, another seq or another role is not found.
func TestReplaceRewritesOneEntryOfTheOwner(t *testing.T) {
	s, clk, _ := newStore(t)
	c, err := s.Create(ctx, 1, "mark web1 on demand", Subject{}, "Epibot")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Append(ctx, 1, c.ID, "person", map[string]string{"text": "mark web1 on demand"}, 0, 0); err != nil {
		t.Fatal(err)
	}
	e, err := s.Append(ctx, 1, c.ID, "tool", map[string]string{"change": "waiting"}, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	clk.Advance(time.Minute)
	for _, bad := range []struct {
		user int64
		seq  int
		role string
	}{{2, e.Seq, "tool"}, {1, e.Seq + 1, "tool"}, {1, e.Seq, "proposal"}, {1, 1, "tool"}} {
		if err := s.Replace(ctx, bad.user, c.ID, bad.seq, bad.role, map[string]string{"change": "done"}); !errors.Is(err, ErrNotFound) {
			t.Errorf("%+v: %v", bad, err)
		}
	}
	if err := s.Replace(ctx, 1, c.ID, e.Seq, "tool", map[string]string{"change": "done"}); err != nil {
		t.Fatal(err)
	}
	got, entries, err := s.Get(ctx, 1, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || string(entries[1].Body) != `{"change":"done"}` || string(entries[0].Body) != `{"text":"mark web1 on demand"}` {
		t.Errorf("entries: %v", entries)
	}
	if !got.UpdatedAt.Equal(c.UpdatedAt) {
		t.Errorf("updated_at moved: %v → %v", c.UpdatedAt, got.UpdatedAt)
	}
	lower(t, &maxBody, 8)
	if err := s.Replace(ctx, 1, c.ID, e.Seq, "tool", map[string]string{"change": "done"}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("too large: %v", err)
	}
}
