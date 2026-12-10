// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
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

// An allowed text is public on purpose; the marker still counts anywhere else, also on the same line.
func TestAllowIsExact(t *testing.T) {
	dir := t.TempDir()
	m := filepath.Join(dir, "markers.txt")
	if err := os.WriteFile(m, []byte("lab\\.invalid\nallow: site.lab.invalid\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	markers, err := loadMarkers(m)
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(dir, "tree")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	text := "see https://site.lab.invalid/\n" + // 1: allowed
		"see https://other.lab.invalid/\n" + // 2: another name
		"see https://site.lab.invalid/ and api.lab.invalid\n" + // 3: allowed, then another name
		"at `site.lab.invalid`, or site.lab.invalid.\n" + // 4: allowed twice, a sentence's full stop
		"mysite.lab.invalid\n" + // 5: a longer name that contains it
		"a.site.lab.invalid\n" + // 6: a name under it
		"site.lab.invalid-old\n" // 7: glued to a hyphen
	if err := os.WriteFile(filepath.Join(root, "README.md"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	hits, err := scan(root, markers)
	if err != nil {
		t.Fatal(err)
	}
	var lines []int
	for _, h := range hits {
		lines = append(lines, h.Line)
	}
	if fmt.Sprint(lines) != "[2 3 5 6 7]" {
		t.Errorf("hits on lines %v, want [2 3 5 6 7]", lines)
	}
	if err := os.WriteFile(m, []byte("allow:\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadMarkers(m); err == nil {
		t.Error("an allow with no text was accepted")
	}
}
