// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"net/http/httptest"
	"testing"

	"github.com/rbferreira/epiak/internal/auth"
)

// A change that was committed is audited even when the client has left meanwhile.
func TestAuditEntryIsWrittenWhenTheClientLeft(t *testing.T) {
	e := newEnv(t, newPassword)
	ctx, leave := context.WithCancel(context.Background())
	leave()
	req := httptest.NewRequest("POST", "/api/v1/hosts", nil)
	e.api.record(ctx, req, auth.Principal{User: auth.User{ID: 1, Username: "admin"}}, "host.delete", "host:web1", nil)
	e.api.recordLoginFailure(req.WithContext(ctx), "admin", auth.ErrInvalidCredentials)
	var n int
	if err := e.api.DB.Read().QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action IN ('host.delete', 'login.failed')`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Errorf("%d of 2 entries written", n)
	}
}
