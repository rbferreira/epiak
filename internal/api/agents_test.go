// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// TestInstallCommand: the command names the server, a fresh token and the certificate's pin, and
// is refused, naming the files, while the server has no agent binaries (spec 003, FR-001).
func TestInstallCommand(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	e.expect(a.do("POST", "/hosts", map[string]any{"name": "web1", "address": "192.0.2.10"}), 201, "")
	e.expect(a.do("GET", "/hosts/web1/agent", nil), 404, "no_agent")
	e.expect(a.do("POST", "/hosts/nope/agent/install", nil), 404, "not_found")

	r := a.do("POST", "/hosts/web1/agent/install", nil)
	e.expect(r, 409, "agent_binaries_missing")
	if msg, _ := r.body["message"].(string); !strings.Contains(msg, "epiak-agent-linux-arm64") {
		t.Errorf("message does not name the files: %q", msg)
	}

	dir := e.api.AgentDist.Dir
	for _, arch := range []string{"amd64", "arm64"} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "epiak-agent-linux-"+arch), []byte("agent "+arch), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	r = a.do("POST", "/hosts/web1/agent/install", nil)
	e.expect(r, 201, "")
	cmd, _ := r.body["command"].(string)
	pin := e.api.Certs.Info().PublicKeyPin
	host := strings.TrimPrefix(e.ts.URL, "https://")
	want := regexp.MustCompile(`^curl -fsSLk --pinnedpubkey '` + regexp.QuoteMeta(pin) + `' https://` + regexp.QuoteMeta(host) +
		`/install\.sh \| EPIAK_URL=https://` + regexp.QuoteMeta(host) + ` EPIAK_TOKEN=[A-Za-z0-9_-]{43} EPIAK_PIN='` +
		regexp.QuoteMeta(pin) + `' sh$`)
	if !want.MatchString(cmd) {
		t.Errorf("command %q", cmd)
	}
	exp, err := time.Parse(time.RFC3339Nano, r.body["expires_at"].(string))
	if err != nil || exp.Sub(e.clock.Now()) != time.Hour {
		t.Errorf("expires_at %v %v", r.body["expires_at"], err)
	}
	if again := a.do("POST", "/hosts/web1/agent/install", nil); again.body["command"] == cmd {
		t.Error("two install commands share a token")
	}
	e.expect(a.do("GET", "/agents", nil), 200, "")
	entries := a.do("GET", "/audit?action=agent.install_command", nil)
	if len(entries.list) != 2 {
		t.Errorf("audit entries: %v", entries.list)
	}
}

