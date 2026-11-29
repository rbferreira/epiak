// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package server

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/rbferreira/epiak/internal/i18n"
)

func newTestServer(t *testing.T) (*Server, *bytes.Buffer) {
	t.Helper()
	cat, err := i18n.Load(fstest.MapFS{
		"en.json":    {Data: []byte(`{"internal_error": "Server error.", "not_found": "Not found.", "bad_range": "Use {min} to {max}."}`)},
		"pt-BR.json": {Data: []byte(`{"internal_error": "Erro no servidor.", "not_found": "Não encontrado.", "bad_range": "Use de {min} a {max}."}`)},
	})
	if err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	return New(NewLogger(&logs, slog.LevelInfo), cat), &logs
}

func decode(t *testing.T, rec *httptest.ResponseRecorder) errorBody {
	t.Helper()
	var body errorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("body %q: %v", rec.Body.String(), err)
	}
	return body
}

func TestErrorIsTranslated(t *testing.T) {
	s, _ := newTestServer(t)
	s.Handle("GET /x", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.WriteError(w, r, Errorf(http.StatusBadRequest, "bad_range", map[string]any{"min": 1, "max": 90}))
	}))
	for lang, want := range map[string]string{"pt-BR": "Use de 1 a 90.", "en": "Use 1 to 90."} {
		req := httptest.NewRequest("GET", "/x", nil)
		req.Header.Set("Accept-Language", lang)
		rec := httptest.NewRecorder()
		s.http.Handler.ServeHTTP(rec, req)
		body := decode(t, rec)
		if rec.Code != http.StatusBadRequest || body.Code != "bad_range" || body.Message != want {
			t.Errorf("%s: status %d, body %+v", lang, rec.Code, body)
		}
	}
}

func TestInternalErrorsAreHidden(t *testing.T) {
	s, logs := newTestServer(t)
	s.Handle("GET /fail", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.WriteError(w, r, errors.New("disk on fire at /var/lib/epiak"))
	}))
	s.Handle("GET /panic", http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic("boom")
	}))
	for _, path := range []string{"/fail", "/panic"} {
		rec := httptest.NewRecorder()
		s.http.Handler.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		body := decode(t, rec)
		if rec.Code != http.StatusInternalServerError || body.Code != "internal_error" {
			t.Errorf("%s: status %d, body %+v", path, rec.Code, body)
		}
		if strings.Contains(rec.Body.String(), "fire") || strings.Contains(rec.Body.String(), "boom") {
			t.Errorf("%s: internal detail leaked: %s", path, rec.Body.String())
		}
	}
	if !strings.Contains(logs.String(), "disk on fire") {
		t.Error("the internal error was not logged")
	}
}

func TestUnknownRouteIs404(t *testing.T) {
	s, logs := newTestServer(t)
	rec := httptest.NewRecorder()
	s.http.Handler.ServeHTTP(rec, httptest.NewRequest("GET", "/nope", nil))
	if body := decode(t, rec); rec.Code != http.StatusNotFound || body.Code != "not_found" {
		t.Fatalf("status %d, body %+v", rec.Code, body)
	}
	if !strings.Contains(logs.String(), `"status":404`) {
		t.Errorf("request log lacks the status: %s", logs.String())
	}
}

func TestLoggerRedactsSecrets(t *testing.T) {
	var buf bytes.Buffer
	log := NewLogger(&buf, slog.LevelInfo)
	log.Info("login", "username", "ana", "password", "hunter2hunter2",
		slog.Group("target", "auth_secret", "s3cr3t", "url", "https://exporter.example.com"),
		"Authorization", "Bearer epk_abc", "api_token", "epk_xyz")
	out := buf.String()
	for _, leaked := range []string{"hunter2", "s3cr3t", "epk_abc", "epk_xyz"} {
		if strings.Contains(out, leaked) {
			t.Errorf("log contains %q: %s", leaked, out)
		}
	}
	for _, kept := range []string{"ana", "https://exporter.example.com"} {
		if !strings.Contains(out, kept) {
			t.Errorf("log lost %q: %s", kept, out)
		}
	}
}

