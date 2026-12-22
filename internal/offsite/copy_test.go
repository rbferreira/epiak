// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package offsite

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func automatic(name string) bool {
	return strings.HasPrefix(name, "epiak-automatic-") && strings.HasSuffix(name, ".epiak-backup")
}

func writeBackup(t *testing.T, dir, name, body string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestCopyUploadsRecordsAndKeepsTheNewest(t *testing.T) {
	fx := newFixture(t)
	f := newFakeS3(t)
	if _, err := fx.store.Put(bg, s3Input(f, ptr(testSecret)), 0, "a"); err != nil {
		t.Fatal(err)
	}
	c := &Copier{Store: fx.store, Log: slog.New(slog.DiscardHandler)}
	for i := 1; i <= 4; i++ {
		name := fmt.Sprintf("epiak-automatic-2026111%dT120000Z.epiak-backup", i)
		c.Copy(bg, writeBackup(t, fx.dir, name, "backup "+name), automatic, 3)
	}
	// A manual backup is uploaded and never pruned.
	c.Copy(bg, writeBackup(t, fx.dir, "epiak-manual-20261101T000000Z.epiak-backup", "manual"), nil, 0)
	want := []string{
		"epiak/epiak-automatic-20261112T120000Z.epiak-backup",
		"epiak/epiak-automatic-20261113T120000Z.epiak-backup",
		"epiak/epiak-automatic-20261114T120000Z.epiak-backup",
		"epiak/epiak-manual-20261101T000000Z.epiak-backup",
	}
	if got := f.names(); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("objects:\n got %v\nwant %v", got, want)
	}
	st, err := fx.store.LastStatus(bg)
	if err != nil || st == nil || !st.OK || st.File != "epiak-manual-20261101T000000Z.epiak-backup" || st.SizeBytes != 6 || st.Error != "" {
		t.Errorf("status = %+v %v", st, err)
	}
}

func TestCopyFailureIsAStatusAndTheLocalFileStays(t *testing.T) {
	fx := newFixture(t)
	f := newFakeS3(t)
	if _, err := fx.store.Put(bg, s3Input(f, ptr(testSecret)), 0, "a"); err != nil {
		t.Fatal(err)
	}
	f.failPuts = true
	file := writeBackup(t, fx.dir, "epiak-automatic-20261114T120000Z.epiak-backup", "precious")
	c := &Copier{Store: fx.store, Log: slog.New(slog.DiscardHandler)}
	c.Copy(bg, file, automatic, 3)
	st, _ := fx.store.LastStatus(bg)
	if st == nil || st.OK || !strings.Contains(st.Error, "AccessDenied") {
		t.Fatalf("status = %+v", st)
	}
	if b, err := os.ReadFile(file); err != nil || string(b) != "precious" {
		t.Errorf("the local backup changed: %q %v", b, err)
	}
	// It recovers by itself on the next copy.
	f.failPuts = false
	c.Copy(bg, file, automatic, 3)
	if st, _ := fx.store.LastStatus(bg); st == nil || !st.OK {
		t.Errorf("status after recovery = %+v", st)
	}
}

func TestCopyWithoutATargetDoesNothing(t *testing.T) {
	fx := newFixture(t)
	c := &Copier{Store: fx.store, Log: slog.New(slog.DiscardHandler)}
	c.Copy(bg, writeBackup(t, fx.dir, "epiak-automatic-1.epiak-backup", "x"), automatic, 3)
	if st, _ := fx.store.LastStatus(bg); st != nil {
		t.Errorf("status = %+v", st)
	}
}

