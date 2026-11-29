// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Command checkheaders fails when a source file does not start with the license header required
// by ADR-0006: Go, and the UI's TypeScript, JavaScript modules and CSS (spec 004).
package main

import (
	"bufio"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

var slashes = []string{
	"// Copyright The Epiak Authors",
	"// SPDX-License-Identifier: Apache-2.0",
}

// headers holds the header of each checked file type, by extension.
var headers = map[string][]string{
	".go":  slashes,
	".ts":  slashes,
	".tsx": slashes,
	".mjs": slashes,
	".css": {"/* Copyright The Epiak Authors */", "/* SPDX-License-Identifier: Apache-2.0 */"},
}

// skipDirs are never scanned: tool state, worktrees, dependencies and build output.
var skipDirs = map[string]bool{".git": true, ".claude": true, ".graphify": true, "vendor": true, "node_modules": true,
	"dist": true, "test-results": true, "playwright-report": true}

func main() {
	root := "."
	if len(os.Args) > 1 {
		root = os.Args[1]
	}
	missing, err := check(root)
	if err != nil {
		fmt.Fprintln(os.Stderr, "checkheaders:", err)
		os.Exit(2)
	}
	for _, f := range missing {
		fmt.Fprintf(os.Stderr, "%s: missing license header\n", f)
	}
	if len(missing) > 0 {
		os.Exit(1)
	}
}

// check returns the source files under root whose first lines are not their license header.
func check(root string) ([]string, error) {
	var missing []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != root && skipDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		header, checked := headers[filepath.Ext(path)]
		if !checked || strings.HasSuffix(path, ".d.ts") {
			return nil
		}
		ok, err := hasHeader(path, header)
		if err != nil {
			return err
		}
		if !ok {
			missing = append(missing, path)
		}
		return nil
	})
	return missing, err
}

func hasHeader(path string, header []string) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer func() { _ = f.Close() }() // read-only: a close error cannot lose data
	s := bufio.NewScanner(f)
	for _, want := range header {
		if !s.Scan() || strings.TrimRight(s.Text(), "\r") != want {
			return false, s.Err()
		}
	}
	return true, nil
}
