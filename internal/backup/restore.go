// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package backup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/secrets"
	"github.com/rbferreira/epiak/internal/settings"
	"github.com/rbferreira/epiak/internal/version"
)

// Restore happens in two steps (research R12). Stage decrypts and verifies a backup into
// <data>/restore-staging while Epiak runs, and changes nothing. Then Epiak restarts, and
// ApplyPending swaps the staged files in before anything opens them.
const (
	stagingDir  = "restore-staging"
	readyMarker = ".ready" // written last: a staging directory without it is discarded
)

// Stage verifies the backup read from src (password, checksums, version) into the staging
// directory. On any error nothing has changed. It returns the backup's manifest.
func Stage(dataDir string, src io.Reader, password string) (*Manifest, error) {
	dir := filepath.Join(dataDir, stagingDir)
	if err := os.RemoveAll(dir); err != nil {
		return nil, fmt.Errorf("backup: staging: %w", err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("backup: staging: %w", err)
	}
	m, err := unpack(src, password, dir, db.SchemaVersion())
	if err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	raw, _ := json.Marshal(m)
	if err := os.WriteFile(filepath.Join(dir, readyMarker), raw, 0o600); err != nil {
		_ = os.RemoveAll(dir)
		return nil, fmt.Errorf("backup: staging: %w", err)
	}
	return m, nil
}

// Discard removes a staged restore that will not be applied.
func Discard(dataDir string) error { return os.RemoveAll(filepath.Join(dataDir, stagingDir)) }

// ApplyPending swaps a staged restore in, at startup, before the database and the storage are
// opened. Current files move to <data>/pre-restore-<time>; history is carried over when the
// backup has none; metrics stay as they are when the backup has none. It reports whether a
// restore was applied.
func ApplyPending(ctx context.Context, dataDir string, now time.Time, log *slog.Logger) (bool, error) {
	dir := filepath.Join(dataDir, stagingDir)
	raw, err := os.ReadFile(filepath.Join(dir, readyMarker))
	if errors.Is(err, os.ErrNotExist) {
		if _, statErr := os.Stat(dir); statErr == nil {
			log.Warn("discarding an incomplete restore staging directory")
			return false, os.RemoveAll(dir)
		}
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("backup: restore: %w", err)
	}
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return false, fmt.Errorf("backup: restore: %w", err)
	}
	aside := filepath.Join(dataDir, "pre-restore-"+now.UTC().Format("20060102T150405Z"))
	if err := os.MkdirAll(aside, 0o700); err != nil {
		return false, fmt.Errorf("backup: restore: %w", err)
	}
	names := []string{"epiak.db", "epiak.db-wal", "epiak.db-shm", "secret.key"}
	if m.Has(PartMetrics) {
		names = append(names, "tsdb", "rollups")
	}
	for _, n := range names {
		if err := moveIfExists(filepath.Join(dataDir, n), filepath.Join(aside, n)); err != nil {
			return false, err
		}
	}
	for _, n := range []string{"epiak.db", "secret.key", "tsdb", "rollups"} {
		if err := moveIfExists(filepath.Join(dir, n), filepath.Join(dataDir, n)); err != nil {
			return false, err
		}
	}
	if !m.Has(PartHistory) {
		if _, err := os.Stat(filepath.Join(aside, "epiak.db")); err == nil {
			if err := db.CopyHistory(ctx, filepath.Join(dataDir, "epiak.db"), filepath.Join(aside, "epiak.db")); err != nil {
				return false, err
			}
		}
	}
	if err := os.RemoveAll(dir); err != nil {
		return false, fmt.Errorf("backup: restore: %w", err)
	}
	log.Info("restore applied", "backup_created_at", m.CreatedAt, "parts", m.Parts, "previous_files", filepath.Base(aside))
	return true, nil
}

func moveIfExists(src, dst string) error {
	if _, err := os.Stat(src); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err := os.Rename(src, dst); err != nil {
		return fmt.Errorf("backup: restore: %w", err)
	}
	return nil
}

// PreMigrationHook returns the db.BeforeMigrate that saves the database, encrypted with the
// automatic-backup password, into the backup directory, before a new version changes its schema
// (FR-027). It reads the password and the directory from the copy itself, since nothing else is
// open yet.
func PreMigrationHook(dataDir string, sealer *secrets.Sealer, now func() time.Time) db.BeforeMigrate {
	return func(ctx context.Context, from int, copyTo func(string) error) error {
		stage, err := os.MkdirTemp(dataDir, ".backup-stage-")
		if err != nil {
			return err
		}
		defer func() { _ = os.RemoveAll(stage) }()
		dbCopy := filepath.Join(stage, "epiak.db")
		if err := copyTo(dbCopy); err != nil {
			return err
		}
		password, backupDir, err := readBackupSettings(ctx, dbCopy, sealer)
		if err != nil {
			return err
		}
		if err := copyFile(filepath.Join(dataDir, "secret.key"), filepath.Join(stage, "secret.key")); err != nil {
			return err
		}
		if backupDir == "" {
			backupDir = filepath.Join(dataDir, "backups")
		}
		if err := os.MkdirAll(backupDir, 0o700); err != nil {
			return err
		}
		t := now().UTC()
		name := fmt.Sprintf("epiak-%s-%s%s", KindPreMigration, t.Format("20060102T150405Z"), Extension)
		_, _, err = writeEncrypted(filepath.Join(backupDir, name), stage, password, Manifest{
			Format: formatVersion, EpiakVersion: version.Version, SchemaVersion: from,
			CreatedAt: t, Kind: KindPreMigration, Parts: []string{PartConfig, PartHistory},
		})
		return err
	}
}

// readBackupSettings reads the automatic-backup password and directory from a database copy.
func readBackupSettings(ctx context.Context, path string, sealer *secrets.Sealer) (string, string, error) {
	conn, err := db.OpenFile(path)
	if err != nil {
		return "", "", err
	}
	defer func() { _ = conn.Close() }()
	var sealed []byte
	var dir string
	err = conn.QueryRowContext(ctx, `SELECT backup_password, COALESCE(backup_dir, '') FROM settings WHERE id = 1`).Scan(&sealed, &dir)
	if err != nil {
		return "", "", fmt.Errorf("backup: read the backup settings: %w", err)
	}
	if sealed == nil {
		return "", "", errors.New("backup: no backup password is set")
	}
	plain, err := sealer.Open(sealed, settings.BackupPasswordAD)
	if err != nil {
		return "", "", fmt.Errorf("backup: open the backup password: %w", err)
	}
	return string(plain), dir, nil
}
