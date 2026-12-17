// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package study

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

var (
	tablesIn = regexp.MustCompile(`(?i)\b(?:FROM|JOIN)\s+([a-z_]+)`)
	idents   = regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_]*`)
)

// outside lists the columns a query names that readable does not hold, by the schema of the tables
// it reads.
func outside(t *testing.T, f *fixture, sql string) []string {
	t.Helper()
	var out []string
	for _, m := range tablesIn.FindAllStringSubmatch(sql, -1) {
		table := m[1]
		cols := f.columns(t, table)
		if len(cols) == 0 {
			t.Fatalf("no table %s", table)
		}
		for _, id := range idents.FindAllString(sql, -1) {
			if _, ok := readable[table][id]; slices.Contains(cols, id) && !ok {
				out = append(out, table+"."+id)
			}
		}
	}
	return out
}

// Every query reads only the columns of the list, the list names only columns that exist, and no
// statement of the package is written outside columns.go.
func TestColumns(t *testing.T) {
	f := newFixture(t)
	for name, q := range queries {
		if bad := outside(t, f, q.sql); len(bad) > 0 {
			t.Errorf("query %s reads %v, which are not in the list", name, bad)
		}
		if !strings.Contains(q.sql, "FROM "+q.table) {
			t.Errorf("query %s does not read its table %s", name, q.table)
		}
	}
	if bad := outside(t, f, `SELECT id, reason FROM incidents`); !slices.Equal(bad, []string{"incidents.reason"}) {
		t.Errorf("the check misses a column outside the list: %v", bad)
	}
	for table, cols := range readable {
		have := f.columns(t, table)
		for col, why := range cols {
			if !slices.Contains(have, col) || why == "" {
				t.Errorf("%s.%s: not in the schema, or no word on why it is safe", table, col)
			}
		}
	}
	files, _ := filepath.Glob("*.go")
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") || file == "columns.go" || file == "learning.go" { // the mode's own settings: not material
			continue
		}
		src, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), file, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(parsed, func(n ast.Node) bool {
			if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING && tablesIn.MatchString(lit.Value) && strings.Contains(strings.ToUpper(lit.Value), "SELECT") {
				t.Errorf("%s: a statement outside columns.go: %.60s", file, lit.Value)
			}
			return true
		})
	}
}
