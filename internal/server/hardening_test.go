// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package server

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestStatusPageLinkIsNotLogged (spec 082, E11): a status page's link is its secret, so the request
// log keeps none of it, whether the API or the browser's page was asked, and whatever its length.
func TestStatusPageLinkIsNotLogged(t *testing.T) {
	for in, want := range map[string]string{
		"/api/v1/public/status/s3cr3t-slug-value": "/api/v1/public/status/…",
		"/api/v1/public/status/abc":               "/api/v1/public/status/…",
		"/api/v1/public/status":                   "/api/v1/public/status",
		"/status/s3cr3t-slug-value":               "/status/…",
		"/status":                                 "/status",
		"/api/v1/hosts/web1":                      "/api/v1/hosts/web1",
	} {
		if got := loggedPath(in); got != want {
			t.Errorf("%s: %q, want %q", in, got, want)
		}
	}
}

// TestHSTSOnlyOnTrustedTLS (spec 082, E12): the header is sent over TLS with an installed
// certificate, never with the self-signed one, never over plain HTTP.
func TestHSTSOnlyOnTrustedTLS(t *testing.T) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {})
	for name, tc := range map[string]struct {
		tls, trusted bool
		want         string
	}{
		"installed certificate":   {true, true, hstsMaxAge},
		"self-signed certificate": {true, false, ""},
		"plain HTTP behind proxy": {false, true, ""},
	} {
		r := httptest.NewRequest("GET", "/", nil)
		if tc.tls {
			r.TLS = &tls.ConnectionState{}
		}
		w := httptest.NewRecorder()
		HSTS(func() bool { return tc.trusted })(ok).ServeHTTP(w, r)
		if got := w.Header().Get("Strict-Transport-Security"); got != tc.want {
			t.Errorf("%s: %q", name, got)
		}
	}
}
