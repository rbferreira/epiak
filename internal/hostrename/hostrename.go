// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package hostrename renames a host (spec 036). A host's name is held in many tables, besides the
// host's own row; one transaction moves all of them, so a failure leaves the host as it was. What
// the storage keeps under the old name (the samples) is not rewritten: the old name becomes an
// alias that the query layer reads.
package hostrename

import (
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"strings"

	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/inventory"
)

// Store renames hosts.
type Store struct {
	DB        *db.DB
	Inventory *inventory.Store
}

// Counts is what a rename carries, by kind.
type Counts struct {
	Dependents    int  `json:"dependents"`     // hosts and checks that list the host in depends_on
	Checks        int  `json:"checks"`         // its own checks: they follow by id, nothing to move
	Windows       int  `json:"windows"`        // maintenance windows of the host and of its checks
	Overrides     int  `json:"overrides"`      // threshold overrides: they follow by id
	Incidents     int  `json:"incidents"`      // incidents of the host's objects, open or not
	OpenIncidents int  `json:"open_incidents"` // of those, still open
	Knowledge     int  `json:"knowledge"`      // knowledge entries about the host
	PinnedCharts  int  `json:"pinned_charts"`  // pinned host charts
	PanelCharts   int  `json:"panel_charts"`   // host charts of panels
	History       int  `json:"history"`        // action runs, agent gaps and updates, the AI's sessions, repair proposals and conversations
	Agent         bool `json:"agent"`          // the host has an agent: it keeps its certificate
	Vantage       bool `json:"vantage"`        // the host is one of Epiak's paths to the network
}

// Reference is something that holds the old name in an expression and cannot be moved: a chart or a
// threshold written by hand. It keeps working, because the query layer reads both names.
type Reference struct {
	Kind  string `json:"kind"` // pinned_chart, panel_chart, threshold
	ID    int64  `json:"id"`
	Title string `json:"title"`
	Panel string `json:"panel,omitempty"` // a panel chart's panel
}

// Preview is what GET /hosts/{name}/rename-preview answers.
type Preview struct {
	Owner      string      `json:"owner,omitempty"` // proxmox or coolify: the name follows the source
	Counts     Counts      `json:"counts"`
	References []Reference `json:"references"`
}

// Result is what a rename did.
type Result struct {
	From       string      `json:"from"`
	To         string      `json:"to"`
	Counts     Counts      `json:"counts"`
	References []Reference `json:"references"`

	DependentHosts  []string `json:"-"` // hosts whose depends_on changed, for the audit log
	DependentChecks []int64  `json:"-"` // checks whose depends_on changed
}

type querier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// Preview says what renaming the host would carry.
func (s *Store) Preview(ctx context.Context, name string) (Preview, error) {
	h, err := s.Inventory.GetHost(ctx, name)
	if err != nil {
		return Preview{}, err
	}
	q := s.DB.Read()
	ids, err := s.Inventory.CheckIDsTx(ctx, q, h.ID)
	if err != nil {
		return Preview{}, err
	}
	c, refs, err := s.survey(ctx, q, h, ids)
	return Preview{Owner: h.Owner(), Counts: c, References: refs}, err
}

// Rename gives the host called from, whose version is still version, the name to.
func (s *Store) Rename(ctx context.Context, from, to string, version int64) (Result, error) {
	return s.rename(ctx, from, to, version, s.Inventory.RenameHostTx)
}

// RenameJoined renames a host just joined with a plugin's object to the name the plugin gave it
// (#237), which a plain rename refuses for a host a plugin reads.
func (s *Store) RenameJoined(ctx context.Context, from, to string, version int64) (Result, error) {
	return s.rename(ctx, from, to, version, s.Inventory.RenameJoinedHostTx)
}

