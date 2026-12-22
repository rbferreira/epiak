// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package harness

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

var (
	buildMu sync.Mutex
	built   = map[string][]byte{}
)

// buildModule compiles a main package of this module to a WASI reactor; the test is skipped where
// the toolchain is not available.
func buildModule(t *testing.T, pkg string) []byte {
	t.Helper()
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("the Go toolchain is not available")
	}
	buildMu.Lock()
	defer buildMu.Unlock()
	if b, ok := built[pkg]; ok {
		return b
	}
	out := filepath.Join(t.TempDir(), "m.wasm")
	cmd := exec.Command(goBin, "build", "-buildmode=c-shared", "-o", out, pkg)
	cmd.Dir = ".."
	cmd.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm", "CGO_ENABLED=0")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("cannot build %s: %v\n%s", pkg, err, b)
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	built[pkg] = b
	return b
}

func TestCorpus(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("..", "testdata", "contract", "*.json"))
	if err != nil || len(files) < 6 {
		t.Fatalf("no corpus: %v %d", err, len(files))
	}
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		var c struct {
			Call   string          `json:"call"`
			Valid  bool            `json:"valid"`
			Answer json.RawMessage `json:"answer"`
		}
		if err := json.Unmarshal(raw, &c); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		problems := CheckAnswer(c.Call, c.Answer)
		if (len(problems) == 0) != c.Valid {
			t.Errorf("%s: valid=%v, problems %v", filepath.Base(f), c.Valid, problems)
		}
	}
}

// The harness refuses what the server would: a plugin that passes it is not refused once installed.
func TestMetricsOverTheServersLimitAreRefused(t *testing.T) {
	big := strings.Repeat("x", 1<<20+1)
	ans := `{"objects":[{"id":"a","kind":"node","name":"a","state":"up","metrics":"` + big + `"}]}`
	if p := CheckAnswer("discover", []byte(ans)); len(p) != 1 || p[0].Path != "discover.objects[0].metrics" {
		t.Fatalf("%v", p)
	}
}

// A plugin that pages through a big API must not hold every page it has read: 40 pages of 2 MiB
// pass under the default ceiling of 64 MiB.
func TestPagingDoesNotHoldEveryPage(t *testing.T) {
	page := make([]byte, 2<<20)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(page) }))
	defer srv.Close()
	rep, err := Run(context.Background(), buildModule(t, "./testdata/pages"), Options{Settings: map[string]any{"url": srv.URL}, HTTPCapMiB: 4})
	if err != nil || !rep.OK() {
		t.Fatalf("%v\n%s", err, rep)
	}
}

func TestExamplePasses(t *testing.T) {
	wasm := buildModule(t, "./examples/jsonapi")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"items":[{"id":"s","type":"server","name":"pve1","status":"running","address":"192.0.2.10"},
			{"id":"v","type":"vm","name":"web","status":"stopped","host":"s"}]}`))
	}))
	defer srv.Close()
	rep := Check(t, wasm, Options{Settings: map[string]any{"url": srv.URL}})
	if len(rep.Objects) != 2 || !rep.TestRan || len(rep.Requests) != 2 {
		t.Fatalf("%s", rep)
	}
	if !strings.Contains(rep.Output, "the API lists 2 objects") {
		t.Fatalf("the plugin's log is in the report: %q", rep.Output)
	}
}

func TestExampleWithoutItsRequiredSettingIsSaidSo(t *testing.T) {
	rep, err := Run(context.Background(), buildModule(t, "./examples/jsonapi"), Options{})
	if err != nil || rep.OK() || !strings.Contains(rep.String(), "settings.url") {
		t.Fatalf("%v\n%s", err, rep)
	}
}

func TestBadAnswersAreNamedExactly(t *testing.T) {
	rep, err := Run(context.Background(), buildModule(t, "./testdata/badobjects"), Options{})
	if err != nil {
		t.Fatal(err)
	}
	text := rep.String()
	for _, want := range []string{
		`discover.objects[0].kind: "vm" must be one of node, guest, container, application, service, device`,
		`discover.objects[1].state: "running" must be one of up, down, stopped, unknown`,
		`discover.objects[2].id: "b" is repeated`,
		`discover.objects[2].name: must be 1 to 200 characters`,
		`discover.objects[1].parent: "nowhere" is not the id of any object`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the report does not say %q:\n%s", want, text)
		}
	}
}

func TestAHostThePluginDidNotDeclareIsRefused(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Error("reached") }))
	defer other.Close()
	rep, err := Run(context.Background(), buildModule(t, "./testdata/undeclared"), Options{Settings: map[string]any{"other": other.URL}})
	if err != nil || rep.OK() || !strings.Contains(rep.String(), "host_not_approved") {
		t.Fatalf("%v\n%s", err, rep)
	}
}

func TestNotAModule(t *testing.T) {
	rep, err := Run(context.Background(), []byte("hello"), Options{})
	if err != nil || rep.OK() || !strings.Contains(rep.String(), "WebAssembly") {
		t.Fatalf("%v\n%s", err, rep)
	}
}
