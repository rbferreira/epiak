// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentloop

import (
	"context"
	"fmt"
	"testing"

	"github.com/rbferreira/epiak/internal/agentapi"
	"github.com/rbferreira/epiak/internal/chat"
)

// The notebook is asked about the conversation's incident and host, the page and the person's last
// words, and what it holds follows the incident's context, in Context, which goes fenced as data.
func TestNotesGoInTheContext(t *testing.T) {
	f := newFixture(t, func(n int, _ agentapi.In) (agentapi.Out, error) {
		if n == 1 {
			return consult("list_incidents"), nil
		}
		return say("x"), nil
	})
	var asked string
	f.svc.Notes = func(_ context.Context, incident int64, host, page, words string) (string, error) {
		asked = fmt.Sprint(incident, "|", host, "|", page, "|", words)
		return "# What Epibot learned by itself\n- host:web1, fact: web1 serves the shop", nil
	}
	if _, err := f.svc.StartAt(context.Background(), person(ana), "is nas1 ok?", "/hosts/nas1", chat.Subject{Incident: 15, Host: "web1"}); err != nil {
		t.Fatal(err)
	}
	f.svc.Wait()
	in := f.brain.seen()[0]
	if in.Context != "incident facts\n\n# What Epibot learned by itself\n- host:web1, fact: web1 serves the shop" {
		t.Errorf("the context: %q", in.Context)
	}
	if asked != "15|web1|/hosts/nas1|is nas1 ok?" {
		t.Errorf("the notebook was asked about %q", asked)
	}
	if w := wire(t, in); w.Context == in.Context {
		t.Error("the notes went unfenced")
	}
}
