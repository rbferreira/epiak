// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package actions runs the host's actions by name when the server asks (spec 003, FR-014). The
// command is always the one in the host's file; a request carries a name and a run id, nothing
// that could change what runs, and a name no file defines is refused.
package actions

import (
	"context"
	"log/slog"
	"time"

	"github.com/rbferreira/epiak/internal/agent/localfiles"
	"github.com/rbferreira/epiak/internal/agent/runner"
	"github.com/rbferreira/epiak/internal/agentproto"
)

// Sender takes the reports: the connection to the server.
type Sender interface {
	Results(ctx context.Context, res agentproto.Results) error
}

// Runner runs actions.
type Runner struct {
	actions func() map[string]localfiles.Action
	send    Sender
	log     *slog.Logger
	run     func(ctx context.Context, command string, timeout time.Duration) runner.Result
}

// New returns a Runner. actions gives the actions the host's files define now.
func New(actions func() map[string]localfiles.Action, send Sender, log *slog.Logger) *Runner {
	return &Runner{actions: actions, send: send, log: log, run: runner.Run}
}

// Run runs the action called name for run runID and reports its progress and result.
func (r *Runner) Run(ctx context.Context, runID int64, name string) {
	a, ok := r.actions()[name]
	if !ok {
		r.log.Warn("refused to run an action no file defines", "action", name, "run", runID)
		r.report(ctx, agentproto.ActionResult{RunID: runID, State: agentproto.ActionRefused})
		return
	}
	r.log.Info("running an action", "action", name, "run", runID, "file", a.File)
	r.report(ctx, agentproto.ActionResult{RunID: runID, State: agentproto.ActionRunning})
	res := r.run(ctx, a.Run, a.Timeout)
	out := agentproto.ActionResult{RunID: runID, State: agentproto.ActionDone, Output: res.Output}
	switch {
	case res.TimedOut:
		out.State = agentproto.ActionTimedOut
	case res.Err != nil:
		out.Output = res.Err.Error()
		fallthrough
	default:
		code := res.ExitCode
		out.ExitCode = &code
	}
	r.log.Info("action finished", "action", name, "run", runID, "state", out.State, "exit_code", res.ExitCode)
	r.report(ctx, out)
}

func (r *Runner) report(ctx context.Context, res agentproto.ActionResult) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := r.send.Results(ctx, agentproto.Results{Actions: []agentproto.ActionResult{res}}); err != nil {
		r.log.Warn("reporting an action failed", "run", res.RunID, "err", err)
	}
}
