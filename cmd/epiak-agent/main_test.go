// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package main

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// An update's trial goes through the agent's set-up before it connects (FR-018): a binary whose
// start fails is refused there, before the server's hello can pass it.
func TestTrialSetsUpBeforeItConnects(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "agent.yaml")
	if err := os.WriteFile(cfg, []byte("server_url: https://192.0.2.1:8443\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	notADir := filepath.Join(dir, "file")
	if err := os.WriteFile(notADir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", notADir) // the set-up cannot make its directory
	err := trial([]string{"-config", cfg, "-state", dir})
	if !errors.Is(err, syscall.ENOTDIR) {
		t.Errorf("trial: %v, want the set-up's failure, before any connection", err)
	}
}

// The trial's set-up leaves the running agent's state as it is: the shutdown marker is not
// consumed, nothing is written beside it, and its own directory goes with it.
func TestTrialStartLeavesTheStateAlone(t *testing.T) {
	state, tmp := t.TempDir(), t.TempDir()
	t.Setenv("TMPDIR", tmp)
	marker := filepath.Join(state, "shutdown.json")
	if err := os.WriteFile(marker, []byte(`{"boot_id":"b1"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := trialStart(slog.New(slog.DiscardHandler), state); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(marker); err != nil || string(b) != `{"boot_id":"b1"}` {
		t.Errorf("the shutdown marker: %q, %v", b, err)
	}
	if ents, _ := os.ReadDir(state); len(ents) != 1 {
		t.Errorf("the state directory holds %v, want only the marker", ents)
	}
	if ents, _ := os.ReadDir(tmp); len(ents) != 0 {
		t.Errorf("the trial left %v", ents)
	}
}

// A collection that blocks (a hung /etc/pve, a silent system bus) does not stop the loop: the
// reports go on, no second collection starts beside it, the next one starts once it has ended,
// and a cancel ends the loop at once, so the leaving notice of a shutdown is still sent.
func TestCollectLoopGoesOnPastAStuckCollection(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	release, never := make(chan struct{}), make(chan struct{})
	defer close(never)
	var collects, reports atomic.Int32
	collect := func() {
		switch collects.Add(1) {
		case 1:
			<-release
		case 3:
			<-never
		}
	}
	ended := make(chan struct{})
	go func() {
		collectLoop(ctx, slog.New(slog.DiscardHandler), 5*time.Millisecond, 2*time.Millisecond, collect, func() { reports.Add(1) })
		close(ended)
	}()
	waitFor(t, "reports while the first collection is stuck", func() bool { return reports.Load() >= 5 })
	if n := collects.Load(); n != 1 {
		t.Fatalf("%d collections started beside a stuck one", n)
	}
	close(release)
	waitFor(t, "a collection stuck again", func() bool { return collects.Load() == 3 })
	cancel()
	select {
	case <-ended:
	case <-time.After(2 * time.Second):
		t.Fatal("the end of the run waited for a stuck collection")
	}
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(time.Millisecond)
	}
}
