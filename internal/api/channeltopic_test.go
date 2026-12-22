// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"fmt"
	"strings"
	"testing"
)

// TestNtfyTopicIsHiddenFromViewers: on a server with no access token the topic is the only secret of
// an ntfy channel, so those who cannot edit channels do not read it (review of 2026-12-22, finding 9).
func TestNtfyTopicIsHiddenFromViewers(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	r := a.do("POST", "/channels", map[string]any{"name": "phone", "kind": "ntfy", "topic": "epiak-private-topic"})
	e.expect(r, 201, "")
	id := fmt.Sprint(int64(r.body["id"].(float64)))
	e.expect(a.do("POST", "/users", map[string]any{"username": "ana", "password": newPassword, "role": "viewer"}), 201, "")
	viewer := e.client()
	e.expect(viewer.login("ana", newPassword), 200, "")

	if got := a.do("GET", "/channels/"+id, nil); got.body["topic"] != "epiak-private-topic" {
		t.Fatalf("the administrator reads it: %v", got.body)
	}
	one, list := viewer.do("GET", "/channels/"+id, nil), viewer.do("GET", "/channels", nil)
	e.expect(one, 200, "")
	if strings.Contains(one.raw, "epiak-private-topic") || strings.Contains(list.raw, "epiak-private-topic") {
		t.Fatalf("a viewer reads the topic: %s %s", one.raw, list.raw)
	}
}
