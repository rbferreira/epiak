// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package lifecycle records whether Epiak stopped cleanly last time, and when it was last known
// to run (FR-032). ADR-0005 later turns an unclean stop into a "restarted unexpectedly"
// notification; the start message says how long Epiak was away.
package lifecycle

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// markerName is the file present while Epiak runs. Finding it at start means the previous run
// did not reach a clean stop: a crash, a kill or a power loss. Its modification time is the last
// moment that run was known alive (see Alive).
const markerName = "running"

// stoppedName holds the time of the last clean stop.
const stoppedName = "stopped"

// Previous is what the start learns about the run before it.
type Previous struct {
	Clean bool      // it stopped cleanly; true on the first start ever
	Since time.Time // when it stopped, or was last known alive; zero when unknown
}

// Start creates the marker in dataDir and reports how the previous run ended. Call Alive now and
// then while running, and Stop after a clean shutdown.
func Start(dataDir string, now time.Time) (Previous, error) {
	path := filepath.Join(dataDir, markerName)
	var prev Previous
	info, statErr := os.Stat(path)
	switch {
	case statErr == nil:
		prev = Previous{Clean: false, Since: info.ModTime()}
	case errors.Is(statErr, os.ErrNotExist):
		prev.Clean = true
		if b, err := os.ReadFile(filepath.Join(dataDir, stoppedName)); err == nil {
			prev.Since, _ = time.Parse(time.RFC3339Nano, strings.TrimSpace(string(b)))
		}
	default:
		return Previous{}, fmt.Errorf("lifecycle: %w", statErr)
	}
	if err := os.WriteFile(path, []byte(fmt.Sprintf("%d\n", os.Getpid())), 0o600); err != nil {
		return Previous{}, fmt.Errorf("lifecycle: %w", err)
	}
	if err := os.Chtimes(path, now, now); err != nil {
		return Previous{}, fmt.Errorf("lifecycle: %w", err)
	}
	return prev, nil
}

// Alive records that Epiak still runs, so that after a crash the next start can tell how long it
// was away, to the minute.
func Alive(dataDir string, now time.Time) error {
	if err := os.Chtimes(filepath.Join(dataDir, markerName), now, now); err != nil {
		return fmt.Errorf("lifecycle: %w", err)
	}
	return nil
}

// Stop removes the marker and records the time of a clean stop.
func Stop(dataDir string, now time.Time) error {
	if err := os.WriteFile(filepath.Join(dataDir, stoppedName), []byte(now.UTC().Format(time.RFC3339Nano)+"\n"), 0o600); err != nil {
		return fmt.Errorf("lifecycle: %w", err)
	}
	if err := os.Remove(filepath.Join(dataDir, markerName)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("lifecycle: %w", err)
	}
	return nil
}
