// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestCheck(t *testing.T) {
	root := t.TempDir()
	good := "// Copyright The Epiak Authors\n// SPDX-License-Identifier: Apache-2.0\n\npackage x\n"
	write(t, filepath.Join(root, "ok.go"), good)
	write(t, filepath.Join(root, "crlf.go"), "// Copyright The Epiak Authors\r\n// SPDX-License-Identifier: Apache-2.0\r\n\r\npackage x\r\n")
	write(t, filepath.Join(root, "sub", "bad.go"), "package x\n")
	write(t, filepath.Join(root, "short.go"), "// Copyright The Epiak Authors\n")
	write(t, filepath.Join(root, "notes.txt"), "no header needed\n")
	write(t, filepath.Join(root, "vendor", "dep.go"), "package dep\n")
	write(t, filepath.Join(root, "web", "app.tsx"), "// Copyright The Epiak Authors\n// SPDX-License-Identifier: Apache-2.0\n")
	write(t, filepath.Join(root, "web", "bad.ts"), "export {}\n")
	write(t, filepath.Join(root, "web", "vite-env.d.ts"), "/// <reference types=\"vite/client\" />\n")
	write(t, filepath.Join(root, "web", "ok.css"), "/* Copyright The Epiak Authors */\n/* SPDX-License-Identifier: Apache-2.0 */\n")
	write(t, filepath.Join(root, "web", "bad.css"), "// Copyright The Epiak Authors\n// SPDX-License-Identifier: Apache-2.0\n")
	write(t, filepath.Join(root, "web", "node_modules", "x.ts"), "export {}\n")
	write(t, filepath.Join(root, "web", "dist", "x.css"), "a{}\n")

	got, err := check(root)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{filepath.Join(root, "short.go"), filepath.Join(root, "sub", "bad.go"),
		filepath.Join(root, "web", "bad.css"), filepath.Join(root, "web", "bad.ts")}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Fatalf("missing = %v, want %v", got, want)
	}
}
