// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package knowledge

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/inventory"
)

// lab is a small graph: switch sw-2; host web-01 depends on it, carries role=web, and has an
// nginx check; host app-01 depends on web-01.
func lab() []inventory.Node {
	return []inventory.Node{
		{Key: "host:sw-2", Name: "sw-2"},
		{Key: "host:web-01", Name: "web-01", Parents: []string{"host:sw-2"}},
		{Key: "check:12", Name: "web-01/nginx", Parents: []string{"host:web-01"}},
		{Key: "host:app-01", Name: "app-01", Parents: []string{"host:web-01"}},
	}
}

func newRetriever(t *testing.T) (*Retriever, *Store) {
	s, _ := newStore(t)
	r := &Retriever{Store: s, Graph: lab, Labels: func(_ context.Context, host string) (map[string]string, error) {
		if host == "web-01" {
			return map[string]string{"role": "web"}, nil
		}
		return nil, inventory.ErrNotFound
	}}
	return r, s
}

func add(t *testing.T, s *Store, typ, title string, subjects []string, fields map[string]string) Entry {
	t.Helper()
	if fields == nil {
		fields = map[string]string{}
	}
	e, err := s.Create(ctx, alex, Input{Type: typ, Title: title, Subjects: subjects, Fields: fields})
	if err != nil {
		t.Fatal(err)
	}
	s.Clock.(interface{ Advance(time.Duration) }).Advance(time.Minute)
	return e
}

func fixOf(fix string) map[string]string { return map[string]string{"symptom": "down", "fix": fix} }

func TestRetrievalOrder(t *testing.T) {
	r, s := newRetriever(t)
	old := add(t, s, Resolution, "older fix on web-01", []string{"host:web-01"}, fixOf("restart"))
	add(t, s, Note, "unrelated note on app-02", []string{"host:app-02"}, nil)
	newer := add(t, s, Resolution, "newer fix on web-01", []string{"host:web-01"}, fixOf("reboot"))
	issue := add(t, s, KnownIssue, "web-01 slow at backups", []string{"host:web-01"}, map[string]string{"symptom": "slow"})
	runbook := add(t, s, Runbook, "Web tier runbook", []string{"label:role=web"}, map[string]string{"when": "a web host fails", "url": "https://wiki.example.com/web"})
	sw := add(t, s, Note, "sw-2 port 7 is flaky", []string{"host:sw-2"}, nil)
	nginx := add(t, s, Resolution, "nginx worker leak", []string{"check:12"}, fixOf("reload nginx"))
	text := add(t, s, Note, "Timeouts after the certificate rotation", []string{Any}, nil)
	add(t, s, Note, "The patch cable", []string{"host:far-away"}, nil) // shares only "the" with the reason

	res, err := r.ForObject(ctx, "host:web-01")
	if err != nil {
		t.Fatal(err)
	}
	type row struct {
		id     int64
		reason string
		via    string
	}
	var got []row
	for _, e := range res.Entries {
		got = append(got, row{e.Entry.ID, e.Reason, e.Via})
	}
	// The known issue first in its rank, then most recently confirmed; neighbours: the switch it
	// depends on, its nginx check, app-01 that depends on it. The certificate note does not match.
	want := []row{
		{issue.ID, BySubject, "host:web-01"}, {newer.ID, BySubject, "host:web-01"}, {old.ID, BySubject, "host:web-01"},
		{runbook.ID, ByLabel, "label:role=web"},
		{nginx.ID, ByNeighbour, "check:12"}, {sw.ID, ByNeighbour, "host:sw-2"},
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("got  %v\nwant %v", got, want)
	}
	// Last time: resolutions of the host's family, newest first, the nginx check included.
	if want := []int64{nginx.ID, newer.ID, old.ID}; !slices.Equal(res.LastTime, want) {
		t.Errorf("last time %v, want %v", res.LastTime, want)
	}

	// From the check: the host is its own (rank 1); text fills with the reason's words.
	res, err = r.retrieve(ctx, r.graph(), Target{Key: "check:12/blips", Name: "web-01/nginx", Reason: "failed: the certificate expired"})
	if err != nil {
		t.Fatal(err)
	}
	// The host's known issue still leads rank 1 (known issues first); the check's own fix is rank 1.
	if !slices.ContainsFunc(res.Entries, func(e Retrieved) bool { return e.Entry.ID == nginx.ID && e.Rank == 1 }) ||
		res.Entries[0].Entry.ID != issue.ID {
		t.Errorf("for the check: %+v", res.Entries)
	}
	last := res.Entries[len(res.Entries)-1]
	if last.Entry.ID != text.ID || last.Reason != ByText || last.Rank != 4 {
		t.Errorf("text match: %+v", last)
	}
	for _, e := range res.Entries {
		if e.Entry.Title == "The patch cable" {
			t.Error("a stopword matched")
		}
	}
}

