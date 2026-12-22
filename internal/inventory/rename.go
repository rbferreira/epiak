// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package inventory

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/hostalias"
)

// OwnedError says a host takes its name from the machine reader that owns it, so it cannot be
// renamed (spec 036, FR-003). Owner is "proxmox" or "coolify".
type OwnedError struct{ Owner string }

func (e *OwnedError) Error() string { return "inventory: the name follows its " + e.Owner + " source" }

// Owner says which reader owns the host's name: "proxmox", "coolify", "plugin", or "" for a host
// nobody but an administrator names.
func (h Host) Owner() string {
	switch {
	case h.Proxmox != nil:
		return "proxmox"
	case h.Coolify != nil:
		return "coolify"
	case h.Plugin != nil:
		return "plugin"
	}
	return ""
}

// Dependent is an object that lists a host in its depends_on: a host (Check false) or a check.
type Dependent struct {
	Check bool
	ID    int64
	Name  string
}

// DependentsTx lists the hosts and checks that depend on the host called name.
func (s *Store) DependentsTx(ctx context.Context, q querier, name string) ([]Dependent, error) {
	var out []Dependent
	for _, table := range []string{"hosts", "checks"} {
		deps, err := dependentsIn(ctx, q, table, name)
		if err != nil {
			return nil, err
		}
		for _, d := range deps {
			out = append(out, Dependent{Check: table == "checks", ID: d.id, Name: d.name})
		}
	}
	return out, nil
}

type dependent struct {
	id   int64
	name string
	deps []string
}

func dependentsIn(ctx context.Context, q querier, table string, names ...string) ([]dependent, error) {
	if len(names) == 0 {
		return nil, nil
	}
	args := make([]any, len(names))
	for i, n := range names {
		args[i] = `%"` + n + `"%`
	}
	where := strings.Repeat(" OR depends_on LIKE ?", len(names))[len(" OR "):]
	rows, err := q.QueryContext(ctx, `SELECT id, name, depends_on FROM `+table+` WHERE `+where, args...)
	if err != nil {
		return nil, fmt.Errorf("inventory: dependents: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var found []dependent
	for rows.Next() {
		var d dependent
		var raw string
		if err := rows.Scan(&d.id, &d.name, &raw); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(raw), &d.deps)
		if slices.ContainsFunc(d.deps, func(x string) bool { return slices.Contains(names, x) }) {
			found = append(found, d)
		}
	}
	return found, rows.Err()
}

// CheckIDsTx lists the ids of the host's own checks.
func (s *Store) CheckIDsTx(ctx context.Context, q querier, hostID int64) ([]int64, error) {
	rows, err := q.QueryContext(ctx, `SELECT id FROM checks WHERE host_id = ? ORDER BY id`, hostID)
	if err != nil {
		return nil, fmt.Errorf("inventory: checks of a host: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// GetHostTx returns a host inside the caller's transaction.
func (s *Store) GetHostTx(ctx context.Context, tx *sql.Tx, name string) (Host, error) {
	return s.getHost(ctx, tx, name)
}

// RenameHostTx gives the host called from, whose version is still version, the name to, inside the
// caller's transaction (spec 036). It moves what the inventory holds by name: the host, the
// depends_on of the hosts and checks that list it, and its maintenance windows (windows of its checks
// follow by id), and it records the old name as an alias. It returns the dependents it changed.
// What lives in other packages' tables is moved by the caller, in the same transaction.
func (s *Store) RenameHostTx(ctx context.Context, tx *sql.Tx, from, to string, version int64) ([]Dependent, error) {
	return s.renameHostTx(ctx, tx, from, to, version, false)
}

// RenameJoinedHostTx is RenameHostTx for a host just joined with a plugin's object that takes the
// name the plugin gave it (#237): the name then follows the source, so a plugin's link is no
// reason to refuse.
func (s *Store) RenameJoinedHostTx(ctx context.Context, tx *sql.Tx, from, to string, version int64) ([]Dependent, error) {
	return s.renameHostTx(ctx, tx, from, to, version, true)
}

func (s *Store) renameHostTx(ctx context.Context, tx *sql.Tx, from, to string, version int64, joined bool) ([]Dependent, error) {
	cur, err := s.getHost(ctx, tx, from)
	if err != nil {
		return nil, err
	}
	if owner := cur.Owner(); owner != "" && (owner != "plugin" || !joined) {
		return nil, &OwnedError{Owner: owner}
	}
	if !namePattern.MatchString(to) {
		return nil, &FieldError{Field: "name", Code: "invalid_name"}
	}
	if to == from {
		return nil, &FieldError{Field: "name", Code: "unchanged"}
	}
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM hosts WHERE name = ?`, to).Scan(&n); err != nil {
		return nil, fmt.Errorf("inventory: rename: %w", err)
	}
	if n > 0 {
		return nil, ErrNameTaken
	}
	// A name that was another host's stays that host's: its history is under it.
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM host_aliases WHERE alias = ? AND host_id != ?`, to, cur.ID).Scan(&n); err != nil {
		return nil, fmt.Errorf("inventory: rename: %w", err)
	}
	if n > 0 {
		return nil, ErrNameTaken
	}
	now := db.FormatTime(s.clock.Now())
	res, err := tx.ExecContext(ctx, `UPDATE hosts SET name = ?, version = version + 1, updated_at = ? WHERE id = ? AND version = ?`,
		to, now, cur.ID, version)
	if err != nil {
		return nil, fmt.Errorf("inventory: rename: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrVersionConflict
	}
	var changed []Dependent
	for _, table := range []string{"hosts", "checks"} {
		found, err := dependentsIn(ctx, tx, table, from)
		if err != nil {
			return nil, err
		}
		for _, d := range found {
			next := slices.Clone(d.deps)
			for i, x := range next {
				if x == from {
					next[i] = to
				}
			}
			slices.Sort(next)
			raw, _ := json.Marshal(slices.Compact(next))
			if _, err := tx.ExecContext(ctx, `UPDATE `+table+` SET depends_on = ?, version = version + 1, updated_at = ? WHERE id = ?`,
				string(raw), now, d.id); err != nil {
				return nil, fmt.Errorf("inventory: rename dependents: %w", err)
			}
			changed = append(changed, Dependent{Check: table == "checks", ID: d.id, Name: d.name})
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE maintenance SET object = ? WHERE object = ?`, "host:"+to, "host:"+from); err != nil {
		return nil, fmt.Errorf("inventory: rename windows: %w", err)
	}
	// A name the host had before keeps the time it was first left: the oldest is the host's first
	// name, which what follows it across renames is keyed by (#388).
	if _, err := tx.ExecContext(ctx, `INSERT INTO host_aliases (alias, host_id, renamed_at) VALUES (?, ?, ?)
		ON CONFLICT (alias) DO NOTHING`, from, cur.ID, now); err != nil {
		return nil, fmt.Errorf("inventory: rename alias: %w", err)
	}
	return changed, nil
}

// HostAliases lists the old names of every host, with each host's current name, for the query
// layer (spec 036).
func (s *Store) HostAliases(ctx context.Context) ([]hostalias.Alias, error) {
	rows, err := s.db.Read().QueryContext(ctx, `SELECT a.alias, h.name, a.renamed_at FROM host_aliases a JOIN hosts h ON h.id = a.host_id`)
	if err != nil {
		return nil, fmt.Errorf("inventory: aliases: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []hostalias.Alias
	for rows.Next() {
		var a hostalias.Alias
		var at string
		if err := rows.Scan(&a.Name, &a.Host, &at); err != nil {
			return nil, err
		}
		if a.At, err = db.ParseTime(at); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}
