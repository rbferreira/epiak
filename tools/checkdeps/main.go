// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Command checkdeps fails when the server and the agent reach into each other (spec 003, research
// R1). depguard in the linter sees only direct imports; this check follows every package's full
// dependency list, so an indirect path through a third package is caught too.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sort"
	"strings"
)

const module = "github.com/rbferreira/epiak"

// pkg is the part of `go list -json` the rules need.
type pkg struct {
	ImportPath string
	Imports    []string
	Deps       []string
}

func main() {
	dir := "."
	if len(os.Args) > 1 {
		dir = os.Args[1]
	}
	pkgs, err := list(dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "checkdeps:", err)
		os.Exit(2)
	}
	if v := check(pkgs); len(v) > 0 {
		for _, line := range v {
			fmt.Fprintln(os.Stderr, line)
		}
		os.Exit(1)
	}
	fmt.Printf("checkdeps: %d packages, no boundary crossed\n", len(pkgs))
}

// list runs `go list` over every package of the module in dir.
func list(dir string) ([]pkg, error) {
	cmd := exec.Command("go", "list", "-e", "-json=ImportPath,Imports,Deps", "./...")
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go list: %w: %s", err, stderr.String())
	}
	var pkgs []pkg
	dec := json.NewDecoder(bytes.NewReader(out))
	for {
		var p pkg
		if err := dec.Decode(&p); errors.Is(err, io.EOF) {
			return pkgs, nil
		} else if err != nil {
			return nil, fmt.Errorf("go list output: %w", err)
		}
		pkgs = append(pkgs, p)
	}
}

// Server packages the agent must never carry: storage, database, API (research R1).
var serverOnly = []string{
	module + "/internal/store",
	module + "/internal/query",
	module + "/internal/db",
	module + "/internal/api",
	// The inventory reads the database; the agent's probes take their input from internal/checkparams
	// (spec 092).
	module + "/internal/inventory",
	"github.com/prometheus/prometheus/tsdb",
	"github.com/prometheus/prometheus/promql",
	"modernc.org/sqlite",
	module + "/internal/plugin", // the plugin host and its WebAssembly runtime (spec 067)
	"github.com/tetratelabs/wazero",
}

// Agent packages the server must never carry.
var agentOnly = []string{
	module + "/internal/agent",
	"github.com/prometheus/node_exporter",
}

// check returns one line per boundary crossed, sorted.
func check(pkgs []pkg) []string {
	var out []string
	for _, p := range pkgs {
		path := p.ImportPath
		switch {
		case within(path, module+"/bench", module+"/tools"):
			// Benchmarks and tools may use both sides.
		case path == module+"/internal/agentproto":
			for _, d := range p.Deps {
				if !standard(d) {
					out = append(out, fmt.Sprintf("%s: imports %s; the wire types must stay standard library only", path, d))
				}
			}
		case within(path, module+"/cmd/epiak-agent", module+"/internal/agent"):
			for _, d := range p.Deps {
				if within(d, serverOnly...) {
					out = append(out, fmt.Sprintf("%s: depends on %s, which belongs to the server", path, d))
				}
			}
		default:
			for _, d := range p.Deps {
				if within(d, agentOnly...) {
					out = append(out, fmt.Sprintf("%s: depends on %s, which belongs to the agent", path, d))
				}
			}
		}
		if path == module+"/internal/agent/collect" || within(path, "github.com/prometheus/node_exporter") {
			continue
		}
		for _, imp := range p.Imports {
			if within(imp, "github.com/prometheus/node_exporter") {
				out = append(out, fmt.Sprintf("%s: imports %s; only internal/agent/collect may", path, imp))
			}
		}
	}
	sort.Strings(out)
	return out
}

// within reports whether path is one of the prefixes or a package below one.
func within(path string, prefixes ...string) bool {
	for _, p := range prefixes {
		if path == p || strings.HasPrefix(path, p+"/") {
			return true
		}
	}
	return false
}

// standard reports whether path is in the standard library: its first element has no dot.
func standard(path string) bool {
	first, _, _ := strings.Cut(path, "/")
	return !strings.Contains(first, ".")
}