func (s *Store) rename(ctx context.Context, from, to string, version int64, renameTx func(context.Context, *sql.Tx, string, string, int64) ([]inventory.Dependent, error)) (Result, error) {
	res := Result{From: from, To: to}
	err := s.DB.Write(ctx, func(tx *sql.Tx) error {
		h, err := s.Inventory.GetHostTx(ctx, tx, from)
		if err != nil {
			return err
		}
		ids, err := s.Inventory.CheckIDsTx(ctx, tx, h.ID)
		if err != nil {
			return err
		}
		res.Counts, res.References, err = s.survey(ctx, tx, h, ids)
		if err != nil {
			return err
		}
		deps, err := renameTx(ctx, tx, from, to, version)
		if err != nil {
			return err
		}
		for _, d := range deps {
			if d.Check {
				res.DependentChecks = append(res.DependentChecks, d.ID)
			} else {
				res.DependentHosts = append(res.DependentHosts, d.Name)
			}
		}
		return move(ctx, tx, from, to, ids)
	})
	return res, err
}

// objectKeys are the keys of the host's own objects that carry its name: the host, its agent, its
// container engine and (as a prefix, "container:<host>/<name>") its containers. Check keys carry the
// check's id and stay.
func objectKeys(name string) []string {
	return []string{"host:" + name, "agent:" + name, "docker:" + name, "container:" + name}
}

// keyMatch is the SQL for "col is key, or key with a suffix such as /blips".
func keyMatch(col string, keys []string) (string, []any) {
	var parts []string
	var args []any
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("(%s = ? OR substr(%s, 1, ?) = ?)", col, col))
		args = append(args, k, len(k)+1, k+"/")
	}
	return strings.Join(parts, " OR "), args
}

func checkKeys(ids []int64) []string {
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = fmt.Sprintf("check:%d", id)
	}
	return out
}

func count(ctx context.Context, q querier, query string, args ...any) (int, error) {
	var n int
	if err := q.QueryRowContext(ctx, query, args...).Scan(&n); err != nil {
		return 0, fmt.Errorf("hostrename: %w", err)
	}
	return n, nil
}

// survey counts what a rename carries and finds the expressions that name the host.
func (s *Store) survey(ctx context.Context, q querier, h inventory.Host, checkIDs []int64) (Counts, []Reference, error) {
	var c Counts
	name := h.Name
	deps, err := s.Inventory.DependentsTx(ctx, q, name)
	if err != nil {
		return c, nil, err
	}
	c.Dependents, c.Checks = len(deps), len(checkIDs)
	all := append(objectKeys(name), checkKeys(checkIDs)...)
	match, args := keyMatch("object", append([]string{"host:" + name}, checkKeys(checkIDs)...)) // a window is on a host or a check
	if c.Windows, err = count(ctx, q, `SELECT COUNT(*) FROM maintenance WHERE `+match, args...); err != nil {
		return c, nil, err
	}
	if c.Overrides, err = count(ctx, q, `SELECT COUNT(*) FROM threshold_overrides WHERE host_id = ?`, h.ID); err != nil {
		return c, nil, err
	}
	match, args = keyMatch("root", all)
	if c.Incidents, err = count(ctx, q, `SELECT COUNT(*) FROM incidents WHERE `+match, args...); err != nil {
		return c, nil, err
	}
	if c.OpenIncidents, err = count(ctx, q, `SELECT COUNT(*) FROM incidents WHERE state != 'resolved' AND (`+match+`)`, args...); err != nil {
		return c, nil, err
	}
	if c.Knowledge, err = count(ctx, q, `SELECT COUNT(DISTINCT entry_id) FROM knowledge_subjects WHERE subject IN (?, ?)`, "host:"+name, "agent:"+name); err != nil {
		return c, nil, err
	}
	if c.PinnedCharts, err = count(ctx, q, `SELECT COUNT(*) FROM pinned_charts WHERE kind = 'host' AND host = ?`, name); err != nil {
		return c, nil, err
	}
	if c.PanelCharts, err = count(ctx, q, `SELECT COUNT(*) FROM panel_charts WHERE kind = 'host' AND host = ?`, name); err != nil {
		return c, nil, err
	}
	for _, t := range []string{"action_runs", "agent_gaps", "agent_updates", "investigations", "repair_proposals"} {
		n, err := count(ctx, q, `SELECT COUNT(*) FROM `+t+` WHERE host = ?`, name)
		if err != nil {
			return c, nil, err
		}
		c.History += n
	}
	if n, err := count(ctx, q, `SELECT COUNT(*) FROM conversations WHERE subject_host = ?`, name); err != nil {
		return c, nil, err
	} else {
		c.History += n
	}
	if n, err := count(ctx, q, `SELECT COUNT(*) FROM agents WHERE host_id = ?`, h.ID); err != nil {
		return c, nil, err
	} else {
		c.Agent = n > 0
	}
	var vantage string
	if err := q.QueryRowContext(ctx, `SELECT vantage_hosts FROM settings WHERE id = 1`).Scan(&vantage); err != nil {
		return c, nil, fmt.Errorf("hostrename: %w", err)
	}
	for _, v := range strings.Split(vantage, ",") {
		c.Vantage = c.Vantage || v == name
	}
	refs, err := references(ctx, q, name)
	return c, refs, err
}

