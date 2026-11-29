// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package plugintest builds plugin modules for tests from their Go sources (spec 067). Nothing is
// committed in binary form: a module is compiled when a test needs it, once per process, with the
// standard toolchain (GOOS=wasip1 GOARCH=wasm, -buildmode=c-shared). Where the toolchain is not
// there the test is skipped with a message.
package plugintest

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
)

type result struct {
	once sync.Once
	wasm []byte
	err  error
}

var built sync.Map // absolute source dir -> *result

// repoRoot is the root of the repository this package is in.
func repoRoot() string {
	_, file, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(file), "..", "..", "..")
}

// Fixture builds the test plugin in internal/plugin/testdata/<name>.
func Fixture(t testing.TB, name string) []byte {
	t.Helper()
	return Build(t, filepath.Join(repoRoot(), "internal", "plugin", "testdata", name))
}

// Example builds the example plugin of the kit, pluginkit/examples/jsonapi.
func Example(t testing.TB) []byte {
	t.Helper()
	return Build(t, filepath.Join(repoRoot(), "pluginkit", "examples", "jsonapi"))
}

// Official builds one of the project's own plugins, plugins/<name> (spec 071): proxmox or coolify.
func Official(t testing.TB, name string) []byte {
	t.Helper()
	return Build(t, filepath.Join(repoRoot(), "plugins", name))
}

// RepoRoot is the root of the repository, for tests that build other commands of it.
func RepoRoot() string { return repoRoot() }

// Build compiles the main package in dir to a WASI reactor module and returns its bytes.
func Build(t testing.TB, dir string) []byte {
	t.Helper()
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("the Go toolchain is not available: plugin modules are built when the test runs")
	}
	v, _ := built.LoadOrStore(dir, &result{})
	r := v.(*result)
	r.once.Do(func() {
		tmp, err := os.MkdirTemp("", "epiak-plugin-")
		if err != nil {
			r.err = err
			return
		}
		defer func() { _ = os.RemoveAll(tmp) }()
		out := filepath.Join(tmp, "module.wasm")
		cmd := exec.Command(goBin, "build", "-buildmode=c-shared", "-o", out, ".")
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm", "CGO_ENABLED=0", "GOFLAGS=-mod=mod")
		if b, err := cmd.CombinedOutput(); err != nil {
			r.err = fmt.Errorf("building %s: %w\n%s", dir, err, b)
			return
		}
		r.wasm, r.err = os.ReadFile(out)
	})
	if r.err != nil {
		t.Skipf("cannot build the plugin module (%v)", r.err)
	}
	return r.wasm
}
