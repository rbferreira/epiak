// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package uninstall removes the agent when the server asks (spec 059, #82). The removal is fixed in
// this package: the request carries an id and nothing that could change what runs, and it is the
// documented one-line uninstall of docs/guide/agent.md, with a short wait so that the agent reports
// before its own service is stopped. The removal runs in a transient systemd unit, because stopping
// the service would otherwise stop the process doing the removal.
package uninstall

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"os/exec"
	"sync/atomic"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
)

// Unit is the transient systemd unit that performs the removal.
const Unit = "epiak-agent-uninstall"

// Script is the removal. It keeps /etc/epiak/actions.d/, as the documented uninstall does. The first
// step waits for the agent's answer to reach the server.
const Script = "sleep 10; systemctl disable --now epiak-agent; " +
	"rm -rf /usr/local/bin/epiak-agent /usr/local/bin/epiak-agent.prev /etc/epiak/agent.yaml " +
	"/var/lib/epiak-agent /etc/systemd/system/epiak-agent.service; systemctl daemon-reload"

// Sender takes the answer: the connection to the server.
type Sender interface {
	Results(ctx context.Context, res agentproto.Results) error
}

// Runner schedules the removal, once.
type Runner struct {
	send    Sender
	log     *slog.Logger
	start   func(ctx context.Context, script string) error
	started atomic.Bool
}

// New returns a Runner that removes the agent with systemd-run.
func New(send Sender, log *slog.Logger) *Runner {
	return &Runner{send: send, log: log, start: startUnit}
}

// Start schedules the removal for request id and answers the server: done once it is scheduled,
// failed, keeping the agent, when it is not. A request while one is scheduled is ignored.
func (r *Runner) Start(ctx context.Context, id int64) {
	if !r.started.CompareAndSwap(false, true) {
		r.log.Warn("an uninstall is already scheduled; the request is ignored", "request", id)
		return
	}
	res := agentproto.UninstallResult{UninstallID: id, State: agentproto.UninstallDone}
	if err := r.start(ctx, Script); err != nil {
		r.started.Store(false)
		r.log.Error("the uninstall could not be scheduled; this agent keeps running", "request", id, "err", err)
		res = agentproto.UninstallResult{UninstallID: id, State: agentproto.UninstallFailed, Error: err.Error()}
	} else {
		r.log.Info("the uninstall is scheduled; the agent stops in about 10 s", "request", id, "unit", Unit)
	}
	r.report(ctx, res)
}

func (r *Runner) report(ctx context.Context, res agentproto.UninstallResult) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := r.send.Results(ctx, agentproto.Results{Uninstall: &res}); err != nil {
		r.log.Warn("reporting the uninstall failed", "request", res.UninstallID, "err", err)
	}
}

// startUnit runs script as a transient unit, which systemd keeps after this agent stops.
func startUnit(ctx context.Context, script string) error {
	if _, err := exec.LookPath("systemd-run"); err != nil {
		return fmt.Errorf("systemd-run is not available: %w", err)
	}
	var out bytes.Buffer
	cmd := exec.CommandContext(ctx, "systemd-run", "--unit="+Unit, "--collect", "--quiet",
		"--description=Epiak agent uninstall", "/bin/sh", "-c", script)
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("systemd-run: %w: %s", err, bytes.TrimSpace(out.Bytes()))
	}
	return nil
}
