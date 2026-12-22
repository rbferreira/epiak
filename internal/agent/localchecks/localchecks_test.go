// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package localchecks

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/agent/localfiles"
	"github.com/rbferreira/epiak/internal/agent/runner"
	"github.com/rbferreira/epiak/internal/agentproto"
)

type sink struct {
	mu  sync.Mutex
	got []agentproto.CheckResult
}

func (s *sink) Results(_ context.Context, r agentproto.Results) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.got = append(s.got, r.Checks...)
	return nil
}

func (s *sink) results() []agentproto.CheckResult {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]agentproto.CheckResult(nil), s.got...)
}

func wait(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestRunsAndReports(t *testing.T) {
	out := &sink{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := New(ctx, out, slog.New(slog.DiscardHandler))
	s.first = func(time.Duration) time.Duration { return 0 }
	var mu sync.Mutex
	outputs := map[string]runner.Result{
		"echo 17":    {ExitCode: 0, Output: "17\n", Duration: 3 * time.Millisecond},
		"check-mail": {ExitCode: 2, Output: "queue too long\nmore detail"},
	}
	s.run = func(_ context.Context, cmd string, _ time.Duration) runner.Result {
		mu.Lock()
		defer mu.Unlock()
		return outputs[cmd]
	}
	s.Apply(map[string]localfiles.Check{
		"queue": {Name: "queue", Run: "echo 17", Every: 50 * time.Millisecond, Timeout: time.Second},
		"mail":  {Name: "mail", Run: "check-mail", Every: time.Hour, Timeout: time.Second},
	})
	wait(t, "two runs of queue", func() bool {
		n := 0
		for _, r := range out.results() {
			if r.Name == "queue" {
				n++
			}
		}
		return n >= 2
	})
	var queue, mail *agentproto.CheckResult
	for _, r := range out.results() {
		r := r
		switch r.Name {
		case "queue":
			queue = &r
		case "mail":
			mail = &r
		}
	}
	if queue == nil || queue.Value == nil || *queue.Value != 17 || queue.ExitCode != 0 || queue.DurationMS != 3 {
		t.Errorf("queue %+v", queue)
	}
	if mail == nil || mail.ExitCode != 2 || mail.Value != nil || mail.Output != "queue too long\nmore detail" {
		t.Errorf("mail %+v", mail)
	}

	// A check that changes restarts; one that goes stops.
	s.Apply(map[string]localfiles.Check{"queue": {Name: "queue", Run: "check-mail", Every: time.Hour, Timeout: time.Second}})
	s.mu.Lock()
	n := len(s.loops)
	s.mu.Unlock()
	if n != 1 {
		t.Errorf("%d loops", n)
	}
	wait(t, "the changed check", func() bool {
		rs := out.results()
		last := rs[len(rs)-1]
		return last.Name == "queue" && last.ExitCode == 2
	})
	s.Stop()
}

// mawk prints inf for a division by zero and exits 0. JSON has no infinity, so a value of inf made
// the whole result unsendable: it goes without a value, as any output that is not a number.
func TestNonFiniteOutputSendsNoValue(t *testing.T) {
	for _, output := range []string{"inf\n", "-inf", "nan", "Infinity"} {
		out := &sink{}
		s := New(t.Context(), out, slog.New(slog.DiscardHandler))
		s.run = func(context.Context, string, time.Duration) runner.Result { return runner.Result{Output: output} }
		s.once(t.Context(), localfiles.Check{Name: "ratio", Run: "ratio", Timeout: time.Second})
		got := out.results()
		if len(got) != 1 || got[0].Value != nil || got[0].Output != output {
			t.Errorf("%q: sent %+v, want one result without a value", output, got)
			continue
		}
		if _, err := json.Marshal(agentproto.Results{Checks: got}); err != nil {
			t.Errorf("%q: the result cannot be sent: %v", output, err)
		}
	}
}
