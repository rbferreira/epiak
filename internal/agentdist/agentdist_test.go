// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentdist

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func serve(t *testing.T, d *Dist) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	d.Register(mux.Handle)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func get(t *testing.T, url string) (int, string) {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func sum(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func TestDevelopmentBuildServesWhatIsThere(t *testing.T) {
	dir := t.TempDir()
	bin := []byte("\x7fELF pretend agent")
	if err := os.WriteFile(filepath.Join(dir, FileName("amd64")), bin, 0o644); err != nil {
		t.Fatal(err)
	}
	d := &Dist{Dir: dir, Log: slog.New(slog.DiscardHandler), want: map[string]string{}, cache: map[string]cached{}}
	srv := serve(t, d)
	if code, body := get(t, srv.URL+"/agent/v1/download/linux-amd64"); code != 200 || body != string(bin) {
		t.Errorf("binary: %d %q", code, body)
	}
	if code, body := get(t, srv.URL+"/agent/v1/download/linux-amd64.sha256"); code != 200 || strings.TrimSpace(body) != sum(bin) {
		t.Errorf("checksum: %d %q", code, body)
	}
	if code, body := get(t, srv.URL+"/agent/v1/download/linux-arm64"); code != 503 || !strings.Contains(body, "agent_binaries_missing") {
		t.Errorf("missing arm64: %d %q", code, body)
	}
	if code, _ := get(t, srv.URL+"/agent/v1/download/linux-mips"); code != 404 {
		t.Errorf("unknown architecture: %d", code)
	}
	if m := d.Missing(); len(m) != 1 || m[0] != FileName("arm64") {
		t.Errorf("missing %v", m)
	}
}

// TestReleaseBuildServesOnlyMatchingFiles: a file that does not match the checksum this server
// carries is never served (research R6).
func TestReleaseBuildServesOnlyMatchingFiles(t *testing.T) {
	dir := t.TempDir()
	good, bad := []byte("the real amd64 agent"), []byte("a tampered arm64 agent")
	_ = os.WriteFile(filepath.Join(dir, FileName("amd64")), good, 0o644)
	_ = os.WriteFile(filepath.Join(dir, FileName("arm64")), bad, 0o644)
	list := sum(good) + "  " + FileName("amd64") + "\n" + sum([]byte("the real arm64 agent")) + "  " + FileName("arm64") + "\n"
	d := &Dist{Dir: dir, Log: slog.New(slog.DiscardHandler), want: parseChecksums([]byte(list)), cache: map[string]cached{}}
	srv := serve(t, d)
	if code, _ := get(t, srv.URL+"/agent/v1/download/linux-amd64"); code != 200 {
		t.Errorf("matching file: %d", code)
	}
	if code, _ := get(t, srv.URL+"/agent/v1/download/linux-arm64"); code != 503 {
		t.Errorf("tampered file served: %d", code)
	}
	if code, _ := get(t, srv.URL+"/agent/v1/download/linux-arm64.sha256"); code != 503 {
		t.Errorf("checksum of a tampered file served: %d", code)
	}
}

func TestInstallScript(t *testing.T) {
	srv := serve(t, &Dist{Dir: t.TempDir(), Log: slog.New(slog.DiscardHandler), cache: map[string]cached{}})
	code, body := get(t, srv.URL+"/install.sh")
	if code != 200 || !strings.HasPrefix(body, "#!/bin/sh") || strings.Contains(body, "{{") {
		t.Fatalf("install.sh: %d %.40q", code, body)
	}
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh")
	}
	out, err := exec.Command("sh", "-n", "install.sh").CombinedOutput()
	if err != nil {
		t.Errorf("install.sh syntax: %v\n%s", err, out)
	}
}

// TestFetchFromTheRelease: a release build fetches the agents of its version and keeps only those
// that match the checksums it carries (research R6).
func TestFetchFromTheRelease(t *testing.T) {
	good, bad := []byte("the real amd64 agent"), []byte("a tampered arm64 agent")
	mux := http.NewServeMux()
	var mu sync.Mutex
	var asked []string
	mux.HandleFunc("/v0.3.0/", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		asked = append(asked, r.URL.Path)
		mu.Unlock()
		switch r.URL.Path {
		case "/v0.3.0/" + FileName("amd64"):
			_, _ = w.Write(good)
		case "/v0.3.0/" + FileName("arm64"):
			_, _ = w.Write(bad)
		default:
			http.NotFound(w, r)
		}
	})
	rel := httptest.NewServer(mux)
	defer rel.Close()
	old := ReleaseBase
	ReleaseBase = rel.URL
	defer func() { ReleaseBase = old }()

	dir := t.TempDir()
	list := sum(good) + "  " + FileName("amd64") + "\n" + sum([]byte("the real arm64 agent")) + "  " + FileName("arm64") + "\n"
	d := &Dist{Dir: dir, Log: slog.New(slog.DiscardHandler), want: parseChecksums([]byte(list)), cache: map[string]cached{}}
	if err := d.Fetch(t.Context(), "0.3.0"); err == nil {
		t.Error("a tampered asset gave no error")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, FileName("amd64"))); string(b) != string(good) {
		t.Error("the matching agent was not kept")
	}
	if _, err := os.Stat(filepath.Join(dir, FileName("arm64"))); err == nil {
		t.Error("the tampered agent was kept")
	}
	if m := d.Missing(); len(m) != 1 || m[0] != FileName("arm64") {
		t.Errorf("missing %v", m)
	}
	mu.Lock()
	asked = nil
	mu.Unlock()
	_ = d.Fetch(t.Context(), "v0.3.0")
	mu.Lock()
	defer mu.Unlock()
	if len(asked) != 1 || asked[0] != "/v0.3.0/"+FileName("arm64") {
		t.Errorf("second fetch asked %v: want only the missing one", asked)
	}
	dev := &Dist{Dir: t.TempDir(), Log: slog.New(slog.DiscardHandler), want: map[string]string{}, cache: map[string]cached{}}
	asked = nil
	if err := dev.Fetch(t.Context(), "0.3.0"); err != nil || len(asked) != 0 {
		t.Errorf("a development build fetched: %v %v", asked, err)
	}
}
