// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"strconv"
	"testing"
)

// TestRoutingAPI (spec 060): the rules and schedules are read and replaced together, refusals name
// the field, the change is audited, only an administrator writes, and who is on call is listed.
func TestRoutingAPI(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	for _, n := range []string{"tg", "mail"} {
		e.expect(a.do("POST", "/channels", map[string]any{"name": n, "kind": "webhook", "url": "https://hooks.example.com/" + n}), 201, "")
	}
	e.expect(a.do("POST", "/users", map[string]any{"username": "ana", "password": newPassword, "role": "viewer"}), 201, "")

	r := a.do("GET", "/routing", nil)
	e.expect(r, 200, "")
	// Saves are based on the version read (#661).
	num := func(v any) string { return strconv.FormatFloat(v.(float64), 'f', -1, 64) }
	version := func() string { return num(a.do("GET", "/routing", nil).body["version"]) }
	if len(r.body["rules"].([]any)) != 0 || len(r.body["schedules"].([]any)) != 0 || len(r.body["on_call"].([]any)) != 0 {
		t.Errorf("a fresh server has routing: %v", r.body)
	}

	body := map[string]any{
		"schedules": []any{map[string]any{"name": "weekly", "timezone": "America/Sao_Paulo", "weekday": 1, "handover": "09:00",
			"members": []any{map[string]any{"user": "ana", "channels": []string{"tg"}}, map[string]any{"channels": []string{"mail"}}}}},
		"rules": []any{
			map[string]any{"severities": []string{"critical"}, "labels": map[string]string{"env": "prod"}, "channels": []string{"mail"}, "on_call": []string{"weekly"}},
			map[string]any{"channels": []string{"mail"}},
		},
	}
	e.expect(a.do("PUT", "/routing", body), 428, "if_match_required")
	first := version()
	r = a.do("PUT", "/routing", body, "If-Match", first)
	e.expect(r, 200, "")
	if version() == first || num(r.body["version"]) != version() {
		t.Errorf("the version did not follow the save: %v %v", first, r.body["version"])
	}
	e.expect(a.do("PUT", "/routing", body, "If-Match", first), 409, "version_conflict") // someone saved since
	rules := r.body["rules"].([]any)
	sched := r.body["schedules"].([]any)[0].(map[string]any)
	if len(rules) != 2 || sched["starts_on"] == "" || len(r.body["on_call"].([]any)) != 1 {
		t.Fatalf("stored: %v", r.body)
	}
	on := r.body["on_call"].([]any)[0].(map[string]any)
	if on["schedule"] != "weekly" || on["now"].(map[string]any)["member"].(map[string]any)["user"] != "ana" || on["next"] == nil {
		t.Errorf("on call: %v", on)
	}
	if again := a.do("GET", "/routing", nil); len(again.body["rules"].([]any)) != 2 {
		t.Errorf("read back: %v", again.body)
	}

	// Refusals name the field and speak the caller's language.
	bad := map[string]any{"rules": []any{map[string]any{"severities": []string{"urgent"}, "channels": []string{"tg"}}}}
	r = a.do("PUT", "/routing", bad, "If-Match", version())
	e.expect(r, 400, "invalid_severity")
	e.expect(a.do("PUT", "/routing", map[string]any{"rules": []any{map[string]any{"channels": []string{"nope"}}}}, "If-Match", version()), 400, "unknown_channel")
	e.expect(a.do("PUT", "/routing", map[string]any{"typo": 1}, "If-Match", version()), 400, "")
	if still := a.do("GET", "/routing", nil); len(still.body["rules"].([]any)) != 2 {
		t.Errorf("a refusal changed the rules: %v", still.body)
	}

	// Audited; viewers read and cannot write.
	var n int
	if err := e.api.DB.Read().QueryRowContext(context.Background(), `SELECT COUNT(*) FROM audit_log WHERE action = 'routing.update'`).Scan(&n); err != nil || n != 1 {
		t.Errorf("audited %d (%v), want 1", n, err)
	}
	viewer := e.client()
	e.expect(viewer.login("ana", newPassword), 200, "")
	e.expect(viewer.do("GET", "/routing", nil), 200, "")
	e.expect(viewer.do("PUT", "/routing", body), 403, "forbidden")

	// Emptied again.
	e.expect(a.do("PUT", "/routing", map[string]any{"rules": []any{}, "schedules": []any{}}, "If-Match", version()), 200, "")
}
