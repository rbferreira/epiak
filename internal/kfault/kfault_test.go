// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package kfault

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/db"
)

var (
	ctx    = context.Background()
	opened = time.Date(2026, 12, 9, 3, 1, 39, 0, time.UTC)
)

type ev struct {
	at           time.Duration // from the opening
	kind, detail string
}

func find(t *testing.T, until time.Time, evs ...ev) Found {
	t.Helper()
	got, err := (&Finder{DB: seed(t, evs...)}).Find(ctx, "pve2", "warning", opened, until)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// seed is a database with the hosts pve2 and other, and evs on pve2 ("elsewhere": a fault on other).
func seed(t *testing.T, evs ...ev) *db.DB {
	t.Helper()
	d, err := db.Open(ctx, filepath.Join(t.TempDir(), "epiak.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	err = d.Write(ctx, func(tx *sql.Tx) error {
		for _, h := range []string{"pve2", "other"} {
			if _, err := tx.ExecContext(ctx, `INSERT INTO hosts (name, address, created_at, updated_at) VALUES (?, '192.0.2.2', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`, h); err != nil {
				return err
			}
		}
		for i, e := range evs {
			host := "pve2"
			if e.kind == "elsewhere" {
				host, e.kind = "other", "kernel_fault"
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO host_events (host_id, at, kind, dedupe, detail, recorded_at)
				SELECT id, ?, ?, ?, ?, ? FROM hosts WHERE name = ?`,
				db.FormatTime(opened.Add(e.at)), e.kind, string(rune('a'+i)), e.detail, db.FormatTime(opened), host); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func add(t *testing.T, d *db.DB, key string, e ev) {
	t.Helper()
	err := d.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO host_events (host_id, at, kind, dedupe, detail, recorded_at)
			SELECT id, ?, ?, ?, ?, ? FROM hosts WHERE name = 'pve2'`,
			db.FormatTime(opened.Add(e.at)), e.kind, key, e.detail, db.FormatTime(opened))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

const (
	cpa  = `{"flag":"warning","where":"arch/x86/mm/pat/set_memory.c:721","func":"__change_page_attr_set_clr","msg":"CPA detected W^X violation","release":"7.0.14-32-pve"}`
	oops = `{"flag":"oops","msg":"BUG: kernel NULL pointer dereference"}`
)

// The fault that raised an incident is the one of the boot it opened in, of its own flag.
func TestTheFaultOfTheBoot(t *testing.T) {
	got := find(t, time.Time{},
		ev{-59 * time.Second, "reboot", `{"shutdown":"clean"}`},
		ev{-54 * time.Second, "kernel_fault", cpa},
		ev{-50 * time.Second, "kernel_fault", oops},
		ev{-40 * time.Second, "elsewhere", `{"flag":"warning","where":"other.c:1"}`})
	if !got.OK || got.Where != "arch/x86/mm/pat/set_memory.c:721" || got.Func != "__change_page_attr_set_clr" ||
		got.Msg != "CPA detected W^X violation" || got.Release != "7.0.14-32-pve" || got.Again != nil {
		t.Fatalf("got %+v", got)
	}
	// A fault of the boot before is not this incident's: its flag went with that boot.
	got = find(t, time.Time{},
		ev{-3 * time.Hour, "kernel_fault", cpa},
		ev{-59 * time.Second, "reboot", `{"shutdown":"clean"}`})
	if got.OK || got.Again != nil {
		t.Fatalf("a fault of another boot was taken: %+v", got)
	}
	// The restart is dated by the uptime, the fault by the log: a fault dated a second before its
	// restart is still that boot's.
	got = find(t, time.Time{},
		ev{-59 * time.Second, "reboot", `{"shutdown":"clean"}`},
		ev{-60 * time.Second, "kernel_fault", cpa})
	if !got.OK {
		t.Fatalf("the fault of the boot was not found: %+v", got)
	}
}

// The machine restarted while the incident was open and the kernel logged the fault again (spec 121).
func TestTheFaultCameBackAfterARestart(t *testing.T) {
	first := []ev{{-59 * time.Second, "reboot", `{"shutdown":"clean"}`}, {-54 * time.Second, "kernel_fault", cpa}}
	again := append(first[:2:2],
		ev{16 * time.Hour, "reboot", `{"shutdown":"clean"}`}, ev{16*time.Hour + 5*time.Second, "kernel_fault", cpa},
		ev{18 * time.Hour, "reboot", `{"shutdown":"clean"}`}, ev{18*time.Hour + 5*time.Second, "kernel_fault", cpa})
	got := find(t, time.Time{}, again...)
	if !got.OK || got.Again == nil || !got.Again.Equal(opened.Add(18*time.Hour)) {
		t.Fatalf("got %+v, want the last restart", got)
	}
	// A restart with no fault after it says nothing yet, and another flag's fault is not this one's.
	got = find(t, time.Time{}, append(first[:2:2], ev{16 * time.Hour, "reboot", `{}`}, ev{16*time.Hour + 5*time.Second, "kernel_fault", oops})...)
	if got.Again != nil {
		t.Fatalf("got %+v, want no return", got)
	}
	// What happened after the incident closed is not its story.
	got = find(t, opened.Add(time.Hour), again...)
	if got.Again != nil || !got.OK {
		t.Fatalf("got %+v, want no return for a closed incident", got)
	}
}

// Spec 121: an acceptance covers the one fault the kernel logs on one release. It survives a
// restart that logs the same fault, and ends with another fault of the flag or another kernel.
func TestAcceptHoldsForOneFaultOnOneKernel(t *testing.T) {
	d := seed(t,
		ev{-59 * time.Second, "reboot", `{"shutdown":"clean"}`},
		ev{-54 * time.Second, "kernel_fault", cpa},
		ev{-50 * time.Second, "kernel_fault", oops})
	f := &Finder{DB: d}
	quiet := func(flag string) bool {
		t.Helper()
		q, err := f.Quiet(ctx)
		if err != nil {
			t.Fatal(err)
		}
		by, ok := q("pve2", flag)
		if ok && by != "alex" {
			t.Errorf("accepted by %q", by)
		}
		return ok
	}
	if quiet("warning") {
		t.Fatal("quiet before anyone accepted")
	}
	// The oops has no release: there is nothing to tell it from the next one.
	if _, err := f.Accept(ctx, "pve2", "oops", "alex", opened); !errors.Is(err, ErrUnread) {
		t.Fatalf("oops: %v, want ErrUnread", err)
	}
	if _, err := f.Accept(ctx, "nowhere", "warning", "alex", opened); !errors.Is(err, ErrUnread) {
		t.Fatalf("unknown host: %v", err)
	}
	a, err := f.Accept(ctx, "pve2", "warning", "alex", opened)
	if err != nil || a.Fault != "arch/x86/mm/pat/set_memory.c:721" || a.Release != "7.0.14-32-pve" {
		t.Fatalf("accept: %+v %v", a, err)
	}
	st, err := f.State(ctx, "pve2", "warning")
	if err != nil || st.Accepted == nil || st.Accepted.By != "alex" || st.Fault != a.Fault || st.Several {
		t.Fatalf("state: %+v %v", st, err)
	}
	if !quiet("warning") || quiet("oops") {
		t.Fatal("the accepted flag, and only it, is quiet")
	}
	// A restart: quiet while nothing is read, and when the same fault is logged again.
	add(t, d, "r2", ev{time.Hour, "reboot", `{"shutdown":"clean"}`})
	if !quiet("warning") {
		t.Fatal("a restart alone ended the acceptance")
	}
	add(t, d, "k2", ev{time.Hour + 5*time.Second, "kernel_fault", cpa})
	if !quiet("warning") {
		t.Fatal("the same fault after a restart ended the acceptance")
	}
	// Another warning in the same boot is news.
	add(t, d, "k3", ev{2 * time.Hour, "kernel_fault", `{"flag":"warning","where":"drivers/net/x.c:88","release":"7.0.14-32-pve"}`})
	if quiet("warning") {
		t.Fatal("another fault of the flag stayed quiet")
	}
	if st, _ := f.State(ctx, "pve2", "warning"); !st.Several || st.Accepted != nil {
		t.Fatalf("state with two faults: %+v", st)
	}
	if _, err := f.Accept(ctx, "pve2", "warning", "alex", opened); !errors.Is(err, ErrSeveral) {
		t.Fatalf("accepting one of two: %v", err)
	}
	// The next boot logs only the accepted one: quiet again. Then a new kernel logs it too: news.
	add(t, d, "r3", ev{3 * time.Hour, "reboot", `{"shutdown":"clean"}`})
	add(t, d, "k4", ev{3*time.Hour + 5*time.Second, "kernel_fault", cpa})
	if !quiet("warning") {
		t.Fatal("the next boot with the accepted fault alone is not quiet")
	}
	add(t, d, "r4", ev{4 * time.Hour, "reboot", `{"shutdown":"clean"}`})
	add(t, d, "k5", ev{4*time.Hour + 5*time.Second, "kernel_fault", strings.Replace(cpa, "7.0.14-32-pve", "7.0.14-40-pve", 1)})
	if quiet("warning") {
		t.Fatal("the fault on another kernel stayed quiet")
	}
	// Accepting again replaces it; removing ends it.
	if a, err := f.Accept(ctx, "pve2", "warning", "alex", opened); err != nil || a.Release != "7.0.14-40-pve" || !quiet("warning") {
		t.Fatalf("accepting the new kernel: %+v %v", a, err)
	}
	if had, err := f.Remove(ctx, "pve2", "warning"); err != nil || !had || quiet("warning") {
		t.Fatalf("remove: %v %v", had, err)
	}
	if had, _ := f.Remove(ctx, "pve2", "warning"); had {
		t.Fatal("removed twice")
	}
}
