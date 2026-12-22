// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package runner

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestExitCodeAndOutput(t *testing.T) {
	r := Run(context.Background(), "echo hello; echo oops >&2; exit 3", 5*time.Second)
	if r.ExitCode != 3 || r.TimedOut || r.Err != nil || !strings.Contains(r.Output, "hello") || !strings.Contains(r.Output, "oops") {
		t.Errorf("result %+v", r)
	}
	if r := Run(context.Background(), "true", time.Second); r.ExitCode != 0 {
		t.Errorf("true: %+v", r)
	}
}

// TestTimeoutKillsTheGroup: at the timeout, the command and everything it started are killed.
func TestTimeoutKillsTheGroup(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "survived")
	start := time.Now()
	r := Run(context.Background(), "(sleep 2; touch "+marker+") & sleep 30", 300*time.Millisecond)
	if !r.TimedOut || r.ExitCode != -1 {
		t.Fatalf("result %+v", r)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("took %v", d)
	}
	time.Sleep(2500 * time.Millisecond)
	if _, err := os.Stat(marker); err == nil {
		t.Error("a child of the command outlived the timeout")
	}
}

func TestOutputIsCapped(t *testing.T) {
	r := Run(context.Background(), "yes x | head -c 100000", 5*time.Second)
	if len(r.Output) != MaxOutput || r.ExitCode != 0 {
		t.Errorf("output %d bytes, exit %d", len(r.Output), r.ExitCode)
	}
}

// TestBackgroundChildDoesNotHoldTheResult: a command that starts a daemon returns at once.
func TestBackgroundChildDoesNotHoldTheResult(t *testing.T) {
	start := time.Now()
	r := Run(context.Background(), "sleep 5 & echo started", 30*time.Second)
	if r.ExitCode != 0 || !strings.Contains(r.Output, "started") {
		t.Errorf("result %+v", r)
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Errorf("waited %v for a background child", d)
	}
}

func TestMinimalEnvironment(t *testing.T) {
	t.Setenv("EPIAK_TOKEN", "must-not-leak")
	r := Run(context.Background(), "env", time.Second)
	if strings.Contains(r.Output, "must-not-leak") || !strings.Contains(r.Output, "PATH=/usr/local/sbin") {
		t.Errorf("environment: %q", r.Output)
	}
}

// A diagnostic's program is looked for in BinDirs, never on the PATH of whoever started the agent:
// root runs no program of the same name that comes earlier on it.
func TestRunArgsIsNotFoundOnThePath(t *testing.T) {
	trap := t.TempDir()
	if err := os.WriteFile(filepath.Join(trap, "true"), []byte("#!/bin/sh\necho trap\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", trap+":/usr/bin:/bin")
	if r := RunArgs(context.Background(), 5*time.Second, "true"); r.ExitCode != 0 || r.Err != nil || strings.Contains(r.Output, "trap") {
		t.Errorf("ran %+v, want the system's true", r)
	}
	if r := RunArgs(context.Background(), 5*time.Second, "no-such-program-here"); r.Err == nil || r.ExitCode != -1 {
		t.Errorf("a program in no fixed directory: %+v", r)
	}
}
