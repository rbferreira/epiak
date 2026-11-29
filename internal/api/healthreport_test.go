// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"strconv"
	"testing"
)

func TestHealthReportSettings(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)

	e.expect(a.do("POST", "/users", map[string]any{"username": "op", "password": newPassword, "role": "operator"}), 201, "")
	op := e.client()
	e.expect(op.login("op", newPassword), 200, "")
	e.expect(op.do("GET", "/settings/health-report", nil), 403, "forbidden")
	e.expect(op.do("POST", "/health-reports", map[string]any{"kind": "report"}), 403, "forbidden")

	// Off by default, weekly on Monday at 08:00 when switched on.
	r := a.do("GET", "/settings/health-report", nil)
	e.expect(r, 200, "")
	rep := r.body["report"].(map[string]any)
	if rep["enabled"] != false || rep["period"] != "weekly" || r.body["checkup"].(map[string]any)["enabled"] != false {
		t.Fatalf("defaults: %s", r.raw)
	}
	version := versionOf(r)

	body := map[string]any{
		"report":  map[string]any{"enabled": true, "period": "weekly", "time": "07:30", "weekday": 1, "month_day": 1, "channel": "", "exclude_hosts": []string{"lab"}, "exclude_labels": []string{"env=test"}, "include_checkup": true},
		"checkup": map[string]any{"enabled": true, "time": "08:00", "channel": ""},
	}
	e.expect(a.do("PUT", "/settings/health-report", body), 428, "if_match_required")
	// A channel that does not exist, a time that is not one, a label with no key.
	body["report"].(map[string]any)["channel"] = "nowhere"
	r = a.do("PUT", "/settings/health-report", body, "If-Match", version)
	e.expect(r, 400, "hr_unknown_channel")
	if r.body["params"].(map[string]any)["field"] != "report.channel" {
		t.Errorf("field: %v", r.body["params"])
	}
	body["report"].(map[string]any)["channel"] = ""
	body["report"].(map[string]any)["time"] = "7:30"
	e.expect(a.do("PUT", "/settings/health-report", body, "If-Match", version), 400, "hr_invalid_time")
	body["report"].(map[string]any)["time"] = "07:30"
	body["report"].(map[string]any)["exclude_labels"] = []string{"nokey"}
	e.expect(a.do("PUT", "/settings/health-report", body, "If-Match", version), 400, "hr_invalid_label")
	body["report"].(map[string]any)["exclude_labels"] = []string{"env=test"}

	r = a.do("PUT", "/settings/health-report", body, "If-Match", version)
	e.expect(r, 200, "")
	if r.body["report"].(map[string]any)["time"] != "07:30" || versionOf(r) == version {
		t.Fatalf("saved: %s", r.raw)
	}
	e.expect(a.do("PUT", "/settings/health-report", body, "If-Match", version), 409, "version_conflict")
	if got := a.do("GET", "/audit?action=settings.health_report", nil); len(got.list) != 1 {
		t.Errorf("audit entries: %s", got.raw)
	}
}

func TestHealthReportPages(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	e.expect(a.do("POST", "/users", map[string]any{"username": "viewer", "password": newPassword, "role": "viewer"}), 201, "")
	v := e.client()
	e.expect(v.login("viewer", newPassword), 200, "")

	e.expect(a.do("POST", "/health-reports", map[string]any{"kind": "weekly"}), 400, "invalid_choice")
	r := a.do("POST", "/health-reports", map[string]any{"kind": "report"})
	e.expect(r, 201, "")
	id := int64(r.body["id"].(float64))
	if r.body["manual"] != true || r.body["sent_to"] != "" || r.body["content"].(map[string]any)["report"] == nil {
		t.Fatalf("built: %s", r.raw)
	}
	e.expect(a.do("POST", "/health-reports", map[string]any{"kind": "checkup"}), 201, "")
	if got := a.do("GET", "/audit?action=health_report.build", nil); len(got.list) != 2 {
		t.Errorf("audit entries: %s", got.raw)
	}

	// Everyone signed in reads them.
	list := v.do("GET", "/health-reports", nil)
	e.expect(list, 200, "")
	if len(list.list) != 2 {
		t.Fatalf("list: %s", list.raw)
	}
	if only := v.do("GET", "/health-reports?kind=checkup", nil); len(only.list) != 1 {
		t.Errorf("by kind: %s", only.raw)
	}
	e.expect(v.do("GET", "/health-reports?kind=daily", nil), 400, "invalid_choice")
	one := v.do("GET", "/health-reports/"+strconv.FormatInt(id, 10), nil)
	e.expect(one, 200, "")
	if one.body["kind"] != "report" || one.body["content"] == nil {
		t.Errorf("one: %s", one.raw)
	}
	e.expect(v.do("GET", "/health-reports/9999", nil), 404, "report_not_found")
	e.expect(v.do("POST", "/health-reports", map[string]any{"kind": "report"}), 403, "forbidden")
}
