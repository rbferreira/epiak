// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package diagnose

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/rbferreira/epiak/internal/agent/runner"
	"github.com/rbferreira/epiak/internal/agentproto"
)

type sink struct{ got []agentproto.ActionResult }

func (s *sink) Results(_ context.Context, r agentproto.Results) error {
	s.got = append(s.got, r.Actions...)
	return nil
}

func TestServiceOnAHostWithoutSystemd(t *testing.T) {
	defer func(f func() bool) { systemdBooted = f }(systemdBooted)
	systemdBooted = func() bool { return false }
	prog, args, ok := Command(agentproto.DiagService, "sshd.service")
	if !ok || prog != "rc-service" || strings.Join(args, " ") != "sshd status" {
		t.Errorf("Command = %q %q %v, want rc-service sshd status", prog, args, ok)
	}
	// What reaches rc-service is looked up in /etc/init.d: only a plain service name goes.
	for _, bad := range []string{"../x", "../../tmp/x", "a/b", "", "--help", ".", "..", ".hidden", "a b", "x\x00y", "x:y", "x@y"} {
		if _, _, ok := Command(agentproto.DiagService, bad); ok {
			t.Errorf("Command allowed the service %q", bad)
		}
	}
	if _, _, ok := Command(agentproto.DiagService, "-f"); ok {
		t.Errorf("a parameter that starts with a dash was allowed")
	}
}

func TestCommandIsFixed(t *testing.T) {
	defer func(f func() bool) { systemdBooted = f }(systemdBooted)
	systemdBooted = func() bool { return true }
	defer func(f func() bool) { busyboxPS = f }(busyboxPS)
	busyboxPS = func() bool { return false }
	for _, tc := range []struct {
		name, param, prog, args string
		ok                      bool
	}{
		{agentproto.DiagDisk, "", "df", "-P -h", true},
		{agentproto.DiagService, "nginx.service", "systemctl", "status --no-pager --lines=0 -- nginx.service", true},
		{agentproto.DiagProcesses, "", "ps", "-eo pid,user,pcpu,pmem,comm --sort=-pcpu", true},
		{agentproto.DiagService, "x; reboot", "", "", false},
		{agentproto.DiagService, "--output=export", "", "", false},
		{"logs", "nginx.service", "", "", false},
		{agentproto.DiagDisk, "/", "", "", false},
		{"shell", "id", "", "", false},
	} {
		prog, args, ok := Command(tc.name, tc.param)
		if ok != tc.ok || prog != tc.prog || strings.Join(args, " ") != tc.args {
			t.Errorf("Command(%q,%q) = %q %q %v", tc.name, tc.param, prog, args, ok)
		}
	}
}

// BusyBox's ps has no --sort and no pcpu: its top lists the processes instead.
func TestProcessesOnBusybox(t *testing.T) {
	defer func(f func() bool) { busyboxPS = f }(busyboxPS)
	busyboxPS = func() bool { return true }
	prog, args, ok := Command(agentproto.DiagProcesses, "")
	if !ok || prog != "top" || strings.Join(args, " ") != "-b -n 1" {
		t.Errorf("Command = %q %q %v, want top -b -n 1", prog, args, ok)
	}
}

func TestRunReportsAndCaps(t *testing.T) {
	big := strings.Repeat("x", agentproto.DiagnosticOutputMax*2)
	var gotProg string
	for _, tc := range []struct {
		name, param string
		res         runner.Result
		state       string
		wantRuns    bool
	}{
		{agentproto.DiagDisk, "", runner.Result{Output: big}, agentproto.ActionDone, true},
		{agentproto.DiagService, "a.service", runner.Result{ExitCode: 3, Output: "inactive"}, agentproto.ActionDone, true},
		{agentproto.DiagService, "a.service", runner.Result{ExitCode: -1, TimedOut: true}, agentproto.ActionTimedOut, true},
		{agentproto.DiagService, "-f", runner.Result{}, agentproto.ActionRefused, false},
	} {
		s := &sink{}
		r := New(s, slog.New(slog.NewTextHandler(io.Discard, nil)))
		ran := false
		r.run = func(_ context.Context, to time.Duration, name string, args ...string) runner.Result {
			ran, gotProg = true, name
			if to != Timeout {
				t.Errorf("timeout = %s", to)
			}
			return tc.res
		}
		r.Run(context.Background(), 7, tc.name, tc.param)
		if ran != tc.wantRuns {
			t.Errorf("%s %q: ran = %v", tc.name, tc.param, ran)
		}
		last := s.got[len(s.got)-1]
		if last.State != tc.state || last.RunID != 7 {
			t.Errorf("%s %q: last = %+v", tc.name, tc.param, last)
		}
		if len(last.Output) > agentproto.DiagnosticOutputMax {
			t.Errorf("output not capped: %d", len(last.Output))
		}
	}
	_ = gotProg
}

func TestProcessesKeepsFirstLines(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 40; i++ {
		b.WriteString("line\n")
	}
	s := &sink{}
	r := New(s, slog.New(slog.NewTextHandler(io.Discard, nil)))
	r.run = func(context.Context, time.Duration, string, ...string) runner.Result {
		return runner.Result{Output: b.String()}
	}
	r.Run(context.Background(), 1, agentproto.DiagProcesses, "")
	if n := strings.Count(s.got[len(s.got)-1].Output, "\n"); n != processLines {
		t.Errorf("lines = %d, want %d", n, processLines)
	}
}

// An output cut at the limit ends on a whole character.
func TestOutputIsCutOnACharacter(t *testing.T) {
	out := strings.Repeat("x", agentproto.DiagnosticOutputMax-1) + "\u00e9" + "tail" // the accented e is 2 bytes, straddling the limit
	s := &sink{}
	r := New(s, slog.New(slog.NewTextHandler(io.Discard, nil)))
	r.run = func(context.Context, time.Duration, string, ...string) runner.Result {
		return runner.Result{Output: out}
	}
	r.Run(context.Background(), 7, agentproto.DiagDisk, "")
	got := s.got[len(s.got)-1].Output
	if !utf8.ValidString(got) || len(got) > agentproto.DiagnosticOutputMax {
		t.Errorf("output of %d bytes, valid UTF-8: %v", len(got), utf8.ValidString(got))
	}
}
