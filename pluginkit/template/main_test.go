// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/rbferreira/epiak/pluginkit"
	"github.com/rbferreira/epiak/pluginkit/harness"
)

func source(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[{"id":"a","name":"alpha","up":true},{"id":"b","name":"beta","up":false}]`))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// The plugin's own functions run natively: the kit's HTTP client then talks to the test server.
func TestDiscover(t *testing.T) {
	srv := source(t)
	objs, err := discover(pluginkit.Settings{"url": srv.URL})
	if err != nil || len(objs) != 2 || objs[0].State != pluginkit.StateUp || objs[1].State != pluginkit.StateDown {
		t.Fatalf("%+v %v", objs, err)
	}
}

// TestContract builds the module and runs it the way Epiak does. When it fails, its message says
// what is wrong and where: read it, fix the plugin, run it again.
func TestContract(t *testing.T) {
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("the Go toolchain is not available")
	}
	out := filepath.Join(t.TempDir(), "plugin.wasm")
	cmd := exec.Command(goBin, "build", "-buildmode=c-shared", "-o", out, ".")
	cmd.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm", "CGO_ENABLED=0")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("building the module: %v\n%s", err, b)
	}
	wasm, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	srv := source(t)
	harness.Check(t, wasm, harness.Options{Settings: map[string]any{"url": srv.URL}})
}
