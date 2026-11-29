// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package server is Epiak's HTTP server: routing, error responses, request logging and graceful
// shutdown. Resource handlers live in other packages and register here.
package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/i18n"
)

// Server wraps an http.Server with Epiak's conventions.
type Server struct {
	log     *slog.Logger
	catalog *i18n.Catalog
	mux     *http.ServeMux
	http    *http.Server

	fallback http.Handler
}

// New returns a Server with no routes.
func New(log *slog.Logger, catalog *i18n.Catalog) *Server {
	s := &Server{log: log, catalog: catalog, mux: http.NewServeMux()}
	s.mux.Handle("/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.fallback != nil && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
			s.fallback.ServeHTTP(w, r)
			return
		}
		s.NotFound().ServeHTTP(w, r)
	}))
	s.http = &http.Server{
		Handler:           s.recover(s.logRequests(s.mux)),
		ReadHeaderTimeout: 10 * time.Second,
		// An idle keep-alive connection is closed (spec 082, E12). No ReadTimeout or WriteTimeout:
		// restores upload for long and the agents' streams and /events answer for hours; the API
		// bounds how long a small body may take instead.
		IdleTimeout: 2 * time.Minute,
		ErrorLog:    slog.NewLogLogger(log.Handler(), slog.LevelWarn),
	}
	return s
}

// Wrap puts mw around every request, outside the logging and recovery layers. Call it before
// Serve.
func (s *Server) Wrap(mw func(http.Handler) http.Handler) { s.http.Handler = mw(s.http.Handler) }

// OnShutdown registers f to run when Shutdown starts, to end long-lived responses such as the
// agents' streams, which Shutdown would otherwise wait for.
func (s *Server) OnShutdown(f func()) { s.http.RegisterOnShutdown(f) }

// Handler returns the full handler chain, for tests that serve it with httptest.
func (s *Server) Handler() http.Handler { return s.http.Handler }

// Fallback serves the GET and HEAD requests no route matches (the UI's screens, spec 004). Other
// methods still get a 404. Call it before Serve.
func (s *Server) Fallback(h http.Handler) { s.fallback = h }

// NotFound answers like an unknown route: a 404 with code not_found.
func (s *Server) NotFound() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.WriteError(w, r, Errorf(http.StatusNotFound, "not_found", nil))
	})
}

// Handle registers h for a ServeMux pattern such as "GET /api/v1/me".
func (s *Server) Handle(pattern string, h http.Handler) { s.mux.Handle(pattern, h) }

// HealthPath is where `epiak healthcheck` and any other probe ask whether the server works.
const HealthPath = "/healthz"

// Health serves GET HealthPath with no authentication: 200 and "ok" when check returns nil, 503
// and the error's text otherwise, so check must return words fit for anyone, never a secret or a
// path. A healthy answer is left out of the request log: a container asks every 30 seconds.
func (s *Server) Health(check func(context.Context) error) {
	s.mux.Handle("GET "+HealthPath, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		if err := check(ctx); err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = fmt.Fprintln(w, err)
			return
		}
		_, _ = fmt.Fprintln(w, "ok")
	}))
}

// Serve accepts connections on ln until Shutdown is called.
func (s *Server) Serve(ln net.Listener) error {
	if err := s.http.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("server: %w", err)
	}
	return nil
}

// Shutdown stops accepting connections and waits for in-flight requests until ctx ends.
func (s *Server) Shutdown(ctx context.Context) error {
	if err := s.http.Shutdown(ctx); err != nil {
		return fmt.Errorf("server: shutdown: %w", err)
	}
	return nil
}

// statusRecorder remembers the status a handler wrote, for the request log.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(status int) {
	r.status = status
	r.ResponseWriter.WriteHeader(status)
}

// Unwrap lets http.ResponseController reach the underlying writer.
func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

func (s *Server) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		if r.URL.Path == HealthPath && rec.status == http.StatusOK {
			return // probes that pass say nothing; a failing one is logged like any request
		}
		s.log.InfoContext(r.Context(), "request",
			"method", r.Method, "path", loggedPath(r.URL.Path), "status", rec.status,
			"duration_ms", time.Since(start).Milliseconds(), "remote", r.RemoteAddr)
	})
}

// hstsMaxAge is 7 days, without includeSubDomains: the other names of the domain are not Epiak's.
// Short on purpose (review finding 7): a browser that noted it refuses a certificate warning for
// that name until it expires, and an installation that goes back to a self-signed certificate (a
// new data directory, a moved server) would otherwise be out of reach for half a year. A browser
// that uses Epiak renews it at every answer.
const hstsMaxAge = "max-age=604800"

// HSTS tells browsers to come back only over HTTPS while trusted says the certificate is one an
// administrator installed (spec 082, E12). Never with the self-signed certificate: a browser that
// noted HSTS could no longer be told to accept it. Only on TLS connections, so never in
// --insecure-http mode, where the reverse proxy decides.
func HSTS(trusted func() bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.TLS != nil && trusted() {
				w.Header().Set("Strict-Transport-Security", hstsMaxAge)
			}
			next.ServeHTTP(w, r)
		})
	}
}

// statusPagePaths are where a public status page is read, by the API and by the page the browser
// opens; the rest of the path is its secret link.
var statusPagePaths = []string{"/api/v1/public/status/", "/status/"}

// loggedPath is a request's path as the log keeps it: a status page's link is a secret (only its
// hash is stored), and logs leave the machine, so none of it is written (spec 082).
func loggedPath(p string) string {
	for _, prefix := range statusPagePaths {
		if slug, ok := strings.CutPrefix(p, prefix); ok && slug != "" {
			return prefix + "…"
		}
	}
	return p
}

// recover turns a handler panic into a logged 500 instead of a dropped connection.
func (s *Server) recover(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				if err, ok := v.(error); ok && errors.Is(err, http.ErrAbortHandler) {
					panic(v) // the handler asked to abort the connection; keep that behavior
				}
				s.WriteError(w, r, fmt.Errorf("panic: %v", v))
			}
		}()
		next.ServeHTTP(w, r)
	})
}

type languageKey struct{}

// WithLanguage stores the authenticated user's language setting in ctx, for WriteError.
func WithLanguage(ctx context.Context, lang string) context.Context {
	return context.WithValue(ctx, languageKey{}, lang)
}

// LanguageFrom returns the language stored by WithLanguage, or "".
func LanguageFrom(ctx context.Context) string {
	lang, _ := ctx.Value(languageKey{}).(string)
	return lang
}
