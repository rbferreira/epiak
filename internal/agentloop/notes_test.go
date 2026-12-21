// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentloop

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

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

func TestOpenBlock(t *testing.T) {
	many := make([]OpenRow, 22)
	for i := range many {
		many[i] = OpenRow{ID: int64(100 + i), Severity: "info", Since: "2026-12-19 22:54", Title: fmt.Sprintf("Host web1 item %d", i)}
	}
	longTitle := strings.Repeat("é", 170)
	wantCut := strings.Repeat("é", 160)

	cases := []struct {
		name string
		rows []OpenRow
		more int
		want string
	}{
		{
			name: "nothing open",
			rows: nil,
			more: 0,
			want: "# Open right now\n\nNo incident is open right now.",
		},
		{
			name: "one unacknowledged",
			rows: []OpenRow{{ID: 690, Severity: "info", Since: "2026-12-19 22:54", Title: "O host web1 tem atualizações de segurança pendentes"}},
			more: 0,
			want: "# Open right now\n\nIncidents open at this moment, most severe first. They are on the person's overview: never answer as if they were not there.\n" +
				"- incident 690 · info · since 2026-12-19 22:54 · O host web1 tem atualizações de segurança pendentes",
		},
		{
			name: "acknowledged and more",
			rows: []OpenRow{
				{ID: 690, Severity: "critical", Since: "2026-12-19 22:54", Title: "The host web1 is down", By: "alex"},
				{ID: 691, Severity: "info", Since: "2026-12-19 23:00", Title: "The host pve1 has security updates waiting"},
			},
			more: 7,
			want: "# Open right now\n\nIncidents open at this moment, most severe first. They are on the person's overview: never answer as if they were not there.\n" +
				"- incident 690 · critical · since 2026-12-19 22:54 · The host web1 is down · seen or taken by alex\n" +
				"- incident 691 · info · since 2026-12-19 23:00 · The host pve1 has security updates waiting\n" +
				"- and 7 more: list_incidents shows all",
		},
		{
			name: "line breaks and multibyte cut at 160 runes",
			rows: []OpenRow{
				{ID: 12, Severity: "high", Since: "2026-12-19 10:00", Title: "first\nsecond\r\nthird\rfourth"},
				{ID: 13, Severity: "medium", Since: "2026-12-19 10:05", Title: longTitle},
			},
			more: 0,
			want: "# Open right now\n\nIncidents open at this moment, most severe first. They are on the person's overview: never answer as if they were not there.\n" +
				"- incident 12 · high · since 2026-12-19 10:00 · first second third fourth\n" +
				"- incident 13 · medium · since 2026-12-19 10:05 · " + wantCut,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := OpenBlock(c.rows, c.more)
			if got != c.want {
				t.Errorf("got:\n%s\n\nwant:\n%s", got, c.want)
			}
			if !utf8.ValidString(got) {
				t.Errorf("invalid UTF-8 in output")
			}
		})
	}

	t.Run("at most 20 rows", func(t *testing.T) {
		got := OpenBlock(many, 3)
		lines := strings.Split(got, "\n")
		// 1 heading + 1 blank + 1 intro + 20 rows + 1 more line = 24 lines.
		if len(lines) != 24 {
			t.Fatalf("got %d lines, want 24:\n%s", len(lines), got)
		}
		if lines[len(lines)-1] != "- and 5 more: list_incidents shows all" {
			t.Errorf("last line: %q", lines[len(lines)-1])
		}
	})
}

func TestOpenGoesInTheContext(t *testing.T) {
	f := newFixture(t, func(n int, _ agentapi.In) (agentapi.Out, error) {
		if n == 1 {
			return consult("list_incidents"), nil
		}
		return say("x"), nil
	})
	f.svc.Notes = func(context.Context, int64, string, string, string) (string, error) {
		return "# Notes\n- web1 serves the shop", nil
	}
	var gotPerson Person
	openText := OpenBlock([]OpenRow{{ID: 690, Severity: "info", Since: "2026-12-19 22:54", Title: "The host web1 has security updates waiting"}}, 0)
	f.svc.Open = func(_ context.Context, p Person) (string, error) {
		gotPerson = p
		return openText, nil
	}
	p := person(ana)
	p.Language = agentapi.LangPTBR
	if _, err := f.svc.Start(context.Background(), p, "pending updates?", chat.Subject{Incident: 15}); err != nil {
		t.Fatal(err)
	}
	f.svc.Wait()
	in := f.brain.seen()[0]
	want := "incident facts\n\n# Notes\n- web1 serves the shop\n\n" + openText
	if in.Context != want {
		t.Errorf("context:\n%q\nwant:\n%q", in.Context, want)
	}
	if gotPerson != p {
		t.Errorf("open was called with %+v, want %+v", gotPerson, p)
	}
	if w := wire(t, in); w.Context == in.Context {
		t.Error("the open incidents went unfenced")
	}

	t.Run("failure logs and goes on", func(t *testing.T) {
		f2 := newFixture(t, func(n int, _ agentapi.In) (agentapi.Out, error) {
			if n == 1 {
				return consult("list_incidents"), nil
			}
			return say("ok"), nil
		})
		f2.svc.Open = func(context.Context, Person) (string, error) {
			return "", errors.New("boom")
		}
		c := f2.start(person(ana), "what is open?")
		if got := roles(f2.entries(person(ana), c.ID)); got != "person,tool,agent" {
			t.Fatalf("entries %s", got)
		}
		if in := f2.brain.seen()[0]; in.Context != "" {
			t.Errorf("unexpected context: %q", in.Context)
		}
	})
}
