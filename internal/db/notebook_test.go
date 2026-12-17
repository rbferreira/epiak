// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package db

import (
	"context"
	"slices"
	"testing"
)

// Migration 0060 adds Epibot's notebook (spec 115): its sources go with a note, a note and a night
// accept only the states of their lists, and the three tables are history, so a backup without
// history leaves them out and a restore without history keeps them.
func TestNotebookMigration(t *testing.T) {
	conn, ms := beforeMigration(t, 60)
	if err := applyMigrations(context.Background(), conn, ms, nil); err != nil {
		t.Fatal(err)
	}
	note := run(t, conn, `INSERT INTO agent_notes (subject, text, kind, written_by, created_at, updated_at) VALUES ('host:web1', 'web1 runs nginx', 'fact', 'agent', ?, ?)`, at("01"), at("01"))
	run(t, conn, `INSERT INTO agent_note_sources (note_id, kind, ref, day) VALUES (?, 'incident', '7', '2026-11-01')`, note)
	night := run(t, conn, `INSERT INTO agent_nights (kind, state, before) VALUES ('night', 'done', '[]')`)
	if got := text(t, conn, `SELECT state || '|' || pinned || '|' || seen || '|' || every_s || '|' || version FROM agent_notes WHERE id = ?`, note); got != "tentative|0|0|0|1" {
		t.Errorf("a new note: %q", got)
	}
	if got := text(t, conn, `SELECT counts || '|' || tokens FROM agent_nights WHERE id = ?`, night); got != "{}|0" {
		t.Errorf("a new night: %q", got)
	}
	for name, q := range map[string]string{
		"a kind not in the list": `INSERT INTO agent_notes (subject, text, kind, written_by, created_at, updated_at) VALUES ('x', 'x', 'rumour', 'agent', 'x', 'x')`,
		"an author not in it":    `INSERT INTO agent_notes (subject, text, kind, written_by, created_at, updated_at) VALUES ('x', 'x', 'fact', 'model', 'x', 'x')`,
		"a state not in it":      `UPDATE agent_notes SET state = 'forgotten'`,
		"a source of no kind":    `INSERT INTO agent_note_sources (note_id, kind, ref, day) VALUES (1, 'log', '1', '2026-11-01')`,
		"the same source twice":  `INSERT INTO agent_note_sources (note_id, kind, ref, day) VALUES (1, 'incident', '7', '2026-11-01')`,
		"a night of no kind":     `INSERT INTO agent_nights (kind, state) VALUES ('weekly', 'done')`,
		"a night in no state":    `INSERT INTO agent_nights (kind, state) VALUES ('night', 'half')`,
	} {
		if _, err := conn.Exec(q); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	run(t, conn, `PRAGMA foreign_keys = ON`)
	run(t, conn, `DELETE FROM agent_notes WHERE id = ?`, note)
	if got := text(t, conn, `SELECT COUNT(*) FROM agent_note_sources`); got != "0" {
		t.Errorf("after the note went, %s sources", got)
	}
	for _, table := range []string{"agent_nights", "agent_notes", "agent_note_sources"} {
		if !slices.Contains(HistoryTables, table) || slices.Contains(transientTables, table) {
			t.Errorf("%s is not history", table)
		}
	}
	if slices.Index(HistoryTables, "agent_notes") > slices.Index(HistoryTables, "agent_note_sources") {
		t.Error("history tables go parents first")
	}
}
