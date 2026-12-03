// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package db

import (
	"context"
	"strconv"
	"testing"
)

// Migration 0056 rebuilds repair_proposals so a proposal may belong to a conversation: what spec
// 104 kept stays, id included, and a conversation's proposal needs no investigation.
func TestAgentConversationsMigrationKeepsProposals(t *testing.T) {
	conn, ms := beforeMigration(t, 56)
	inc := run(t, conn, addCase, "host:web1", "web1", at("01"))
	inv := run(t, conn, `INSERT INTO investigations (incident_id, host, mode, trigger, state, started_at) VALUES (?, 'web1', 'repair_ask', 'ana', 'done', ?)`, inc, at("01"))
	run(t, conn, `INSERT INTO repair_proposals (id, investigation_id, incident_id, host, commands, expect, risk, state, created_at, expires_at)
		VALUES (41, ?, ?, 'web1', '[{"command":"systemctl restart x"}]', 'x runs', 'short outage', 'waiting', ?, ?)`, inv, inc, at("01"), at("02"))
	if err := applyMigrations(context.Background(), conn, ms, nil); err != nil {
		t.Fatal(err)
	}
	if got := text(t, conn, `SELECT commands || '|' || state || '|' || investigation_id || '|' || incident_id || '|' || problem FROM repair_proposals WHERE id = 41`); got != `[{"command":"systemctl restart x"}]|waiting|`+strconv.FormatInt(inv, 10)+`|`+strconv.FormatInt(inc, 10)+`|` {
		t.Fatalf("the old proposal changed: %q", got)
	}
	if got := text(t, conn, `SELECT enabled FROM ai_features WHERE feature = 'agent'`); got != "0" {
		t.Errorf("agent feature enabled = %s, want off", got)
	}
	user := run(t, conn, `INSERT INTO users (username, password_hash, role, created_at, updated_at) VALUES ('u', 'x', 'admin', ?, ?)`, at("03"), at("03"))
	conv := run(t, conn, `INSERT INTO conversations (user_id, title, agent, created_at, updated_at) VALUES (?, 't', 'Epibot', ?, ?)`, user, at("03"), at("03"))
	run(t, conn, `INSERT INTO repair_proposals (conversation_id, host, commands, expect, risk, state, created_at, expires_at) VALUES (?, 'web1', '[]', '', '', 'waiting', ?, ?)`, conv, at("03"), at("04"))
	// Neither or both owners are refused.
	if _, err := conn.Exec(`INSERT INTO repair_proposals (host, commands, expect, risk, state, created_at, expires_at) VALUES ('web1', '[]', '', '', 'waiting', ?, ?)`, at("03"), at("04")); err == nil {
		t.Error("a proposal with no owner was accepted")
	}
	if _, err := conn.Exec(`INSERT INTO repair_proposals (investigation_id, incident_id, conversation_id, host, commands, expect, risk, state, created_at, expires_at)
		VALUES (?, ?, ?, 'web1', '[]', '', '', 'waiting', ?, ?)`, inv, inc, conv, at("03"), at("04")); err == nil {
		t.Error("a proposal with two owners was accepted")
	}
}
