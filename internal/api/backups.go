// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/backup"
	"github.com/rbferreira/epiak/internal/server"
)

func (a *API) registerBackups() {
	a.handle("GET", "/backups", access{perm: auth.PermAdmin}, a.listBackups)
	a.handle("POST", "/backups", access{perm: auth.PermAdmin}, a.startBackup)
	a.handle("POST", "/backups/estimate", access{perm: auth.PermAdmin}, a.estimateBackup)
	a.handle("GET", "/backups/{id}", access{perm: auth.PermAdmin}, a.getBackup)
	a.handle("GET", "/backups/{id}/download", access{perm: auth.PermAdmin, sessionOnly: true, reauth: reauthAlways}, a.downloadBackup)
	// Backup files can be large. Not at the first start: whoever holds the one-time password sets
	// a real one first (spec 082, E1), and a token never restores (E2).
	a.handle("POST", "/restore", access{perm: auth.PermAdmin, sessionOnly: true, reauth: reauthAlways, maxBody: math.MaxInt64}, a.restore)
}

func (a *API) listBackups(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	jobs, err := a.Backups.List(r.Context())
	if err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusOK, jobs)
	return nil
}

func (a *API) startBackup(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	var in struct {
		Parts    []string `json:"parts"`
		Password string   `json:"password"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if err := auth.ValidatePassword(in.Password); err != nil {
		return err
	}
	j, err := a.Backups.Start(r.Context(), backup.KindManual, in.Parts, in.Password)
	if err != nil {
		return err
	}
	a.record(r.Context(), r, p, "backup.create", fmt.Sprintf("backup %d", j.ID), map[string]any{"parts": j.Parts})
	server.WriteJSON(w, http.StatusAccepted, j)
	return nil
}

func (a *API) estimateBackup(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	var in struct {
		Parts []string `json:"parts"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	n, err := a.Backups.Estimate(r.Context(), in.Parts)
	if err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusOK, map[string]int64{"estimated_bytes": n})
	return nil
}

func (a *API) getBackup(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	j, err := a.Backups.Get(r.Context(), id)
	if err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusOK, j)
	return nil
}

func (a *API) downloadBackup(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	f, j, err := a.Backups.Open(r.Context(), id)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	a.record(r.Context(), r, p, "backup.download", fmt.Sprintf("backup %d", j.ID), nil)
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="`+j.FileName+`"`)
	w.Header().Set("Content-Length", strconv.FormatInt(j.SizeBytes, 10))
	_, _ = io.Copy(w, f)
	return nil
}

// restore verifies an uploaded backup, or one already on the server (backup_id), stages it, and
// restarts Epiak, which swaps the files in before opening anything (research R12). It needs
// confirm=true and first takes a pre-restore backup.
func (a *API) restore(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	// One at a time: they share the upload file and the staging folder. Held until the handler
	// returns, restart included.
	if !a.restoreMu.TryLock() {
		return server.Errorf(http.StatusConflict, "restore_running", nil)
	}
	defer a.restoreMu.Unlock()
	mr, err := r.MultipartReader()
	if err != nil {
		return server.Errorf(http.StatusBadRequest, "upload_missing", nil)
	}
	upload := filepath.Join(a.Backups.DataDir, ".restore-upload")
	defer func() { _ = os.Remove(upload) }()
	var password, backupID string
	var confirm, haveFile bool
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return server.Errorf(http.StatusBadRequest, "upload_missing", nil)
		}
		switch part.FormName() {
		case "password":
			password = readField(part)
		case "confirm":
			confirm = readField(part) == "true"
		case "backup_id":
			backupID = readField(part)
		case "file":
			f, err := os.OpenFile(upload, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
			if err != nil {
				return err
			}
			_, err = io.Copy(f, part)
			if cerr := f.Close(); err == nil {
				err = cerr
			}
			if err != nil {
				return err
			}
			haveFile = true
		}
		_ = part.Close()
	}
	source := upload
	if !haveFile {
		id, err := strconv.ParseInt(backupID, 10, 64)
		if err != nil {
			return server.Errorf(http.StatusBadRequest, "upload_missing", nil)
		}
		f, _, err := a.Backups.Open(r.Context(), id)
		if err != nil {
			return err
		}
		source = f.Name()
		_ = f.Close()
	}
	if !confirm {
		return server.Errorf(http.StatusBadRequest, "confirm_required", nil)
	}
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	m, err := backup.Stage(a.Backups.DataDir, in, password)
	_ = in.Close()
	if err != nil {
		return err
	}
	pw, err := a.Settings.BackupPassword(r.Context())
	var pre backup.Job
	if err == nil {
		pre, err = a.Backups.Start(r.Context(), backup.KindPreRestore, []string{backup.PartConfig, backup.PartHistory}, pw)
	}
	if err == nil {
		// Start only queues the job: a backup that failed is a state of the job, not an error.
		// Its own end is awaited, not Wait: that would also wait for the off-site copy of any
		// other backup in flight.
		if pre, err = a.waitBackup(r.Context(), pre.ID); err == nil && pre.State != "done" {
			err = server.Errorf(http.StatusInternalServerError, "backup_pre_restore_failed", nil)
		}
	}
	if err != nil {
		_ = backup.Discard(a.Backups.DataDir)
		return err
	}
	a.record(r.Context(), r, p, "backup.restore", "restore", map[string]any{"parts": m.Parts, "created_at": m.CreatedAt})
	server.WriteJSON(w, http.StatusAccepted, map[string]any{"restarting": true, "parts": m.Parts, "created_at": m.CreatedAt})
	_ = http.NewResponseController(w).Flush() // the answer reaches the client before the restart
	a.Restart()
	return nil
}

// waitBackup returns the job once it is done or failed.
func (a *API) waitBackup(ctx context.Context, id int64) (backup.Job, error) {
	for {
		j, err := a.Backups.Get(ctx, id)
		if err != nil || j.State == "done" || j.State == "failed" {
			return j, err
		}
		select {
		case <-ctx.Done():
			return j, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// readField reads a small multipart form value.
func readField(r io.Reader) string {
	b, _ := io.ReadAll(io.LimitReader(r, 4096))
	return string(b)
}
