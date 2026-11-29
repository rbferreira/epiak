// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package inventory

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/rbferreira/epiak/internal/db"
)

// Spec 051: an entry of depends_on is a reference to any object. A bare name is a host (what
// every stored value is today), "check:<id>" a check and "target:<name>" a target.

const (
	// CheckRefPrefix and TargetRefPrefix start the references to a check and to a target.
	CheckRefPrefix  = "check:"
	TargetRefPrefix = "target:"
)

var (
	checkRefPattern  = regexp.MustCompile(`^check:[1-9][0-9]{0,17}$`)
	targetRefPattern = regexp.MustCompile(`^target:[a-z0-9][a-z0-9._-]{0,62}$`)
)

// CheckDepRef is the reference to the check with id.
func CheckDepRef(id int64) string { return CheckRefPrefix + strconv.FormatInt(id, 10) }

// validRef reports whether d is well formed, whatever it points to.
func validRef(d string) bool {
	return namePattern.MatchString(d) || checkRefPattern.MatchString(d) || targetRefPattern.MatchString(d)
}

// depGraph is the graph of everything a dependency can point to. Hosts are keyed by their bare
// name, as the host graph always was; checks by "check:<id>" and targets by "target:<name>". A
// check's host and a target's host are edges too: the owner is impacted by nothing the owned
// object depends on, but a host that depends on its own check is a loop.
type depGraph struct {
	edges map[string][]string
	// hostCheck maps the reference of a host check to its host's name.
	hostCheck map[string]string
	// label is how the key is shown to a person.
	label map[string]string
}

