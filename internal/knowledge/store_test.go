// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package knowledge

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"time"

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
	clk := clock.NewFake(time.Date(2026, 10, 24, 12, 0, 0, 0, time.UTC))
	return &Store{DB: d, Clock: clk}, clk
}

var (
	alex  = Actor{Name: "alex"}
	token = Actor{Name: "alex", Token: true}
)

func resolutionIn() Input {
	return Input{Type: Resolution, Title: "NAS drops off the network", Subjects: []string{"host:nas"},
		Fields: map[string]string{"symptom": "no reply to ping", "fix": "reboot the NIC"}}
}

// TestFTS5 is ADR-0015's build check: the driver must create the index Epiak uses, and fold accents.
func TestFTS5(t *testing.T) {
	s, _ := newStore(t)
	in := resolutionIn()
	in.Title = "Janela de manutenção do NAS"
	if _, err := s.Create(ctx, alex, in); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{"manutencao", "MANUTENÇÃO", "manut", "nic"} {
		got, n, err := s.List(ctx, Filter{Query: q})
		if err != nil || n != 1 || len(got) != 1 {
			t.Errorf("search %q: %d results, %v", q, n, err)
		}
	}
}

func TestValidation(t *testing.T) {
	s, _ := newStore(t)
	long := func(n int) string { return string(make([]rune, n)) }
	cases := []struct {
		name  string
		edit  func(*Input)
		field string
		code  string
	}{
		{"no type", func(in *Input) { in.Type = "howto" }, "type", "invalid_choice"},
		{"no title", func(in *Input) { in.Title = "  " }, "title", "knowledge_required"},
		{"long title", func(in *Input) { in.Title = "x" + long(200) }, "title", "knowledge_too_long"},
		{"no symptom", func(in *Input) { delete(in.Fields, "symptom") }, "symptom", "knowledge_required"},
		{"confirmed without fix", func(in *Input) { delete(in.Fields, "fix") }, "fix", "knowledge_required"},
		{"unknown field", func(in *Input) { in.Fields["when"] = "x" }, "fields", "knowledge_unknown_field"},
		{"no subject", func(in *Input) { in.Subjects = nil }, "subjects", "knowledge_required"},
		{"bad subject", func(in *Input) { in.Subjects = []string{"server:nas"} }, "subjects", "invalid_subject"},
		{"bad label", func(in *Input) { in.Subjects = []string{"label:role"} }, "subjects", "invalid_subject"},
		{"model from a session", func(in *Input) { in.Model = "llama3" }, "model", "knowledge_model_tokens_only"},
	}
	for _, c := range cases {
		in := resolutionIn()
		c.edit(&in)
		_, err := s.Create(ctx, alex, in)
		var fe *FieldError
		if !errors.As(err, &fe) || fe.Field != c.field || fe.Code != c.code {
			t.Errorf("%s: got %v, want %s/%s", c.name, err, c.field, c.code)
		}
	}
	runbook := Input{Type: Runbook, Title: "DB failover", Subjects: []string{"label:role=db"}, Fields: map[string]string{"when": "primary down"}}
	if _, err := s.Create(ctx, alex, runbook); err == nil {
		t.Error("a runbook needs steps or a url")
	}
	runbook.Fields["url"] = "javascript:alert(1)"
	if _, err := s.Create(ctx, alex, runbook); err == nil {
		t.Error("a runbook url must be http or https")
	}
	runbook.Fields["url"] = "https://wiki.example.com/db"
	if _, err := s.Create(ctx, alex, runbook); err != nil {
		t.Error(err)
	}
	// A draft may lack the fix: someone fills it before confirming.
	draft := resolutionIn()
	delete(draft.Fields, "fix")
	draft.Status = Draft
	if _, err := s.Create(ctx, alex, draft); err != nil {
		t.Error(err)
	}
}

