// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package e2e

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/backup"
	"github.com/rbferreira/epiak/internal/db"
)

// restoreForm builds the multipart body of POST /restore: the password first, then the file.
func restoreForm(t *testing.T, password string, file []byte, confirm bool) (*bytes.Buffer, string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("password", password)
	if confirm {
		_ = mw.WriteField("confirm", "true")
	}
	fw, _ := mw.CreateFormFile("file", "backup"+backup.Extension)
	_, _ = fw.Write(file)
	_ = mw.Close()
	return &buf, mw.FormDataContentType()
}

func (s *stack) postRestore(password string, file []byte, confirm bool) (int, map[string]any) {
	s.t.Helper()
	body, ct := restoreForm(s.t, password, file, confirm)
	req, _ := http.NewRequest("POST", s.ts.URL+"/api/v1/restore", body)
	req.Header.Set("Content-Type", ct)
	req.Header.Set("X-Epiak-CSRF", s.csrf)
	res, err := s.browser.Do(req)
	if err != nil {
		s.t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	out := map[string]any{}
	_ = decodeJSON(res.Body, &out)
	return res.StatusCode, out
}

// TestStory4 walks the acceptance scenarios of User Story 4 (spec 001) through the API.
func TestStory4(t *testing.T) {
	src := newStack(t)
	src.call("POST", "/api/v1/targets", map[string]any{"name": "migrated", "url": "http://192.0.2.10:9100/metrics"})

	// Scenario 2: the estimate comes first, then a manual backup with a password.
	est := src.call("POST", "/api/v1/backups/estimate", map[string]any{"parts": []string{"config", "history"}})
	if est["estimated_bytes"].(float64) <= 0 {
		t.Errorf("estimate: %v", est)
	}
	// Scenario 3: no password, no backup.
	if code, r := src.raw(src.browser, "POST", "/api/v1/backups", map[string]any{"parts": []string{"config"}}, "X-Epiak-CSRF", src.csrf); code != 400 || r["code"] != "password_too_short" {
		t.Errorf("backup without a password: %d %v", code, r)
	}
	job := src.call("POST", "/api/v1/backups", map[string]any{"parts": []string{"config", "history"}, "password": backupPassword})
	id := itoa(int(job["id"].(float64)))
	deadline := time.Now().Add(10 * time.Second)
	for job["state"] != "done" {
		if time.Now().After(deadline) {
			t.Fatalf("backup did not finish: %v", job)
		}
		time.Sleep(20 * time.Millisecond)
		job = src.call("GET", "/api/v1/backups/"+id, nil)
	}
	req, _ := http.NewRequest("GET", src.ts.URL+"/api/v1/backups/"+id+"/download", nil)
	res, err := src.browser.Do(req)
	if err != nil || res.StatusCode != 200 {
		t.Fatalf("download: %v %v", res.StatusCode, err)
	}
	file, _ := io.ReadAll(res.Body)
	_ = res.Body.Close()

	// Scenario 4: a fresh installation restores it once its administrator has a real password:
	// with the one-time password alone, a restore is refused (spec 082, SC-002).
	dst := startStack(t, "")
	r := dst.call("POST", "/api/v1/auth/login", map[string]string{"username": "admin", "password": dst.oneTime})
	dst.csrf, _ = r["csrf_token"].(string)
	if code, r := dst.postRestore(backupPassword, file, true); code != 403 || r["code"] != "password_change_required" {
		t.Fatalf("restore before the password change: %d %v", code, r)
	}
	r = dst.call("POST", "/api/v1/auth/password", map[string]string{"current_password": dst.oneTime, "new_password": adminPassword})
	if c, ok := r["csrf_token"].(string); ok && c != "" {
		dst.csrf = c
	}

	// Scenario 5: a wrong password or a damaged file changes nothing.
	if code, r := dst.postRestore("not-the-password", file, true); code != 400 || r["code"] != "backup_wrong_password" {
		t.Errorf("wrong password: %d %v", code, r)
	}
	if code, r := dst.postRestore(backupPassword, file[:len(file)/2], true); code != 400 || r["code"] != "backup_damaged" {
		t.Errorf("damaged file: %d %v", code, r)
	}
	if dst.restarts.Load() != 0 {
		t.Fatal("a refused restore restarted the server")
	}
	code, r := dst.postRestore(backupPassword, file, true)
	if code != 202 || r["restarting"] != true || !dst.waitRestarts(1) {
		t.Fatalf("restore on a fresh install: %d %v restarts=%d", code, r, dst.restarts.Load())
	}
	// What the restart does: swap the staged files in, then open them.
	applied, err := backup.ApplyPending(context.Background(), dst.dir, time.Now(), slog.New(slog.DiscardHandler))
	if err != nil || !applied {
		t.Fatalf("apply: %v %v", applied, err)
	}
	conn, _ := db.OpenFile(filepath.Join(dst.dir, "epiak.db"))
	defer func() { _ = conn.Close() }()
	var name string
	if err := conn.QueryRow(`SELECT name FROM targets`).Scan(&name); err != nil || name != "migrated" {
		t.Errorf("restored target: %q %v", name, err)
	}

	// On an installation already set up, a restore needs confirmation.
	if code, r := src.postRestore(backupPassword, file, false); code != 400 || r["code"] != "confirm_required" {
		t.Errorf("restore without confirm: %d %v", code, r)
	}
	if code, _ := src.postRestore(backupPassword, file, true); code != 202 || !src.waitRestarts(1) {
		t.Errorf("confirmed restore: %d restarts=%d", code, src.restarts.Load())
	}
	// It took a pre-restore backup of the current state first.
	jobs := src.listJobs()
	found := false
	for _, j := range jobs {
		if j["kind"] == "pre-restore" && j["state"] == "done" {
			found = true
		}
	}
	if !found {
		t.Errorf("no pre-restore backup: %v", jobs)
	}
}

// waitRestarts waits for the restart the server asks for right after answering 202: the answer
// is sent first, on purpose, so it reaches the client before the server goes down.
func (s *stack) waitRestarts(n int32) bool {
	deadline := time.Now().Add(5 * time.Second)
	for s.restarts.Load() < n {
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(5 * time.Millisecond)
	}
	return s.restarts.Load() == n
}

func (s *stack) listJobs() []map[string]any {
	s.t.Helper()
	req, _ := http.NewRequest("GET", s.ts.URL+"/api/v1/backups", nil)
	res, err := s.browser.Do(req)
	if err != nil {
		s.t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	var out []map[string]any
	_ = decodeJSON(res.Body, &out)
	return out
}
