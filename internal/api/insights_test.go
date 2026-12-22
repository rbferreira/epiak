// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"database/sql"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/db"
)

// TestInsights covers the route of spec 008: parameters, who may read it, the filter and the
// breakdown by label. The figures themselves are tested in internal/insights.
func TestInsights(t *testing.T) {
	e, admin, _ := liveEnv(t)
	to := e.clock.Now()
	period := func(extra string) string {
		q := url.Values{"from": {to.Add(-30 * 24 * time.Hour).Format(time.RFC3339)}, "to": {to.Format(time.RFC3339)}}
		return "/insights?" + q.Encode() + extra
	}

	// A package threshold's incident: its coded name comes back as words.
	if err := e.api.DB.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO incidents (id, root, root_name, severity, state, reason, opened_at)
			VALUES (900, 'threshold:6/abc', '@linux_unit_failed|web1|nginx.service', 'high', 'open', 'failed', ?)`, db.FormatTime(to.Add(-time.Hour)))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	r := admin.do("GET", period(""), nil)
	e.expect(r, 200, "")
	if top := r.body["overview"].(map[string]any)["top_objects"].([]any); len(top) == 0 || top[0].(map[string]any)["name"] != "The nginx service failed on the host web1" {
		t.Errorf("top objects = %v", top)
	}
	rng := r.body["range"].(map[string]any)
	if rng["granularity"] != "day" || rng["tz"] != "local" || rng["filtered"] != false || r.body["by_label"] != nil {
		t.Fatalf("range = %v, by_label = %v", rng, r.body["by_label"])
	}
	if r := admin.do("GET", period("&label=role%3Ddb&label_key=site&tz=utc"), nil); r.status != 200 ||
		r.body["range"].(map[string]any)["filtered"] != true || r.body["by_label"] == nil ||
		r.body["range"].(map[string]any)["tz"] != "utc" {
		t.Errorf("filtered: %d %v", r.status, r.body["range"])
	}

	e.expect(admin.do("GET", "/insights?from=yesterday&to=today", nil), 400, "invalid_period")
	e.expect(admin.do("GET", period("&tz=Mars/Olympus"), nil), 400, "invalid_input")
	if r := admin.do("GET", period("&tz=America%2FSao_Paulo"), nil); r.status != 200 || r.body["range"].(map[string]any)["tz"] != "America/Sao_Paulo" {
		t.Errorf("named zone: %d %v", r.status, r.body["range"])
	}
	e.expect(admin.do("GET", period("&label=nodelimiter"), nil), 400, "invalid_input")
	q := url.Values{"from": {to.Format(time.RFC3339)}, "to": {to.Add(-time.Hour).Format(time.RFC3339)}}
	e.expect(admin.do("GET", "/insights?"+q.Encode(), nil), 400, "invalid_period")
	// A range that ends in the far future, or spans centuries, would build millions of buckets.
	q = url.Values{"from": {to.Add(-time.Hour).Format(time.RFC3339)}, "to": {to.AddDate(100, 0, 0).Format(time.RFC3339)}}
	e.expect(admin.do("GET", "/insights?"+q.Encode(), nil), 400, "invalid_period")
	q = url.Values{"from": {"0001-01-01T00:00:00Z"}, "to": {to.Format(time.RFC3339)}}
	e.expect(admin.do("GET", "/insights?"+q.Encode(), nil), 400, "invalid_period")

	// Every role reads it, and so does a read token.
	e.expect(admin.do("POST", "/users", map[string]any{"username": "ana", "password": newPassword, "role": "viewer"}), 201, "")
	viewer := e.client()
	e.expect(viewer.login("ana", newPassword), 200, "")
	e.expect(viewer.do("GET", period(""), nil), 200, "")
	tok := admin.do("POST", "/tokens", map[string]any{"name": "reports", "scope": "read"})
	e.expect(tok, 201, "")
	reader := e.client()
	reader.token, _ = tok.body["value_once"].(string)
	e.expect(reader.do("GET", period(""), nil), 200, "")

	// A panel shows only the overview.
	p := admin.do("POST", "/panels", map[string]any{"name": "office TV"})
	e.expect(p, 201, "")
	link, _ := p.body["link"].(string)
	tv := e.client()
	e.expect(tv.do("POST", "/panels/claim", map[string]string{"code": link[strings.Index(link, "#")+1:]}), 204, "")
	e.expect(tv.do("GET", period(""), nil), 403, "panel_read_only")
}
