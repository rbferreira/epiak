// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package knowledge

import (
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// seedBulk writes n entries straight into the tables, as an import of a large base would: titles and
// bodies that hold "disk" a different number of times, so bm25 tells them apart, every tenth archived
// and every other one a note.
func seedBulk(t *testing.T, s *Store, n int) {
	t.Helper()
	err := s.DB.Write(ctx, func(tx *sql.Tx) error {
		for i := 0; i < n; i++ {
			typ, status := Resolution, Confirmed
			if i%2 == 1 {
				typ = Note
			}
			if i%10 == 9 {
				status = Archived
			}
			title := fmt.Sprintf("Entry %d", i)
			if i%25 == 0 {
				title = fmt.Sprintf("Disk entry %d", i)
			}
			body := strings.Repeat("disk ", i%7+1) + strings.Repeat("filler ", 20)
			if i%100 == 3 {
				body += " rareword"
			}
			res, err := tx.ExecContext(ctx, `INSERT INTO knowledge_entries (type, title, body, fields, fields_text, status, origin, created_by, created_at, updated_at)
				VALUES (?, ?, ?, '{}', '', ?, 'person', 'alex', ?, ?)`, typ, title, body, status,
				fmt.Sprintf("2026-10-24T12:%02d:%02dZ", i/60%60, i%60), fmt.Sprintf("2026-10-24T12:%02d:%02dZ", i/60%60, i%60))
			if err != nil {
				return err
			}
			id, _ := res.LastInsertId()
			subject := "host:a"
			if i%3 == 0 {
				subject = "host:b"
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO knowledge_subjects (entry_id, subject) VALUES (?, ?)`, id, subject); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// reference is how a page was found before spec 073: every match joined to its entry, counted and
// ranked together.
func reference(t *testing.T, s *Store, f Filter) (ids []int64, count int) {
	t.Helper()
	if f.Status == "" {
		f.Status = Confirmed
	}
	where, args := "e.status = ? AND knowledge_fts MATCH ?", []any{f.Status, matchAll(f.Query)}
	if f.Type != "" {
		where += " AND e.type = ?"
		args = append(args, f.Type)
	}
	if f.Subject != "" {
		where += " AND EXISTS (SELECT 1 FROM knowledge_subjects k WHERE k.entry_id = e.id AND k.subject = ?)"
		args = append(args, f.Subject)
	}
	from := ` FROM knowledge_entries e JOIN knowledge_fts ON knowledge_fts.rowid = e.id WHERE ` + where
	if err := s.DB.Read().QueryRowContext(ctx, `SELECT COUNT(*)`+from, args...).Scan(&count); err != nil {
		t.Fatal(err)
	}
	rows, err := s.DB.Read().QueryContext(ctx, `SELECT e.id`+from+` ORDER BY bm25(knowledge_fts, 10.0, 1.0, 3.0), e.id DESC LIMIT ? OFFSET ?`,
		append(args, f.Limit, f.Offset)...)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	return ids, count
}

// The order, the filters and the pages are the ones the join gave; only the total stops at the cap.
func TestSearchMatchesTheJoin(t *testing.T) {
	s, _ := newStore(t)
	seedBulk(t, s, 1300)
	for _, f := range []Filter{
		{Query: "disk"},
		{Query: "disk", Offset: 50},
		{Query: "disk", Offset: 990, Limit: 50},
		{Query: "disk", Offset: 1050, Limit: 200},
		{Query: "disk", Offset: 5000},
		{Query: "dis"},
		{Query: "disk entry"},
		{Query: "entry 12"},
		{Query: "disk", Type: Note},
		{Query: "disk", Status: Archived, Limit: 10},
		{Query: "disk", Subject: "host:b"},
		{Query: "disk", Subject: "host:b", Type: Resolution, Offset: 100},
		{Query: "rareword"},
		{Query: "nothingmatchesthis"},
	} {
		g := f
		if g.Limit == 0 {
			g.Limit = 50
		}
		want, count := reference(t, s, g)
		page, err := s.Search(ctx, f)
		if err != nil {
			t.Fatalf("%+v: %v", f, err)
		}
		got := make([]int64, len(page.Entries))
		for i, e := range page.Entries {
			got[i] = e.ID
		}
		if !slices.Equal(got, want) {
			t.Errorf("%+v: ids %v, want %v", f, got, want)
		}
		wantTotal, wantCapped := min(count, TotalCap), count > TotalCap
		if page.Total != wantTotal || page.Capped != wantCapped {
			t.Errorf("%+v: total %d capped %v, want %d %v (exact count %d)", f, page.Total, page.Capped, wantTotal, wantCapped, count)
		}
	}
}

// A word nearly every entry holds counts to the cap and says so; a narrower search stays exact.
func TestSearchTotalIsCapped(t *testing.T) {
	s, _ := newStore(t)
	seedBulk(t, s, 1300) // 1170 confirmed
	p, err := s.Search(ctx, Filter{Query: "disk"})
	if err != nil || p.Total != TotalCap || !p.Capped || len(p.Entries) != 50 {
		t.Fatalf("common word: total %d capped %v entries %d, %v", p.Total, p.Capped, len(p.Entries), err)
	}
	p, err = s.Search(ctx, Filter{Query: "disk", Offset: 1150, Limit: 100})
	if err != nil || len(p.Entries) != 20 || !p.Capped {
		t.Errorf("past the cap the matches are still listed: %d entries, capped %v, %v", len(p.Entries), p.Capped, err)
	}
	p, err = s.Search(ctx, Filter{Query: "disk", Type: Note})
	if err != nil || p.Total != 520 || p.Capped {
		t.Errorf("under the cap: total %d capped %v, %v", p.Total, p.Capped, err)
	}
	p, err = s.Search(ctx, Filter{Query: "rareword"})
	if err != nil || p.Total != 13 || p.Capped {
		t.Errorf("rare word: total %d capped %v, %v", p.Total, p.Capped, err)
	}
	// A list without words keeps its exact total.
	p, err = s.Search(ctx, Filter{})
	if err != nil || p.Total != 1170 || p.Capped {
		t.Errorf("plain list: total %d capped %v, %v", p.Total, p.Capped, err)
	}
}

// The title weighs more than the body, then the type's fields; equal matches go newest first.
func TestSearchRanking(t *testing.T) {
	s, clk := newStore(t)
	mk := func(title, body string) int64 {
		in := resolutionIn()
		in.Type, in.Title, in.Body, in.Fields = Note, title, body, nil
		e, err := s.Create(ctx, alex, in)
		if err != nil {
			t.Fatal(err)
		}
		clk.Advance(1e9)
		return e.ID
	}
	inBody := mk("Nightly job", "the proxy restarted")
	inTitle := mk("Proxy restarts", "nothing else")
	twinOld := mk("Proxy twin", "same")
	twinNew := mk("Proxy twin", "same")
	p, err := s.Search(ctx, Filter{Query: "proxy"})
	if err != nil || len(p.Entries) != 4 {
		t.Fatalf("%d entries, %v", len(p.Entries), err)
	}
	var got []int64
	for _, e := range p.Entries {
		got = append(got, e.ID)
	}
	if got[3] != inBody {
		t.Errorf("a body match must come last: %v", got)
	}
	if slices.Index(got, twinNew) >= slices.Index(got, twinOld) {
		t.Errorf("equal matches must go newest first: %v (old %d, new %d, title %d)", got, twinOld, twinNew, inTitle)
	}
}

// Any word is enough when asked so: a question in one language finds the entry in another by the
// words it carries in both, and words that say nothing find nothing (#464).
func TestSearchAnyWord(t *testing.T) {
	s, _ := newStore(t)
	in := resolutionIn()
	in.Type, in.Title, in.Body, in.Fields = Note, "Start order after a power cut", "dns1 first", nil
	e, err := s.Create(ctx, alex, in)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		filter Filter
		want   int
	}{
		{Filter{Query: "ordem ligar order power"}, 0},
		{Filter{Query: "ordem ligar order power", AnyWord: true}, 1},
		{Filter{Query: "ordem ligar", AnyWord: true}, 0},
		{Filter{Query: "que para the", AnyWord: true}, 0},
	} {
		p, err := s.Search(ctx, c.filter)
		if err != nil || len(p.Entries) != c.want || p.Total != c.want || (c.want == 1 && p.Entries[0].ID != e.ID) {
			t.Errorf("%+v: %+v %v", c.filter, p, err)
		}
	}
}