func TestLifecycle(t *testing.T) {
	s, _ := newStore(t)
	in := resolutionIn()
	delete(in.Fields, "fix")
	in.Status = Draft
	in.Incidents = []int64{7, 7, 3}
	e, err := s.Create(ctx, alex, in)
	if err != nil {
		t.Fatal(err)
	}
	if e.Status != Draft || e.Origin != ByPerson || !slices.Equal(e.Incidents, []int64{3, 7}) || e.Version != 1 {
		t.Fatalf("created %+v", e)
	}
	if n, _ := s.Summary(ctx); n != 1 {
		t.Errorf("summary %d", n)
	}
	in.Fields["fix"] = "reboot the NIC"
	in.Version = 1
	if _, err := s.Confirm(ctx, token, e.ID, in); !errors.Is(err, ErrPeopleOnly) {
		t.Errorf("a token confirmed: %v", err)
	}
	in.Version = 9
	if _, err := s.Confirm(ctx, alex, e.ID, in); !errors.Is(err, ErrVersionConflict) {
		t.Errorf("stale version: %v", err)
	}
	in.Version = 1
	e, err = s.Confirm(ctx, alex, e.ID, in)
	if err != nil || e.Status != Confirmed || e.ConfirmedBy == nil || *e.ConfirmedBy != "alex" || e.Version != 2 {
		t.Fatalf("confirm: %+v %v", e, err)
	}
	if _, err := s.Discard(ctx, alex, e.ID, e.Version); !errors.Is(err, ErrNotDraft) {
		t.Errorf("a confirmed entry was discarded: %v", err)
	}
	in.Title = "edited by a token"
	in.Version = e.Version
	if _, err := s.Update(ctx, token, e.ID, in); !errors.Is(err, ErrPeopleOnly) {
		t.Errorf("a token edited a confirmed entry: %v", err)
	}
	if _, err := s.Archive(ctx, token, e.ID, e.Version); !errors.Is(err, ErrPeopleOnly) {
		t.Errorf("a token archived: %v", err)
	}
	e, err = s.Archive(ctx, alex, e.ID, e.Version)
	if err != nil || e.Status != Archived {
		t.Fatalf("archive: %v", err)
	}
	if list, _, _ := s.List(ctx, Filter{}); len(list) != 0 {
		t.Error("an archived entry is in the default list")
	}
	if list, _, _ := s.List(ctx, Filter{Status: Archived}); len(list) != 1 {
		t.Error("the archived filter does not find it")
	}
	if e, err = s.Restore(ctx, alex, e.ID, e.Version); err != nil || e.Status != Confirmed {
		t.Fatalf("restore: %v", err)
	}
}

func TestTokensWriteDrafts(t *testing.T) {
	s, _ := newStore(t)
	in := resolutionIn()
	in.Status = Confirmed
	in.Model = "qwen3-max"
	e, err := s.Create(ctx, token, in)
	if err != nil {
		t.Fatal(err)
	}
	if e.Status != Draft || e.Origin != ByAI || e.Model != "qwen3-max" {
		t.Fatalf("token entry %+v", e)
	}
	in.Title = "rewritten by the model"
	in.Version = e.Version
	if e, err = s.Update(ctx, token, e.ID, in); err != nil || e.Title != "rewritten by the model" {
		t.Fatalf("a token edits its draft: %v", err)
	}
	if _, err := s.Discard(ctx, token, e.ID, e.Version); !errors.Is(err, ErrPeopleOnly) {
		t.Errorf("a token discarded: %v", err)
	}
	if _, err := s.Discard(ctx, alex, e.ID, e.Version); err != nil {
		t.Errorf("a person discards: %v", err)
	}
	if _, err := s.Get(ctx, e.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("discarded draft still there: %v", err)
	}
}