// references finds the charts and thresholds whose expression names the host as a quoted value or
// a branch of a regular expression.
func references(ctx context.Context, q querier, name string) ([]Reference, error) {
	re := regexp.MustCompile(`(^|["|(])` + regexp.QuoteMeta(name) + `($|["|)])`)
	out := []Reference{}
	for _, src := range []struct{ kind, query string }{
		{"pinned_chart", `SELECT id, title, '', expr FROM pinned_charts WHERE kind = 'query' AND instr(expr, ?) > 0 ORDER BY id`},
		{"panel_chart", `SELECT c.id, c.title, p.name, c.expr FROM panel_charts c JOIN panels p ON p.id = c.panel_id
			WHERE c.kind = 'query' AND instr(c.expr, ?) > 0 ORDER BY c.id`},
		{"threshold", `SELECT id, package || '/' || name, '', expr FROM thresholds WHERE instr(expr, ?) > 0 ORDER BY id`},
	} {
		rows, err := q.QueryContext(ctx, src.query, name)
		if err != nil {
			return nil, fmt.Errorf("hostrename: references: %w", err)
		}
		for rows.Next() {
			r := Reference{Kind: src.kind}
			var expr string
			if err := rows.Scan(&r.ID, &r.Title, &r.Panel, &expr); err != nil {
				_ = rows.Close()
				return nil, err
			}
			if re.MatchString(expr) {
				out = append(out, r)
			}
		}
		err = rows.Err()
		_ = rows.Close()
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// move rewrites what other packages hold by the host's name.
func move(ctx context.Context, tx *sql.Tx, from, to string, checkIDs []int64) error {
	exec := func(query string, args ...any) error {
		if _, err := tx.ExecContext(ctx, query, args...); err != nil {
			return fmt.Errorf("hostrename: %w", err)
		}
		return nil
	}
	// Incident names first: they are found by the root, which changes after.
	hostKeys, ownKeys := objectKeys(from), checkKeys(checkIDs)
	for _, t := range []struct{ table, keyCol, nameCol string }{
		{"incidents", "root", "root_name"}, {"incident_impacts", "object", "name"},
	} {
		m, args := keyMatch(t.keyCol, hostKeys)
		if err := exec(`UPDATE `+t.table+` SET `+t.nameCol+` = ? WHERE `+t.nameCol+` = ? AND (`+m+`)`, append([]any{to, from}, args...)...); err != nil {
			return err
		}
		if len(ownKeys) > 0 { // a check's name is "host/check"
			m, args = keyMatch(t.keyCol, ownKeys)
			if err := exec(`UPDATE `+t.table+` SET `+t.nameCol+` = ? || substr(`+t.nameCol+`, ?) WHERE substr(`+t.nameCol+`, 1, ?) = ? AND (`+m+`)`,
				append([]any{to, len(from) + 1, len(from) + 1, from + "/"}, args...)...); err != nil {
				return err
			}
		}
		// The engine's and the containers' names are coded: "@docker|host", "@container|host|name".
		if err := exec(`UPDATE `+t.table+` SET `+t.nameCol+` = '@docker|' || ? WHERE `+t.nameCol+` = '@docker|' || ?`, to, from); err != nil {
			return err
		}
		if err := exec(`UPDATE `+t.table+` SET `+t.nameCol+` = '@container|' || ? || substr(`+t.nameCol+`, ?) WHERE substr(`+t.nameCol+`, 1, ?) = '@container|' || ? || '|'`,
			to, len("@container|"+from)+1, len("@container|"+from)+1, from); err != nil {
			return err
		}
		for i, k := range hostKeys {
			nk := objectKeys(to)[i]
			if err := exec(`UPDATE `+t.table+` SET `+t.keyCol+` = ? || substr(`+t.keyCol+`, ?) WHERE `+t.keyCol+` = ? OR substr(`+t.keyCol+`, 1, ?) = ?`,
				nk, len(k)+1, k, len(k)+1, k+"/"); err != nil {
				return err
			}
		}
	}
	for i, k := range hostKeys {
		nk := objectKeys(to)[i]
		if err := exec(`UPDATE OR IGNORE knowledge_subjects SET subject = ? WHERE subject = ?`, nk, k); err != nil {
			return err
		}
		if err := exec(`DELETE FROM knowledge_subjects WHERE subject = ?`, k); err != nil { // already there under the new name
			return err
		}
		if err := exec(`UPDATE OR IGNORE knowledge_entries SET root = ? || substr(root, ?) WHERE root = ? OR substr(root, 1, ?) = ?`,
			nk, len(k)+1, k, len(k)+1, k+"/"); err != nil {
			return err
		}
	}
	for _, t := range []string{"pinned_charts", "panel_charts"} {
		if err := exec(`UPDATE `+t+` SET host = ? WHERE kind = 'host' AND host = ?`, to, from); err != nil {
			return err
		}
	}
	// The AI's sessions and repair proposals follow the host too: a proposal waiting for approval
	// reaches the host by its name (#381).
	for _, t := range []string{"action_runs", "agent_gaps", "agent_updates", "investigations", "repair_proposals"} {
		if err := exec(`UPDATE `+t+` SET host = ? WHERE host = ?`, to, from); err != nil {
			return err
		}
	}
	if err := exec(`UPDATE conversations SET subject_host = ? WHERE subject_host = ?`, to, from); err != nil {
		return err
	}
	// A public status page lists the host by name, the report's exclude list too, and the notebook has
	// its notes about the host.
	if err := exec(`UPDATE status_page_entries SET ref = ? WHERE kind = 'host' AND ref = ?`, to, from); err != nil {
		return err
	}
	if err := exec(`UPDATE health_report_settings SET version = version + 1,
		exclude_hosts = (SELECT json_group_array(CASE WHEN value = ? THEN ? ELSE value END) FROM (SELECT value FROM json_each(exclude_hosts) ORDER BY key))
		WHERE id = 1 AND EXISTS (SELECT 1 FROM json_each(exclude_hosts) WHERE value = ?)`, from, to, from); err != nil {
		return err
	}
	if err := exec(`UPDATE agent_notes SET subject = ? WHERE subject = ?`, "host:"+to, "host:"+from); err != nil {
		return err
	}
	if err := exec(`UPDATE OR IGNORE agent_note_sources SET ref = ? WHERE kind = 'host' AND ref = ?`, to, from); err != nil {
		return err
	}
	return vantage(ctx, tx, from, to)
}

// vantage renames the host in the setting that names Epiak's paths to the network.
func vantage(ctx context.Context, tx *sql.Tx, from, to string) error {
	var list string
	if err := tx.QueryRowContext(ctx, `SELECT vantage_hosts FROM settings WHERE id = 1`).Scan(&list); err != nil {
		return fmt.Errorf("hostrename: %w", err)
	}
	if list == "" {
		return nil
	}
	parts, changed := strings.Split(list, ","), false
	for i, p := range parts {
		if p == from {
			parts[i], changed = to, true
		}
	}
	if !changed {
		return nil
	}
	_, err := tx.ExecContext(ctx, `UPDATE settings SET vantage_hosts = ?, version = version + 1, updated_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now') WHERE id = 1`, strings.Join(parts, ","))
	if err != nil {
		return fmt.Errorf("hostrename: %w", err)
	}
	return nil
}
