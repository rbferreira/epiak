// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package diagnose runs the read-only diagnostics that ship inside the agent (spec 045). The
// server's request names one of a fixed catalog and, for some, a unit name; the program and its
// arguments are constants here, run without a shell, so nothing in a request can become another
// command. A name or a parameter the catalog does not allow is refused, even though the server
// checked it too.
package diagnose

import (
	"context"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/agent/collect"
	"github.com/rbferreira/epiak/internal/agent/runner"
	"github.com/rbferreira/epiak/internal/agentproto"
)

// Timeout is how long a diagnostic may run.
const Timeout = 10 * time.Second

// processLines is how many lines of the process list are kept, the header included.
const processLines = 16

// systemdBooted says whether the host runs systemd; without it the service diagnostic asks OpenRC.
var systemdBooted = func() bool { _, err := os.Stat("/run/systemd/system"); return err == nil }

// busyboxPS says whether the host's ps is BusyBox's (Alpine), which has neither --sort nor pcpu.
var busyboxPS = func() bool {
	for _, p := range []string{"/bin/ps", "/usr/bin/ps"} {
		if t, err := os.Readlink(p); err == nil {
			return strings.Contains(t, "busybox")
		}
	}
	return false
}

// Sender takes the reports: the connection to the server.
type Sender interface {
	Results(ctx context.Context, res agentproto.Results) error
}

// Runner runs diagnostics.
type Runner struct {
	send Sender
	log  *slog.Logger
	run  func(ctx context.Context, timeout time.Duration, name string, args ...string) runner.Result
}

// New returns a Runner.
func New(send Sender, log *slog.Logger) *Runner {
	return &Runner{send: send, log: log, run: runner.RunArgs}
}

// Command is the program and arguments of a diagnostic. ok is false for a name or parameter the
// catalog does not allow.
func Command(name, param string) (prog string, args []string, ok bool) {
	if !agentproto.ValidDiagnostic(name, param) {
		return "", nil, false
	}
	switch name {
	case agentproto.DiagDisk:
		return "df", []string{"-P", "-h"}, true
	case agentproto.DiagService:
		if !systemdBooted() {
			// OpenRC names a service without the suffix a systemd unit has, and rc-service looks
			// the name up in /etc/init.d: a name that is not a plain service name is refused.
			name := strings.TrimSuffix(param, ".service")
			if !collect.ValidServiceName(name) {
				return "", nil, false
			}
			return "rc-service", []string{name, "status"}, true
		}
		return "systemctl", []string{"status", "--no-pager", "--lines=0", "--", param}, true
	case agentproto.DiagProcesses:
		if busyboxPS() {
			// BusyBox's top, one batch snapshot, lists the processes by their share of the CPU.
			return "top", []string{"-b", "-n", "1"}, true
		}
		return "ps", []string{"-eo", "pid,user,pcpu,pmem,comm", "--sort=-pcpu"}, true
	}
	return "", nil, false
}

// Run runs the diagnostic name with param for run runID and reports its progress and result.
func (r *Runner) Run(ctx context.Context, runID int64, name, param string) {
	prog, args, ok := Command(name, param)
	if !ok {
		r.log.Warn("refused a diagnostic outside the catalog", "diagnostic", name, "run", runID)
		r.report(ctx, agentproto.ActionResult{RunID: runID, State: agentproto.ActionRefused})
		return
	}
	r.log.Info("running a diagnostic", "diagnostic", name, "run", runID)
	r.report(ctx, agentproto.ActionResult{RunID: runID, State: agentproto.ActionRunning})
	res := r.run(ctx, Timeout, prog, args...)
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
	if name == agentproto.DiagProcesses {
		out.Output = firstLines(out.Output, processLines)
	}
	if len(out.Output) > agentproto.DiagnosticOutputMax {
		out.Output = out.Output[:agentproto.DiagnosticOutputMax]
	}
	r.log.Info("diagnostic finished", "diagnostic", name, "run", runID, "state", out.State, "exit_code", res.ExitCode)
	r.report(ctx, out)
}

func (r *Runner) report(ctx context.Context, res agentproto.ActionResult) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := r.send.Results(ctx, agentproto.Results{Actions: []agentproto.ActionResult{res}}); err != nil {
		r.log.Warn("reporting a diagnostic failed", "run", res.RunID, "err", err)
	}
}

// firstLines keeps the first n lines of s.
func firstLines(s string, n int) string {
	lines := strings.SplitAfter(s, "\n")
	if len(lines) <= n {
		return s
	}
	return strings.Join(lines[:n], "")
}
