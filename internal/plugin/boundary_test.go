// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package plugin

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestOnlyThePluginPackageImportsWazero is ADR-0017's boundary, as ADR-0004's is for the storage
// engine: the WebAssembly runtime is imported by internal/plugin and by nothing else in the
// server's module. The kit's own module (pluginkit/) is separate and is not the server.
func TestOnlyThePluginPackageImportsWazero(t *testing.T) {
	root := filepath.Join("..", "..")
	self, _ := filepath.Abs(".")
	checked := 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", ".graphify", ".claude":
				return filepath.SkipDir
			}
			if abs, _ := filepath.Abs(path); abs == self {
				return filepath.SkipDir
			}
			if path != root {
				if _, err := os.Stat(filepath.Join(path, "go.mod")); err == nil {
					return filepath.SkipDir // another module: pluginkit, the test fixtures
				}
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			return nil // a fixture that is not Go for this toolchain is not this test's business
		}
		checked++
		for _, imp := range f.Imports {
			p, _ := strconv.Unquote(imp.Path.Value)
			if strings.HasPrefix(p, "github.com/tetratelabs/wazero") {
				t.Errorf("%s imports %s; only internal/plugin may (ADR-0017)", filepath.ToSlash(path), p)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if checked < 100 {
		t.Fatalf("only %d files were checked: the walk is broken", checked)
	}
}
