// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/incident"
	"github.com/rbferreira/epiak/internal/inventory"
)

// BenchmarkOverview measures GET /overview at the standard profile: 500 hosts with 4 checks each
// besides their ping (ADR-0011: 300 ms at the 95th percentile, on the profile's machine).
func BenchmarkOverview(b *testing.B) {
	e := newEnv(b, "")
	ctx := context.Background()
	for n := range 500 {
		name := fmt.Sprintf("host-%03d", n)
		if _, err := e.api.Inventory.CreateHost(ctx, inventory.Host{Name: name, Address: "192.0.2.10",
			Labels: map[string]string{"site": fmt.Sprint(n % 5)}}, true); err != nil {
			b.Fatal(err)
		}
		for _, c := range []string{"a", "b", "c", "d"} {
			if _, err := e.api.Inventory.CreateCheck(ctx, inventory.Check{Host: name, Name: c, Type: "tcp",
				Params: inventory.Params{Address: "192.0.2.10", Port: 22}, IntervalS: 30, TimeoutS: 10, ConfirmS: 60,
				Severity: "high", Enabled: true}, ""); err != nil {
				b.Fatal(err)
			}
		}
	}
	nodes, err := e.api.Inventory.Nodes(ctx)
	if err != nil {
		b.Fatal(err)
	}
	eng := e.api.Engine.(*incident.Engine)
	if err := eng.Reload(ctx, nodes, incident.DefaultSettings); err != nil {
		b.Fatal(err)
	}
	for _, n := range nodes {
		eng.Report(n.Key, false, "", e.clock.Now())
	}
	admin := e.client()
	if r := admin.login(auth.DefaultAdminName, e.oneTime); r.status != 200 {
		b.Fatal(r.status)
	}
	if r := admin.do("POST", "/auth/password", map[string]string{"current_password": e.oneTime, "new_password": newPassword}); r.status != 200 {
		b.Fatal(r.status)
	}
	u, _ := url.Parse(e.ts.URL)
	cookies := admin.http.Jar.Cookies(u)
	h := e.api.Server.Handler()
	b.ResetTimer()
	for b.Loop() {
		req := httptest.NewRequest(http.MethodGet, Prefix+"/overview", nil)
		req.Header.Set("Accept-Encoding", "gzip")
		for _, c := range cookies {
			req.AddCookie(c)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			b.Fatalf("overview: %d %s", rec.Code, rec.Body.String())
		}
	}
}
