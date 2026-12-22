// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package backup

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/settings"
	"github.com/rbferreira/epiak/internal/store"
	"github.com/rbferreira/epiak/internal/version"
)

// Job kinds (data-model.md, backup_jobs).
const (
	KindAutomatic    = "automatic"
	KindManual       = "manual"
	KindPreMigration = "pre-migration"
	KindPreRestore   = "pre-restore"
)

// Errors for the API layer.
var (
	ErrNotFound    = errors.New("backup: not found")
	ErrNotFinished = errors.New("backup: the backup has not finished")
	ErrNoConfig    = errors.New("backup: a backup always includes the configuration")
	// ErrInterrupted is the error of a backup Epiak stopped during.
	ErrInterrupted = errors.New("backup: interrupted, Epiak stopped during the backup")
)

// Job is one backup, running or done.
type Job struct {
	ID             int64      `json:"id"`
	Kind           string     `json:"kind"`
	Parts          []string   `json:"parts"`
	State          string     `json:"state"` // queued, running, done, failed
	File           string     `json:"-"`
	FileName       string     `json:"file_name,omitempty"`
	SizeBytes      int64      `json:"size_bytes"`
	EstimatedBytes int64      `json:"estimated_bytes"`
	Error          string     `json:"error,omitempty" i18n:"external"`
	StartedAt      time.Time  `json:"started_at"`
	FinishedAt     *time.Time `json:"finished_at"`
}

// Metrics is what the backup needs from the time-series storage.
type Metrics interface {
	Snapshot(dir string) error
	Overview() store.Overview
}

// Offsite copies a finished backup file to the off-site target, when there is one (spec 040). It
// never fails the backup: it records its own outcome. With retain, it then keeps only the newest
// keep of the target's files that retain accepts.
type Offsite interface {
	Copy(ctx context.Context, file string, retain func(name string) bool, keep int)
}

// Service makes backups and restores them.
type Service struct {
	DataDir  string
	DB       *db.DB
	Metrics  Metrics
	Settings *settings.Store
	Clock    clock.Clock
	Log      *slog.Logger
	Offsite  Offsite // nil: backups stay on this machine
	// Stop is closed when Epiak stops: an off-site copy still going ends with it, so a stop never
	// waits for an upload (#370). nil: never.
	Stop <-chan struct{}

	mu      sync.Mutex
	running map[int64]chan struct{} // running jobs, each closed when it ends (#677)
}

// Wait blocks until the jobs running now end, so a shutdown can wait for them.
func (s *Service) Wait() {
	s.mu.Lock()
	jobs := slices.Collect(maps.Values(s.running))
	s.mu.Unlock()
	for _, done := range jobs {
		<-done
	}
}

// WaitFor blocks until job id ends; it returns at once when the job is not running.
func (s *Service) WaitFor(id int64) {
	s.mu.Lock()
	done := s.running[id]
	s.mu.Unlock()
	if done != nil {
		<-done
	}
}

// normalizeParts validates parts and puts them in a fixed order.
func normalizeParts(parts []string) ([]string, error) {
	out := []string{PartConfig}
	for _, p := range parts {
		switch p {
		case PartConfig:
		case PartHistory, PartMetrics:
			if !slices.Contains(out, p) {
				out = append(out, p)
			}
		default:
			return nil, fmt.Errorf("backup: unknown part %q", p)
		}
	}
	if !slices.Contains(parts, PartConfig) {
		return nil, ErrNoConfig
	}
	slices.Sort(out[1:])
	return out, nil
}

// Estimate returns the approximate size of a backup of parts, before encryption overhead.
func (s *Service) Estimate(ctx context.Context, parts []string) (int64, error) {
	ps, err := normalizeParts(parts)
	if err != nil {
		return 0, err
	}
	var n int64
	if st, err := os.Stat(filepath.Join(s.DataDir, "epiak.db")); err == nil {
		n += st.Size()
	}
	if slices.Contains(ps, PartMetrics) {
		n += s.Metrics.Overview().DiskBytes
	}
	return n, ctx.Err()
}

// Start queues a backup and runs it in the background; the returned job is "queued".
func (s *Service) Start(ctx context.Context, kind string, parts []string, password string) (Job, error) {
	ps, err := normalizeParts(parts)
	if err != nil {
		return Job{}, err
	}
	est, err := s.Estimate(ctx, ps)
	if err != nil {
		return Job{}, err
	}
	partsJSON, _ := json.Marshal(ps)
	now := s.Clock.Now()
	var id int64
	err = s.DB.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `INSERT INTO backup_jobs (kind, parts, state, estimated_bytes, started_at)
			VALUES (?, ?, 'queued', ?, ?)`, kind, string(partsJSON), est, db.FormatTime(now))
		if err != nil {
			return err
		}
		id, err = res.LastInsertId()
		return err
	})
	if err != nil {
		return Job{}, fmt.Errorf("backup: start: %w", err)
	}
	done := make(chan struct{})
	s.mu.Lock()
	if s.running == nil {
		s.running = map[int64]chan struct{}{}
	}
	s.running[id] = done
	s.mu.Unlock()
	go func() {
		defer func() {
			s.mu.Lock()
			delete(s.running, id)
			s.mu.Unlock()
			close(done)
		}()
		s.run(context.WithoutCancel(ctx), id, kind, ps, password)
	}()
	return s.Get(ctx, id)
}

