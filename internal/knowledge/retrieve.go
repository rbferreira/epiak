// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package knowledge

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/rbferreira/epiak/internal/inventory"
)

// Retrieval reasons (ADR-0015, Retrieval), best first.
const (
	BySubject   = "subject"
	ByLabel     = "label"
	ByNeighbour = "neighbour"
	ByText      = "text"
)

// maxRetrieved is how many entries retrieval keeps.
const maxRetrieved = 10

// maxNeighbours bounds the subjects asked for at rank 3, for a host with very many checks.
const maxNeighbours = 200

// Retrieved is an entry chosen for an object or an incident, and why.
type Retrieved struct {
	Rank   int    `json:"rank"`
	Reason string `json:"reason" i18n:"code"`
	Via    string `json:"via"` // the subject it came through; the words for text
	Entry  Entry  `json:"entry"`
}

// Result is what retrieval found. LastTime lists the resolutions about the object's own family,
// most recently confirmed first (research R4).
type Result struct {
	Entries  []Retrieved `json:"entries"`
	LastTime []int64     `json:"last_time"`
}

// Retriever finds the confirmed knowledge that applies to an object or an incident.
type Retriever struct {
	Store  *Store
	Graph  func() []inventory.Node                                           // the engine's objects
	Labels func(ctx context.Context, host string) (map[string]string, error) // a host's labels
}

// graph indexes the engine's nodes.
type graph struct {
	nodes    map[string]inventory.Node
	children map[string][]string
}

func (r *Retriever) graph() graph {
	g := graph{nodes: map[string]inventory.Node{}, children: map[string][]string{}}
	if r.Graph == nil {
		return g
	}
	for _, n := range r.Graph() {
		if base(n.Key) != n.Key {
			continue // a check's notice or micro-outage object: base() maps it to the check
		}
		// The vantage hosts are every probe's parents only to hold incidents under Epiak's own path
		// to the network (spec 019): they are no neighbourhood, or the internet's page would list
		// every host's knowledge (#278).
		if len(n.Vantage) > 0 {
			n.Parents = slices.DeleteFunc(slices.Clone(n.Parents), func(p string) bool { return slices.Contains(n.Vantage, p) })
		}
		g.nodes[n.Key] = n
		for _, p := range n.Parents {
			g.children[p] = append(g.children[p], n.Key)
		}
	}
	for _, c := range g.children {
		sort.Strings(c)
	}
	return g
}

// base is the object a notice or micro-outage object belongs to: check:12/blips is check:12.
func base(key string) string {
	if kind, rest, ok := strings.Cut(key, ":"); ok && kind == "check" {
		b, _, _ := strings.Cut(rest, "/")
		return "check:" + b
	}
	return key
}

// hostOf is the host an object is on: itself for a host, else its first host parent.
func (g graph) hostOf(key string) string {
	if strings.HasPrefix(key, "host:") {
		return key
	}
	for _, k := range []string{key, base(key)} {
		for _, p := range g.nodes[k].Parents {
			if strings.HasPrefix(p, "host:") {
				return p
			}
		}
	}
	if name, ok := strings.CutPrefix(key, "agent:"); ok {
		return "host:" + name
	}
	return ""
}

// family is the object, the object it belongs to, its host, and the host's own non-host objects:
// what "last time" is about.
func (g graph) family(key string) []string {
	out := []string{key}
	add := func(k string) {
		if k != "" && !slices.Contains(out, k) {
			out = append(out, k)
		}
	}
	add(base(key))
	host := g.hostOf(key)
	add(host)
	if host != "" {
		for _, c := range g.children[host] {
			if !strings.HasPrefix(c, "host:") {
				add(c)
			}
		}
	}
	return out
}

// Target is what retrieval starts from.
type Target struct {
	Key      string   // the object, or the incident's root
	Name     string   // its display name, for text search
	Reason   string   // the incident's failure reason, for text search
	Impacted []string // the incident's impacted objects
}

// ForObject retrieves the knowledge about an object.
func (r *Retriever) ForObject(ctx context.Context, key string) (Result, error) {
	g := r.graph()
	name := g.nodes[key].Name
	if name == "" {
		_, name, _ = strings.Cut(key, ":")
	}
	return r.retrieve(ctx, g, Target{Key: key, Name: name})
}

// ForIncident retrieves the knowledge about an incident's root, its neighbours and what it
// impacted.
func (r *Retriever) ForIncident(ctx context.Context, id int64) (Result, error) {
	t, err := r.Store.incidentTarget(ctx, id)
	if err != nil {
		return Result{}, err
	}
	return r.retrieve(ctx, r.graph(), t)
}