// TestWriteJSONGzip: compressed only for a client that asks for it.
func TestWriteJSONGzip(t *testing.T) {
	for _, tc := range []struct {
		accept string
		gzip   bool
	}{{"gzip, deflate, br", true}, {"br;q=1, gzip;q=0", false}, {"", false}} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/x", nil)
		req.Header.Set("Accept-Encoding", tc.accept)
		WriteJSONGzip(rec, req, http.StatusOK, map[string]int{"n": 1})
		body := rec.Body.Bytes()
		if tc.gzip {
			zr, err := gzip.NewReader(bytes.NewReader(body))
			if err != nil {
				t.Fatalf("%q: %v", tc.accept, err)
			}
			body, _ = io.ReadAll(zr)
		}
		if (rec.Header().Get("Content-Encoding") == "gzip") != tc.gzip || strings.TrimSpace(string(body)) != `{"n":1}` {
			t.Errorf("%q: encoding %q body %q", tc.accept, rec.Header().Get("Content-Encoding"), body)
		}
	}
}

// TestWordParameterIsTranslatedInTheMessageOnly: a parameter that is a message of the catalogs
// reads in the reader's language inside the message, while params keeps the stable code.
func TestWordParameterIsTranslatedInTheMessageOnly(t *testing.T) {
	cat, err := i18n.Load(fstest.MapFS{
		"en.json":    {Data: []byte(`{"internal_error": "x", "failed": "It failed ({why}).", "why_slow": "too slow"}`)},
		"pt-BR.json": {Data: []byte(`{"internal_error": "x", "failed": "Falhou ({why}).", "why_slow": "lento demais"}`)},
	})
	if err != nil {
		t.Fatal(err)
	}
	s := New(NewLogger(io.Discard, slog.LevelInfo), cat)
	s.Handle("GET /x", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.WriteError(w, r, Errorf(http.StatusBadGateway, "failed", map[string]any{"reason": "slow", "why": Word("why_slow")}))
	}))
	s.Handle("GET /y", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.WriteError(w, r, Errorf(http.StatusBadGateway, "failed", map[string]any{"why": Word("why_unknown")}))
	}))
	for lang, want := range map[string]string{"pt-BR": "Falhou (lento demais).", "en": "It failed (too slow)."} {
		req := httptest.NewRequest("GET", "/x", nil)
		req.Header.Set("Accept-Language", lang)
		rec := httptest.NewRecorder()
		s.http.Handler.ServeHTTP(rec, req)
		body := decode(t, rec)
		if body.Message != want || body.Params["reason"] != "slow" || body.Params["why"] != "why_slow" {
			t.Errorf("%s: %+v", lang, body)
		}
	}
	rec := httptest.NewRecorder()
	s.http.Handler.ServeHTTP(rec, httptest.NewRequest("GET", "/y", nil))
	if got := decode(t, rec).Message; got != "It failed (why_unknown)." { // visible, never blank
		t.Errorf("unknown word: %q", got)
	}
}

func TestHealth(t *testing.T) {
	s, logs := newTestServer(t)
	var fail error
	s.Health(func(context.Context) error { return fail })
	ask := func() *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, httptest.NewRequest("GET", HealthPath, nil))
		return rec
	}
	if rec := ask(); rec.Code != http.StatusOK || rec.Body.String() != "ok\n" {
		t.Errorf("healthy: %d %q, want 200 \"ok\"", rec.Code, rec.Body.String())
	}
	if strings.Contains(logs.String(), HealthPath) {
		t.Errorf("a passing probe is not logged: %s", logs.String())
	}
	fail = errors.New("the incident engine has not run for 30 s")
	rec := ask()
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "incident engine") {
		t.Errorf("unhealthy: %d %q, want 503 and the reason", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", rec.Header().Get("Cache-Control"))
	}
	if !strings.Contains(logs.String(), HealthPath) {
		t.Error("a failing probe is logged like any request")
	}
}