// run builds the backup file and records the outcome.
func (s *Service) run(ctx context.Context, id int64, kind string, parts []string, password string) {
	s.setState(ctx, id, "running", "", "", 0)
	file, size, err := s.build(ctx, id, kind, parts, password)
	if err != nil {
		s.Log.Error("backup failed", "id", id, "kind", kind, "err", err)
		s.setState(ctx, id, "failed", err.Error(), "", 0)
		return
	}
	s.setState(ctx, id, "done", "", file, size)
	s.Log.Info("backup done", "id", id, "kind", kind, "file", filepath.Base(file), "bytes", size)
	cctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if s.Stop != nil {
		go func() {
			select {
			case <-s.Stop:
				cancel()
			case <-cctx.Done():
			}
		}()
	}
	s.copyOffsite(cctx, kind, file)
}

// copyOffsite sends a finished automatic or manual backup to the off-site target. The copy after
// the state is "done": the file can be downloaded while it goes. Only automatic backups are
// pruned there, to the same number as locally; a manual backup was asked for by a person and
// stays until a person removes it.
func (s *Service) copyOffsite(ctx context.Context, kind, file string) {
	if s.Offsite == nil || (kind != KindAutomatic && kind != KindManual) {
		return
	}
	var retain func(string) bool
	keep := 0
	if kind == KindAutomatic {
		set, err := s.Settings.Get(ctx)
		if err != nil {
			s.Log.Error("off-site copy: settings", "err", err)
		} else {
			keep = int(set.BackupKeep)
			retain = func(name string) bool {
				return strings.HasPrefix(name, "epiak-"+KindAutomatic+"-") && strings.HasSuffix(name, Extension)
			}
		}
	}
	s.Offsite.Copy(ctx, file, retain, keep)
}

