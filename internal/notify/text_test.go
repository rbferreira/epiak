// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package notify

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// A message that is already written (spec 044: the health report and the check-up) is sent as it
// is, in the channel's language, through the same queue as an incident's messages.

var writtenTexts = map[string]string{
	"en":    "📋 Epiak health report\nIncidents opened: 3",
	"pt-BR": "📋 Relatório de saúde do Epiak\nOcorrências abertas: 3",
}

func TestTextWebhookCarriesTheWholeMessage(t *testing.T) {
	s, _ := newService(t)
	var mu sync.Mutex
	var bodies []map[string]any
	var events []string
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		var in map[string]any
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &in)
		mu.Lock()
		bodies, events = append(bodies, in), append(events, r.Header.Get("X-Epiak-Event"))
		mu.Unlock()
	}))
	defer srv.Close()
	c, _, err := s.Store.Create(ctx, Channel{Name: "hook", Kind: Webhook, Language: "pt-BR", URL: srv.URL, Enabled: true}, "")
	if err != nil {
		t.Fatal(err)
	}
	queued, err := s.EnqueueText(ctx, c.ID, "report", writtenTexts)
	if err != nil || !queued {
		t.Fatalf("queued %v, %v", queued, err)
	}
	drainAll(t, s)
	mu.Lock()
	defer mu.Unlock()
	if len(bodies) != 1 || events[0] != "report" || bodies[0]["text"] != writtenTexts["pt-BR"] ||
		bodies[0]["summary"] != "📋 Relatório de saúde do Epiak" || bodies[0]["incident"] != nil {
		t.Errorf("webhook: %v %v", events, bodies)
	}
}

func TestTextOnTheOtherKinds(t *testing.T) {
	s, _ := newService(t)
	var mu sync.Mutex
	got := map[string][]map[string]any{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in map[string]any
		_ = json.NewDecoder(r.Body).Decode(&in)
		mu.Lock()
		got[r.URL.Path] = append(got[r.URL.Path], in)
		mu.Unlock()
		if r.URL.Path == "/discord" {
			_, _ = io.WriteString(w, `{"id":"900"}`)
			return
		}
		_, _ = io.WriteString(w, "ok")
	}))
	defer srv.Close()
	ntfy, _, err := s.Store.Create(ctx, Channel{Name: "phone", Kind: Ntfy, Language: "en", URL: srv.URL + "/ntfy", Topic: "epiak", Enabled: true}, "")
	if err != nil {
		t.Fatal(err)
	}
	slack, _, err := s.Store.Create(ctx, Channel{Name: "team", Kind: Slack, Language: "pt-BR", Enabled: true}, srv.URL+"/slack")
	if err != nil {
		t.Fatal(err)
	}
	discord, _, err := s.Store.Create(ctx, Channel{Name: "chat", Kind: Discord, Language: "en", Enabled: true}, srv.URL+"/discord")
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{ntfy.ID, slack.ID, discord.ID} {
		if queued, err := s.EnqueueText(ctx, id, "checkup", writtenTexts); err != nil || !queued {
			t.Fatalf("channel %d: %v %v", id, queued, err)
		}
	}
	drainAll(t, s)
	mu.Lock()
	defer mu.Unlock()
	// ntfy: the first line is the title, the rest the message, at the neutral priority.
	if b := got["/ntfy/"]; len(b) != 1 || b[0]["title"] != "📋 Epiak health report" || b[0]["message"] != "Incidents opened: 3" || b[0]["priority"] != float64(3) {
		t.Errorf("ntfy: %v", got)
	}
	// Slack in Portuguese: the text of the channel's language.
	if b := got["/slack"]; len(b) != 1 || !strings.HasPrefix(b[0]["text"].(string), "📋 Relatório de saúde") {
		t.Errorf("slack: %v", b)
	}
	if b := got["/discord"]; len(b) != 1 || !strings.Contains(string(mustJSON(b[0])), "Incidents opened: 3") {
		t.Errorf("discord: %v", b)
	}
}

func TestTextOnTelegramAndOneChannelOnly(t *testing.T) {
	s, _ := newService(t)
	bot := &fakeBot{}
	srv := httptest.NewServer(bot.handler(t))
	defer srv.Close()
	s.TelegramAPI = srv.URL
	token := "123456:" + strings.Repeat("a", 30)
	ops, _, err := s.Store.Create(ctx, Channel{Name: "ops", Kind: Telegram, Language: "en", ChatID: "4242", Enabled: true}, token)
	if err != nil {
		t.Fatal(err)
	}
	other, _, err := s.Store.Create(ctx, Channel{Name: "other", Kind: Telegram, Language: "en", ChatID: "4243", Enabled: true}, token)
	if err != nil {
		t.Fatal(err)
	}
	// A text for a language the channel does not have falls back to English.
	if _, err := s.EnqueueText(ctx, ops.ID, "report", map[string]string{"en": "hello"}); err != nil {
		t.Fatal(err)
	}
	drainAll(t, s)
	bot.mu.Lock()
	if len(bot.calls) != 1 || bot.calls[0] != "sendMessage" || len(bot.texts) != 1 || bot.texts[0] != "hello" {
		t.Errorf("telegram: %v %q", bot.calls, bot.texts)
	}
	bot.mu.Unlock()
	if pending, _ := s.Deliveries(ctx, "pending", 10); len(pending) != 0 {
		t.Errorf("another channel got it too: %+v (%s)", pending, other.Name)
	}
	sent, _ := s.Deliveries(ctx, "sent", 10)
	if len(sent) != 1 || sent[0].Channel != "ops" || sent[0].Event != "report" || sent[0].IncidentID != nil {
		t.Errorf("deliveries: %+v", sent)
	}

	// A channel that is switched off, or gone, takes nothing.
	off := other
	off.Enabled = false
	if _, _, err := s.Store.Update(ctx, off, "", false); err != nil {
		t.Fatal(err)
	}
	if queued, err := s.EnqueueText(ctx, other.ID, "report", writtenTexts); err != nil || queued {
		t.Errorf("a disabled channel: %v %v", queued, err)
	}
	if queued, err := s.EnqueueText(ctx, 999, "report", writtenTexts); err != nil || queued {
		t.Errorf("a channel that is gone: %v %v", queued, err)
	}
}

func mustJSON(v any) []byte {
	raw, _ := json.Marshal(v)
	return raw
}