func TestSearch(t *testing.T) {
	s, clk := newStore(t)
	for _, title := range []string{"Certificate renewal on the proxy", "Disk full on the NAS", "Proxy restarts at night"} {
		in := resolutionIn()
		in.Title = title
		if _, err := s.Create(ctx, alex, in); err != nil {
			t.Fatal(err)
		}
		clk.Advance(time.Minute)
	}
	got, n, err := s.List(ctx, Filter{Query: "proxy"})
	if err != nil || n != 2 {
		t.Fatalf("proxy: %d %v", n, err)
	}
	// Characters of the FTS5 syntax are words apart, never syntax.
	for _, q := range []string{`proxy" OR "nas`, "NEAR(proxy)", "-proxy", "proxy*", `"`, "AND"} {
		if _, _, err := s.List(ctx, Filter{Query: q}); err != nil {
			t.Errorf("query %q: %v", q, err)
		}
	}
	if _, n, _ := s.List(ctx, Filter{Query: "certif rene"}); n != 1 {
		t.Errorf("prefix of the last word: %d", n)
	}
	if got[0].Title == "" {
		t.Error("empty title")
	}
	if _, n, _ := s.List(ctx, Filter{Subject: "host:nas", Type: Resolution}); n != 3 {
		t.Errorf("subject filter: %d", n)
	}
}

func TestExpired(t *testing.T) {
	s, clk := newStore(t)
	in := Input{Type: KnownIssue, Title: "Backup job slow on Sundays", Subjects: []string{"host:nas"},
		Fields: map[string]string{"symptom": "backup takes 6 h", "until": "2026-10-24"}}
	e, err := s.Create(ctx, alex, in)
	if err != nil || e.Expired {
		t.Fatalf("on its last day: %+v %v", e, err)
	}
	clk.Advance(24 * time.Hour)
	if e, _ = s.Get(ctx, e.ID); !e.Expired {
		t.Error("not expired the day after")
	}
	var until sql.NullString
	_ = s.DB.Read().QueryRow(`SELECT until FROM knowledge_entries WHERE id = ?`, e.ID).Scan(&until)
	if until.String != "2026-10-24" {
		t.Errorf("until column %q", until.String)
	}
}

// TestDiscardMany: the drafts listed go in one step, anything else is reported and kept, and a
// token may not (spec 084).
func TestDiscardMany(t *testing.T) {
	s, _ := newStore(t)
	in := resolutionIn()
	var drafts []int64
	for _, title := range []string{"first", "second", "third"} {
		in.Title = title
		d, err := s.CreateByAI(ctx, "qwen3.8-max", in)
		if err != nil {
			t.Fatal(err)
		}
		drafts = append(drafts, d.ID)
	}
	kept, err := s.Create(ctx, alex, resolutionIn())
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.DiscardMany(ctx, token, drafts); !errors.Is(err, ErrPeopleOnly) {
		t.Fatalf("a token discarded many: %v", err)
	}
	c, err := s.Counts(ctx)
	if err != nil || c != (Counts{Drafts: 3, Confirmed: 1}) {
		t.Fatalf("counts %+v, %v", c, err)
	}

	gone, skipped, err := s.DiscardMany(ctx, alex, []int64{drafts[0], drafts[1], drafts[0], kept.ID, 999})
	if err != nil {
		t.Fatal(err)
	}
	if len(gone) != 2 || gone[0].ID != drafts[0] || gone[1].ID != drafts[1] {
		t.Errorf("discarded %+v", gone)
	}
	want := []Skipped{{ID: kept.ID, Reason: "not_draft"}, {ID: 999, Reason: "not_found"}}
	if !slices.Equal(skipped, want) {
		t.Errorf("skipped %+v, want %+v", skipped, want)
	}
	if _, err := s.Get(ctx, kept.ID); err != nil {
		t.Errorf("a confirmed entry went: %v", err)
	}
	if _, err := s.Get(ctx, drafts[2]); err != nil {
		t.Errorf("a draft that was not listed went: %v", err)
	}
	if c, _ := s.Counts(ctx); c != (Counts{Drafts: 1, Confirmed: 1}) {
		t.Errorf("counts after %+v", c)
	}

	// Status all lists every status.
	page, err := s.Search(ctx, Filter{Status: All})
	if err != nil || page.Total != 2 {
		t.Errorf("all: %d, %v", page.Total, err)
	}
	page, err = s.Search(ctx, Filter{Status: All, Query: "NAS"})
	if err != nil || page.Total == 0 {
		t.Errorf("all with a search: %d, %v", page.Total, err)
	}
}
