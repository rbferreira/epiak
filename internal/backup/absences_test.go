// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package backup

import (
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/absence"
	"github.com/rbferreira/epiak/internal/db"
)

// TestAbsencesAreHistory (spec 111): the times Epiak was away go with a backup with history, stay
// out of one without, and a restore without history keeps the installation's own.
func TestAbsencesAreHistory(t *testing.T) {
	at := time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC)
	record := func(in *install, start time.Time) {
		t.Helper()
		if err := absence.Record(ctx, in.db, absence.Absence{Start: start, End: start.Add(time.Hour), How: absence.Unclean}); err != nil {
			t.Fatal(err)
		}
	}
	restore := func(file string, into *install) []absence.Absence {
		t.Helper()
		into.close()
		f, err := os.Open(file)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = f.Close() }()
		if _, err := Stage(into.dir, f, password); err != nil {
			t.Fatal(err)
		}
		if _, err := ApplyPending(ctx, into.dir, time.Now(), slog.New(slog.DiscardHandler)); err != nil {
			t.Fatal(err)
		}
		d, err := db.Open(ctx, filepath.Join(into.dir, "epiak.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = d.Close() }()
		got, err := absence.List(ctx, d, at.Add(-24*time.Hour), at.Add(24*time.Hour), 100)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}

	src := newInstall(t)
	record(src, at)
	with := src.backupNow(t, KindManual, PartConfig, PartHistory)
	src.clk.Advance(time.Minute) // a file of its own
	without := src.backupNow(t, KindManual, PartConfig)

	dst := newInstall(t)
	record(dst, at.Add(2*time.Hour))
	if got := restore(with.File, dst); len(got) != 1 || !got[0].Start.Equal(at) {
		t.Errorf("a backup with history restored %+v, want the source's absence", got)
	}

	dst = newInstall(t)
	record(dst, at.Add(2*time.Hour))
	if got := restore(without.File, dst); len(got) != 1 || !got[0].Start.Equal(at.Add(2*time.Hour)) {
		t.Errorf("a restore without history left %+v, want the installation's own absence", got)
	}
}
