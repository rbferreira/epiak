// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package runner

import (
	"context"
	"log/slog"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
)

// Sender takes the reports: the connection to the server.
type Sender interface {
	Results(ctx context.Context, res agentproto.Results) error
}

// ActionResult is how the server is told what a run came to: done with its exit code, timed out
// without one, or, when the command could not start, the reason as its output.
func (r Result) ActionResult(runID int64) agentproto.ActionResult {
	out := agentproto.ActionResult{RunID: runID, State: agentproto.ActionDone, Output: r.Output}
	switch {
	case r.TimedOut:
		out.State = agentproto.ActionTimedOut
	case r.Err != nil:
		out.Output = r.Err.Error()
		fallthrough
	default:
		code := r.ExitCode
		out.ExitCode = &code
	}
	return out
}

// Report sends one run's progress or result, waiting at most 30 seconds. what names the kind of
// run in the log ("an action", "a diagnostic").
func Report(ctx context.Context, send Sender, log *slog.Logger, what string, res agentproto.ActionResult) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := send.Results(ctx, agentproto.Results{Actions: []agentproto.ActionResult{res}}); err != nil {
		log.Warn("reporting "+what+" failed", "run", res.RunID, "err", err)
	}
}