// incidentTarget reads what retrieval needs of an incident.
func (s *Store) incidentTarget(ctx context.Context, id int64) (Target, error) {
	var t Target
	err := s.DB.Read().QueryRowContext(ctx, `SELECT root, root_name, reason FROM incidents WHERE id = ?`, id).
		Scan(&t.Key, &t.Name, &t.Reason)
	if errors.Is(err, sql.ErrNoRows) {
		return Target{}, ErrNotFound
	}
	if err != nil {
		return Target{}, fmt.Errorf("knowledge: incident: %w", err)
	}
	rows, err := s.DB.Read().QueryContext(ctx, `SELECT object FROM incident_impacts WHERE incident_id = ? ORDER BY since`, id)
	if err != nil {
		return Target{}, fmt.Errorf("knowledge: impacts: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return Target{}, err
		}
		t.Impacted = append(t.Impacted, k)
	}
	return t, rows.Err()
}

func (r *Retriever) retrieve(ctx context.Context, g graph, t Target) (Result, error) {
	res := Result{Entries: []Retrieved{}, LastTime: []int64{}}
	seen := map[int64]bool{}
	host := g.hostOf(t.Key)

	own := []string{t.Key}
	for _, k := range []string{base(t.Key), host} {
		if k != "" && !slices.Contains(own, k) {
			own = append(own, k)
		}
	}
	var labels []string
	if host != "" && r.Labels != nil {
		m, err := r.Labels(ctx, strings.TrimPrefix(host, "host:"))
		if err != nil && !errors.Is(err, inventory.ErrNotFound) {
			return Result{}, err
		}
		for k, v := range m {
			labels = append(labels, "label:"+k+"="+v)
		}
		sort.Strings(labels)
	}
	var neighbours []string
	addN := func(k string) {
		if k != "" && !slices.Contains(own, k) && !slices.Contains(neighbours, k) && len(neighbours) < maxNeighbours {
			neighbours = append(neighbours, k)
		}
	}
	for _, k := range own {
		for _, p := range g.nodes[k].Parents {
			addN(p)
		}
		for _, c := range g.children[k] {
			addN(c)
		}
	}
	for _, k := range t.Impacted {
		addN(k)
	}

	for rank, step := range []struct {
		reason   string
		subjects []string
	}{{BySubject, own}, {ByLabel, labels}, {ByNeighbour, neighbours}} {
		if len(res.Entries) >= maxRetrieved {
			break
		}
		found, err := r.Store.bySubjects(ctx, step.subjects, maxRetrieved, seen, maxRetrieved-len(res.Entries))
		if err != nil {
			return Result{}, err
		}
		for _, f := range found {
			seen[f.entry.ID] = true
			res.Entries = append(res.Entries, Retrieved{Rank: rank + 1, Reason: step.reason, Via: f.via, Entry: f.entry})
		}
	}
	if q := matchAny(t.Reason + " " + t.Name); q != "" && len(res.Entries) < maxRetrieved {
		found, err := r.Store.byText(ctx, q, maxRetrieved+len(seen))
		if err != nil {
			return Result{}, err
		}
		for _, e := range found {
			if !seen[e.ID] && len(res.Entries) < maxRetrieved {
				seen[e.ID] = true
				res.Entries = append(res.Entries, Retrieved{Rank: 4, Reason: ByText, Via: strings.TrimSpace(t.Reason + " " + t.Name), Entry: e})
			}
		}
	}
	list := make([]Entry, len(res.Entries))
	for i, e := range res.Entries {
		list[i] = e.Entry
	}
	if err := r.Store.fill(ctx, list); err != nil {
		return Result{}, err
	}
	family := g.family(t.Key)
	var last []Retrieved
	for i := range res.Entries {
		res.Entries[i].Entry = list[i]
		if e := res.Entries[i]; e.Entry.Type == Resolution && e.Reason != ByText && e.Reason != ByLabel && slices.Contains(family, e.Via) {
			last = append(last, e)
		}
	}
	sort.SliceStable(last, func(i, j int) bool { return confirmedAt(last[i].Entry) > confirmedAt(last[j].Entry) })
	for _, e := range last {
		res.LastTime = append(res.LastTime, e.Entry.ID)
	}
	return res, nil
}