// Two broad entries, each tied to the twenty hosts a host depends on, do not fill the neighbours'
// rank by themselves: one row an entry, not one a subject.
func TestRetrievalOfBroadEntries(t *testing.T) {
	r, s := newRetriever(t)
	var nodes []inventory.Node
	var parents, subjects []string
	for i := range 20 {
		key := fmt.Sprintf("host:sw-%02d", i)
		nodes = append(nodes, inventory.Node{Key: key, Name: key[5:]})
		parents, subjects = append(parents, key), append(subjects, key)
	}
	r.Graph = func() []inventory.Node {
		return append(nodes, inventory.Node{Key: "host:web-01", Name: "web-01", Parents: parents})
	}
	narrow := add(t, s, Resolution, "sw-05 firmware fix", []string{"host:sw-05"}, fixOf("downgrade"))
	add(t, s, KnownIssue, "power cut", subjects, map[string]string{"symptom": "all down"})
	add(t, s, KnownIssue, "firmware 3.1", subjects, map[string]string{"symptom": "flapping"})
	res, err := r.ForObject(ctx, "host:web-01")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Entries) != 3 || !slices.ContainsFunc(res.Entries, func(e Retrieved) bool { return e.Entry.ID == narrow.ID }) {
		t.Errorf("%d entries, the narrow one among them: %v", len(res.Entries), slices.ContainsFunc(res.Entries, func(e Retrieved) bool { return e.Entry.ID == narrow.ID }))
	}
}

func TestRetrievalLeavesOut(t *testing.T) {
	r, s := newRetriever(t)
	draft, _ := s.Create(ctx, alex, Input{Type: Note, Title: "draft", Subjects: []string{"host:web-01"}, Status: Draft})
	archived := add(t, s, Note, "archived", []string{"host:web-01"}, nil)
	if _, err := s.Archive(ctx, alex, archived.ID, archived.Version); err != nil {
		t.Fatal(err)
	}
	add(t, s, KnownIssue, "expired", []string{"host:web-01"}, map[string]string{"symptom": "x", "until": "2026-10-23"})
	for i := 0; i < 12; i++ {
		add(t, s, Note, fmt.Sprintf("note %d", i), []string{"host:web-01"}, nil)
	}
	res, err := r.ForObject(ctx, "host:web-01")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Entries) != maxRetrieved {
		t.Errorf("%d entries, want %d", len(res.Entries), maxRetrieved)
	}
	for _, e := range res.Entries {
		if e.Entry.ID == draft.ID || e.Entry.Title == "archived" || e.Entry.Title == "expired" {
			t.Errorf("retrieved %q", e.Entry.Title)
		}
	}
}

func TestRetrievalOfRemovedObject(t *testing.T) {
	r, s := newRetriever(t)
	e := add(t, s, Resolution, "old VM", []string{"host:gone-01"}, fixOf("rebuilt"))
	res, err := r.ForObject(ctx, "host:gone-01")
	if err != nil || len(res.Entries) != 1 || res.Entries[0].Entry.ID != e.ID {
		t.Fatalf("removed object: %+v %v", res, err)
	}
}

func TestRetrievalForIncident(t *testing.T) {
	r, s := newRetriever(t)
	now := db.FormatTime(s.Clock.Now())
	if err := s.DB.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO incidents (id, root, root_name, severity, state, reason, opened_at)
			VALUES (5, 'host:sw-2', 'sw-2', 'critical', 'open', 'no reply to ping', ?)`, now); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO incident_impacts (incident_id, object, name, since) VALUES (5, 'host:db-09', 'db-09', ?)`, now)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	impacted := add(t, s, Note, "db-09 needs a manual mount", []string{"host:db-09"}, nil)
	res, err := r.ForIncident(ctx, 5)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(res.Entries, func(e Retrieved) bool { return e.Entry.ID == impacted.ID && e.Reason == ByNeighbour }) {
		t.Errorf("impacted object's knowledge missing: %+v", res.Entries)
	}
	if _, err := r.ForIncident(ctx, 99); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing incident: %v", err)
	}
}

// The vantage host is every probe's parent only to hold incidents (spec 019): its page does not
// list every host's knowledge as a neighbour's, nor does a host list the vantage's (#278).
func TestVantageIsNoNeighbour(t *testing.T) {
	s, _ := newStore(t)
	r := &Retriever{Store: s, Graph: func() []inventory.Node {
		return []inventory.Node{
			{Key: "host:internet", Name: "internet"},
			{Key: "host:sw-2", Name: "sw-2"},
			{Key: "host:web-01", Name: "web-01", Parents: []string{"host:sw-2", "host:internet"}, Vantage: []string{"host:internet"}},
			{Key: "check:7", Name: "internet/speed", Parents: []string{"host:internet"}},
		}
	}}
	web := add(t, s, Note, "web-01 was switched off on purpose", []string{"host:web-01"}, nil)
	net := add(t, s, Note, "the provider throttles at night", []string{"host:internet"}, nil)
	sw := add(t, s, Note, "sw-2 port 7 is flaky", []string{"host:sw-2"}, nil)

	for _, key := range []string{"host:internet", "check:7"} {
		res, err := r.ForObject(ctx, key)
		if err != nil {
			t.Fatal(err)
		}
		var ids []int64
		for _, e := range res.Entries {
			ids = append(ids, e.Entry.ID)
		}
		if !slices.Equal(ids, []int64{net.ID}) {
			t.Errorf("%s: entries %v, want only %d (not web-01's %d)", key, ids, net.ID, web.ID)
		}
	}
	res, err := r.ForObject(ctx, "host:web-01")
	if err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for _, e := range res.Entries {
		ids = append(ids, e.Entry.ID)
	}
	if !slices.Equal(ids, []int64{web.ID, sw.ID}) {
		t.Errorf("web-01: entries %v, want its own %d and the switch's %d", ids, web.ID, sw.ID)
	}
}
