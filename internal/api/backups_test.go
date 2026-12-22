// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/backup"
)

const restorePassword = "a-backup-password"

// restoreEnv wires a backup service to the API and takes one backup the restore can start from.
// restarts counts the restarts a restore asked for.
func restoreEnv(t *testing.T) (e *env, a *client, svc *backup.Service, job backup.Job, restarts *int) {
	t.Helper()
	e = newEnv(t, newPassword)
	a = adminClient(e)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "secret.key"), []byte("0123456789abcdef0123456789abcdef"), 0o600); err != nil {
		t.Fatal(err)
	}
	svc = &backup.Service{DataDir: dir, DB: e.api.DB, Metrics: e.series, Settings: e.api.Settings, Clock: e.clock, Log: e.api.Log}
	t.Cleanup(svc.Wait) // runs before the database closes
	e.api.Backups = svc
	restarts = new(int)
	e.api.Restart = func() { *restarts++ }
	job, err := svc.Start(context.Background(), backup.KindManual, []string{backup.PartConfig}, restorePassword)
	if err != nil {
		t.Fatal(err)
	}
	svc.Wait()
	if job, err = svc.Get(context.Background(), job.ID); err != nil || job.State != "done" {
		t.Fatalf("the first backup: %+v, %v", job, err)
	}
	return e, a, svc, job, restarts
}

// postRestore asks for a restore from a backup the server already holds.
func (c *client) postRestore(id int64) resp {
	c.e.t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("password", restorePassword)
	_ = mw.WriteField("confirm", "true")
	_ = mw.WriteField("backup_id", strconv.FormatInt(id, 10))
	_ = mw.Close()
	req, _ := http.NewRequest("POST", c.e.ts.URL+Prefix+"/restore", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set(CSRFHeader, c.csrf)
	res, err := c.http.Do(req)
	if err != nil {
		c.e.t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	raw, _ := io.ReadAll(res.Body)
	out := resp{status: res.StatusCode, header: res.Header, raw: string(raw)}
	_ = json.Unmarshal(raw, &out.body)
	return out
}

// A restore always takes a backup of the current state first (spec 082, FR-003): when that backup
// cannot be made, nothing is staged and Epiak does not restart.
func TestRestoreRefusedWhenThePreRestoreBackupFails(t *testing.T) {
	e, a, svc, job, restarts := restoreEnv(t)
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := e.api.Settings.Get(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	s.BackupDir = filepath.Join(blocker, "backups") // a folder that cannot be made
	if _, err := e.api.Settings.Update(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	e.expect(a.postRestore(job.ID), 500, "backup_pre_restore_failed")
	if *restarts != 0 {
		t.Errorf("Epiak restarted %d times with no pre-restore backup", *restarts)
	}
	if _, err := os.Stat(filepath.Join(svc.DataDir, "restore-staging")); err == nil {
		t.Error("a restore stayed staged")
	}
	if n := len(a.do("GET", "/audit?action=backup.restore", nil).list); n != 0 {
		t.Errorf("a restore that did not happen is in the audit log: %d", n)
	}
}

// blockedOffsite is an off-site target whose copy never ends until it is released.
type blockedOffsite struct{ release chan struct{} }

func (b blockedOffsite) Copy(context.Context, string, func(string) bool, int) { <-b.release }

// A restore waits for its own pre-restore backup, not for the off-site copy of another backup
// that is still going over a slow link.
func TestRestoreDoesNotWaitForAnOffsiteCopy(t *testing.T) {
	e, a, svc, job, _ := restoreEnv(t)
	slow := blockedOffsite{release: make(chan struct{})}
	t.Cleanup(func() { close(slow.release) }) // runs before the service's Wait
	svc.Offsite = slow
	if _, err := svc.Start(context.Background(), backup.KindManual, []string{backup.PartConfig}, restorePassword); err != nil {
		t.Fatal(err)
	}
	done := make(chan resp, 1)
	go func() { done <- a.postRestore(job.ID) }()
	select {
	case r := <-done:
		e.expect(r, 202, "")
	case <-time.After(10 * time.Second):
		t.Fatal("the restore is waiting for an off-site copy")
	}
}

// Two restores share one upload file and one staging folder: while one is under way, a second is
// refused.
func TestOnlyOneRestoreAtATime(t *testing.T) {
	e, a, _, job, _ := restoreEnv(t)
	inRestart, release := make(chan struct{}), make(chan struct{})
	e.api.Restart = func() { close(inRestart); <-release }
	released := false
	t.Cleanup(func() {
		if !released {
			close(release)
		}
	})
	first := make(chan resp, 1)
	go func() { first <- a.postRestore(job.ID) }()
	select {
	case <-inRestart:
	case <-time.After(10 * time.Second):
		t.Fatal("the first restore did not get to the restart")
	}
	e.expect(a.postRestore(job.ID), 409, "restore_running")
	released = true
	close(release)
	e.expect(<-first, 202, "")
}
