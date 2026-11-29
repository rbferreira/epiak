// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package collect

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestServices(t *testing.T) {
	proc := t.TempDir()
	for pid, comm := range map[string]string{"1": "systemd", "812": "pveproxy", "813": "pveproxy", "990": "mariadbd", "1201": "bash"} {
		if err := os.MkdirAll(filepath.Join(proc, pid), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(proc, pid, "comm"), []byte(comm+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if got := Services(proc); !slices.Equal(got, []string{"mysqld", "pveproxy"}) {
		t.Errorf("services: %v", got)
	}
	if got := Services(t.TempDir()); len(got) != 0 {
		t.Errorf("nothing running: %v", got)
	}
}
