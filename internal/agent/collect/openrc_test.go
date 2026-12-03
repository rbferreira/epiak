// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package collect

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestOpenRCUnitState(t *testing.T) {
	root := t.TempDir()
	touch := func(rel string) {
		t.Helper()
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	o := OpenRC{Root: root}
	if _, _, err := o.UnitState(context.Background(), "nftables.service"); !errors.Is(err, ErrNoSystemd) {
		t.Fatalf("a host that OpenRC did not boot: %v, want ErrNoSystemd", err)
	}
	touch("run/openrc/softlevel")
	for _, s := range []string{"nftables", "iptables", "ip6tables", "ufw"} {
		touch("etc/init.d/" + s)
	}
	touch("run/openrc/started/nftables")
	touch("run/openrc/started/iptables")
	touch("run/openrc/failed/iptables") // a start that failed after the service was marked
	for _, tc := range []struct{ unit, load, active string }{
		{"nftables.service", "loaded", "active"},
		{"iptables.service", "loaded", "failed"},
		{"ip6tables.service", "loaded", "inactive"},
		{"firewalld.service", "not-found", ""},
		{"../../etc/passwd", "not-found", ""},
	} {
		load, active, err := o.UnitState(context.Background(), tc.unit)
		if err != nil || load != tc.load || active != tc.active {
			t.Errorf("%s = %q %q %v, want %q %q", tc.unit, load, active, err, tc.load, tc.active)
		}
	}
}

func TestOpenRCFailedUnits(t *testing.T) {
	root := t.TempDir()
	write := func(rel, body string) {
		t.Helper()
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	o := OpenRC{Root: root}
	if _, err := o.FailedUnits(context.Background()); !errors.Is(err, ErrNoSystemd) {
		t.Fatalf("a host that OpenRC did not boot: %v, want ErrNoSystemd", err)
	}
	write("run/openrc/softlevel", "")
	write("run/openrc/failed/iptables", "")
	// Gone only when no process has the pid; a missing, empty, unreadable, oversized or relative
	// pidfile, and a record with none, say nothing.
	cases := []struct {
		svc, rec, pid string // the daemon's record, and the pidfile's content ("-" for none)
		failed        bool
	}{
		{"sshd", "exec=/usr/sbin/sshd\npidfile=/run/sshd.pid\n", "100\n", false},
		{"chronyd", "exec=/usr/sbin/chronyd\npidfile=/run/chronyd.pid\n", "200\n", true},
		{"crond", "exec=/usr/sbin/crond\npidfile=/run/crond.pid\n", "-", false},
		{"empty", "exec=/x\npidfile=/run/empty.pid\n", "", false},
		{"junk", "exec=/x\npidfile=/run/junk.pid\n", "abc\n", false},
		{"huge", "exec=/x\npidfile=/run/huge.pid\n", strings.Repeat("1", 200), false},
		{"spaced", "exec=/x\npidfile=/run/spaced.pid  \nother=1\n", "300\n", true},
		{"relative", "exec=/x\npidfile=../x\n", "300\n", false},
		{"nopid", "exec=/usr/sbin/nopid\n", "-", false},
	}
	write("proc/100/stat", "")
	for _, c := range cases {
		write("run/openrc/started/"+c.svc, "")
		write("run/openrc/daemons/"+c.svc+"/001", c.rec)
		if c.pid != "-" {
			write("run/"+c.svc+".pid", c.pid)
		}
	}
	write("run/openrc/daemons/bigrec/001", "exec=/x\npidfile=/run/chronyd.pid\n"+strings.Repeat("#", 5000))
	write("run/openrc/started/bigrec", "")
	var want []string
	for _, c := range cases {
		if c.failed {
			want = append(want, c.svc)
		}
	}
	want = append(want, "iptables")
	slices.Sort(want)
	got, err := o.FailedUnits(context.Background())
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("FailedUnits = %v %v, want %v", got, err, want)
	}
}

// A pid that another program took is a gone daemon only on clear evidence: another program that
// also started well after the pidfile was written. A different program alone (supervise-daemon's
// pidfile names the supervisor) is alive.
func TestOpenRCPidReuse(t *testing.T) {
	root := t.TempDir()
	write := func(rel, body string) {
		t.Helper()
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	o := OpenRC{Root: root}
	write("run/openrc/softlevel", "")
	write("run/openrc/started/web", "")
	write("run/openrc/daemons/web/001", "exec=/usr/sbin/web\npidfile=/run/web.pid\n")
	write("run/web.pid", "500\n")
	old := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(filepath.Join(root, "run/web.pid"), old, old); err != nil {
		t.Fatal(err)
	}
	boot := time.Now().Add(-3 * time.Hour).Unix()
	write("proc/stat", "cpu 1 2 3\nbtime "+strconv.FormatInt(boot, 10)+"\n")
	// Boot was 3 hours ago and the pidfile was written 2 hours ago, 1 hour after boot. Ticks are
	// hundredths of a second since boot.
	stat := func(ticks int64) string {
		return "500 (web) S 1 1 1 0 -1 0 0 0 0 0 0 0 0 0 20 0 1 0 " + strconv.FormatInt(ticks, 10) + " 0 0\n"
	}
	write("proc/500/stat", stat(3600*100))
	write("proc/500/comm", "web\n")
	if err := os.Symlink("/usr/sbin/web", filepath.Join(root, "proc/500/exe")); err != nil {
		t.Fatal(err)
	}
	failed := func() bool { u, _ := o.FailedUnits(context.Background()); return len(u) > 0 }
	if failed() {
		t.Error("the recorded program is running: reported failed")
	}
	// Another program, started long before the pidfile's last write: the supervisor case.
	_ = os.Remove(filepath.Join(root, "proc/500/exe"))
	write("proc/500/comm", "supervise-daemon\n")
	if err := os.Symlink("/sbin/supervise-daemon", filepath.Join(root, "proc/500/exe")); err != nil {
		t.Fatal(err)
	}
	if failed() {
		t.Error("another program that predates the pidfile: reported failed")
	}
	// Another program that started two hours after the pidfile was written: the pid was reused.
	write("proc/500/stat", stat(3*3600*100))
	if !failed() {
		t.Error("a pid taken by another program after the pidfile was written: not reported")
	}
	// The same, but the program cannot be told (no exe link): not clear, not reported.
	_ = os.Remove(filepath.Join(root, "proc/500/exe"))
	if failed() {
		t.Error("an unreadable program: reported failed")
	}
}

type noSystemd struct{}

func (noSystemd) FailedUnits(context.Context) ([]string, error) { return nil, ErrNoSystemd }

func TestInitUnitsFallsBackToOpenRC(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "run/openrc/failed"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"run/openrc/softlevel", "run/openrc/failed/crond"} {
		if err := os.WriteFile(filepath.Join(root, f), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := InitUnits{Systemd: noSystemd{}, OpenRC: OpenRC{Root: root}}.FailedUnits(context.Background())
	if err != nil || !slices.Equal(got, []string{"crond"}) {
		t.Errorf("FailedUnits = %v %v, want [crond]", got, err)
	}
	if _, err := (InitUnits{Systemd: noSystemd{}, OpenRC: OpenRC{Root: t.TempDir()}}).FailedUnits(context.Background()); !errors.Is(err, ErrNoSystemd) {
		t.Errorf("a host with neither init: %v, want ErrNoSystemd", err)
	}
}
