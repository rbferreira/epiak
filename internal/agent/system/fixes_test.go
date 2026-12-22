// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package system

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/agent/runner"
)

// script writes an executable shell script named name in a new directory and returns the directory.
func script(t *testing.T, name, body string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

// The package manager is found in the fixed directories whatever the agent's PATH says: a program
// of the same name earlier on the PATH of whoever started the agent is never run as root.
func TestPackageManagerIsNotFoundOnThePath(t *testing.T) {
	trap := script(t, "apt-get", "echo trap")
	legit := script(t, "apt-get", "echo legit")
	t.Setenv("PATH", trap+":/usr/bin:/bin")
	out, exit, err := runIn(context.Background(), []string{legit}, uint32(os.Getuid()), 10*time.Second, "apt-get")
	if err != nil || exit != 0 || strings.TrimSpace(string(out)) != "legit" {
		t.Errorf("ran %q (exit %d, %v), want the fixed directory's", out, exit, err)
	}
	// Not in the fixed directories: not found, though the PATH has it.
	if _, _, err := runIn(context.Background(), []string{t.TempDir()}, uint32(os.Getuid()), 10*time.Second, "apt-get"); err == nil {
		t.Error("a program only on the PATH was run")
	}
}

// Root runs nothing that another user owns or can write.
func TestPackageManagerMustBeRootsAndClosed(t *testing.T) {
	dir := script(t, "dnf", "echo hi")
	me := uint32(os.Getuid())
	if _, err := runner.ResolveBinary([]string{dir}, "dnf", me); err != nil {
		t.Fatalf("a safe program: %v", err)
	}
	if _, err := runner.ResolveBinary([]string{dir}, "dnf", me+1); err == nil {
		t.Error("a program of another owner was accepted")
	}
	for _, mode := range []os.FileMode{0o775, 0o757, 0o777} {
		if err := os.Chmod(filepath.Join(dir, "dnf"), mode); err != nil {
			t.Fatal(err)
		}
		if _, err := runner.ResolveBinary([]string{dir}, "dnf", me); err == nil {
			t.Errorf("a program with mode %o was accepted", mode)
		}
	}
	for _, bad := range []string{"", "../x", "a/b"} {
		if _, err := runner.ResolveBinary([]string{dir}, bad, me); err == nil {
			t.Errorf("%q was taken for a program name", bad)
		}
	}
}

func alive(pid int) bool {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return false
	}
	_, rest, _ := strings.Cut(string(b), ") ")
	return !strings.HasPrefix(rest, "Z") // a zombie is dead, only not reaped yet
}

// A timeout ends what the program started too, not only the program.
func TestTimeoutKillsTheWholeProcessGroup(t *testing.T) {
	pidfile := filepath.Join(t.TempDir(), "pid")
	dir := script(t, "dnf", "sleep 60 &\necho $! > "+pidfile+"\nwait")
	start := time.Now()
	_, exit, err := runIn(context.Background(), []string{dir}, uint32(os.Getuid()), 300*time.Millisecond, "dnf")
	if err == nil && exit == 0 {
		t.Error("a program that outlived its timeout reported success")
	}
	if time.Since(start) > 5*time.Second {
		t.Errorf("the timeout took %s", time.Since(start))
	}
	b, rerr := os.ReadFile(pidfile)
	if rerr != nil {
		t.Fatal(rerr)
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	if pid == 0 {
		t.Fatalf("pid file: %q", b)
	}
	defer func() { _ = syscall.Kill(pid, syscall.SIGKILL) }()
	for range 100 {
		if !alive(pid) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Errorf("the program's child %d outlived the timeout", pid)
}

// Stop ends a count in flight: it never outlives the agent.
func TestStopEndsACountInFlight(t *testing.T) {
	tr := newTree(t)
	tr.write("var/lib/dpkg/status", "")
	started, ended := make(chan struct{}), make(chan struct{})
	o := tr.opts()
	now := t0
	o.Now = func() time.Time { return now }
	o.Exec = func(ctx context.Context, _ string, _ ...string) ([]byte, int, error) {
		close(started)
		<-ctx.Done()
		close(ended)
		return nil, -1, ctx.Err()
	}
	s := New(o)
	now = t0.Add(2 * time.Minute)
	gather(t, s.Updates())
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("no count started")
	}
	s.Stop()
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("a count outlived Stop")
	}
}

// /proc/vmstat is longer than the cap of the small files: the counter is found past it.
func TestVmstatOOMPastTheSmallFileCap(t *testing.T) {
	tr := newTree(t)
	var b strings.Builder
	for b.Len() < 3*maxFile {
		b.WriteString("nr_some_counter_of_the_kernel 123456\n")
	}
	b.WriteString("oom_kill 7\n")
	tr.write("proc/vmstat", b.String())
	n, ok := New(tr.opts()).vmstatOOM()
	if !ok || n != 7 {
		t.Errorf("oom_kill = %d (found %v)", n, ok)
	}
}

// A container keeps since when its security updates have been pending across the agent's restarts.
func TestSealedSecuritySinceSurvivesARestart(t *testing.T) {
	tr := newTree(t)
	o := tr.opts()
	o.Sealed = true
	s := New(o)
	s.noteSecurity(result{all: 2, security: 2})
	if s.state.SecuritySince == nil {
		t.Fatal("not noted")
	}
	first := *s.state.SecuritySince
	o.Now = func() time.Time { return t0.Add(48 * time.Hour) }
	again := New(o)
	again.noteSecurity(result{all: 2, security: 2})
	if again.state.SecuritySince == nil || !again.state.SecuritySince.Equal(first) {
		t.Errorf("after a restart: %v, want %v", again.state.SecuritySince, first)
	}
}

// A flood of reads that lose records ends the round.
func TestKmsgFloodOfLostRecordsEnds(t *testing.T) {
	reads := 0
	k := &kmsgReader{rd: func(int, []byte) (int, error) { reads++; return 0, syscall.EPIPE }}
	if got := k.read(200, func(record) {}); got != 0 {
		t.Errorf("%d records from nothing", got)
	}
	if reads == 0 || reads > 4*200 {
		t.Errorf("%d reads", reads)
	}
}

// A kill is dated when the kernel logged it, not when the round read it.
func TestOOMEventIsDatedByTheKernelLog(t *testing.T) {
	tr := newTree(t) // uptime 3600.5 s, now t0
	s := New(tr.opts())
	r, ok := parseRecord("6,10,3000000000,-;Out of memory: Killed process 5 (java) total-vm:1kB")
	if !ok || r.usec != 3000000000 {
		t.Fatalf("record %+v", r)
	}
	// logged at 3000 s after boot, 600.5 s before now
	want := t0.Add(-600500 * time.Millisecond)
	if got := s.recordTime(r, t0); !got.Equal(want) {
		t.Errorf("dated %s, want %s", got, want)
	}
	if got := s.recordTime(record{usec: 9e12}, t0); !got.Equal(t0) {
		t.Errorf("a time in the future: %s", got)
	}
	if got := s.recordTime(record{}, t0); !got.Equal(t0) {
		t.Errorf("no time: %s", got)
	}
}

// The agent registers the system and the updates collectors in one registry; both report
// epiak_system_source, which one of them only may describe. Found on a real host.
func TestSystemAndUpdatesShareARegistry(t *testing.T) {
	tr := newTree(t)
	s := New(tr.opts())
	got := gather(t, s.System(), s.Updates())
	if _, ok := got["epiak_system_source{source=taint,state=ok}"]; !ok {
		t.Errorf("no system source in %v", got)
	}
}
