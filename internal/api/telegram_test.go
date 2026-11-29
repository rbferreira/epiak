// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/notify"
)

// TestTelegramLinkRoutes: a user sees and changes only their own Telegram link (spec 061). Linking
// needs an enabled Telegram channel; the bot's name comes from Telegram, here a fake Bot API.
func TestTelegramLinkRoutes(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	e.expect(a.do("POST", "/users", map[string]any{"username": "vera", "password": newPassword, "role": "viewer"}), 201, "")
	vera := e.client()
	e.expect(vera.login("vera", newPassword), 200, "")

	r := vera.do("GET", "/me/telegram", nil)
	e.expect(r, 200, "")
	if r.body["linked"] != false || r.body["channel"] != false {
		t.Fatalf("no channel, not linked: %v", r.body)
	}
	e.expect(vera.do("POST", "/me/telegram/link", nil), 409, "telegram_no_channel")

	bot := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/getMe") {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": map[string]any{"id": 1, "username": "epiak_test_bot"}})
	}))
	t.Cleanup(bot.Close)
	e.api.Notify.TelegramAPI = bot.URL
	if _, _, err := e.api.Channels.Create(context.Background(),
		notify.Channel{Name: "ops", Kind: notify.Telegram, ChatID: "4242", Enabled: true}, "123456:"+strings.Repeat("a", 30)); err != nil {
		t.Fatal(err)
	}

	r = vera.do("POST", "/me/telegram/link", nil)
	e.expect(r, 201, "")
	url, _ := r.body["url"].(string)
	if !strings.HasPrefix(url, "https://t.me/epiak_test_bot?start=") || r.body["expires_at"] == nil {
		t.Fatalf("link: %v", r.body)
	}
	r = vera.do("GET", "/me/telegram", nil)
	if r.body["channel"] != true || r.body["linked"] != false {
		t.Fatalf("channel, not linked yet: %v", r.body)
	}

	// The bot's Start would link the account; the row is written here directly.
	if err := e.api.DB.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.ExecContext(context.Background(), `INSERT INTO telegram_links (user_id, telegram_id, telegram_name, linked_at)
			VALUES ((SELECT id FROM users WHERE username = 'vera'), 777, '@vera_tg', ?)`, db.FormatTime(time.Date(2026, 11, 15, 9, 0, 0, 0, time.UTC)))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	r = vera.do("GET", "/me/telegram", nil)
	if r.body["linked"] != true || r.body["telegram_name"] != "@vera_tg" || r.body["linked_at"] == nil {
		t.Fatalf("linked: %v", r.body)
	}

	e.expect(vera.do("DELETE", "/me/telegram", nil), 204, "")
	e.expect(vera.do("DELETE", "/me/telegram", nil), 204, "")
	if r = vera.do("GET", "/me/telegram", nil); r.body["linked"] != false {
		t.Fatalf("after unlink: %v", r.body)
	}
}

// TestTelegramLinkSetting: the acknowledgement setting is on for a new installation (spec 082)
// and written through GET and PATCH /settings, like the other settings (spec 061, FR-006).
func TestTelegramLinkSetting(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	if r := a.do("GET", "/settings", nil); r.body["telegram_ack_linked_only"] != true {
		t.Fatalf("default: %v", r.body["telegram_ack_linked_only"])
	}
	r := a.do("PATCH", "/settings", map[string]any{"telegram_ack_linked_only": false}, "If-Match", versionOf(a.do("GET", "/settings", nil)))
	e.expect(r, 200, "")
	if r := a.do("GET", "/settings", nil); r.body["telegram_ack_linked_only"] != false {
		t.Fatalf("saved: %v", r.body["telegram_ack_linked_only"])
	}
}
