// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rbferreira/epiak/internal/server"
)

func TestHealthURL(t *testing.T) {
	for _, c := range []struct {
		listen string
		plain  bool
		want   string
	}{
		{":8443", false, "https://127.0.0.1:8443/healthz"},
		{"0.0.0.0:9000", false, "https://127.0.0.1:9000/healthz"},
		{"192.0.2.7:8443", true, "http://192.0.2.7:8443/healthz"},
		{"[::]:8443", false, "https://127.0.0.1:8443/healthz"},
	} {
		if got := healthURL(c.listen, c.plain); got != c.want {
			t.Errorf("healthURL(%q, %v) = %q, want %q", c.listen, c.plain, got, c.want)
		}
	}
}

func TestHealthcheck(t *testing.T) {
	status, reason := http.StatusOK, "ok"
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != server.HealthPath {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(status)
		_, _ = fmt.Fprintln(w, reason)
	}))
	defer srv.Close()
	cfg := config{listen: strings.TrimPrefix(srv.URL, "https://")}
	if err := healthcheck(cfg); err != nil {
		t.Errorf("a server whose health path answers 200 is healthy: %v", err)
	}
	status, reason = http.StatusServiceUnavailable, "the incident engine has not run in the last 30 seconds"
	if err := healthcheck(cfg); err == nil || !strings.Contains(err.Error(), "incident engine") {
		t.Errorf("a 503 is not healthy, and its reason is passed on: %v", err)
	}
	status = http.StatusUnauthorized // a server that answers, but not "I work", is not healthy
	if err := healthcheck(cfg); err == nil {
		t.Error("a 401 is not healthy")
	}
	srv.Close()
	if err := healthcheck(cfg); err == nil {
		t.Error("no server is not healthy")
	}
}
