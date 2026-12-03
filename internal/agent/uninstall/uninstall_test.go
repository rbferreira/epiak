// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package uninstall

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/rbferreira/epiak/internal/agentproto"
)

type sink struct {
	mu  sync.Mutex
	got []agentproto.UninstallResult
}

func (s *sink) Results(_ context.Context, r agentproto.Results) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.Uninstall != nil {
		s.got = append(s.got, *r.Uninstall)
	}
	return nil
}

func TestSchedulesTheDocumentedRemovalAndAnswersDone(t *testing.T) {
	out := &sink{}
	r := New(out, slog.New(slog.DiscardHandler))
	r.script = Script
	var scripts []string
	r.start = func(_ context.Context, script string) error {
		scripts = append(scripts, script)
		return nil
	}
	r.Start(context.Background(), 7)
	if len(scripts) != 1 || scripts[0] != Script {
		t.Fatalf("scripts = %q, want the fixed removal once", scripts)
	}
	if len(out.got) != 1 || out.got[0].UninstallID != 7 || out.got[0].State != agentproto.UninstallDone {
		t.Fatalf("answers = %+v, want done for request 7", out.got)
	}
}

func TestRemovalIsTheDocumentedOneLineInOrder(t *testing.T) {
	steps := []string{
		"systemctl disable --now epiak-agent",
		"rm -rf /usr/local/bin/epiak-agent /usr/local/bin/epiak-agent.prev /etc/epiak/agent.yaml /var/lib/epiak-agent /etc/systemd/system/epiak-agent.service",
		"systemctl daemon-reload",
	}
	at := 0
	for _, step := range steps {
		i := strings.Index(Script[at:], step)
		if i < 0 {
			t.Fatalf("script %q lacks %q after position %d", Script, step, at)
		}
		at += i + len(step)
	}
	if strings.Contains(Script, "actions.d") {
		t.Fatalf("the removal must keep /etc/epiak/actions.d/: %q", Script)
	}
}

func TestOpenRCRemovalStopsTheServiceLast(t *testing.T) {
	steps := []string{
		"rc-update del epiak-agent default",
		"rm -rf /usr/local/bin/epiak-agent /usr/local/bin/epiak-agent.prev /etc/epiak/agent.yaml /var/lib/epiak-agent",
		"rc-service epiak-agent stop",
		"rm -f /etc/init.d/epiak-agent",
	}
	at := 0
	for _, step := range steps {
		i := strings.Index(OpenRCScript[at:], step)
		if i < 0 {
			t.Fatalf("script %q lacks %q after position %d", OpenRCScript, step, at)
		}
		at += i + len(step)
	}
	if strings.Contains(OpenRCScript, "actions.d") || strings.Contains(OpenRCScript, "systemctl") {
		t.Fatalf("the OpenRC removal keeps actions.d and does not use systemd: %q", OpenRCScript)
	}
}

func TestFailureKeepsTheAgentAndSaysWhy(t *testing.T) {
	out := &sink{}
	r := New(out, slog.New(slog.DiscardHandler))
	r.start = func(context.Context, string) error { return errors.New("no bus") }
	r.Start(context.Background(), 8)
	if len(out.got) != 1 || out.got[0].State != agentproto.UninstallFailed || !strings.Contains(out.got[0].Error, "no bus") {
		t.Fatalf("answers = %+v, want failed with the reason", out.got)
	}
	// A failed start does not block the next request.
	calls := 0
	r.start = func(context.Context, string) error { calls++; return nil }
	r.Start(context.Background(), 9)
	if calls != 1 {
		t.Fatalf("the retry was not scheduled")
	}
}

func TestOneRemovalAtATime(t *testing.T) {
	out := &sink{}
	r := New(out, slog.New(slog.DiscardHandler))
	calls := 0
	r.start = func(context.Context, string) error { calls++; return nil }
	r.Start(context.Background(), 1)
	r.Start(context.Background(), 2)
	if calls != 1 {
		t.Fatalf("scheduled %d times, want once", calls)
	}
	if len(out.got) != 1 || out.got[0].UninstallID != 1 {
		t.Fatalf("answers = %+v, want one answer, for request 1", out.got)
	}
}
