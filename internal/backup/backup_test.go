// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package backup

import (
	"archive/tar"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/secrets"
	"github.com/rbferreira/epiak/internal/settings"
	"github.com/rbferreira/epiak/internal/store"
)

var ctx = context.Background()

const password = "a-backup-password"

type install struct {
	dir   string
	db    *db.DB
	store *store.Store
	sets  *settings.Store
	svc   *Service
	clk   *clock.Fake
}

// newInstall builds the parts of an installation that backups touch, in a fresh data directory.
func newInstall(t *testing.T) *install {
	t.Helper()
	dir := t.TempDir()
	log := slog.New(slog.DiscardHandler)
	clk := clock.NewFake(time.Now().UTC().Truncate(time.Second))
	sealer, err := secrets.LoadOrCreate(filepath.Join(dir, "secret.key"))
	if err != nil {
		t.Fatal(err)
	}
	d, err := db.Open(ctx, filepath.Join(dir, "epiak.db"))
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(store.Config{RawDir: filepath.Join(dir, "tsdb"), ArchiveDir: filepath.Join(dir, "rollups"), Log: log, Clock: clk})
	if err != nil {
		t.Fatal(err)
	}
	sets := settings.New(d, clk, sealer, filepath.Join(dir, "backups"))
	if err := sets.EnsureBackupPassword(ctx, password); err != nil {
		t.Fatal(err)
	}
	in := &install{dir: dir, db: d, store: st, sets: sets, clk: clk,
		svc: &Service{DataDir: dir, DB: d, Metrics: st, Settings: sets, Clock: clk, Log: log}}
	t.Cleanup(in.close)
	return in
}

func (in *install) close() {
	in.svc.Wait()
	_ = in.store.Close()
	_ = in.db.Close()
}

