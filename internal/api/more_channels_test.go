// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestMoreChannelsAPI (spec 037): email, ntfy, Discord and Slack are created, read and changed
// through the channel routes; their secrets are write-only; a test message says how it went.
func TestMoreChannelsAPI(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	var got []string
	ntfy := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got = append(got, r.Method+" "+r.URL.Path) }))
	defer ntfy.Close()

	secrets := []string{"smtp-password-sentinel", "ntfy-token-sentinel", "discord-sentinel", "slack-sentinel"}
	create := func(body map[string]any) int64 {
		t.Helper()
		r := a.do("POST", "/channels", body)
		e.expect(r, 201, "")
		if r.body["has_secret"] != true || r.body["secret_once"] != nil {
			t.Fatalf("%v: has_secret and no secret_once expected: %v", body["kind"], r.body)
		}
		return int64(r.body["id"].(float64))
	}
	mail := create(map[string]any{"name": "mail", "kind": "email", "host": "smtp.example.com", "username": "epiak", "from": "epiak@example.com",
		"to": []string{"ops@example.com"}, "secret": secrets[0]})
	phone := create(map[string]any{"name": "phone", "kind": "ntfy", "url": ntfy.URL, "topic": "epiak-alerts", "secret": secrets[1]})
	guild := create(map[string]any{"name": "guild", "kind": "discord", "secret": "https://discord.example.com/api/webhooks/1/" + secrets[2]})
	create(map[string]any{"name": "team", "kind": "slack", "secret": "https://hooks.example.com/services/" + secrets[3]})

	// Reads carry the settings and never the secrets.
	r := a.do("GET", fmt.Sprintf("/channels/%d", mail), nil)
	if r.body["host"] != "smtp.example.com" || r.body["port"] != float64(587) || r.body["security"] != "starttls" || r.body["from"] != "epiak@example.com" {
		t.Errorf("email: %v", r.body)
	}
	list := a.do("GET", "/channels", nil)
	for _, s := range secrets {
		if strings.Contains(list.raw, s) {
			t.Errorf("the list holds %q: %s", s, list.raw)
		}
	}
	if len(list.list) != 4 {
		t.Errorf("channels listed: %d", len(list.list))
	}

	// Changing the recipients keeps the password; an empty secret removes an optional one and is
	// refused for a required one.
	r = a.do("PATCH", fmt.Sprintf("/channels/%d", mail), map[string]any{"to": []string{"ops@example.com", "sre@example.com"}}, "If-Match", "1")
	e.expect(r, 200, "")
	if r.body["has_secret"] != true || len(r.body["to"].([]any)) != 2 {
		t.Errorf("after the change: %v", r.body)
	}
	r = a.do("PATCH", fmt.Sprintf("/channels/%d", phone), map[string]any{"secret": ""}, "If-Match", "1")
	e.expect(r, 200, "")
	if r.body["has_secret"] != false {
		t.Errorf("token not removed: %v", r.body)
	}
	e.expect(a.do("PATCH", fmt.Sprintf("/channels/%d", guild), map[string]any{"secret": ""}, "If-Match", "1"), 400, "channel_secret_required")

	// Refusals name the field, in the caller's language.
	e.expect(a.do("POST", "/channels", map[string]any{"name": "bad", "kind": "email", "host": "smtp.example.com", "from": "epiak@example.com",
		"to": []string{"nope"}}), 400, "invalid_email")
	e.expect(a.do("POST", "/channels", map[string]any{"name": "bad", "kind": "ntfy", "topic": "no spaces"}), 400, "invalid_topic")
	e.expect(a.do("POST", "/channels", map[string]any{"name": "bad", "kind": "slack", "secret": "https://u:p@hooks.example.com/x"}), 400, "invalid_webhook_url")
	e.expect(a.do("POST", "/channels", map[string]any{"name": "bad", "kind": "sms"}), 400, "invalid_choice")

	// The test button: delivered, then not delivered with the reason worded for the reader.
	r = a.do("POST", fmt.Sprintf("/channels/%d/test", phone), nil)
	if r.body["ok"] != true || len(got) != 1 || got[0] != "POST /" {
		t.Errorf("test: %v %v", r.body, got)
	}
	ntfy.Close()
	a.lang = "pt-BR"
	r = a.do("POST", fmt.Sprintf("/channels/%d/test", phone), nil)
	if r.body["ok"] != false || r.body["error_code"] != "channel_request" || r.body["error"] != "a requisição para ntfy falhou" {
		t.Errorf("failed test: %v", r.body)
	}
}
