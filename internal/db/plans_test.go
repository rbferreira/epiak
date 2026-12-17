// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package db

import (
	"context"
	"testing"
)

// Migration 0058 adds the plans an agent asks for (spec 114): one belongs to a person and their
// conversation, or to neither (the learning mode's); it goes with its conversation, and its items
// with it.
func TestPlansMigration(t *testing.T) {
	conn, ms := beforeMigration(t, 58)
	user := run(t, conn, `INSERT INTO users (username, password_hash, role, created_at, updated_at) VALUES ('ana', 'x', 'operator', ?, ?)`, at("01"), at("01"))
	conv := run(t, conn, `INSERT INTO conversations (user_id, title, agent, created_at, updated_at) VALUES (?, 't', 'Epibot', ?, ?)`, user, at("01"), at("01"))
	if err := applyMigrations(context.Background(), conn, ms, nil); err != nil {
		t.Fatal(err)
	}
	const add = `INSERT INTO plans (user_id, conversation_id, agent, action, risk, created_at, expires_at) VALUES (?, ?, 'Epibot', 'PATCH /checks/{id}', ?, ?, ?)`
	plan := run(t, conn, add, user, conv, "change", at("02"), at("03"))
	run(t, conn, add, nil, nil, "change", at("02"), at("03"))
	run(t, conn, `INSERT INTO plan_items (plan_id, n, name, args) VALUES (?, 1, 'web1/ping', '{}')`, plan)
	if got := text(t, conn, `SELECT state || '|' || secrets || '|' || (SELECT state || chosen FROM plan_items WHERE plan_id = ?) FROM plans WHERE id = ?`, plan, plan); got != "waiting|[]|waiting1" {
		t.Errorf("a new plan: %q", got)
	}
	for name, q := range map[string]string{
		"a person's plan without its conversation": `INSERT INTO plans (user_id, agent, action, risk, created_at, expires_at) VALUES (1, 'Epibot', 'x', 'change', 'x', 'x')`,
		"a risk not in the table":                  `INSERT INTO plans (agent, action, risk, created_at, expires_at) VALUES ('Epibot', 'x', 'low', 'x', 'x')`,
		"an item in no state of the list":          `INSERT INTO plan_items (plan_id, n, name, args, state) VALUES (1, 2, 'x', '{}', 'half')`,
		"two items with one number":                `INSERT INTO plan_items (plan_id, n, name, args) VALUES (1, 1, 'x', '{}')`,
		"decided somewhere else":                   `UPDATE plans SET decided_in = 'email' WHERE id = 1`,
	} {
		if _, err := conn.Exec(q); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	run(t, conn, `PRAGMA foreign_keys = ON`)
	run(t, conn, `DELETE FROM conversations WHERE id = ?`, conv)
	if got := text(t, conn, `SELECT (SELECT COUNT(*) FROM plans) || '|' || (SELECT COUNT(*) FROM plan_items)`); got != "1|0" {
		t.Errorf("after the conversation went, plans|items = %s, want the learning mode's alone", got)
	}
}

// Migration 0059 keeps a plan's one Telegram message: one row per plan, gone with the plan.
func TestPlanMessagesMigration(t *testing.T) {
	conn, ms := beforeMigration(t, 59)
	user := run(t, conn, `INSERT INTO users (username, password_hash, role, created_at, updated_at) VALUES ('ana', 'x', 'operator', ?, ?)`, at("01"), at("01"))
	conv := run(t, conn, `INSERT INTO conversations (user_id, title, agent, created_at, updated_at) VALUES (?, 't', 'Epibot', ?, ?)`, user, at("01"), at("01"))
	plan := run(t, conn, `INSERT INTO plans (user_id, conversation_id, agent, action, risk, created_at, expires_at) VALUES (?, ?, 'Epibot', 'x', 'change', ?, ?)`,
		user, conv, at("02"), at("03"))
	channel := run(t, conn, `INSERT INTO channels (name, kind, language, params, secret, created_at, updated_at) VALUES ('ops', 'telegram', 'en', '{}', x'', ?, ?)`, at("01"), at("01"))
	if err := applyMigrations(context.Background(), conn, ms, nil); err != nil {
		t.Fatal(err)
	}
	const add = `INSERT INTO plan_messages (plan_id, channel_id, chat_id, sent_at) VALUES (?, ?, '777', ?)`
	run(t, conn, add, plan, channel, at("02"))
	if got := text(t, conn, `SELECT message_id || '|' || unticked FROM plan_messages WHERE plan_id = ?`, plan); got != "0|[]" {
		t.Errorf("a new message: %q", got)
	}
	if _, err := conn.Exec(add, plan, channel, at("02")); err == nil {
		t.Error("a second message for one plan was accepted")
	}
	run(t, conn, `PRAGMA foreign_keys = ON`)
	run(t, conn, `DELETE FROM plans WHERE id = ?`, plan)
	if got := text(t, conn, `SELECT COUNT(*) FROM plan_messages`); got != "0" {
		t.Errorf("after the plan went, %s messages", got)
	}
}
