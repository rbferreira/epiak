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
	"strings"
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
// backup has none, and the list of backups always; metrics stay as they are when the backup has
// none. It reports whether a restore was applied.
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
	// A start that stops halfway (a power cut, a stop during the history copy) is finished by the next
	// one: the folder the current files go to is chosen once, and a part already swapped is left as
	// it is, so the restored files are never put aside in their turn (#363).
	aside, err := asideDir(dataDir, dir, now)
	if err != nil {
		return false, err
	}
	parts := []swapPart{{"epiak.db", []string{"epiak.db", "epiak.db-wal", "epiak.db-shm"}}, {"secret.key", []string{"secret.key"}}}
	if m.Has(PartMetrics) {
		parts = append(parts, swapPart{"tsdb", []string{"tsdb"}}, swapPart{"rollups", []string{"rollups"}})
	}
	for _, p := range parts {
		if _, err := os.Stat(filepath.Join(dir, p.staged)); errors.Is(err, os.ErrNotExist) {
			continue // swapped by a start that stopped halfway
		} else if err != nil {
			return false, fmt.Errorf("backup: restore: %w", err)
		}
		for _, n := range p.current {
			if err := moveIfExists(filepath.Join(dataDir, n), filepath.Join(aside, n)); err != nil {
				return false, err
			}
		}
		if err := moveIfExists(filepath.Join(dir, p.staged), filepath.Join(dataDir, p.staged)); err != nil {
			return false, err
		}
	}
	// The backups listed are this machine's, with or without history: the restored copy holds its
	// own job as running, and none made since (#672).
	current, restored := filepath.Join(aside, "epiak.db"), filepath.Join(dataDir, "epiak.db")
	// A copy that fails does not stop every start from then on: Epiak starts with the restored
	// configuration, and what was not carried stays in the previous files (#675). A stop is not a
	// failure: the next start copies again.
	carry := func(what string, copyFn func(context.Context, string, string) error) error {
		err := copyFn(ctx, restored, current)
		if err == nil || ctx.Err() != nil {
			return err
		}
		log.Error("restore: the "+what+" could not be carried over; Epiak starts without it, and the previous database is kept",
			"previous_files", filepath.Base(aside), "err", err)
		return nil
	}
	if _, err := os.Stat(current); err == nil {
		if !m.Has(PartHistory) {
			if err := carry("history", db.CopyHistory); err != nil {
				return false, err
			}
		}
		if err := carry("list of backups", db.KeepMachine); err != nil {
			return false, err
		}
	}
	if err := os.RemoveAll(dir); err != nil {
		return false, fmt.Errorf("backup: restore: %w", err)
	}
	log.Info("restore applied", "backup_created_at", m.CreatedAt, "parts", m.Parts, "previous_files", filepath.Base(aside))
	return true, nil
}

// swapPart is a staged file or folder and the current ones it replaces.
type swapPart struct {
	staged  string
	current []string
}

// asideNote, in the staging directory, names the folder the current files went to.
const asideNote = ".aside"

// asideDir is the folder the current files go to: the one a start that stopped halfway chose, or a
// new one named by now.
func asideDir(dataDir, staging string, now time.Time) (string, error) {
	note := filepath.Join(staging, asideNote)
	name := ""
	if raw, err := os.ReadFile(note); err == nil {
		name = strings.TrimSpace(string(raw))
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("backup: restore: %w", err)
	}
	if !strings.HasPrefix(name, "pre-restore-") || strings.ContainsAny(name, `/\`) {
		name = "pre-restore-" + now.UTC().Format("20060102T150405Z")
		if err := os.WriteFile(note, []byte(name), 0o600); err != nil {
			return "", fmt.Errorf("backup: restore: %w", err)
		}
	}
	aside := filepath.Join(dataDir, name)
	if err := os.MkdirAll(aside, 0o700); err != nil {
		return "", fmt.Errorf("backup: restore: %w", err)
	}
	return aside, nil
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
