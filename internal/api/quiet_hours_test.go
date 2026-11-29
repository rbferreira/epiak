// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"fmt"
	"testing"
)

// Spec 080: a channel's quiet hours are written through the channel routes, read back, left alone
// by a change that does not mention them, removed by null, and refused when they make no sense.
func TestChannelQuietHoursAPI(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	r := a.do("POST", "/channels", map[string]any{"name": "night", "kind": "webhook", "url": "https://hooks.example.com/x",
		"quiet_hours": map[string]any{"from": "23:00", "to": "07:00", "days": []int{6, 5}, "always_from": "high"}})
	e.expect(r, 201, "")
	q, _ := r.body["quiet_hours"].(map[string]any)
	if q["from"] != "23:00" || q["to"] != "07:00" || q["always_from"] != "high" || len(q["days"].([]any)) != 2 {
		t.Fatalf("created: %v", r.body["quiet_hours"])
	}
	path := fmt.Sprintf("/channels/%d", int64(r.body["id"].(float64)))

	// A change that does not mention them keeps them.
	r = a.do("PATCH", path, map[string]any{"enabled": false}, "If-Match", "1")
	e.expect(r, 200, "")
	if r.body["quiet_hours"] == nil {
		t.Fatalf("the quiet hours were lost: %v", r.body)
	}
	e.expect(a.do("PATCH", path, map[string]any{"quiet_hours": map[string]any{"from": "22:00", "to": "22:00"}}, "If-Match", "2"), 400, "invalid_quiet_time")
	e.expect(a.do("PATCH", path, map[string]any{"quiet_hours": map[string]any{"from": "22:00", "to": "06:00", "days": []int{9}}}, "If-Match", "2"), 400, "invalid_quiet_days")
	e.expect(a.do("PATCH", path, map[string]any{"quiet_hours": "never"}, "If-Match", "2"), 400, "")
	r = a.do("PATCH", path, map[string]any{"quiet_hours": nil}, "If-Match", "2")
	e.expect(r, 200, "")
	if r.body["quiet_hours"] != nil {
		t.Errorf("null should remove them: %v", r.body["quiet_hours"])
	}
	// The notifications list filters by the two states.
	e.expect(a.do("GET", "/deliveries?state=held", nil), 200, "")
	e.expect(a.do("GET", "/deliveries?state=digested", nil), 200, "")
	e.expect(a.do("GET", "/deliveries?state=asleep", nil), 400, "invalid_choice")
}

// Spec 080 with spec 082 (E3): quiet hours on an e-mail channel are not a new address, so they
// change without the password; moving the server still needs it, quiet hours or not.
func TestQuietHoursNeedNoSecretButANewAddressDoes(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	r := a.do("POST", "/channels", map[string]any{"name": "mail", "kind": "email", "host": "smtp.example.com", "username": "epiak",
		"from": "epiak@example.com", "to": []string{"ops@example.com"}, "secret": "a-mail-password"})
	e.expect(r, 201, "")
	path := fmt.Sprintf("/channels/%d", int64(r.body["id"].(float64)))
	quiet := map[string]any{"from": "23:00", "to": "07:00", "always_from": "high"}
	r = a.do("PATCH", path, map[string]any{"quiet_hours": quiet}, "If-Match", "1")
	e.expect(r, 200, "")
	if r.body["quiet_hours"] == nil || r.body["has_secret"] != true {
		t.Fatalf("quiet hours on a mail channel: %v", r.body)
	}
	e.expect(a.do("PATCH", path, map[string]any{"host": "smtp.example.test", "quiet_hours": nil}, "If-Match", "2"), 400, "new_address_needs_secret")
	e.expect(a.do("PATCH", path, map[string]any{"host": "smtp.example.test", "secret": "a-mail-password"}, "If-Match", "2"), 200, "")
}
