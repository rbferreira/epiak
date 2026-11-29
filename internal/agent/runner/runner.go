// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package runner runs the commands of local checks and actions (spec 003, FR-013, FR-014): with
// /bin/sh, in a process group of their own so a timeout kills everything they started, and with
// their combined output cut at 4 KiB.
package runner

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"
)

// MaxOutput is how much output is kept.
const MaxOutput = 4 << 10

// Result is one run.
type Result struct {
	ExitCode int // -1 when it timed out or could not start
	Output   string
	Duration time.Duration
	TimedOut bool
	Err      error // the command could not start
}

// Run runs command with /bin/sh -c and waits at most timeout.
func Run(ctx context.Context, command string, timeout time.Duration) Result {
	return execute(ctx, exec.Command("/bin/sh", "-c", command), timeout)
}

// RunArgs runs the program name with exactly args, no shell, and waits at most timeout. It is how
// the shipped diagnostics run (spec 045): nothing is parsed, so nothing in args can add a command.
func RunArgs(ctx context.Context, timeout time.Duration, name string, args ...string) Result {
	return execute(ctx, exec.Command(name, args...), timeout)
}

func execute(ctx context.Context, cmd *exec.Cmd, timeout time.Duration) Result {
	start := time.Now()
	cmd.Dir = "/"
	cmd.Env = environment()
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	out := &capped{}
	cmd.Stdout, cmd.Stderr = out, out
	// A command that leaves something running in the background keeps the output pipe open; its
	// result does not wait for that.
	cmd.WaitDelay = time.Second
	if err := cmd.Start(); err != nil {
		return Result{ExitCode: -1, Err: err, Duration: time.Since(start)}
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	var err error
	timedOut := false
	select {
	case err = <-done:
	case <-timer.C:
		timedOut = true
	case <-ctx.Done():
		timedOut = true
	}
	if timedOut {
		// The whole group: a shell's children would otherwise outlive it.
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		<-done
		return Result{ExitCode: -1, Output: out.String(), Duration: time.Since(start), TimedOut: true}
	}
	// What a command started in the background and left running is the command's business: only
	// a timeout kills the group (research R13). Its output is no longer waited for.
	var exit *exec.ExitError
	switch {
	case err == nil, errors.Is(err, exec.ErrWaitDelay), errors.As(err, &exit):
		return Result{ExitCode: cmd.ProcessState.ExitCode(), Output: out.String(), Duration: time.Since(start)}
	}
	return Result{ExitCode: -1, Output: out.String(), Duration: time.Since(start), Err: err}
}

// environment is a minimal, predictable environment: systemd gives the agent little, and a
// command must not depend on how the agent was started.
func environment() []string {
	env := []string{"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin", "LANG=C.UTF-8", "HOME=/root"}
	if tz := os.Getenv("TZ"); tz != "" {
		env = append(env, "TZ="+tz)
	}
	return env
}

// capped keeps the first MaxOutput bytes and discards the rest, so a chatty command can neither
// fill the agent's memory nor block on a full pipe.
type capped struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (c *capped) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if room := MaxOutput - c.buf.Len(); room > 0 {
		c.buf.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}

func (c *capped) String() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.buf.String()
}
