// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package notify

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/incident"
)

const testToken = "123456:" + "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

// linkService is a service with one enabled Telegram channel and a fake Bot API.
func linkService(t *testing.T) (*Service, *fakeBot, *clock.Fake) {
	t.Helper()
	s, clk := newService(t)
	bot := &fakeBot{}
	srv := httptest.NewServer(bot.handler(t))
	t.Cleanup(srv.Close)
	s.TelegramAPI = srv.URL
	if _, _, err := s.Store.Create(ctx, Channel{Name: "ops", Kind: Telegram, ChatID: "4242", Enabled: true}, testToken); err != nil {
		t.Fatal(err)
	}
	return s, bot, clk
}

// addUser makes an Epiak account and returns its id.
func addUser(t *testing.T, s *Service, name, role, language string, disabled bool) int64 {
	t.Helper()
	var id int64
	err := s.DB.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `INSERT INTO users (username, password_hash, role, language, disabled, created_at, updated_at)
			VALUES (?, 'x', ?, NULLIF(?, ''), ?, ?, ?)`, name, role, language, disabled, db.FormatTime(opened), db.FormatTime(opened))
		if err != nil {
			return err
		}
		id, err = res.LastInsertId()
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// setLinkedOnly writes the setting that limits "I'm on it" to linked operators and administrators.
func setLinkedOnly(t *testing.T, s *Service, on bool) {
	t.Helper()
	v := 0
	if on {
		v = 1
	}
	if err := s.DB.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE settings SET telegram_ack_linked_only = ? WHERE id = 1`, v)
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

// startFrom is a message update: text sent by a Telegram account in a chat of the given type.
func startFrom(t *testing.T, chat int64, chatType string, from int64, username, text string) tgUpdate {
	t.Helper()
	var u tgUpdate
	raw := fmt.Sprintf(`{"update_id":7,"message":{"chat":{"id":%d,"type":%q},"from":{"id":%d,"first_name":"Ana","username":%q},"text":%q}}`,
		chat, chatType, from, username, text)
	if err := json.Unmarshal([]byte(raw), &u); err != nil {
		t.Fatal(err)
	}
	return u
}

// press is an "I'm on it" press on incident 42 by a Telegram account, in the configured chat.
func press(t *testing.T, from int64, username string) tgUpdate {
	t.Helper()
	var u tgUpdate
	raw := fmt.Sprintf(`{"update_id":8,"callback_query":{"id":"q","from":{"id":%d,"first_name":"Ana","username":%q},
		"message":{"chat":{"id":4242}},"data":"ack:42"}}`, from, username)
	if err := json.Unmarshal([]byte(raw), &u); err != nil {
		t.Fatal(err)
	}
	return u
}

// sent returns the texts the bot sent so far, and its callback answers.
func sent(bot *fakeBot) (texts []string, answers []string) {
	bot.mu.Lock()
	defer bot.mu.Unlock()
	for _, c := range bot.calls {
		if strings.HasPrefix(c, "answerCallbackQuery:") {
			answers = append(answers, strings.TrimPrefix(c, "answerCallbackQuery:"))
		}
	}
	return append([]string(nil), bot.texts...), answers
}

// link runs the whole flow for an Epiak user: a token from the profile, then Start on the bot.
func link(t *testing.T, s *Service, uid, tgID int64, username string) {
	t.Helper()
	token, _, err := s.IssueLinkToken(ctx, uid)
	if err != nil {
		t.Fatal(err)
	}
	tg, err := s.BotName(ctx)
	if err != nil || tg != "epiak_test_bot" {
		t.Fatalf("bot name: %q %v", tg, err)
	}
	s.handleLinkMessage(ctx, s.bot(testToken), startFrom(t, tgID, "private", tgID, username, "/start "+token))
}

func TestTelegramLinkFlow(t *testing.T) {
	s, bot, _ := linkService(t)
	var hooked []string
	s.Linked = func(_ context.Context, uid int64, username, telegram string) {
		hooked = append(hooked, fmt.Sprintf("%d %s %s", uid, username, telegram))
	}
	ana := addUser(t, s, "ana", "operator", "pt-BR", false)
	token, expires, err := s.IssueLinkToken(ctx, ana)
	if err != nil {
		t.Fatal(err)
	}
	if !expires.Equal(opened.Add(LinkTTL)) || LinkTTL != 15*time.Minute {
		t.Fatalf("expiry %v", expires)
	}
	if got := LinkURL("epiak_test_bot", token); got != "https://t.me/epiak_test_bot?start="+token {
		t.Fatalf("url %q", got)
	}
	s.handleLinkMessage(ctx, s.bot(testToken), startFrom(t, 555, "private", 777, "ana_tg", "/start "+token))
	l, err := s.TelegramLinkOf(ctx, ana)
	if err != nil || l == nil || l.TelegramID != 777 || l.TelegramName != "@ana_tg" {
		t.Fatalf("link: %+v %v", l, err)
	}
	texts, _ := sent(bot)
	if len(texts) != 1 || texts[0] != "Vinculado ao usuário ana do Epiak." {
		t.Errorf("reply in the user's language: %q", texts)
	}
	if len(hooked) != 1 || hooked[0] != "1 ana @ana_tg" {
		t.Errorf("link hook: %v", hooked)
	}

	// Single use: the same token again links nothing and says so.
	s.handleLinkMessage(ctx, s.bot(testToken), startFrom(t, 555, "private", 777, "ana_tg", "/start "+token))
	texts, _ = sent(bot)
	if texts[len(texts)-1] != "This link has expired or was already used. Create a new one in Epiak's profile." {
		t.Errorf("second use: %q", texts[len(texts)-1])
	}
	if len(hooked) != 1 {
		t.Errorf("a spent token linked again: %v", hooked)
	}
}

func TestTelegramLinkExpiresAndReplaces(t *testing.T) {
	s, bot, clk := linkService(t)
	ana := addUser(t, s, "ana", "operator", "", false)
	old, _, err := s.IssueLinkToken(ctx, ana)
	if err != nil {
		t.Fatal(err)
	}
	fresh, _, err := s.IssueLinkToken(ctx, ana)
	if err != nil {
		t.Fatal(err)
	}
	tg := s.bot(testToken)
	s.handleLinkMessage(ctx, tg, startFrom(t, 555, "private", 777, "ana_tg", "/start "+old))
	if l, _ := s.TelegramLinkOf(ctx, ana); l != nil {
		t.Fatal("a replaced token linked the account")
	}
	clk.Advance(LinkTTL + time.Second)
	s.handleLinkMessage(ctx, tg, startFrom(t, 555, "private", 777, "ana_tg", "/start "+fresh))
	if l, _ := s.TelegramLinkOf(ctx, ana); l != nil {
		t.Fatal("an expired token linked the account")
	}
	texts, _ := sent(bot)
	if len(texts) != 2 || !strings.HasPrefix(texts[1], "This link has expired") {
		t.Errorf("replies: %q", texts)
	}
}

func TestTelegramLinkTakenAndReplaced(t *testing.T) {
	s, bot, _ := linkService(t)
	ana := addUser(t, s, "ana", "operator", "", false)
	bia := addUser(t, s, "bia", "admin", "", false)
	link(t, s, ana, 777, "ana_tg")

	// Another Epiak user cannot take the same Telegram account.
	token, _, err := s.IssueLinkToken(ctx, bia)
	if err != nil {
		t.Fatal(err)
	}
	s.handleLinkMessage(ctx, s.bot(testToken), startFrom(t, 888, "private", 777, "ana_tg", "/start "+token))
	if l, _ := s.TelegramLinkOf(ctx, bia); l != nil {
		t.Fatal("a Telegram account was linked to two users")
	}
	if l, _ := s.TelegramLinkOf(ctx, ana); l == nil || l.TelegramID != 777 {
		t.Fatalf("the first link moved: %+v", l)
	}
	texts, _ := sent(bot)
	if texts[len(texts)-1] != "This Telegram account is already linked to another Epiak user." {
		t.Errorf("taken: %q", texts[len(texts)-1])
	}

	// A user has one account: linking again replaces it.
	link(t, s, ana, 999, "ana_new")
	if l, _ := s.TelegramLinkOf(ctx, ana); l == nil || l.TelegramID != 999 || l.TelegramName != "@ana_new" {
		t.Fatalf("relink: %+v", l)
	}
	link(t, s, bia, 777, "ana_tg")
	if l, _ := s.TelegramLinkOf(ctx, bia); l == nil || l.TelegramID != 777 {
		t.Fatalf("the freed account links: %+v", l)
	}
}

func TestTelegramUnlink(t *testing.T) {
	s, _, _ := linkService(t)
	ana := addUser(t, s, "ana", "operator", "", false)
	link(t, s, ana, 777, "ana_tg")
	if _, _, err := s.IssueLinkToken(ctx, ana); err != nil {
		t.Fatal(err)
	}
	if err := s.UnlinkTelegram(ctx, ana); err != nil {
		t.Fatal(err)
	}
	if l, err := s.TelegramLinkOf(ctx, ana); err != nil || l != nil {
		t.Fatalf("after unlink: %+v %v", l, err)
	}
	if err := s.UnlinkTelegram(ctx, ana); err != nil {
		t.Fatalf("unlinking twice: %v", err)
	}
	link(t, s, ana, 777, "ana_tg")
	if l, _ := s.TelegramLinkOf(ctx, ana); l == nil {
		t.Fatal("relink after unlink")
	}
}

func TestTelegramStartIgnoredOrHelped(t *testing.T) {
	s, bot, _ := linkService(t)
	tg := s.bot(testToken)
	s.handleLinkMessage(ctx, tg, startFrom(t, -100, "supergroup", 777, "ana_tg", "/start abc"))
	s.handleLinkMessage(ctx, tg, startFrom(t, 555, "private", 777, "ana_tg", "hello"))
	s.handleLinkMessage(ctx, tg, startFrom(t, 555, "private", 777, "ana_tg", "/start"))
	texts, _ := sent(bot)
	if len(texts) != 1 || texts[0] != "To link this account, open Epiak's profile and press Link Telegram." {
		t.Errorf("only the bare /start is answered, with help: %q", texts)
	}
}

func TestTelegramNoChannel(t *testing.T) {
	s, _ := newService(t)
	if _, err := s.BotName(ctx); !errors.Is(err, ErrNoTelegramChannel) {
		t.Fatalf("no channel: %v", err)
	}
	if ok, err := s.HasTelegramChannel(ctx); err != nil || ok {
		t.Fatalf("has channel: %v %v", ok, err)
	}
}

func TestLinkedOnlyAcknowledgement(t *testing.T) {
	s, bot, _ := linkService(t)
	var acks []string
	s.Ack = func(_ context.Context, id int64, by string) (incident.Snapshot, error) {
		acks = append(acks, by)
		return incident.Snapshot{ID: id, AcknowledgedBy: &by}, nil
	}
	ch := Resolved{Channel: Channel{ID: 1, Name: "ops", Kind: Telegram, ChatID: "4242", Language: "en"}, Secret: testToken}
	chans := []Resolved{ch}
	tg := s.bot(testToken)
	s.init()

	alexander := addUser(t, s, "alexander", "operator", "", false)
	vera := addUser(t, s, "vera", "viewer", "", false)
	dan := addUser(t, s, "dan", "operator", "", false)
	link(t, s, alexander, 1001, "alexander_tg")
	link(t, s, vera, 1002, "vera_tg")
	link(t, s, dan, 1003, "dan_tg")
	// Disabled after linking: the link stays, the acknowledgement does not.
	if err := s.DB.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE users SET disabled = 1 WHERE id = ?`, dan)
		return err
	}); err != nil {
		t.Fatal(err)
	}

	// Off (the old default, kept by installations from before spec 082): anyone in the chat acts,
	// under the Telegram name.
	markSent(t, s, 42, 1)
	setLinkedOnly(t, s, false)
	s.handlePress(ctx, tg, chans, press(t, 1004, "ana"))
	if len(acks) != 1 || acks[0] != "@ana (Telegram)" {
		t.Fatalf("setting off: %v", acks)
	}

	// On: only linked operators and administrators act, under their Epiak name.
	setLinkedOnly(t, s, true)
	s.handlePress(ctx, tg, chans, press(t, 1001, "alexander_tg"))
	s.handlePress(ctx, tg, chans, press(t, 1002, "vera_tg"))
	s.handlePress(ctx, tg, chans, press(t, 1003, "dan_tg"))
	s.handlePress(ctx, tg, chans, press(t, 1004, "ana"))
	if len(acks) != 2 || acks[1] != "alexander" {
		t.Fatalf("acks with the setting on: %v", acks)
	}
	_, answers := sent(bot)
	want := []string{"Done: you are on it.", "Only operators and administrators can take incidents.",
		"Only operators and administrators can take incidents.", "This Telegram account is not linked to Epiak."}
	got := answers[len(answers)-4:]
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("answer %d: %q, want %q", i, got[i], want[i])
		}
	}
}
