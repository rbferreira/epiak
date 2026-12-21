// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"
	"path/filepath"
	"strings"
)

// bootIDName holds, in the data directory, the kernel's boot id of the run that wrote it.
const bootIDName = "boot-id"

// bootIDPath is where Linux says which boot this is: a value made at each start of the kernel.
const bootIDPath = "/proc/sys/kernel/random/boot_id"

// machineRestarted says whether the machine Epiak runs on started again since Epiak's previous
// run: it restarted while Epiak was away, so what runs beside it is starting too (#471). It
// compares the kernel's boot id with the one the previous run left in dataDir, and leaves the
// present one. No clock is read: a clock not yet set after the start cannot change the answer. In
// a container the kernel is the machine's, so a restart of the container alone reads as the same
// boot, as it should: its neighbours did not restart. A first run, or a system that does not say
// its boot id, reads as no.
func machineRestarted(dataDir string) bool {
	return bootChanged(dataDir, readBootID(bootIDPath))
}

func readBootID(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// bootChanged is machineRestarted with the present boot id given.
func bootChanged(dataDir, now string) bool {
	if now == "" {
		return false
	}
	path := filepath.Join(dataDir, bootIDName)
	b, err := os.ReadFile(path)
	before := strings.TrimSpace(string(b))
	if err != nil || before != now {
		_ = os.WriteFile(path, []byte(now+"\n"), 0o600)
	}
	return err == nil && before != "" && before != now
}
