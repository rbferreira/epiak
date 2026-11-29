// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package webui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/rbferreira/epiak/internal/i18n"
	"github.com/rbferreira/epiak/locales"
)

func serve(t *testing.T, fsys fstest.MapFS) http.Handler {
	t.Helper()
	catalog, err := i18n.Load(locales.FS)
	if err != nil {
		t.Fatal(err)
	}
	notFound := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"code":"not_found"}`, http.StatusNotFound)
	})
	return Serve(notFound, catalog, fsys)
}

// answer is a recorded response, read whole.
type answer struct {
	status int
	header http.Header
	body   string
}

func get(mux http.Handler, path string) answer {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Header.Set("Accept-Language", "pt-BR")
	mux.ServeHTTP(rec, req)
	return answer{status: rec.Code, header: rec.Header(), body: rec.Body.String()}
}

var built = fstest.MapFS{
	"dist/index.html":         {Data: []byte("<!doctype html><title>Epiak</title>")},
	"dist/assets/app-1a2b.js": {Data: []byte("console.log(1)")},
	"dist/favicon.svg":        {Data: []byte("<svg/>")},
}

// TestClientRoutes: every screen address gets index.html, never cached, with the security headers.
func TestClientRoutes(t *testing.T) {
	mux := serve(t, built)
	for _, path := range []string{"/", "/incidents/42", "/hosts/web1", "/panel", "/index.html"} {
		r := get(mux, path)
		if r.status != http.StatusOK || !strings.Contains(r.body, "<title>Epiak</title>") {
			t.Errorf("%s: %d", path, r.status)
		}
		if r.header.Get("Cache-Control") != "no-store" {
			t.Errorf("%s: Cache-Control %q", path, r.header.Get("Cache-Control"))
		}
		if !strings.Contains(r.header.Get("Content-Security-Policy"), "frame-ancestors 'none'") {
			t.Errorf("%s: CSP %q", path, r.header.Get("Content-Security-Policy"))
		}
	}
}

// TestAssets: hashed assets are cached for good; a missing one is a 404, not the page.
func TestAssets(t *testing.T) {
	mux := serve(t, built)
	r := get(mux, "/assets/app-1a2b.js")
	if r.status != http.StatusOK || r.body != "console.log(1)" {
		t.Fatalf("asset: %d", r.status)
	}
	if !strings.Contains(r.header.Get("Cache-Control"), "immutable") {
		t.Errorf("Cache-Control %q", r.header.Get("Cache-Control"))
	}
	if r := get(mux, "/assets/gone.js"); r.status != http.StatusNotFound {
		t.Errorf("missing asset: %d", r.status)
	}
	if r := get(mux, "/favicon.svg"); r.status != http.StatusOK || r.body != "<svg/>" {
		t.Errorf("root file: %d", r.status)
	}
}

// TestReservedPrefixes: an unknown address of the API or the agents is the API's 404.
func TestReservedPrefixes(t *testing.T) {
	mux := serve(t, built)
	for _, path := range []string{"/api/v1/nothing", "/prometheus/api/v1/nothing", "/agent/v1/x", "/install.sh", "/metrics"} {
		r := get(mux, path)
		if r.status != http.StatusNotFound || strings.Contains(r.body, "<title>") {
			t.Errorf("%s: %d", path, r.status)
		}
	}
}

// TestInstallFiles: the manifest is read as a web app manifest, and the service worker sits at the
// root (its scope is the whole app), is revalidated on every visit and is allowed by the CSP.
func TestInstallFiles(t *testing.T) {
	mux := serve(t, fstest.MapFS{
		"dist/index.html":           {Data: []byte("<!doctype html><title>Epiak</title>")},
		"dist/manifest.webmanifest": {Data: []byte(`{"name":"Epiak"}`)},
		"dist/sw.js":                {Data: []byte("self.build = 1")},
		"dist/icon-192.png":         {Data: []byte("png")},
	})
	m := get(mux, "/manifest.webmanifest")
	if m.status != http.StatusOK || m.header.Get("Content-Type") != "application/manifest+json" || m.body != `{"name":"Epiak"}` {
		t.Errorf("manifest: %d %q", m.status, m.header.Get("Content-Type"))
	}
	sw := get(mux, "/sw.js")
	if sw.status != http.StatusOK || sw.body != "self.build = 1" {
		t.Fatalf("service worker: %d", sw.status)
	}
	if !strings.HasPrefix(sw.header.Get("Content-Type"), "text/javascript") {
		t.Errorf("service worker Content-Type %q", sw.header.Get("Content-Type"))
	}
	if sw.header.Get("Cache-Control") != "no-cache" {
		t.Errorf("service worker Cache-Control %q", sw.header.Get("Cache-Control"))
	}
	for _, want := range []string{"worker-src 'self'", "manifest-src 'self'"} {
		if !strings.Contains(sw.header.Get("Content-Security-Policy"), want) {
			t.Errorf("CSP %q lacks %s", sw.header.Get("Content-Security-Policy"), want)
		}
	}
	if r := get(mux, "/icon-192.png"); r.status != http.StatusOK || r.body != "png" {
		t.Errorf("icon: %d", r.status)
	}
}

// TestNotBuilt: a build without the UI says so, in the browser's language.
func TestNotBuilt(t *testing.T) {
	mux := serve(t, fstest.MapFS{"dist/README.md": {Data: []byte("x")}})
	r := get(mux, "/incidents/42")
	b := r.body
	if r.status != http.StatusServiceUnavailable || !strings.Contains(b, `lang="pt-BR"`) || !strings.Contains(b, "make ui") {
		t.Fatalf("%d %s", r.status, b)
	}
	if r := get(mux, "/assets/app.js"); r.status != http.StatusNotFound {
		t.Errorf("asset without a build: %d", r.status)
	}
}

// TestEmbedded: the real embedded directory is readable, built or not.
func TestEmbedded(t *testing.T) {
	catalog, err := i18n.Load(locales.FS)
	if err != nil {
		t.Fatal(err)
	}
	if r := get(Handler(http.NotFoundHandler(), catalog), "/"); r.status != http.StatusOK && r.status != http.StatusServiceUnavailable {
		t.Fatalf("%d", r.status)
	}
}
