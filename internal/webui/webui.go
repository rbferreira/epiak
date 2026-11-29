// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package webui serves the UI built from web/app and embedded at build time (ADR-0009, spec 004
// research R1 and R2). It only serves files: the UI talks to the server through the public API
// like any other client.
package webui

import (
	"embed"
	"html/template"
	"io/fs"
	"net/http"
	"strings"

	"github.com/rbferreira/epiak/internal/i18n"
)

// dist holds the output of `make ui`. Without it, only README.md is there, and the server says the
// UI was not built, so backend work needs no Node.js.
//
//go:embed dist
var dist embed.FS

// reserved are the prefixes of everything that is not a screen: an unknown address under them is a
// 404 of the API, never the UI's page.
var reserved = []string{"/api/", "/prometheus/", "/agent/", "/install.sh", "/metrics", "/assets/"}

// csp forbids any script, style or connection not served by Epiak itself, and framing. The
// service worker and the web app manifest (spec 039) are served by Epiak too.
const csp = "default-src 'self'; img-src 'self' data:; worker-src 'self'; manifest-src 'self'; " +
	"frame-ancestors 'none'; base-uri 'none'; form-action 'self'"

func securityHeaders(h http.Header) {
	h.Set("Content-Security-Policy", csp)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
}

var notBuilt = template.Must(template.New("").Parse(`<!doctype html>
<html lang="{{.Lang}}"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>Epiak</title></head>
<body><h1>{{.Title}}</h1><p>{{.Body}}</p></body></html>
`))

// Handler serves the UI: hashed assets under /assets/, files at the root of the build (icons), and
// index.html for every other address, so that /incidents/42 opens its screen. It is the server's
// fallback, behind every API route; notFound answers the reserved prefixes.
func Handler(notFound http.Handler, catalog *i18n.Catalog) http.Handler {
	return Serve(notFound, catalog, dist)
}

// Serve is Handler over any file system with the layout of dist, for tests.
func Serve(notFound http.Handler, catalog *i18n.Catalog, fsys fs.FS) http.Handler {
	root, err := fs.Sub(fsys, "dist")
	if err != nil {
		panic(err) // the embedded directory always exists
	}
	index, err := fs.ReadFile(root, "index.html")
	built := err == nil
	files := http.FileServerFS(root)

	assets := func(w http.ResponseWriter, r *http.Request) {
		if !built || !exists(root, strings.TrimPrefix(r.URL.Path, "/")) {
			notFound.ServeHTTP(w, r)
			return
		}
		securityHeaders(w.Header())
		// Vite puts a content hash in every asset's name: a new build is a new name.
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		files.ServeHTTP(w, r)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/assets/") {
			assets(w, r)
			return
		}
		for _, p := range reserved {
			if strings.HasPrefix(r.URL.Path, p) {
				notFound.ServeHTTP(w, r)
				return
			}
		}
		h := w.Header()
		securityHeaders(h)
		h.Set("Cache-Control", "no-store")
		if !built {
			lang := catalog.Negotiate("", r.Header.Get("Accept-Language"))
			h.Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = notBuilt.Execute(w, struct{ Lang, Title, Body string }{lang,
				catalog.Message(lang, "ui_not_built_title", nil), catalog.Message(lang, "ui_not_built_body", nil)})
			return
		}
		// A file at the root of the build (an icon, the manifest), but never index.html by name.
		if name := strings.TrimPrefix(r.URL.Path, "/"); name != "" && name != "index.html" && !strings.Contains(name, "/") &&
			exists(root, name) {
			rootFile(w.Header(), name)
			files.ServeHTTP(w, r)
			return
		}
		h.Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(index)
	})
}

// rootFile sets the headers of a file at the root of the build (spec 039). The manifest needs its
// own media type to be read as one. The service worker is revalidated on every visit, so a new
// release reaches the browser at once; the browser then checks it byte for byte.
func rootFile(h http.Header, name string) {
	securityHeaders(h)
	switch name {
	case "manifest.webmanifest":
		h.Set("Content-Type", "application/manifest+json")
	case "sw.js":
		h.Set("Content-Type", "text/javascript; charset=utf-8")
		h.Set("Cache-Control", "no-cache")
	}
}

func exists(fsys fs.FS, name string) bool {
	if name == "" || !fs.ValidPath(name) {
		return false
	}
	st, err := fs.Stat(fsys, name)
	return err == nil && !st.IsDir()
}
