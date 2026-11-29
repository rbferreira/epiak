// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package notify

import (
	"context"
	"database/sql"
	"testing"

	"github.com/rbferreira/epiak/internal/incident"
)

// markSent records that the incident's message went through the channel, as the sender does,
// with the incident and channel rows the foreign keys need when the test has none.
func markSent(t *testing.T, s *Service, incidentID, channelID int64) {
	t.Helper()
	err := s.DB.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO incidents (id, root, root_name, severity, state, opened_at)
			VALUES (?, 'host:web1', 'web1', 'high', 'open', 'x')`, incidentID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO channels (id, name, kind, language, params, secret, created_at, updated_at)
			VALUES (?, ?, 'telegram', 'en', '{"chat_id":"4242"}', x'', 'x', 'x')`, channelID, "test-"+itoa(channelID)); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO incident_messages (incident_id, channel_id, message_id) VALUES (?, ?, 1)`, incidentID, channelID)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestPressForAnotherChatsIncident (spec 082, SC-006): the incident number in a button comes from
// the client; a press acknowledges only an incident whose message went to the chat it came from.
func TestPressForAnotherChatsIncident(t *testing.T) {
	s, bot, _ := linkService(t) // channel 1, "ops", posts to chat 4242
	setLinkedOnly(t, s, false)
	var acks []int64
	s.Ack = func(_ context.Context, id int64, by string) (incident.Snapshot, error) {
		acks = append(acks, id)
		return incident.Snapshot{ID: id, AcknowledgedBy: &by}, nil
	}
	other, _, err := s.Store.Create(ctx, Channel{Name: "other-team", Kind: Telegram, ChatID: "5555", Enabled: true}, testToken)
	if err != nil {
		t.Fatal(err)
	}
	markSent(t, s, 42, other.ID) // incident 42 went to the other team's chat only
	chans := []Resolved{
		{Channel: Channel{ID: 1, Name: "ops", Kind: Telegram, ChatID: "4242", Language: "en"}, Secret: testToken},
		{Channel: Channel{ID: other.ID, Name: "other-team", Kind: Telegram, ChatID: "5555", Language: "en"}, Secret: testToken},
	}
	tg := s.bot(testToken)
	s.init()
	s.handlePress(ctx, tg, chans, press(t, 1004, "ana")) // ack:42 from chat 4242
	if len(acks) != 0 {
		t.Fatalf("acknowledged an incident never sent to this chat: %v", acks)
	}
	if _, answers := sent(bot); len(answers) == 0 || answers[len(answers)-1] != "This incident was not sent to this chat." { // review finding 12
		t.Errorf("answers: %v", answers)
	}
	markSent(t, s, 42, 1)
	s.handlePress(ctx, tg, chans, press(t, 1004, "ana"))
	if len(acks) != 1 || acks[0] != 42 {
		t.Errorf("once sent to this chat: %v", acks)
	}
	// Review finding 11: incident 43 went to this chat through a channel disabled since; another
	// channel still posts here, and the press is taken.
	old, _, err := s.Store.Create(ctx, Channel{Name: "ops-old", Kind: Telegram, ChatID: "4242", Enabled: false}, testToken)
	if err != nil {
		t.Fatal(err)
	}
	markSent(t, s, 43, old.ID)
	p := press(t, 1004, "ana")
	p.CallbackQuery.Data = "ack:43"
	s.handlePress(ctx, tg, chans, p)
	if len(acks) != 2 || acks[1] != 43 {
		t.Errorf("sent here by a channel disabled since: %v", acks)
	}
}
