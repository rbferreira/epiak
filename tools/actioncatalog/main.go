// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Command actioncatalog prints what the sources say of every route of internal/api: the arguments
// in its address, the fields of the JSON body it reads and whether it needs If-Match (spec 114,
// FR-001). It reads the handler and the methods of API the handler calls. After a route changes:
//
//	go run ./tools/actioncatalog > internal/actions/sources.json
package main

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
)

type field struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

type action struct {
	Method  string   `json:"method"`
	Path    string   `json:"path"`
	Query   []string `json:"query,omitempty"`
	Fields  []field  `json:"fields,omitempty"`
	Raw     bool     `json:"raw,omitempty"` // reads a body that is not JSON fields: a file
	IfMatch bool     `json:"if_match,omitempty"`
}

var (
	fset  = token.NewFileSet()
	types = map[string]ast.Expr{} // "pkg.Type"
	funcs = map[string]*ast.FuncDecl{}
)

func main() {
	out, err := collect(".")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	_ = write(os.Stdout, out)
}

func write(w io.Writer, out []action) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", " ")
	return enc.Encode(out)
}

// collect reads internal/ of the repository at root.
func collect(root string) ([]action, error) {
	var files []*ast.File
	dirs, _ := filepath.Glob(filepath.Join(root, "internal", "*"))
	for _, dir := range dirs {
		names, _ := filepath.Glob(filepath.Join(dir, "*.go"))
		for _, n := range names {
			if strings.HasSuffix(n, "_test.go") {
				continue
			}
			f, err := parser.ParseFile(fset, n, nil, 0)
			if err != nil {
				return nil, err
			}
			pkg := filepath.Base(dir)
			for _, d := range f.Decls {
				switch d := d.(type) {
				case *ast.GenDecl:
					for _, s := range d.Specs {
						if ts, ok := s.(*ast.TypeSpec); ok {
							types[pkg+"."+ts.Name.Name] = ts.Type
						}
					}
				case *ast.FuncDecl:
					if pkg == "api" && d.Body != nil {
						funcs[d.Name.Name] = d
					}
				}
			}
			if pkg == "api" {
				files = append(files, f)
			}
		}
	}
	var out []action
	var missing error
	for _, f := range files {
		ast.Inspect(f, func(n ast.Node) bool {
			c, ok := n.(*ast.CallExpr)
			if !ok || len(c.Args) < 4 {
				return true
			}
			if s, ok := c.Fun.(*ast.SelectorExpr); !ok || s.Sel.Name != "handle" {
				return true
			}
			m, p := lit(c.Args[0]), lit(c.Args[1])
			if m == "" {
				return true
			}
			a := action{Method: m, Path: p}
			last := c.Args[len(c.Args)-1]
			if f, ok := last.(*ast.FuncLit); ok { // written in place
				a.body(f.Type, f.Body, map[string]bool{})
			} else if h := handler(last); funcs[h] != nil {
				a.read(h, map[string]bool{})
			} else {
				missing = fmt.Errorf("no handler found for %s %s", m, p)
			}
			slices.Sort(a.Query)
			a.Query = slices.Compact(a.Query)
			out = append(out, a)
			return true
		})
	}
	return out, missing
}

func lit(e ast.Expr) string {
	if b, ok := e.(*ast.BasicLit); ok && b.Kind == token.STRING {
		return strings.Trim(b.Value, "\"`")
	}
	return ""
}

// handler is the method's name in a.X, a.wrap(a.X) or a.X(arg).
func handler(e ast.Expr) string {
	switch e := e.(type) {
	case *ast.SelectorExpr:
		return e.Sel.Name
	case *ast.CallExpr:
		for _, a := range e.Args {
			if h := handler(a); h != "" {
				return h
			}
		}
		return handler(e.Fun)
	}
	return ""
}

// read adds what the function called name says, and the methods of API it calls.
func (a *action) read(name string, seen map[string]bool) {
	fn := funcs[name]
	if fn == nil || seen[name] {
		return
	}
	seen[name] = true
	a.body(fn.Type, fn.Body, seen)
}

func (a *action) body(t *ast.FuncType, b *ast.BlockStmt, seen map[string]bool) {
	vars := map[string]ast.Expr{}
	for _, p := range t.Params.List {
		for _, id := range p.Names {
			vars[id.Name] = p.Type
		}
	}
	ast.Inspect(b, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.ValueSpec:
			for _, id := range n.Names {
				vars[id.Name] = n.Type
			}
		case *ast.CallExpr:
			switch f := n.Fun.(type) {
			case *ast.Ident:
				a.call(f.Name, n, vars, seen)
			case *ast.SelectorExpr:
				if x, ok := f.X.(*ast.Ident); ok && x.Name == "a" {
					a.call(f.Sel.Name, n, vars, seen)
				}
				if f.Sel.Name == "Get" && len(n.Args) == 1 && (src(f.X) == "q" || strings.HasSuffix(src(f.X), "URL.Query()")) {
					if q := lit(n.Args[0]); q != "" {
						a.Query = append(a.Query, q)
					}
				}
			}
		}
		return true
	})
}

func (a *action) call(name string, c *ast.CallExpr, vars map[string]ast.Expr, seen map[string]bool) {
	switch name {
	case "ifMatch":
		a.IfMatch = true
	case "readBody":
		a.Raw = true
	case "decode", "decodeOptional":
		for _, arg := range c.Args {
			if u, ok := arg.(*ast.UnaryExpr); ok && u.Op == token.AND {
				if t := vars[src(u.X)]; t != nil && a.Fields == nil {
					a.Fields = fields(t, "api", 0)
				}
			}
		}
	default:
		a.read(name, seen)
	}
}

func fields(t ast.Expr, pkg string, depth int) []field {
	out := []field{}
	if depth > 4 {
		return out
	}
	switch t := t.(type) {
	case *ast.StarExpr:
		return fields(t.X, pkg, depth+1)
	case *ast.Ident:
		return fields(types[pkg+"."+t.Name], pkg, depth+1)
	case *ast.SelectorExpr:
		p := src(t.X)
		return fields(types[p+"."+t.Sel.Name], p, depth+1)
	case *ast.StructType:
		for _, f := range t.Fields.List {
			tag := ""
			if f.Tag != nil {
				tag, _, _ = strings.Cut(reflect.StructTag(strings.Trim(f.Tag.Value, "`")).Get("json"), ",")
			}
			if len(f.Names) == 0 && tag == "" {
				out = append(out, fields(f.Type, pkg, depth+1)...)
				continue
			}
			if tag == "-" || len(f.Names) > 0 && !f.Names[0].IsExported() {
				continue
			}
			if tag == "" {
				tag = f.Names[0].Name
			}
			out = append(out, field{tag, src(f.Type)})
		}
	}
	return out
}

func src(n ast.Node) string {
	if n == nil {
		return ""
	}
	var b strings.Builder
	_ = printer.Fprint(&b, fset, n)
	return strings.Join(strings.Fields(b.String()), " ")
}
