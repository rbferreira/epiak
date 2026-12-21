// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package notify

import (
	"strings"
	"testing"

	"github.com/rbferreira/epiak/internal/inventory"
)

// Spec 117: an info incident is seen, not taken. The button and the line after the press say so in
// both languages; every other severity keeps "I'm on it".
func TestInfoIncidentButtonAndLineSaySeen(t *testing.T) {
	r := renderer(t, "")
	cases := []struct {
		lang, severity, button, line string
	}{
		{"en", inventory.Info, "Got it", "has seen it"},
		{"pt-BR", inventory.Info, "Ciente", "ficou ciente"},
		{"en", inventory.High, "I'm on it", "is on it"},
		{"pt-BR", inventory.High, "Atuar", "está atuando"},
		{"en", inventory.Critical, "I'm on it", "is on it"},
		{"en", inventory.Medium, "I'm on it", "is on it"},
	}
	for _, c := range cases {
		if got := r.Catalog.Message(c.lang, ackButtonKey(c.severity), nil); got != c.button {
			t.Errorf("%s %s: button %q, want %q", c.lang, c.severity, got, c.button)
		}
		ch := Channel{Language: c.lang}
		if got := r.Template(ch, ackLineEvent(c.severity)); !strings.Contains(got, c.line) {
			t.Errorf("%s %s: line %q lacks %q", c.lang, c.severity, got, c.line)
		}
	}
	// The pt-BR sentences about an info incident never say "atuar" or "atuando" (SC-003).
	for _, key := range []string{ackButtonKey(inventory.Info), "notify_tpl_" + ackLineEvent(inventory.Info), "notify_ack_done_seen", "agent_change_acknowledge_incident_info"} {
		if got := strings.ToLower(r.Catalog.Message("pt-BR", key, nil)); strings.Contains(got, "atua") {
			t.Errorf("pt-BR %s: %q", key, got)
		}
	}
}