// loadDepGraph reads the dependencies of every host, check and target inside q.
func loadDepGraph(ctx context.Context, q querier) (*depGraph, error) {
	g := &depGraph{edges: map[string][]string{}, hostCheck: map[string]string{}, label: map[string]string{}}
	rows, err := q.QueryContext(ctx, `SELECT name, depends_on FROM hosts`)
	if err != nil {
		return nil, fmt.Errorf("inventory: hosts: %w", err)
	}
	for rows.Next() {
		var name, raw string
		if err := rows.Scan(&name, &raw); err != nil {
			_ = rows.Close()
			return nil, fmt.Errorf("inventory: hosts: %w", err)
		}
		var d []string
		if err := json.Unmarshal([]byte(raw), &d); err != nil {
			_ = rows.Close()
			return nil, fmt.Errorf("inventory: host %s depends_on: %w", name, err)
		}
		g.edges[name] = d
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	rows, err = q.QueryContext(ctx, `SELECT c.id, IFNULL(h.name, ''), c.name, c.depends_on, IFNULL(h.host_check_id = c.id, 0)
		FROM checks c LEFT JOIN hosts h ON h.id = c.host_id`)
	if err != nil {
		return nil, fmt.Errorf("inventory: checks: %w", err)
	}
	for rows.Next() {
		var id int64
		var host, name, raw string
		var isHostCheck bool
		if err := rows.Scan(&id, &host, &name, &raw, &isHostCheck); err != nil {
			_ = rows.Close()
			return nil, fmt.Errorf("inventory: checks: %w", err)
		}
		var d []string
		if err := json.Unmarshal([]byte(raw), &d); err != nil {
			_ = rows.Close()
			return nil, fmt.Errorf("inventory: check %d depends_on: %w", id, err)
		}
		key := CheckDepRef(id)
		if host != "" {
			d = append([]string{host}, d...)
			g.label[key] = host + "/" + name
		} else {
			g.label[key] = name
		}
		g.edges[key] = d
		if isHostCheck {
			g.hostCheck[key] = host
		}
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	rows, err = q.QueryContext(ctx, `SELECT t.name, IFNULL(h.name, '') FROM targets t LEFT JOIN hosts h ON h.id = t.host_id`)
	if err != nil {
		return nil, fmt.Errorf("inventory: targets: %w", err)
	}
	for rows.Next() {
		var name, host string
		if err := rows.Scan(&name, &host); err != nil {
			_ = rows.Close()
			return nil, fmt.Errorf("inventory: targets: %w", err)
		}
		key := TargetRefPrefix + name
		g.edges[key] = []string{}
		if host != "" {
			g.edges[key] = []string{host}
		}
		g.label[key] = key
	}
	return g, rows.Close()
}

// resolve checks the references deps of the object self ("" for one not stored yet): each must
// exist, a host check becomes its host, and, with self given, no cycle goes through it. It returns
// the references as they are stored. owner is the host a check belongs to, which is an edge.
func (g *depGraph) resolve(self, owner string, deps []string) ([]string, error) {
	out := make([]string, 0, len(deps))
	for _, d := range deps {
		if _, ok := g.edges[d]; !ok {
			if namePattern.MatchString(d) {
				return nil, &FieldError{Field: "depends_on", Code: "unknown_host", Params: map[string]any{"name": d}}
			}
			return nil, &FieldError{Field: "depends_on", Code: "unknown_dependency", Params: map[string]any{"name": d}}
		}
		if host, ok := g.hostCheck[d]; ok {
			d = host
		}
		if !slices.Contains(out, d) {
			out = append(out, d)
		}
	}
	slices.Sort(out)
	if self == "" {
		return out, nil
	}
	if slices.Contains(out, self) {
		return nil, &CycleError{Path: []string{g.show(self), g.show(self)}}
	}
	edges := out
	if owner != "" {
		edges = append([]string{owner}, out...)
	}
	g.edges[self] = edges
	if path := findCycle(g.edges, self); path != nil {
		for i, k := range path {
			path[i] = g.show(k)
		}
		return nil, &CycleError{Path: path}
	}
	return out, nil
}

func (g *depGraph) show(key string) string {
	if l, ok := g.label[key]; ok {
		return l
	}
	return key
}

// Candidate is an object a dependency can point to.
type Candidate struct {
	Ref   string `json:"ref"`
	Kind  string `json:"kind"` // host, check or target
	Label string `json:"label"`
}

// DependencyCandidates lists up to limit objects whose name contains q (case-insensitive), hosts
// first, then checks, then targets, without the object whose reference is exclude. A host's host
// check is not offered: depending on it is depending on the host. The objects that depend on
// exclude, directly or not, are left out too, since choosing one would make a cycle.
func (s *Store) DependencyCandidates(ctx context.Context, q, exclude string, limit int) ([]Candidate, error) {
	g, err := loadDepGraph(ctx, s.db.Read())
	if err != nil {
		return nil, err
	}
	hosts, err := s.ListHosts(ctx)
	if err != nil {
		return nil, err
	}
	// below is everything that reaches exclude: choosing one of those would close a cycle.
	below := map[string]bool{}
	if exclude != "" {
		below[exclude] = true
		for changed := true; changed; {
			changed = false
			for k, d := range g.edges {
				if !below[k] && slices.ContainsFunc(d, func(x string) bool { return below[x] }) {
					below[k], changed = true, true
				}
			}
		}
	}
	q = strings.ToLower(strings.TrimSpace(q))
	var out []Candidate
	add := func(c Candidate) {
		if len(out) < limit && !below[c.Ref] && strings.Contains(strings.ToLower(c.Label), q) {
			out = append(out, c)
		}
	}
	for _, h := range hosts {
		add(Candidate{Ref: h.Name, Kind: "host", Label: h.Name})
	}
	checks := make([]string, 0, len(g.label))
	for k := range g.label {
		if strings.HasPrefix(k, CheckRefPrefix) {
			if _, host := g.hostCheck[k]; !host {
				checks = append(checks, k)
			}
		}
	}
	slices.SortFunc(checks, func(a, b string) int { return strings.Compare(g.label[a], g.label[b]) })
	for _, k := range checks {
		add(Candidate{Ref: k, Kind: "check", Label: g.label[k]})
	}
	var targets []string
	for k := range g.label {
		if strings.HasPrefix(k, TargetRefPrefix) {
			targets = append(targets, k)
		}
	}
	slices.Sort(targets)
	for _, k := range targets {
		add(Candidate{Ref: k, Kind: "target", Label: strings.TrimPrefix(k, TargetRefPrefix)})
	}
	return out, nil
}

// dropRef removes ref from every depends_on that lists it, in the hosts and checks tables, and
// returns the hosts and checks changed. The dependents' version moves, as for a removed host.
func (s *Store) dropRef(ctx context.Context, tx *sql.Tx, ref, now string) (Removed, error) {
	var out Removed
	for _, table := range []string{"hosts", "checks"} {
		rows, err := tx.QueryContext(ctx, `SELECT id, name, depends_on FROM `+table+` WHERE depends_on LIKE ?`, `%"`+ref+`"%`)
		if err != nil {
			return out, fmt.Errorf("inventory: dependents: %w", err)
		}
		type dep struct {
			id   int64
			name string
			deps []string
		}
		var found []dep
		for rows.Next() {
			var d dep
			var raw string
			if err := rows.Scan(&d.id, &d.name, &raw); err != nil {
				_ = rows.Close()
				return out, err
			}
			_ = json.Unmarshal([]byte(raw), &d.deps)
			if slices.Contains(d.deps, ref) {
				found = append(found, d)
			}
		}
		if err := rows.Close(); err != nil {
			return out, err
		}
		for _, d := range found {
			deps, _ := json.Marshal(slices.DeleteFunc(d.deps, func(x string) bool { return x == ref }))
			if _, err := tx.ExecContext(ctx, `UPDATE `+table+` SET depends_on = ?, version = version + 1, updated_at = ? WHERE id = ?`,
				string(deps), now, d.id); err != nil {
				return out, fmt.Errorf("inventory: dependents: %w", err)
			}
			if table == "hosts" {
				out.Hosts = append(out.Hosts, d.name)
			} else {
				out.Checks = append(out.Checks, d.id)
			}
		}
	}
	return out, nil
}

// DropTargetRefsTx removes the references to the target called name from what depended on it.
func (s *Store) DropTargetRefsTx(ctx context.Context, tx *sql.Tx, name string) (Removed, error) {
	return s.dropRef(ctx, tx, TargetRefPrefix+name, db.FormatTime(s.clock.Now()))
}

// DropTargetRefs is DropTargetRefsTx in a transaction of its own, for a target removed elsewhere.
func (s *Store) DropTargetRefs(ctx context.Context, name string) (Removed, error) {
	var out Removed
	err := s.db.Write(ctx, func(tx *sql.Tx) (err error) {
		out, err = s.DropTargetRefsTx(ctx, tx, name)
		return err
	})
	return out, err
}

// StoredRefsTx turns references in the form a configuration file uses into stored ones: a check
// is "check:<host>/<name>", or "check:<name>" when standalone, and becomes "check:<id>". Hosts
// and targets are the same in both. A check that does not exist is an unknown dependency.
func (s *Store) StoredRefsTx(ctx context.Context, tx *sql.Tx, refs []string) ([]string, error) {
	out := make([]string, 0, len(refs))
	for _, r := range refs {
		name, ok := strings.CutPrefix(r, CheckRefPrefix)
		if !ok || checkRefPattern.MatchString(r) {
			out = append(out, r)
			continue
		}
		host, check, hasHost := strings.Cut(name, "/")
		var id int64
		var err error
		if hasHost {
			err = tx.QueryRowContext(ctx, `SELECT c.id FROM checks c JOIN hosts h ON h.id = c.host_id WHERE h.name = ? AND c.name = ?`, host, check).Scan(&id)
		} else {
			err = tx.QueryRowContext(ctx, `SELECT id FROM checks WHERE host_id IS NULL AND name = ?`, name).Scan(&id)
		}
		if errors.Is(err, sql.ErrNoRows) {
			return nil, &FieldError{Field: "depends_on", Code: "unknown_dependency", Params: map[string]any{"name": r}}
		}
		if err != nil {
			return nil, fmt.Errorf("inventory: dependency %s: %w", r, err)
		}
		out = append(out, CheckDepRef(id))
	}
	return out, nil
}
