// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package knowledge

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// words splits what a person typed into the words FTS5 indexes. Its query syntax (AND, NEAR,
// quotes, *, -) is never passed through: research R2.
func words(q string) []string {
	return strings.FieldsFunc(q, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}

// matchAll is an FTS5 query where every word must match as the start of a word, so "certif rene"
// finds "certificate renewal" and results follow typing.
func matchAll(q string) string {
	ws := words(q)
	for i, w := range ws {
		ws[i] = `"` + w + `"*`
	}
	return strings.Join(ws, " ")
}

// stopwords say nothing about a failure: common English and Portuguese words, and those every
// failure reason has. Without them, "the" in an error message matches any note.
var stopwords = map[string]bool{}

func init() {
	for _, w := range strings.Fields(`the and for with from that this was were are has have had not but could would
		because been into than then there their its also after before when while made make can cannot does did any
		all out off our you your which what who how why will just only very more most some such
		que com para por uma umas uns não nao foi era são sao dos das nos nas pelo pela como mais mas ele ela isso
		isto este esta porque quando sem sob sobre entre até ate ser está esta estão estao tem têm
		failed failure error errors falhou falha erro erros`) {
		stopwords[w] = true
	}
}

// matchAny is an FTS5 query where any word may match, for retrieval by text (rank 4). Words of
// one or two letters and stopwords say little and are left out.
func matchAny(text string) string {
	var ws []string
	for _, w := range words(text) {
		if utf8.RuneCountInString(w) > 2 && !stopwords[strings.ToLower(w)] {
			ws = append(ws, `"`+w+`"`)
		}
		if len(ws) == 12 {
			break
		}
	}
	return strings.Join(ws, " OR ")
}

// Filter narrows a list of entries.
type Filter struct {
	Query   string
	AnyWord bool // any word of Query is enough, best match first; without it every word must match
	Type    string
	Status  string // default confirmed; All lists every status
	Subject string
	Limit   int // default 50, at most 200
	Offset  int
}

// All is the status that lists drafts, confirmed and archived entries together (spec 084).
const All = "all"

// bodyPreview is how much of a body a list carries.
const bodyPreview = 300

// Page is a page of entries and how many match.
type Page struct {
	Entries []Entry
	Total   int
	// Capped says Total is a lower bound: a text search with more than TotalCap matches counts to
	// TotalCap and stops (spec 073).
	Capped bool
}

// TotalCap is how far a text search counts its matches.
const TotalCap = 1000

// idBatch is how many ranked ids are tested against the filters at once.
const idBatch = 256

// List returns a page of entries and how many match: see Search.
func (s *Store) List(ctx context.Context, f Filter) ([]Entry, int, error) {
	p, err := s.Search(ctx, f)
	return p.Entries, p.Total, err
}

// Search returns a page of entries and how many match. Drafts come oldest first (the queue), the
// rest newest first, or best match first with a query. A query counts its matches only up to
// TotalCap, and ranks through the full-text index alone: it joins the entries only for the ids it
// needs, so a word that almost every entry holds does not read almost every entry (spec 073).
func (s *Store) Search(ctx context.Context, f Filter) (Page, error) {
	if f.Status == "" {
		f.Status = Confirmed
	}
	if f.Limit <= 0 || f.Limit > 200 {
		f.Limit = 50
	}
	where, args := []string{"1 = 1"}, []any{}
	if f.Status != All {
		where, args = []string{"e.status = ?"}, []any{f.Status}
	}
	if f.Type != "" {
		where = append(where, "e.type = ?")
		args = append(args, f.Type)
	}
	if f.Subject != "" {
		where = append(where, "EXISTS (SELECT 1 FROM knowledge_subjects s WHERE s.entry_id = e.id AND s.subject = ?)")
		args = append(args, f.Subject)
	}
	cond := strings.Join(where, " AND ")
	match := matchAll
	if f.AnyWord {
		match = matchAny
	}
	if m := match(f.Query); m != "" {
		return s.searchText(ctx, f, m, cond, args)
	} else if strings.TrimSpace(f.Query) != "" {
		return Page{Entries: []Entry{}}, nil // only signs, or words that say nothing: nothing can match
	}
	order := "e.updated_at DESC, e.id DESC"
	if f.Status == Draft {
		order = "e.created_at, e.id"
	}
	var total int
	if err := s.DB.Read().QueryRowContext(ctx, `SELECT COUNT(*) FROM knowledge_entries e WHERE `+cond, args...).Scan(&total); err != nil {
		return Page{}, fmt.Errorf("knowledge: count: %w", err)
	}
	rows, err := s.DB.Read().QueryContext(ctx, `SELECT `+prefixed("e.")+` FROM knowledge_entries e WHERE `+cond+
		` ORDER BY `+order+` LIMIT ? OFFSET ?`, append(args, f.Limit, f.Offset)...)
	if err != nil {
		return Page{}, fmt.Errorf("knowledge: list: %w", err)
	}
	list, err := s.scanPreviews(rows)
	if err != nil {
		return Page{}, err
	}
	return Page{Entries: list, Total: total}, s.fill(ctx, list)
}

// scanPreviews reads entries from rows, closes them and cuts the bodies to bodyPreview.
func (s *Store) scanPreviews(rows *sql.Rows) ([]Entry, error) {
	defer func() { _ = rows.Close() }()
	list := []Entry{}
	for rows.Next() {
		e, err := s.scan(rows)
		if err != nil {
			return nil, err
		}
		if r := []rune(e.Body); len(r) > bodyPreview {
			e.Body = string(r[:bodyPreview]) + "…"
		}
		list = append(list, e)
	}
	return list, rows.Err()
}

// searchText ranks the matches of an FTS5 query by bm25 (title weighs most, then the type's fields,
// then the body; ties newest first) without touching the entries, tests the filters on the ids in
// that order, and reads only the entries of the page.
func (s *Store) searchText(ctx context.Context, f Filter, match, cond string, args []any) (Page, error) {
	rows, err := s.DB.Read().QueryContext(ctx, `SELECT rowid FROM knowledge_fts WHERE knowledge_fts MATCH ?
		ORDER BY bm25(knowledge_fts, 10.0, 1.0, 3.0), rowid DESC`, match)
	if err != nil {
		return Page{}, fmt.Errorf("knowledge: search: %w", err)
	}
	var ranked []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return Page{}, fmt.Errorf("knowledge: search: %w", err)
		}
		ranked = append(ranked, id)
	}
	if err := rows.Close(); err != nil {
		return Page{}, fmt.Errorf("knowledge: search: %w", err)
	}
	if err := rows.Err(); err != nil {
		return Page{}, fmt.Errorf("knowledge: search: %w", err)
	}
	// Walk the ranking in batches until the page is full and the count has passed the cap.
	want := max(f.Offset+f.Limit, TotalCap+1)
	var pass []int64
	for from := 0; from < len(ranked) && len(pass) < want; from += idBatch {
		batch := ranked[from:min(from+idBatch, len(ranked))]
		in := make([]any, 0, len(batch)+len(args))
		for _, id := range batch {
			in = append(in, id)
		}
		ok, err := s.DB.Read().QueryContext(ctx, `SELECT e.id FROM knowledge_entries e WHERE e.id IN (`+placeholders(len(batch))+`) AND `+cond,
			append(in, args...)...)
		if err != nil {
			return Page{}, fmt.Errorf("knowledge: search: %w", err)
		}
		keep := map[int64]bool{}
		for ok.Next() {
			var id int64
			if err := ok.Scan(&id); err != nil {
				_ = ok.Close()
				return Page{}, fmt.Errorf("knowledge: search: %w", err)
			}
			keep[id] = true
		}
		if err := ok.Close(); err != nil {
			return Page{}, fmt.Errorf("knowledge: search: %w", err)
		}
		for _, id := range batch {
			if keep[id] {
				pass = append(pass, id)
			}
		}
	}
	page := Page{Entries: []Entry{}, Total: len(pass)}
	if len(pass) > TotalCap {
		page.Total, page.Capped = TotalCap, true
	}
	if f.Offset >= len(pass) {
		return page, nil
	}
	ids := pass[f.Offset:min(f.Offset+f.Limit, len(pass))]
	in := make([]any, len(ids))
	for i, id := range ids {
		in[i] = id
	}
	got, err := s.DB.Read().QueryContext(ctx, `SELECT `+entryColumns+` FROM knowledge_entries WHERE id IN (`+placeholders(len(ids))+`)`, in...)
	if err != nil {
		return Page{}, fmt.Errorf("knowledge: search: %w", err)
	}
	entries, err := s.scanPreviews(got)
	if err != nil {
		return Page{}, err
	}
	byID := make(map[int64]Entry, len(entries))
	for _, e := range entries {
		byID[e.ID] = e
	}
	for _, id := range ids {
		if e, ok := byID[id]; ok {
			page.Entries = append(page.Entries, e)
		}
	}
	return page, s.fill(ctx, page.Entries)
}

// prefixed is entryColumns with every column qualified by p, for joins.
func prefixed(p string) string {
	cols := strings.Split(entryColumns, ",")
	for i, c := range cols {
		cols[i] = p + strings.TrimSpace(c)
	}
	return strings.Join(cols, ", ")
}

// Summary is how many drafts wait in To review.
func (s *Store) Summary(ctx context.Context) (int, error) {
	var n int
	err := s.DB.Read().QueryRowContext(ctx, `SELECT COUNT(*) FROM knowledge_entries WHERE status = 'draft'`).Scan(&n)
	return n, err
}

// Counts is how many entries each status holds (spec 084).
type Counts struct {
	Drafts    int `json:"drafts"`
	Confirmed int `json:"confirmed"`
	Archived  int `json:"archived"`
}

// Counts reads how many entries each status holds.
func (s *Store) Counts(ctx context.Context) (Counts, error) {
	var c Counts
	err := s.DB.Read().QueryRowContext(ctx, `SELECT
		COALESCE(SUM(status = 'draft'), 0), COALESCE(SUM(status = 'confirmed'), 0), COALESCE(SUM(status = 'archived'), 0)
		FROM knowledge_entries`).Scan(&c.Drafts, &c.Confirmed, &c.Archived)
	return c, err
}