func (in *install) audit(t *testing.T, action string) {
	t.Helper()
	err := in.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO audit_log (at, actor_kind, actor_name, action) VALUES (?, 'system', 'test', ?)`,
			db.FormatTime(in.clk.Now()), action)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func (in *install) sample(t *testing.T, v float64) {
	t.Helper()
	app := in.store.Appender(ctx)
	if _, err := app.Append(0, labels.FromStrings("__name__", "node_load1", "job", "lab"), in.clk.Now().UnixMilli(), v); err != nil {
		t.Fatal(err)
	}
	if err := app.Commit(); err != nil {
		t.Fatal(err)
	}
}

// backupNow runs a backup and waits for it.
func (in *install) backupNow(t *testing.T, kind string, parts ...string) Job {
	t.Helper()
	j, err := in.svc.Start(ctx, kind, parts, password)
	if err != nil {
		t.Fatal(err)
	}
	in.svc.Wait()
	if j, err = in.svc.Get(ctx, j.ID); err != nil || j.State != "done" {
		t.Fatalf("job: %+v, %v", j, err)
	}
	return j
}

func TestBackupStageApplyRoundTrip(t *testing.T) {
	src := newInstall(t)
	src.audit(t, "history-entry")
	src.sample(t, 0.42)
	j := src.backupNow(t, KindManual, PartConfig, PartHistory, PartMetrics)
	if st, err := os.Stat(j.File); err != nil || st.Mode().Perm() != 0o600 || !strings.HasSuffix(j.File, Extension) {
		t.Fatalf("file: %v %v", st, err)
	}
	if j.EstimatedBytes <= 0 || j.SizeBytes <= 0 {
		t.Errorf("sizes: %+v", j)
	}

	// Restore it into another installation.
	dst := newInstall(t)
	dst.audit(t, "will-be-replaced")
	dst.close()
	f, err := os.Open(j.File)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	m, err := Stage(dst.dir, f, password)
	if err != nil {
		t.Fatal(err)
	}
	if !m.Has(PartMetrics) || !m.Has(PartHistory) {
		t.Fatalf("manifest parts: %v", m.Parts)
	}
	applied, err := ApplyPending(ctx, dst.dir, time.Now(), slog.New(slog.DiscardHandler))
	if err != nil || !applied {
		t.Fatalf("apply: %v %v", applied, err)
	}
	if again, err := ApplyPending(ctx, dst.dir, time.Now(), slog.New(slog.DiscardHandler)); again || err != nil {
		t.Errorf("a second apply: %v %v", again, err)
	}

	d, err := db.Open(ctx, filepath.Join(dst.dir, "epiak.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.Close() }()
	var actions []string
	rows, _ := d.Read().Query(`SELECT action FROM audit_log`)
	for rows.Next() {
		var a string
		_ = rows.Scan(&a)
		actions = append(actions, a)
	}
	_ = rows.Close()
	if len(actions) != 1 || actions[0] != "history-entry" {
		t.Errorf("restored history: %v", actions)
	}
	// The restored secret key opens the restored secrets.
	sealer, err := secrets.LoadOrCreate(filepath.Join(dst.dir, "secret.key"))
	if err != nil {
		t.Fatal(err)
	}
	if pw, err := settings.New(d, dst.clk, sealer, "").BackupPassword(ctx); err != nil || pw != password {
		t.Errorf("backup password after restore: %q %v", pw, err)
	}
	st, err := store.Open(store.Config{RawDir: filepath.Join(dst.dir, "tsdb"), ArchiveDir: filepath.Join(dst.dir, "rollups"), Clock: dst.clk})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	q, _ := st.Queryable().Querier(0, dst.clk.Now().Add(time.Hour).UnixMilli())
	set := q.Select(ctx, false, nil, labels.MustNewMatcher(labels.MatchEqual, "__name__", "node_load1"))
	if !set.Next() {
		t.Fatal("restored metrics missing")
	}
	_ = q.Close()
	if entries, _ := os.ReadDir(dst.dir); !hasPrefix(entries, "pre-restore-") {
		t.Error("previous files were not kept aside")
	}
}

func hasPrefix(entries []os.DirEntry, p string) bool {
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), p) {
			return true
		}
	}
	return false
}

func TestRestoreWithoutHistoryKeepsCurrentHistory(t *testing.T) {
	src := newInstall(t)
	src.audit(t, "source-history")
	j := src.backupNow(t, KindManual, PartConfig)

	dst := newInstall(t)
	dst.audit(t, "local-history")
	dst.close()
	f, _ := os.Open(j.File)
	defer func() { _ = f.Close() }()
	if _, err := Stage(dst.dir, f, password); err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyPending(ctx, dst.dir, time.Now(), slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	conn, _ := db.OpenFile(filepath.Join(dst.dir, "epiak.db"))
	defer func() { _ = conn.Close() }()
	var action string
	if err := conn.QueryRow(`SELECT action FROM audit_log`).Scan(&action); err != nil || action != "local-history" {
		t.Errorf("history after a restore without history: %q %v", action, err)
	}
}

// TestRestoreFinishesWhatAStartLeftHalfway: a start that stopped after swapping the database (a
// power cut, a failed history copy) is finished by the next one, which never puts the restored
// database aside and still carries the history of the one it replaced (#363).
func TestRestoreFinishesWhatAStartLeftHalfway(t *testing.T) {
	src := newInstall(t)
	src.audit(t, "source-history")
	if err := src.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE settings SET public_url = 'https://web1.example.com' WHERE id = 1`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	j := src.backupNow(t, KindManual, PartConfig)

	dst := newInstall(t)
	dst.audit(t, "local-history")
	dst.close()
	f, _ := os.Open(j.File)
	defer func() { _ = f.Close() }()
	if _, err := Stage(dst.dir, f, password); err != nil {
		t.Fatal(err)
	}
	// What the first start did before it stopped: the aside folder chosen, the database swapped.
	staging := filepath.Join(dst.dir, stagingDir)
	if _, err := asideDir(dst.dir, staging, time.Now().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(filepath.Join(staging, asideNote))
	aside := filepath.Join(dst.dir, string(raw))
	for _, n := range []string{"epiak.db", "epiak.db-wal", "epiak.db-shm"} {
		if err := moveIfExists(filepath.Join(dst.dir, n), filepath.Join(aside, n)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Rename(filepath.Join(staging, "epiak.db"), filepath.Join(dst.dir, "epiak.db")); err != nil {
		t.Fatal(err)
	}

	if applied, err := ApplyPending(ctx, dst.dir, time.Now(), slog.New(slog.DiscardHandler)); err != nil || !applied {
		t.Fatalf("the second start: %v %v", applied, err)
	}
	conn, err := db.OpenFile(filepath.Join(dst.dir, "epiak.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	var action string
	if err := conn.QueryRow(`SELECT action FROM audit_log`).Scan(&action); err != nil || action != "local-history" {
		t.Errorf("history after the finished restore: %q %v", action, err)
	}
	var url string
	if err := conn.QueryRow(`SELECT public_url FROM settings WHERE id = 1`).Scan(&url); err != nil || url != "https://web1.example.com" {
		t.Errorf("the configuration in place is not the restored one: %q %v", url, err)
	}
	entries, _ := os.ReadDir(dst.dir)
	n := 0
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "pre-restore-") {
			n++
		}
	}
	if n != 1 {
		t.Errorf("%d aside folders, want the one the first start chose", n)
	}
	if _, err := os.Stat(filepath.Join(aside, "secret.key")); err != nil {
		t.Errorf("the previous key was not put aside: %v", err)
	}
}

func TestRestoreRefusesBadFiles(t *testing.T) {
	src := newInstall(t)
	j := src.backupNow(t, KindManual, PartConfig)
	good, err := os.ReadFile(j.File)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if _, err := Stage(dir, bytes.NewReader(good), "wrong-password"); !errors.Is(err, ErrWrongPassword) {
		t.Errorf("wrong password: %v", err)
	}
	if _, err := Stage(dir, bytes.NewReader(good[:len(good)/2]), password); !errors.Is(err, ErrDamaged) {
		t.Errorf("truncated: %v", err)
	}
	if _, err := Stage(dir, strings.NewReader("not a backup"), password); !errors.Is(err, ErrDamaged) {
		t.Errorf("garbage: %v", err)
	}
	newer := craft(t, Manifest{Format: formatVersion, SchemaVersion: db.SchemaVersion() + 1, Parts: []string{PartConfig}, Files: map[string]string{}}, nil)
	if _, err := Stage(dir, bytes.NewReader(newer), password); !errors.Is(err, ErrNewer) {
		t.Errorf("newer version: %v", err)
	}
	badSum := craft(t, Manifest{Format: formatVersion, Parts: []string{PartConfig}, Files: map[string]string{"epiak.db": "00"}},
		map[string]string{"epiak.db": "content"})
	if _, err := Stage(dir, bytes.NewReader(badSum), password); !errors.Is(err, ErrDamaged) {
		t.Errorf("bad checksum: %v", err)
	}
	escape := craft(t, Manifest{Format: formatVersion, Parts: []string{PartConfig}, Files: map[string]string{}},
		map[string]string{"../outside": "x"})
	if _, err := Stage(dir, bytes.NewReader(escape), password); !errors.Is(err, ErrDamaged) {
		t.Errorf("path escaping the staging directory: %v", err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(dir), "outside")); err == nil {
		t.Error("a file was written outside the staging directory")
	}
	// Nothing was staged by any refused file.
	if applied, _ := ApplyPending(ctx, dir, time.Now(), slog.New(slog.DiscardHandler)); applied {
		t.Error("a refused file left a restore to apply")
	}
}

// craft builds an encrypted archive with arbitrary content and manifest, for negative tests.
func craft(t *testing.T, m Manifest, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	enc, err := encrypt(&buf, password)
	if err != nil {
		t.Fatal(err)
	}
	tw := tar.NewWriter(enc)
	for name, content := range files {
		_ = tw.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: int64(len(content))})
		_, _ = io.WriteString(tw, content)
	}
	raw, _ := json.Marshal(m)
	_ = tw.WriteHeader(&tar.Header{Name: "manifest.json", Mode: 0o600, Size: int64(len(raw))})
	_, _ = tw.Write(raw)
	_ = tw.Close()
	_ = enc.Close()
	return buf.Bytes()
}

func TestAutomaticBackups(t *testing.T) {
	in := newInstall(t)
	s, _ := in.sets.Get(ctx)
	s.BackupKeep = 2
	if _, err := in.sets.Update(ctx, s); err != nil {
		t.Fatal(err)
	}
	for i := range 3 {
		if err := in.svc.automaticOnce(ctx); err != nil {
			t.Fatalf("run %d: %v", i, err)
		}
		if err := in.svc.automaticOnce(ctx); err != nil { // not due again yet
			t.Fatal(err)
		}
		in.clk.Advance(24*time.Hour + time.Second)
	}
	var ran int
	if err := in.db.Read().QueryRowContext(ctx, `SELECT COUNT(*) FROM backup_jobs WHERE kind = 'automatic'`).Scan(&ran); err != nil || ran != 3 {
		t.Fatalf("automatic jobs: %d, want 3 (one per day) %v", ran, err)
	}
	// Issue #290: the list offers only the backups whose file is still there.
	if jobs, _ := in.svc.List(ctx); len(jobs) != 2 {
		t.Fatalf("listed %d backups, want the 2 kept", len(jobs))
	}
	files, _ := filepath.Glob(filepath.Join(in.dir, "backups", "epiak-automatic-*"+Extension))
	if len(files) != 2 {
		t.Errorf("kept %d files, want 2", len(files))
	}
	st, err := in.svc.Automatic(ctx)
	if err != nil || st.Failing || st.LastSuccess == nil {
		t.Errorf("status: %+v %v", st, err)
	}

	// A backup directory that cannot be written makes the automatic backup fail, visibly.
	blocker := filepath.Join(in.dir, "not-a-dir")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	s, _ = in.sets.Get(ctx)
	s.BackupDir = blocker
	if _, err := in.sets.Update(ctx, s); err != nil {
		t.Fatal(err)
	}
	_ = in.svc.automaticOnce(ctx)
	in.svc.Wait()
	if st, _ := in.svc.Automatic(ctx); !st.Failing || st.LastError == "" {
		t.Errorf("failure not visible: %+v", st)
	}

	// A failed backup is tried again an hour later, not a whole period later (#370).
	_ = in.svc.automaticOnce(ctx)
	s, _ = in.sets.Get(ctx)
	s.BackupDir = filepath.Join(in.dir, "backups")
	if _, err := in.sets.Update(ctx, s); err != nil {
		t.Fatal(err)
	}
	if err := in.svc.automaticOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if err := in.db.Read().QueryRowContext(ctx, `SELECT COUNT(*) FROM backup_jobs WHERE kind = 'automatic'`).Scan(&ran); err != nil || ran != 4 {
		t.Fatalf("automatic jobs right after the failure: %d, want 4 (no retry within the hour) %v", ran, err)
	}
	in.clk.Advance(retryAfter + time.Second)
	if err := in.svc.automaticOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if st, _ := in.svc.Automatic(ctx); st.Failing {
		t.Errorf("the retry an hour later did not run: %+v", st)
	}
}

// TestInterruptedBackupIsCleaned: what a process that stopped during a backup left is ended and
// removed at the next start (#370).
func TestInterruptedBackupIsCleaned(t *testing.T) {
	in := newInstall(t)
	if err := in.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO backup_jobs (kind, parts, state, estimated_bytes, started_at) VALUES ('manual', '["config"]', 'running', 1, ?)`,
			db.FormatTime(in.clk.Now()))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	stage := filepath.Join(in.dir, ".backup-stage-123")
	if err := os.MkdirAll(stage, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stage, "epiak.db"), []byte("copy"), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(in.dir, "backups")
	_ = os.MkdirAll(dir, 0o700)
	tmp := filepath.Join(dir, "epiak-manual-20261204T010203Z"+Extension+".tmp")
	if err := os.WriteFile(tmp, []byte("half"), 0o600); err != nil {
		t.Fatal(err)
	}
	in.svc.CleanInterrupted(ctx)
	var state, msg string
	if err := in.db.Read().QueryRowContext(ctx, `SELECT state, IFNULL(error, '') FROM backup_jobs`).Scan(&state, &msg); err != nil || state != "failed" || msg == "" {
		t.Errorf("the interrupted job: %q %q %v", state, msg, err)
	}
	for _, p := range []string{stage, tmp} {
		if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s was left: %v", filepath.Base(p), err)
		}
	}
}

func TestPreMigrationCopy(t *testing.T) {
	in := newInstall(t)
	in.audit(t, "before-upgrade")
	sealer, _ := secrets.LoadOrCreate(filepath.Join(in.dir, "secret.key"))
	hook := PreMigrationHook(in.dir, sealer, in.clk.Now)
	if err := hook(ctx, 1, func(p string) error { return in.db.CopyTo(ctx, p) }); err != nil {
		t.Fatal(err)
	}
	files, _ := filepath.Glob(filepath.Join(in.dir, "backups", "epiak-pre-migration-*"+Extension))
	if len(files) != 1 {
		t.Fatalf("pre-migration files: %v", files)
	}
	f, _ := os.Open(files[0])
	defer func() { _ = f.Close() }()
	m, err := Stage(t.TempDir(), f, password)
	if err != nil || m.Kind != KindPreMigration || !m.Has(PartHistory) {
		t.Fatalf("pre-migration copy: %+v %v", m, err)
	}
}

// TestStandardAgeTool opens a backup with the age command, without Epiak (FR-023). The age tool
// reads the passphrase from a terminal; script provides one.
func TestStandardAgeTool(t *testing.T) {
	if _, err := exec.LookPath("age"); err != nil {
		t.Skip("age is not installed")
	}
	if _, err := exec.LookPath("script"); err != nil {
		t.Skip("script is not installed")
	}
	in := newInstall(t)
	j := in.backupNow(t, KindManual, PartConfig)
	out := filepath.Join(t.TempDir(), "plain.tar")
	cmd := exec.Command("script", "-qec", "age -d -o "+out+" "+j.File, "/dev/null")
	cmd.Stdin = strings.NewReader(password + "\n")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("age -d: %v: %s", err, b)
	}
	f, err := os.Open(out)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	tr := tar.NewReader(f)
	names := map[string]bool{}
	for {
		h, err := tr.Next()
		if err != nil {
			break
		}
		names[h.Name] = true
	}
	for _, want := range []string{"epiak.db", "secret.key", "manifest.json"} {
		if !names[want] {
			t.Errorf("decrypted archive lacks %s: %v", want, names)
		}
	}
}