// TestCopyTimeoutEndsAStalledSFTP: a server that stops reading in the middle of a copy is given up
// at the copy's timeout, and the failure recorded, rather than holding the backups for ever (#674).
func TestCopyTimeoutEndsAStalledSFTP(t *testing.T) {
	fx := newFixture(t)
	s := newSSHServer(t)
	s.stall = true
	cfg := s.config(AuthPassword)
	if _, err := fx.store.Put(bg, Input{Kind: KindSFTP, Secret: ptr("pw"), SFTP: &cfg}, 0, "a"); err != nil {
		t.Fatal(err)
	}
	c := &Copier{Store: fx.store, Log: slog.New(slog.DiscardHandler), Timeout: 200 * time.Millisecond}
	file := writeBackup(t, fx.dir, "epiak-automatic-20261114T120000Z.epiak-backup", "stuck")
	done := make(chan struct{})
	go func() {
		defer close(done)
		c.Copy(bg, file, automatic, 7)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the copy to a stalled server did not end at its timeout")
	}
	if st, _ := fx.store.LastStatus(bg); st == nil || st.OK || st.Error == "" {
		t.Errorf("status = %+v", st)
	}
}

func TestCopyWithSFTPAndAChangedHostKey(t *testing.T) {
	fx := newFixture(t)
	s := newSSHServer(t)
	cfg := s.config(AuthPassword)
	in := Input{Kind: KindSFTP, Secret: ptr("pw"), SFTP: &cfg}
	if _, err := fx.store.Put(bg, in, 0, "a"); err != nil {
		t.Fatal(err)
	}
	c := &Copier{Store: fx.store, Log: slog.New(slog.DiscardHandler)}
	c.Copy(bg, writeBackup(t, fx.dir, "epiak-automatic-20261114T120000Z.epiak-backup", "over sftp"), automatic, 7)
	b, err := os.ReadFile(filepath.Join(s.root, "backups", "prod", "epiak-automatic-20261114T120000Z.epiak-backup"))
	if err != nil || string(b) != "over sftp" {
		t.Fatalf("remote file = %q %v", b, err)
	}
	if st, _ := fx.store.LastStatus(bg); st == nil || !st.OK {
		t.Fatalf("status = %+v", st)
	}
	// The server's key changes (it was reinstalled, or someone is in the middle): nothing is sent.
	err = fx.db.Write(bg, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(bg, `UPDATE backup_offsite SET config = replace(config, ?, ?)`, s.fingerprint, "SHA256:"+strings.Repeat("B", 43))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	c.Copy(bg, writeBackup(t, fx.dir, "epiak-automatic-20261115T120000Z.epiak-backup", "second"), automatic, 7)
	st, _ := fx.store.LastStatus(bg)
	if st == nil || st.OK || !strings.Contains(st.Error, "host key") {
		t.Errorf("status = %+v", st)
	}
	if _, err := os.Stat(filepath.Join(s.root, "backups", "prod", "epiak-automatic-20261115T120000Z.epiak-backup")); err == nil {
		t.Error("a file was sent to a server whose key was not the saved one")
	}
}

// TestCopyStoppedIsRecorded: a copy that Epiak's stop interrupts is recorded as not done, so the
// screen does not keep showing the previous copy's success (#684).
func TestCopyStoppedIsRecorded(t *testing.T) {
	fx := newFixture(t)
	f := newFakeS3(t)
	if _, err := fx.store.Put(bg, s3Input(f, ptr(testSecret)), 0, "a"); err != nil {
		t.Fatal(err)
	}
	c := &Copier{Store: fx.store, Log: slog.New(slog.DiscardHandler)}
	c.Copy(bg, writeBackup(t, fx.dir, "epiak-automatic-20261113T120000Z.epiak-backup", "first"), automatic, 3)
	stopped, stop := context.WithCancel(bg)
	stop()
	c.Copy(stopped, writeBackup(t, fx.dir, "epiak-automatic-20261114T120000Z.epiak-backup", "second"), automatic, 3)
	st, err := fx.store.LastStatus(bg)
	if err != nil || st == nil || st.OK || st.File != "epiak-automatic-20261114T120000Z.epiak-backup" || st.Error == "" {
		t.Errorf("status after a stopped copy = %+v %v", st, err)
	}
}
