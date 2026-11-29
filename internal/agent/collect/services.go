// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package collect

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// known maps a process name to the service the server knows it by (spec 005, research R6): what
// the automatic package choice and the host page's suggestions use. A short fixed list; nothing
// else about the host's processes leaves it.
var known = map[string]string{
	"pveproxy": "pveproxy",
	"dockerd":  "docker",
	"postgres": "postgresql",
	"mysqld":   "mysqld",
	"mariadbd": "mysqld",
}

// Services lists the known services running, sorted, from the process names under proc ("" for
// /proc).
func Services(proc string) []string {
	if proc == "" {
		proc = "/proc"
	}
	comms, _ := filepath.Glob(filepath.Join(proc, "[0-9]*", "comm"))
	seen := map[string]bool{}
	for _, c := range comms {
		b, err := os.ReadFile(c)
		if err != nil {
			continue // the process ended
		}
		if s, ok := known[strings.TrimSpace(string(b))]; ok {
			seen[s] = true
		}
	}
	out := make([]string, 0, len(seen))
	for s := range seen {
		out = append(out, s)
	}
	slices.Sort(out)
	return out
}
