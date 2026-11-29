// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package e2e

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

func (s *stack) yamlCall(method, path string, body []byte) (int, []byte) {
	s.t.Helper()
	req, _ := http.NewRequest(method, s.ts.URL+path, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/yaml")
	req.Header.Set("X-Epiak-CSRF", s.csrf)
	res, err := s.browser.Do(req)
	if err != nil {
		s.t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	out, _ := io.ReadAll(res.Body)
	return res.StatusCode, out
}

// TestStory5 walks the acceptance scenarios of User Story 5 (spec 001) through the API.
func TestStory5(t *testing.T) {
	s := newStack(t)
	s.call("POST", "/api/v1/targets", map[string]any{"name": "web", "url": "https://web.example.com/metrics",
		"auth": map[string]any{"kind": "bearer", "secret": "exporter-token-value"}})

	// Scenario 1: the export has the configuration, no users, no history, no secret values.
	code, raw := s.yamlCall("GET", "/api/v1/config/export", nil)
	text := string(raw)
	if code != 200 || !strings.Contains(text, "web:") || strings.Contains(text, "exporter-token-value") ||
		strings.Contains(text, "admin") || !strings.Contains(text, "secret: targets/web/auth") {
		t.Fatalf("export: %d\n%s", code, text)
	}

	// Scenario 2: importing it unchanged shows no difference.
	code, out := s.yamlCall("POST", "/api/v1/config/import/preview", raw)
	var d map[string]any
	_ = json.Unmarshal(out, &d)
	if code != 200 || len(d["added"].([]any))+len(d["changed"].([]any))+len(d["removed"].([]any)) != 0 {
		t.Fatalf("unchanged preview: %d %s", code, out)
	}

	// Scenario 3: an edit is shown, nothing changes until applied with the preview's hash.
	// Anchored on the target's indentation: the settings' heartbeat_interval_s also ends in "interval_s: 60".
	edited := []byte(strings.Replace(text, "    interval_s: 60", "    interval_s: 30", 1))
	_, out = s.yamlCall("POST", "/api/v1/config/import/preview", edited)
	_ = json.Unmarshal(out, &d)
	changed := d["changed"].([]any)
	if len(changed) != 1 || changed[0].(map[string]any)["name"] != "web" {
		t.Fatalf("edit preview: %s", out)
	}
	if tg := s.call("GET", "/api/v1/targets/web", nil); tg["interval_s"].(float64) != 60 {
		t.Errorf("the preview changed something: %v", tg["interval_s"])
	}
	hash := d["diff_hash"].(string)
	if code, out := s.yamlCall("POST", "/api/v1/config/import/apply?diff_hash=stale", edited); code != 409 {
		t.Errorf("stale hash: %d %s", code, out)
	}
	if code, out := s.yamlCall("POST", "/api/v1/config/import/apply?diff_hash="+hash, edited); code != 200 {
		t.Fatalf("apply: %d %s", code, out)
	}
	if tg := s.call("GET", "/api/v1/targets/web", nil); tg["interval_s"].(float64) != 30 {
		t.Errorf("not applied: %v", tg["interval_s"])
	}

	// A broken file changes nothing and says why.
	code, out = s.yamlCall("POST", "/api/v1/config/import/apply?diff_hash="+hash, []byte("kind: Other"))
	if code != 400 || !strings.Contains(string(out), "bad_config_file") {
		t.Errorf("broken file: %d %s", code, out)
	}
}
