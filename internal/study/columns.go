// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package study

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/rbferreira/epiak/internal/db"
)

// readable is every column this package reads, by table, with why it is safe to put before a model:
// each is a value Epiak measured, a choice a person made from a list, a person's own words, or a
// name, which goes in a field of its own and never into a sentence (ADR-0024, "What it studies").
// What is not here is never read: a check's error and an incident's reason, the timeline, a model's
// cause, drafts and what a model wrote, command output. A test fails on a query that names a column
// outside this list.
var readable = map[string]map[string]string{
	"hosts": {
		"id":             "a number",
		"name":           "a name, in its own field, cleaned and cut",
		"labels":         "a person's key=value tags, in their own fields",
		"depends_on":     "object keys a person or a reader set",
		"disabled":       "a person's switch",
		"stopped_normal": "the on-demand switch, a person's",
		"package":        "a package name from Epiak's own list",
		"host_check_id":  "a number",
		"updated_at":     "a time",
	},
	"checks": {
		"id":         "a number",
		"host_id":    "a number",
		"name":       "a name, in its own field, cleaned and cut",
		"type":       "a type from Epiak's list",
		"interval_s": "a number a person chose",
		"severity":   "a level from Epiak's list",
		"enabled":    "a person's switch",
		"created_at": "a time",
		"updated_at": "a time",
	},
	"incidents": {
		"id":              "a number",
		"root":            "the object key Epiak gave it; a container's name in it stays in its own field",
		"root_name":       "the name Epiak built for it: a threshold's code, its host and what on it, each shown in its own field, cleaned and cut",
		"severity":        "a level from Epiak's list",
		"state":           "a state from Epiak's list",
		"opened_at":       "a time Epiak measured",
		"resolved_at":     "a time Epiak measured",
		"acknowledged_by": "the name of the person who took it, in its own field",
		"merged_into":     "a number",
		"resolution":      "a code from Epiak's list",
	},
	"knowledge_entries": {
		"id":           "a number",
		"type":         "a type from Epiak's list",
		"title":        "a person's words, confirmed, cut",
		"fields":       "a person's words, confirmed, cut",
		"status":       "read only to keep the confirmed ones",
		"origin":       "read only to keep what a person wrote",
		"confirmed_at": "a time",
		"updated_at":   "a time",
	},
	"knowledge_subjects": {
		"entry_id": "a number",
		"subject":  "an object key",
	},
}

// confirmed is an entry a person wrote and confirmed: never a draft, never a model's, and never one
// Epiak wrote from an incident, whose title and symptom copy a check's error, confirmed by a person or
// by the hundred.
const confirmed = `status = 'confirmed' AND origin = 'person'`

// queries are every statement of the package, by name, each on one table of readable.
var queries = map[string]struct{ table, sql string }{
	"hosts": {"hosts", `SELECT id, name, labels, depends_on, disabled, stopped_normal, IFNULL(package, ''), IFNULL(host_check_id, 0), updated_at
		FROM hosts ORDER BY name`},
	"checks": {"checks", `SELECT id, IFNULL(host_id, 0), name, type, interval_s, severity, enabled, created_at, updated_at
		FROM checks ORDER BY id`},
	"incidents": {"incidents", `SELECT id, root, root_name, severity, state, opened_at, IFNULL(resolved_at, ''), IFNULL(acknowledged_by, ''),
		IFNULL(merged_into, 0), IFNULL(resolution, '') FROM incidents WHERE opened_at >= ? ORDER BY opened_at, id`},
	"incident": {"incidents", `SELECT root, root_name FROM incidents WHERE id = ?`},
	"knowledge": {"knowledge_entries", `SELECT id, type, title, fields, IFNULL(confirmed_at, ''), updated_at
		FROM knowledge_entries WHERE ` + confirmed + ` ORDER BY id`},
	"subjects": {"knowledge_subjects", `SELECT entry_id, subject FROM knowledge_subjects
		WHERE entry_id IN (SELECT id FROM knowledge_entries WHERE ` + confirmed + `) ORDER BY entry_id, subject`},
}

// each runs a query of queries and calls scan for every row.
func each(ctx context.Context, d *db.DB, name string, scan func(*sql.Rows) error, args ...any) error {
	rows, err := d.Read().QueryContext(ctx, queries[name].sql, args...)
	if err != nil {
		return fmt.Errorf("study: %s: %w", name, err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		if err := scan(rows); err != nil {
			return fmt.Errorf("study: %s: %w", name, err)
		}
	}
	return rows.Err()
}
