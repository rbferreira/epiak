// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package promapi

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/rbferreira/epiak/internal/auth"
)

// A session that must still set up two-factor reaches only the set-up routes (spec 089, FR-010):
// the metrics answer 403 until it has.
func TestSessionThatMustSetUpTwoFactorReadsNothing(t *testing.T) {
	api := &API{Log: slog.New(slog.DiscardHandler),
		Authenticate: func(*http.Request) (auth.Principal, error) {
			return auth.Principal{User: auth.User{Role: auth.RoleViewer}, Scope: auth.ScopeRead, MustSetUp: true}, nil
		},
	}
	mux := http.NewServeMux()
	api.Register(mux.Handle)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", Prefix+"/api/v1/query?query=up", nil))
	if rec.Code != http.StatusForbidden {
		t.Errorf("status %d: %s", rec.Code, rec.Body)
	}
}
