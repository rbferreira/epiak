// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package actions

import (
	"context"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/agent/localfiles"
	"github.com/rbferreira/epiak/internal/agentproto"
)

type sink struct {
	mu  sync.Mutex
	got []agentproto.ActionResult
}

func (s *sink) Results(_ context.Context, r agentproto.Results) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.got = append(s.got, r.Actions...)
	return nil
}

func newRunner(out *sink) *Runner {
	defined := map[string]localfiles.Action{
		"hello": {Name: "hello", Run: "echo hello; exit 4", Timeout: 5 * time.Second},
		"slow":  {Name: "slow", Run: "sleep 30", Timeout: 200 * time.Millisecond},
	}
	return New(func() map[string]localfiles.Action { return defined }, out, slog.New(slog.DiscardHandler))
}

func TestRunsTheFilesCommand(t *testing.T) {
	out := &sink{}
	newRunner(out).Run(context.Background(), 41, "hello")
	if len(out.got) != 2 || out.got[0].State != agentproto.ActionRunning || out.got[1].State != agentproto.ActionDone ||
		out.got[1].ExitCode == nil || *out.got[1].ExitCode != 4 || out.got[1].Output != "hello\n" || out.got[1].RunID != 41 {
		t.Errorf("reports %+v", out.got)
	}
}

func TestTimeout(t *testing.T) {
	out := &sink{}
	start := time.Now()
	newRunner(out).Run(context.Background(), 7, "slow")
	if last := out.got[len(out.got)-1]; last.State != agentproto.ActionTimedOut || last.ExitCode != nil {
		t.Errorf("last report %+v", last)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("took %v", d)
	}
}

// TestUnknownNameRefused: a name no file defines runs nothing, whatever the server believes.
func TestUnknownNameRefused(t *testing.T) {
	out := &sink{}
	newRunner(out).Run(context.Background(), 9, "rm -rf /")
	if len(out.got) != 1 || out.got[0].State != agentproto.ActionRefused || out.got[0].RunID != 9 {
		t.Errorf("reports %+v", out.got)
	}
}