func (s *Service) setState(ctx context.Context, id int64, state, errMsg, file string, size int64) {
	var finished any
	if state == "done" || state == "failed" {
		finished = db.FormatTime(s.Clock.Now())
	}
	err := s.DB.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE backup_jobs SET state = ?, error = NULLIF(?, ''), file = NULLIF(?, ''),
			size_bytes = ?, finished_at = COALESCE(?, finished_at) WHERE id = ?`, state, errMsg, file, size, finished, id)
		return err
	})
	if err != nil {
		s.Log.Error("recording a backup state", "id", id, "err", err)
	}
}

// build stages the parts in a temporary directory, packs and encrypts them into the backup
// directory, and returns the file and its size. The file appears under its final name only
// when complete.
func (s *Service) build(ctx context.Context, id int64, kind string, parts []string, password string) (string, int64, error) {
	set, err := s.Settings.Get(ctx)
	if err != nil {
		return "", 0, err
	}
	if err := os.MkdirAll(set.BackupDir, 0o700); err != nil {
		return "", 0, fmt.Errorf("backup: directory: %w", err)
	}
	stage, err := os.MkdirTemp(s.DataDir, ".backup-stage-")
	if err != nil {
		return "", 0, fmt.Errorf("backup: stage: %w", err)
	}
	defer func() { _ = os.RemoveAll(stage) }()

	dbCopy := filepath.Join(stage, "epiak.db")
	if err := s.DB.CopyTo(ctx, dbCopy); err != nil {
		return "", 0, err
	}
	if !slices.Contains(parts, PartHistory) {
		if err := db.ClearHistory(ctx, dbCopy); err != nil {
			return "", 0, err
		}
	}
	if err := copyFile(filepath.Join(s.DataDir, "secret.key"), filepath.Join(stage, "secret.key")); err != nil {
		return "", 0, err
	}
	if slices.Contains(parts, PartMetrics) {
		if err := s.Metrics.Snapshot(stage); err != nil {
			return "", 0, err
		}
	}
	now := s.Clock.Now().UTC()
	// The job's id after the time: two backups in one second never share a file, and names still
	// sort by age for pruning (#676).
	name := fmt.Sprintf("epiak-%s-%s-%d%s", kind, now.Format("20060102T150405Z"), id, Extension)
	final := filepath.Join(set.BackupDir, name)
	return writeEncrypted(final, stage, password, Manifest{
		Format: formatVersion, EpiakVersion: version.Version, SchemaVersion: db.SchemaVersion(),
		CreatedAt: now, Kind: kind, Parts: parts,
	})
}

// writeEncrypted packs stage into final through a temporary file and a rename.
func writeEncrypted(final, stage, password string, m Manifest) (string, int64, error) {
	tmp := final + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return "", 0, fmt.Errorf("backup: %w", err)
	}
	if _, err := pack(f, stage, password, m); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return "", 0, err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return "", 0, fmt.Errorf("backup: %w", err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return "", 0, fmt.Errorf("backup: %w", err)
	}
	if err := os.Rename(tmp, final); err != nil {
		return "", 0, fmt.Errorf("backup: %w", err)
	}
	st, err := os.Stat(final)
	if err != nil {
		return "", 0, fmt.Errorf("backup: %w", err)
	}
	return final, st.Size(), nil
}

func copyFile(src, dst string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return fmt.Errorf("backup: %w", err)
	}
	if err := os.WriteFile(dst, data, 0o600); err != nil {
		return fmt.Errorf("backup: %w", err)
	}
	return nil
}

const jobColumns = `id, kind, parts, state, COALESCE(file, ''), COALESCE(size_bytes, 0), COALESCE(estimated_bytes, 0),
	COALESCE(error, ''), started_at, finished_at`

func scanJob(row interface{ Scan(...any) error }) (Job, error) {
	var j Job
	var parts, started string
	var finished sql.NullString
	err := row.Scan(&j.ID, &j.Kind, &parts, &j.State, &j.File, &j.SizeBytes, &j.EstimatedBytes, &j.Error, &started, &finished)
	if errors.Is(err, sql.ErrNoRows) {
		return j, ErrNotFound
	}
	if err != nil {
		return j, err
	}
	_ = json.Unmarshal([]byte(parts), &j.Parts)
	if j.StartedAt, err = db.ParseTime(started); err != nil {
		return j, err
	}
	if finished.Valid {
		t, err := db.ParseTime(finished.String)
		if err != nil {
			return j, err
		}
		j.FinishedAt = &t
	}
	j.FileName = filepath.Base(j.File)
	if j.File == "" {
		j.FileName = ""
	}
	return j, nil
}

// Get returns one job.
func (s *Service) Get(ctx context.Context, id int64) (Job, error) {
	return scanJob(s.DB.Read().QueryRowContext(ctx, `SELECT `+jobColumns+` FROM backup_jobs WHERE id = ?`, id))
}

// List returns the jobs, newest first. A finished backup whose file is gone (pruned by the
// automatic retention, or removed by hand) is not listed: it can be neither downloaded nor restored
// (issue #290). Its job stays in the table and in the audit log.
func (s *Service) List(ctx context.Context) ([]Job, error) {
	rows, err := s.DB.Read().QueryContext(ctx, `SELECT `+jobColumns+` FROM backup_jobs ORDER BY id DESC LIMIT 200`)
	if err != nil {
		return nil, fmt.Errorf("backup: list: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []Job{}
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			return nil, fmt.Errorf("backup: list: %w", err)
		}
		if j.State == "done" && j.File != "" {
			if _, err := os.Stat(j.File); errors.Is(err, os.ErrNotExist) {
				continue
			}
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

// Open returns a finished backup file, for download.
func (s *Service) Open(ctx context.Context, id int64) (*os.File, Job, error) {
	j, err := s.Get(ctx, id)
	if err != nil {
		return nil, j, err
	}
	if j.State != "done" || j.File == "" {
		return nil, j, ErrNotFinished
	}
	f, err := os.Open(j.File)
	if errors.Is(err, os.ErrNotExist) {
		return nil, j, ErrNotFound // pruned since
	}
	return f, j, err
}

// AutomaticStatus is shown by the status endpoint (FR-026).
type AutomaticStatus struct {
	LastSuccess *time.Time `json:"last_success"`
	LastFailure *time.Time `json:"last_failure"`
	LastError   string     `json:"last_error,omitempty" i18n:"external"`
	Failing     bool       `json:"failing"` // the latest automatic backup failed
}

// Automatic describes the automatic backups.
func (s *Service) Automatic(ctx context.Context) (AutomaticStatus, error) {
	var st AutomaticStatus
	rows, err := s.DB.Read().QueryContext(ctx, `SELECT `+jobColumns+` FROM backup_jobs
		WHERE kind = 'automatic' AND state IN ('done', 'failed') ORDER BY id DESC LIMIT 50`)
	if err != nil {
		return st, fmt.Errorf("backup: %w", err)
	}
	defer func() { _ = rows.Close() }()
	first := true
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			return st, err
		}
		if first {
			st.Failing = j.State == "failed"
			first = false
		}
		if j.State == "done" && st.LastSuccess == nil {
			st.LastSuccess = j.FinishedAt
		}
		if j.State == "failed" && st.LastFailure == nil {
			st.LastFailure, st.LastError = j.FinishedAt, j.Error
		}
	}
	return st, rows.Err()
}

var frequencies = map[string]time.Duration{"hourly": time.Hour, "daily": 24 * time.Hour, "weekly": 7 * 24 * time.Hour}

// RunAutomatic checks every minute whether an automatic backup is due, runs it with the stored
// password, and keeps only the configured number of automatic files, until ctx ends.
func (s *Service) RunAutomatic(ctx context.Context) {
	t := s.Clock.NewTicker(time.Minute)
	defer t.Stop()
	for {
		if err := s.automaticOnce(ctx); err != nil && ctx.Err() == nil {
			s.Log.Error("automatic backup", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C():
		}
	}
}

// retryAfter is how long a failed automatic backup waits before the next try, whatever the
// frequency: a weekly backup that failed once is not a week without one (#370).
const retryAfter = time.Hour

func (s *Service) automaticOnce(ctx context.Context) error {
	set, err := s.Settings.Get(ctx)
	if err != nil || !set.BackupEnabled {
		return err
	}
	// A job dated after now (recorded while the clock ran ahead) does not count, or no backup would be
	// due until that date (#679).
	now := s.Clock.Now()
	var lastDone, lastTry sql.NullString
	err = s.DB.Read().QueryRowContext(ctx, `SELECT
		(SELECT MAX(started_at) FROM backup_jobs WHERE kind = 'automatic' AND state = 'done' AND started_at <= ?1),
		(SELECT MAX(started_at) FROM backup_jobs WHERE kind = 'automatic' AND started_at <= ?1)`, db.FormatTime(now)).Scan(&lastDone, &lastTry)
	if err != nil {
		return fmt.Errorf("backup: %w", err)
	}
	for _, w := range []struct {
		at   sql.NullString
		wait time.Duration
	}{{lastDone, frequencies[set.BackupFrequency]}, {lastTry, retryAfter}} {
		if !w.at.Valid {
			continue
		}
		t, err := db.ParseTime(w.at.String)
		if err != nil {
			return err
		}
		if now.Before(t.Add(w.wait)) {
			return nil
		}
	}
	pw, err := s.Settings.BackupPassword(ctx)
	if err != nil {
		return err
	}
	j, err := s.Start(ctx, KindAutomatic, []string{PartConfig, PartHistory}, pw)
	if err != nil {
		return err
	}
	s.WaitFor(j.ID)
	if j, err = s.Get(ctx, j.ID); err == nil && j.State == "done" {
		return s.pruneAutomatic(ctx, set.BackupDir, int(set.BackupKeep))
	}
	return err
}

// CleanInterrupted ends what a process that stopped during a backup left (#370): its job, still
// queued or running, is failed, and its staging folders (a copy of the database and of the key) and
// unfinished files are removed. Call it at start, before anything can begin a backup.
func (s *Service) CleanInterrupted(ctx context.Context) {
	err := s.DB.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE backup_jobs SET state = 'failed', error = ?, finished_at = ?
			WHERE state IN ('queued', 'running')`, ErrInterrupted.Error(), db.FormatTime(s.Clock.Now()))
		return err
	})
	if err != nil {
		s.Log.Error("ending interrupted backups", "err", err)
	}
	var left []string
	if m, err := filepath.Glob(filepath.Join(s.DataDir, ".backup-stage-*")); err == nil {
		left = append(left, m...)
	}
	if set, err := s.Settings.Get(ctx); err == nil && set.BackupDir != "" {
		if m, err := filepath.Glob(filepath.Join(set.BackupDir, "epiak-*"+Extension+".tmp")); err == nil {
			left = append(left, m...)
		}
	}
	for _, p := range left {
		if err := os.RemoveAll(p); err != nil {
			s.Log.Error("removing what an interrupted backup left", "path", p, "err", err)
			continue
		}
		s.Log.Info("removed what an interrupted backup left", "path", filepath.Base(p))
	}
}

// pruneAutomatic deletes automatic backup files beyond the newest keep.
func (s *Service) pruneAutomatic(ctx context.Context, dir string, keep int) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("backup: prune: %w", err)
	}
	var files []string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "epiak-"+KindAutomatic+"-") && strings.HasSuffix(e.Name(), Extension) {
			files = append(files, e.Name())
		}
	}
	slices.Sort(files) // names carry a sortable UTC time
	for len(files) > keep {
		if err := os.Remove(filepath.Join(dir, files[0])); err != nil {
			return fmt.Errorf("backup: prune: %w", err)
		}
		files = files[1:]
	}
	return ctx.Err()
}