// TestInstallCommandAddress: the command's address is the agent address, else the public address,
// else the request's host; a link for people keeps the public address (spec 011, FR-002, FR-004).
func TestInstallCommandAddress(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	e.expect(a.do("POST", "/hosts", map[string]any{"name": "web1", "address": "192.0.2.10"}), 201, "")
	dir := e.api.AgentDist.Dir
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, arch := range []string{"amd64", "arm64"} {
		if err := os.WriteFile(filepath.Join(dir, "epiak-agent-linux-"+arch), []byte("agent "+arch), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	base := func() string {
		t.Helper()
		r := a.do("POST", "/hosts/web1/agent/install", nil)
		e.expect(r, 201, "")
		cmd, _ := r.body["command"].(string)
		m := regexp.MustCompile(`' (\S+)/install\.sh \| EPIAK_URL=(\S+) `).FindStringSubmatch(cmd)
		if m == nil || m[1] != m[2] {
			t.Fatalf("command %q", cmd)
		}
		return m[1]
	}
	patch := func(body map[string]any) resp {
		t.Helper()
		return a.do("PATCH", "/settings", body, "If-Match", versionOf(a.do("GET", "/settings", nil)))
	}

	if got, want := base(), e.ts.URL; got != want {
		t.Errorf("neither set: %s, want %s", got, want)
	}
	e.expect(patch(map[string]any{"public_url": "https://epiak.example.com/"}), 200, "")
	if got := base(); got != "https://epiak.example.com" {
		t.Errorf("public address only: %s", got)
	}
	e.expect(patch(map[string]any{"agent_url": "https://10.0.0.5:8443/"}), 200, "")
	if got := base(); got != "https://10.0.0.5:8443" {
		t.Errorf("agent address set: %s", got)
	}
	panel := a.do("POST", "/panels", map[string]any{"name": "office TV"})
	if link, _ := panel.body["link"].(string); !strings.HasPrefix(link, "https://epiak.example.com/panel#") {
		t.Errorf("a panel link left the public address: %q", link)
	}
	e.expect(patch(map[string]any{"agent_url": "http://10.0.0.5:8443"}), 400, "")
	if s, _ := e.api.Settings.Get(context.Background()); s.PublicURL != "https://epiak.example.com/" || s.AgentURL != "https://10.0.0.5:8443/" {
		t.Errorf("settings after a refused value: %q %q", s.PublicURL, s.AgentURL)
	}
}

// TestRunActionPermissions: running an action needs an operator; a viewer is refused; an unknown
// name is refused and recorded (FR-014, FR-015).
func TestRunActionPermissions(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	e.expect(a.do("POST", "/hosts", map[string]any{"name": "web1", "address": "192.0.2.10"}), 201, "")
	err := e.api.DB.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO agent_actions (host_id, name, timeout_s, file)
			VALUES ((SELECT id FROM hosts WHERE name = 'web1'), 'hello', 5, '/etc/epiak/actions.d/web.yaml')`)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	e.expect(a.do("POST", "/users", map[string]any{"username": "ana", "password": newPassword, "role": "viewer"}), 201, "")
	e.expect(a.do("POST", "/users", map[string]any{"username": "op", "password": newPassword, "role": "operator"}), 201, "")
	viewer, op := e.client(), e.client()
	e.expect(viewer.login("ana", newPassword), 200, "")
	e.expect(op.login("op", newPassword), 200, "")

	e.expect(viewer.do("POST", "/hosts/web1/actions/hello/run", nil), 403, "forbidden")
	r := op.do("POST", "/hosts/web1/actions/hello/run", nil)
	e.expect(r, 202, "")
	if r.body["state"] != "agent_offline" || r.body["requested_by"] != "op" {
		t.Errorf("run %v", r.body)
	}
	e.expect(op.do("POST", "/hosts/web1/actions/nope/run", nil), 404, "unknown_action")
	e.expect(viewer.do("GET", "/hosts/web1/actions", nil), 200, "")
	e.expect(viewer.do("GET", "/action-runs/"+fmt.Sprint(int64(r.body["id"].(float64))), nil), 200, "")
	if runs := viewer.do("GET", "/action-runs?host=web1", nil); len(runs.list) != 1 {
		t.Errorf("runs %v", runs.list)
	}
	for action, n := range map[string]int{"action.run": 1, "action.refused": 1} {
		if got := a.do("GET", "/audit?action="+action, nil); len(got.list) != n {
			t.Errorf("%s audit entries: %v", action, got.list)
		}
	}
}

// TestRunDiagnostic (spec 045): the same permission as running an action; a name or unit the
// catalog does not allow is refused and recorded; an agent that is not connected gets a run that
// ends as agent_offline.
func TestRunDiagnostic(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	e.expect(a.do("POST", "/hosts", map[string]any{"name": "web1", "address": "192.0.2.10"}), 201, "")
	e.expect(a.do("POST", "/users", map[string]any{"username": "ana", "password": newPassword, "role": "viewer"}), 201, "")
	e.expect(a.do("POST", "/users", map[string]any{"username": "op", "password": newPassword, "role": "operator"}), 201, "")
	viewer, op := e.client(), e.client()
	e.expect(viewer.login("ana", newPassword), 200, "")
	e.expect(op.login("op", newPassword), 200, "")

	e.expect(viewer.do("POST", "/hosts/web1/diagnostics/disk/run", nil), 403, "forbidden")
	e.expect(op.do("POST", "/hosts/web1/diagnostics/reboot/run", nil), 400, "bad_diagnostic")
	e.expect(op.do("POST", "/hosts/web1/diagnostics/service/run", map[string]any{"param": "--vacuum-size=1M"}), 400, "bad_diagnostic")
	e.expect(op.do("POST", "/hosts/web1/diagnostics/service/run", nil), 400, "bad_diagnostic")
	e.expect(op.do("POST", "/hosts/nope/diagnostics/disk/run", nil), 404, "not_found")
	e.expect(op.do("POST", "/hosts/web1/diagnostics/disk/run", map[string]any{"incident": 999}), 404, "not_found")
	r := op.do("POST", "/hosts/web1/diagnostics/service/run", map[string]any{"param": "nginx.service"})
	e.expect(r, 202, "")
	if r.body["state"] != "agent_offline" || r.body["requested_by"] != "op" || r.body["action"] != "diagnose:service:nginx.service" {
		t.Errorf("run %v", r.body)
	}
	e.expect(op.do("POST", "/hosts/web1/diagnostics/disk/run", nil), 202, "")
	for action, n := range map[string]int{"diagnostic.run": 2, "diagnostic.refused": 3} {
		if got := a.do("GET", "/audit?action="+action, nil); len(got.list) != n {
			t.Errorf("%s audit entries: %v", action, got.list)
		}
	}
}
