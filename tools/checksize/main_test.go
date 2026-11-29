// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTooBig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bin")
	if err := os.WriteFile(path, make([]byte, 1_500_000), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		limit float64
		want  bool
	}{{1, true}, {1.5, false}, {2, false}} {
		over, size, err := tooBig(path, tc.limit)
		if err != nil {
			t.Fatal(err)
		}
		if over != tc.want || size != 1_500_000 {
			t.Errorf("limit %v MB: over=%v size=%d, want over=%v", tc.limit, over, size, tc.want)
		}
	}
	if _, _, err := tooBig(filepath.Join(t.TempDir(), "missing"), 1); err == nil {
		t.Error("missing file: want an error")
	}
}
