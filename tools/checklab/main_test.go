// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"
	"path/filepath"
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

func TestScan(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "tools", "checklab", "markers.txt"), "# a comment\n\nsecret-host\n(?i)\\bjane\\b\n")
	write(t, filepath.Join(root, "a.txt"), "fine\nthe secret-host is here\nJane too\n")
	write(t, filepath.Join(root, "sub", "b.go"), "// nothing\n")
	write(t, filepath.Join(root, "node_modules", "x.js"), "secret-host\n")
	write(t, filepath.Join(root, "CLAUDE.md"), "secret-host\n")
	write(t, filepath.Join(root, "blob.bin"), "secret-host\x00\x01")
	markers, err := loadMarkers(filepath.Join(root, "tools", "checklab", "markers.txt"))
	if err != nil || len(markers) != 2 {
		t.Fatalf("loadMarkers: %v, %d markers", err, len(markers))
	}
	hits, err := scan(root, markers)
	if err != nil {
		t.Fatal(err)
	}
	want := []Hit{{"a.txt", 2, "secret-host"}, {"a.txt", 3, `(?i)\bjane\b`}}
	if len(hits) != len(want) {
		t.Fatalf("hits = %v, want %v", hits, want)
	}
	for i := range want {
		if hits[i] != want[i] {
			t.Errorf("hit %d = %v, want %v", i, hits[i], want[i])
		}
	}
}

func TestLoadMarkersRejects(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "bad.txt"), "(unclosed\n")
	for _, name := range []string{"bad.txt", "missing.txt"} {
		if _, err := loadMarkers(filepath.Join(dir, name)); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
}

func TestLoadAll(t *testing.T) {
	dir := t.TempDir()
	tree, extra := filepath.Join(dir, "tree.txt"), filepath.Join(dir, "extra.txt")
	write(t, tree, "# only a comment: the tree carries no real marker\n")
	write(t, extra, "planted-name\n")
	if m, err := loadAll(tree, ""); err != nil || len(m) != 0 {
		t.Fatalf("without the variable: %v, %d markers", err, len(m))
	}
	if m, err := loadAll(tree, extra); err != nil || len(m) != 1 {
		t.Fatalf("with the variable: %v, %d markers", err, len(m))
	}
	if _, err := loadAll(tree, filepath.Join(dir, "missing.txt")); err == nil {
		t.Error("a variable naming a missing file must be an error")
	}
}

// TestRepositoryIsClean runs the in-tree markers over the repository; it does not depend on the
// private file, which `make checklab` reads when EPIAK_LAB_MARKERS is set.
func TestRepositoryIsClean(t *testing.T) {
	root := filepath.Join("..", "..")
	markers, err := loadMarkers(filepath.Join(root, "tools", "checklab", "markers.txt"))
	if err != nil {
		t.Fatal(err)
	}
	hits, err := scan(root, markers)
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range hits {
		t.Errorf("%s:%d: private data (marker %s)", h.File, h.Line, h.Marker)
	}
}
