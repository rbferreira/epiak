// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBootChanged(t *testing.T) {
	dir := t.TempDir()
	const first, second = "3f0e6a52-7d2b-4c1e-9a55-000000000001", "3f0e6a52-7d2b-4c1e-9a55-000000000002"
	if bootChanged(dir, first) {
		t.Error("the first run ever is not a restart of the machine")
	}
	if bootChanged(dir, first) {
		t.Error("the same boot, a restart for a release")
	}
	if !bootChanged(dir, second) {
		t.Error("another boot: the machine restarted")
	}
	if bootChanged(dir, second) {
		t.Error("said once: the next start on that boot is not one")
	}
	if bootChanged(dir, "") {
		t.Error("a system that does not say its boot is not a restart")
	}
	if b, err := os.ReadFile(filepath.Join(dir, bootIDName)); err != nil || string(b) != second+"\n" {
		t.Errorf("kept: %q %v", b, err)
	}
	if got := readBootID(filepath.Join(dir, "missing")); got != "" {
		t.Errorf("a missing file: %q", got)
	}
}