func confirmedAt(e Entry) int64 {
	if e.ConfirmedAt == nil {
		return 0
	}
	return e.ConfirmedAt.UnixNano()
}

type viaEntry struct {
	entry Entry
	via   string
}

// live is the condition of an entry retrieval may return: confirmed and not an expired known issue.
const live = `e.status = 'confirmed' AND (e.until IS NULL OR e.until >= ?)`

// order within a rank: known issues first, then the most recently confirmed.
const rankOrder = ` ORDER BY (e.type = 'known_issue') DESC, e.confirmed_at DESC, e.id DESC`

// bySubjects returns the first need live entries with one of the subjects that are not in skip,
// each once, with the subject it came through. The choice is made on ids and the sort columns
// alone; the entries are read afterwards, only the ones kept (spec 073).
func (s *Store) bySubjects(ctx context.Context, subjects []string, limit int, skip map[int64]bool, need int) ([]viaEntry, error) {
	if len(subjects) == 0 || need <= 0 {
		return nil, nil
	}
	args := []any{}
	for _, sub := range subjects {
		args = append(args, sub)
	}
	args = append(args, s.today(), limit*4)
	// One row an entry, whatever number of the subjects it has: two entries tied to twenty hosts each
	// would otherwise fill the limit and leave out the one that is about the host asked for.
	rows, err := s.DB.Read().QueryContext(ctx, `SELECT e.id, MIN(ks.subject) FROM knowledge_subjects ks
		JOIN knowledge_entries e ON e.id = ks.entry_id
		WHERE ks.subject IN (`+placeholders(len(subjects))+`) AND `+live+` GROUP BY e.id`+rankOrder+` LIMIT ?`, args...)
	if err != nil {
		return nil, fmt.Errorf("knowledge: retrieve: %w", err)
	}
	defer func() { _ = rows.Close() }()
	type pick struct {
		id  int64
		via string
	}
	var picks []pick
	seen := map[int64]bool{}
	for rows.Next() {
		var p pick
		if err := rows.Scan(&p.id, &p.via); err != nil {
			return nil, fmt.Errorf("knowledge: retrieve: %w", err)
		}
		if !seen[p.id] && !skip[p.id] && len(picks) < need {
			seen[p.id] = true
			picks = append(picks, p)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("knowledge: retrieve: %w", err)
	}
	if len(picks) == 0 {
		return nil, nil
	}
	ids := make([]any, len(picks))
	for i, p := range picks {
		ids[i] = p.id
	}
	got, err := s.DB.Read().QueryContext(ctx, `SELECT `+entryColumns+` FROM knowledge_entries WHERE id IN (`+placeholders(len(ids))+`)`, ids...)
	if err != nil {
		return nil, fmt.Errorf("knowledge: retrieve: %w", err)
	}
	defer func() { _ = got.Close() }()
	byID := map[int64]Entry{}
	for got.Next() {
		e, err := s.scan(got)
		if err != nil {
			return nil, err
		}
		byID[e.ID] = e
	}
	if err := got.Err(); err != nil {
		return nil, fmt.Errorf("knowledge: retrieve: %w", err)
	}
	var out []viaEntry
	for _, p := range picks {
		if e, ok := byID[p.id]; ok {
			out = append(out, viaEntry{entry: e, via: p.via})
		}
	}
	return out, nil
}

// byText returns live entries matching an FTS5 query, best first.
func (s *Store) byText(ctx context.Context, match string, limit int) ([]Entry, error) {
	rows, err := s.DB.Read().QueryContext(ctx, `SELECT `+prefixed("e.")+` FROM knowledge_entries e
		JOIN knowledge_fts ON knowledge_fts.rowid = e.id
		WHERE knowledge_fts MATCH ? AND `+live+` ORDER BY bm25(knowledge_fts, 10.0, 1.0, 3.0) LIMIT ?`, match, s.today(), limit)
	if err != nil {
		return nil, fmt.Errorf("knowledge: retrieve by text: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []Entry
	for rows.Next() {
		e, err := s.scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// DraftFor returns the draft waiting for an incident, if any.
func (s *Store) DraftFor(ctx context.Context, incidentID int64) (*Entry, error) {
	var id int64
	err := s.DB.Read().QueryRowContext(ctx, `SELECT e.id FROM knowledge_incidents ki JOIN knowledge_entries e ON e.id = ki.entry_id
		WHERE ki.incident_id = ? AND e.status = 'draft' ORDER BY e.id LIMIT 1`, incidentID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	e, err := s.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	return &e, nil
}
