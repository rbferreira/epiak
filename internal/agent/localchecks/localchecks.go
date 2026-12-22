// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package localchecks runs the host's local checks on their intervals and sends each result to
// the server (spec 003, FR-013).
package localchecks

import (
	"context"
	"log/slog"
	"math"
	"math/rand/v2"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rbferreira/epiak/internal/agent/localfiles"
	"github.com/rbferreira/epiak/internal/agent/runner"
	"github.com/rbferreira/epiak/internal/agentproto"
)

// Sender takes results: the connection to the server.
type Sender interface {
	Results(ctx context.Context, res agentproto.Results) error
}

// Scheduler keeps one loop per check.
type Scheduler struct {
	send  Sender
	log   *slog.Logger
	run   func(ctx context.Context, command string, timeout time.Duration) runner.Result
	first func(every time.Duration) time.Duration // wait before a check's first run

	mu    sync.Mutex
	base  context.Context
	loops map[string]*loop
}

type loop struct {
	c      localfiles.Check
	cancel context.CancelFunc
	done   chan struct{}
}

// New returns a Scheduler whose loops live until ctx ends.
func New(ctx context.Context, send Sender, log *slog.Logger) *Scheduler {
	return &Scheduler{send: send, log: log, run: runner.Run, first: spread, base: ctx, loops: map[string]*loop{}}
}

// spread waits a random part of the interval, at most 10 s, so checks loaded together do not all
// run at the same second.
func spread(every time.Duration) time.Duration {
	return time.Duration(rand.Int64N(int64(min(every, 10*time.Second))))
}

// Apply starts, restarts and stops loops to match checks.
func (s *Scheduler) Apply(checks map[string]localfiles.Check) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for name, l := range s.loops {
		if c, ok := checks[name]; !ok || c != l.c {
			l.cancel()
			<-l.done
			delete(s.loops, name)
		}
	}
	for name, c := range checks {
		if _, ok := s.loops[name]; ok {
			continue
		}
		ctx, cancel := context.WithCancel(s.base)
		l := &loop{c: c, cancel: cancel, done: make(chan struct{})}
		s.loops[name] = l
		go s.loop(ctx, l)
	}
}

// Stop ends every loop.
func (s *Scheduler) Stop() { s.Apply(nil) }

func (s *Scheduler) loop(ctx context.Context, l *loop) {
	defer close(l.done)
	select {
	case <-ctx.Done():
		return
	case <-time.After(s.first(l.c.Every)):
	}
	t := time.NewTicker(l.c.Every)
	defer t.Stop()
	for {
		s.once(ctx, l.c)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// once runs the check and sends its result. A result that cannot be sent is dropped: the next
// one says the same, and the agent's own liveness covers a server it cannot reach.
func (s *Scheduler) once(ctx context.Context, c localfiles.Check) {
	at := time.Now()
	r := s.run(ctx, c.Run, c.Timeout)
	if ctx.Err() != nil {
		return
	}
	res := agentproto.CheckResult{Name: c.Name, At: at, ExitCode: r.ExitCode, TimedOut: r.TimedOut,
		DurationMS: r.Duration.Milliseconds(), Output: r.Output}
	if r.Err != nil {
		res.Output = r.Err.Error()
	}
	// inf and nan parse, and JSON has no way to send them: such an output carries no value, as any
	// output that is not a number.
	if v, err := strconv.ParseFloat(strings.TrimSpace(r.Output), 64); err == nil && r.ExitCode == 0 && !math.IsInf(v, 0) && !math.IsNaN(v) {
		res.Value = &v
	}
	sctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := s.send.Results(sctx, agentproto.Results{Checks: []agentproto.CheckResult{res}}); err != nil {
		s.log.Debug("sending a local check result failed", "check", c.Name, "err", err)
	}
}
