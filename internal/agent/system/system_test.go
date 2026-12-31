// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package system

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/rbferreira/epiak/internal/agentproto"
)

var t0 = time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)

// tree is a fixture root: a fake /proc, /run, /lib/modules and a state directory.
type tree struct {
	t     *testing.T
	root  string
	state string
}

func newTree(t *testing.T) *tree {
	t.Helper()
	tr := &tree{t: t, root: t.TempDir(), state: t.TempDir()}
	tr.write("proc/sys/kernel/tainted", "0\n")
	tr.write("proc/sys/kernel/random/boot_id", "boot-one\n")
	tr.write("proc/sys/kernel/osrelease", "6.8.12-4-pve\n")
	tr.write("proc/uptime", "3600.50 12000.00\n")
	tr.write("proc/vmstat", "nr_free_pages 1\noom_kill 0\n")
	return tr
}

func (tr *tree) write(rel, content string) {
	tr.t.Helper()
	p := filepath.Join(tr.root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		tr.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		tr.t.Fatal(err)
	}
}

func (tr *tree) opts() Options {
	return Options{Root: tr.root, StateDir: tr.state, Kmsg: "-", Now: func() time.Time { return t0 }}
}

// gather runs a collector and returns its series as "name{labels}" to value.
func gather(t *testing.T, cs ...prometheus.Collector) map[string]float64 {
	t.Helper()
	reg := prometheus.NewRegistry()
	for _, c := range cs {
		if err := reg.Register(c); err != nil {
			t.Fatal(err)
		}
	}
	mfs, err := reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]float64{}
	for _, mf := range mfs {
		for _, m := range mf.GetMetric() {
			var ls []string
			for _, l := range m.GetLabel() {
				ls = append(ls, l.GetName()+"="+l.GetValue())
			}
			slices.Sort(ls)
			out[mf.GetName()+"{"+strings.Join(ls, ",")+"}"] = m.GetGauge().GetValue()
		}
	}
	return out
}

func TestKernelFaultFlagsOnly(t *testing.T) {
	tr := newTree(t)
	// proprietary (0), machine check (4), out of tree (12), warning (9), unsigned (13)
	tr.write("proc/sys/kernel/tainted", fmt.Sprint(1<<0|1<<4|1<<12|1<<9|1<<13)+"\n")
	got := gather(t, New(tr.opts()).System())
	for _, want := range []string{"epiak_kernel_taint{flag=machine_check}", "epiak_kernel_taint{flag=warning}", "epiak_system_source{source=taint,state=ok}"} {
		if _, ok := got[want]; !ok {
			t.Errorf("missing %s in %v", want, got)
		}
	}
	for k := range got {
		if strings.HasPrefix(k, "epiak_kernel_taint") && !strings.Contains(k, "machine_check") && !strings.Contains(k, "warning") {
			t.Errorf("a flag that is not a fault: %s", k)
		}
	}
}

func TestHealthyKernelEmitsNoFlag(t *testing.T) {
	tr := newTree(t)
	for k := range gather(t, New(tr.opts()).System()) {
		if strings.HasPrefix(k, "epiak_kernel_taint") {
			t.Errorf("a healthy host emits %s", k)
		}
	}
}

// An unreadable source is an error state, never a zero.
func TestUnreadableTaintIsAnErrorNotZero(t *testing.T) {
	tr := newTree(t)
	if err := os.Remove(filepath.Join(tr.root, "proc/sys/kernel/tainted")); err != nil {
		t.Fatal(err)
	}
	got := gather(t, New(tr.opts()).System())
	if _, ok := got["epiak_system_source{source=taint,state=error}"]; !ok {
		t.Errorf("no error state: %v", got)
	}
}

func TestRebootRequired(t *testing.T) {
	for _, tc := range []struct {
		name   string
		setup  func(tr *tree)
		series string // the expected epiak_reboot_required, "" for absent
		state  string
	}{
		{"the marker", func(tr *tree) { tr.write("run/reboot-required", "*** System restart required ***\n") }, "1", "ok"},
		{"a newer kernel of the same flavor", func(tr *tree) {
			tr.write("lib/modules/6.8.12-4-pve/modules.dep", "")
			tr.write("lib/modules/6.10.1-1-pve/modules.dep", "")
		}, "1", "ok"},
		{"the newest kernel is the running one", func(tr *tree) {
			tr.write("lib/modules/6.8.12-4-pve/modules.dep", "")
			tr.write("lib/modules/6.5.13-6-pve/modules.dep", "")
		}, "0", "ok"},
		{"a newer kernel of another flavor is not compared", func(tr *tree) {
			tr.write("lib/modules/6.8.12-4-pve/modules.dep", "")
			tr.write("lib/modules/6.12.0-1-generic/modules.dep", "")
		}, "0", "ok"},
		{"6.10 is newer than 6.9", func(tr *tree) {
			tr.write("proc/sys/kernel/osrelease", "6.9.0-1-lts\n")
			tr.write("lib/modules/6.9.0-1-lts/modules.dep", "")
			tr.write("lib/modules/6.10.0-1-lts/modules.dep", "")
		}, "1", "ok"},
		{"no kernel files: the host cannot tell", func(tr *tree) {}, "", "unsupported"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr := newTree(t)
			tc.setup(tr)
			got := gather(t, New(tr.opts()).System())
			v, ok := got["epiak_reboot_required{}"]
			if tc.series == "" && ok {
				t.Errorf("a host that cannot tell reports %v", v)
			}
			if tc.series != "" && fmt.Sprint(v) != tc.series {
				t.Errorf("epiak_reboot_required = %v (present %v), want %s", v, ok, tc.series)
			}
			if _, ok := got["epiak_system_source{source=reboot_required,state="+tc.state+"}"]; !ok {
				t.Errorf("source state %s missing: %v", tc.state, got)
			}
			_, since := got["epiak_reboot_required_since_timestamp_seconds{}"]
			if since != (tc.series == "1") {
				t.Errorf("since present = %v for %q", since, tc.series)
			}
		})
	}
}

func TestParseKernel(t *testing.T) {
	for _, tc := range []struct {
		in     string
		ver    []int
		flavor string
	}{
		{"6.8.12-4-pve", []int{6, 8, 12, 4}, "pve"},
		{"5.15.0-91-generic", []int{5, 15, 0, 91}, "generic"},
		{"6.1.0-18-amd64", []int{6, 1, 0, 18}, ""},
		{"5.14.0-362.8.1.el9_3.x86_64", []int{5, 14, 0, 362, 8, 1}, ""},
		{"6.7.1-arch1-1", []int{6, 7, 1}, ""},
		{"6.6.14-0-lts", []int{6, 6, 14, 0}, "lts"},
		{"not-a-kernel", nil, "kernel"},
	} {
		v, f := parseKernel(tc.in)
		if !slices.Equal(v, tc.ver) || f != tc.flavor {
			t.Errorf("%s: %v %q, want %v %q", tc.in, v, f, tc.ver, tc.flavor)
		}
	}
}

// A reboot is told clean from unclean by the marker the agent leaves when the system stops it.
func TestShutdownVerdict(t *testing.T) {
	tr := newTree(t)

	// The first start is a baseline: no verdict, no event.
	first := New(tr.opts())
	if len(first.Pending()) != 0 {
		t.Fatalf("a first start raised %v", first.Pending())
	}
	if _, ok := gather(t, first.System())["epiak_last_shutdown_clean{}"]; ok {
		t.Error("a first start has a verdict")
	}

	// An agent restart on the same boot changes nothing, with or without the marker.
	first.Stop()
	again := New(tr.opts())
	if len(again.Pending()) != 0 {
		t.Errorf("an agent restart raised %v", again.Pending())
	}

	// The machine reboots after the system stopped the agent: clean.
	again.Stop()
	tr.write("proc/sys/kernel/random/boot_id", "boot-two\n")
	clean := New(tr.opts())
	ev := clean.Pending()
	if len(ev) != 1 || ev[0].Kind != agentproto.EventReboot || ev[0].Detail["shutdown"] != agentproto.ShutdownClean {
		t.Fatalf("clean reboot: %+v", ev)
	}
	if want := t0.Add(-3600*time.Second - 500*time.Millisecond).Truncate(time.Second); !ev[0].At.Equal(want) {
		t.Errorf("the reboot's time %v, want %v", ev[0].At, want)
	}
	if got := gather(t, clean.System())["epiak_last_shutdown_clean{}"]; got != 1 {
		t.Errorf("verdict %v, want 1", got)
	}

	// The next reboot with no marker (a crash, a power cut): unclean, and kept across agent restarts.
	tr.write("proc/sys/kernel/random/boot_id", "boot-three\n")
	unclean := New(tr.opts())
	var kinds []string
	for _, e := range unclean.Pending() {
		kinds = append(kinds, e.Detail["shutdown"])
	}
	if !slices.Contains(kinds, agentproto.ShutdownUnclean) {
		t.Fatalf("unclean reboot: %v", unclean.Pending())
	}
	if got := gather(t, New(tr.opts()).System())["epiak_last_shutdown_clean{}"]; got != 0 {
		t.Errorf("verdict after an agent restart %v, want 0", got)
	}
}

// A marker left by an update's restart does not make a later crash look clean.
func TestMarkerDoesNotOutliveTheNextStart(t *testing.T) {
	tr := newTree(t)
	New(tr.opts()).Stop() // first start, stopped for an update
	New(tr.opts())        // the new agent starts on the same boot and consumes the marker
	tr.write("proc/sys/kernel/random/boot_id", "boot-two\n")
	s := New(tr.opts()) // crash: no stop in between
	if e := s.Pending(); len(e) != 1 || e[0].Detail["shutdown"] != agentproto.ShutdownUnclean {
		t.Errorf("a crash after an update reads %+v", e)
	}
}

func TestEventsAreKeptUntilDelivered(t *testing.T) {
	tr := newTree(t)
	New(tr.opts())
	tr.write("proc/sys/kernel/random/boot_id", "boot-two\n")
	s := New(tr.opts())
	ev := s.Pending()
	if len(ev) != 1 {
		t.Fatalf("%+v", ev)
	}
	// The agent restarts before the server took the event: it is still pending.
	if again := New(tr.opts()).Pending(); len(again) != 1 || again[0].Key != ev[0].Key {
		t.Errorf("after a restart: %+v", again)
	}
	s.Delivered([]string{ev[0].Key})
	if again := New(tr.opts()).Pending(); len(again) != 0 {
		t.Errorf("after delivery: %+v", again)
	}
}

func TestPendingEventsAreCapped(t *testing.T) {
	s := New(Options{Root: t.TempDir(), Kmsg: "-"})
	for i := 0; i < agentproto.MaxEvents+10; i++ {
		s.raise(agentproto.HostEvent{Key: fmt.Sprint("k", i), Kind: agentproto.EventOOM})
	}
	p := s.Pending()
	if len(p) != agentproto.MaxEvents || p[len(p)-1].Key != fmt.Sprint("k", agentproto.MaxEvents+9) {
		t.Errorf("%d pending, last %s", len(p), p[len(p)-1].Key)
	}
}

// In a container the kernel is the node's: nothing of it is emitted, and the source says why.
func TestSealedHostSendsNoKernelSignals(t *testing.T) {
	tr := newTree(t)
	tr.write("proc/sys/kernel/tainted", "16\n")
	tr.write("run/reboot-required", "")
	o := tr.opts()
	o.Sealed = true
	s := New(o)
	got := gather(t, s.System())
	for k := range got {
		if strings.HasPrefix(k, "epiak_kernel_taint") || strings.HasPrefix(k, "epiak_last_shutdown_clean") {
			t.Errorf("a container sends %s", k)
		}
	}
	if _, ok := got["epiak_system_source{source=host_kernel,state=container}"]; !ok {
		t.Errorf("no host_kernel source: %v", got)
	}
	if got["epiak_reboot_required{}"] != 1 {
		t.Errorf("the container's own marker is lost: %v", got)
	}
	if len(s.Pending()) != 0 {
		t.Errorf("a container raised %v", s.Pending())
	}
}

func TestOOMEventFromTheKernelLog(t *testing.T) {
	for _, tc := range []struct {
		raw     string
		ok      bool
		process string
		scope   string
	}{
		{"6,1234,5678,-;Out of memory: Killed process 4321 (stress-ng) total-vm:1kB, anon-rss:1kB", true, "stress-ng", "host"},
		{"6,1235,5679,-;Memory cgroup out of memory: Killed process 77 (java) total-vm:1kB\n SUBSYSTEM=x", true, "java", "cgroup"},
		{"6,1236,5680,-;Out of memory: Killed process 5 (a b\x1b[31mred;rm -rf)", true, "a?b??31mred?rm?-rf", "host"},
		{"6,1237,5681,-;usb 1-1: new high-speed device", false, "", ""},
		{"6,1238,5682,-;a user wrote: Killed process 1 (init)", false, "", ""},
	} {
		r, ok := parseRecord(tc.raw)
		if !ok {
			t.Fatalf("%q does not parse", tc.raw)
		}
		e, ok := oomEvent("abcd", r)
		if ok != tc.ok {
			t.Errorf("%q: ok %v", tc.raw, ok)
			continue
		}
		if ok && (e.Detail["process"] != tc.process || e.Detail["scope"] != tc.scope || e.Kind != agentproto.EventOOM || !strings.HasPrefix(e.Key, "oom:abcd:")) {
			t.Errorf("%q: %+v", tc.raw, e)
		}
	}
	long := clean(strings.Repeat("x", 100), 32)
	if len(long) != 32 {
		t.Errorf("a name is cut at 32: %d", len(long))
	}
}

// The two lines the kernel writes for a kill, as the agent reads them (issue #329): the one that
// says what ran out, and the one that names the victim.
func TestOOMKnowsWhoseLimitWasHit(t *testing.T) {
	const pid = "3270333"
	memcg := func(constraint, oom, task string) string {
		return "oom-kill:constraint=" + constraint + ",nodemask=(null),cpuset=ns,mems_allowed=0,oom_memcg=" + oom + ",task_memcg=" + task + ",task=notes-server,pid=" + pid + ",uid=100000"
	}
	hex64 := strings.Repeat("ab12", 16)
	for _, tc := range []struct {
		name, hint, kill        string
		scope, kind, place, who string
	}{
		{"a guest that reached its limit", memcg("CONSTRAINT_MEMCG", "/lxc/117", "/lxc/117/ns/system.slice/notes.service"),
			"Memory cgroup out of memory: Killed process " + pid + " (notes-server) total-vm:5491624kB, anon-rss:4052248kB", "cgroup", "lxc", "117", "notes-server"},
		{"a guest on a newer layout", memcg("CONSTRAINT_MEMCG", "/lxc.payload.117", "/lxc.payload.117/system.slice/x.service"),
			"Memory cgroup out of memory: Killed process " + pid + " (notes-server)", "cgroup", "lxc", "117", "notes-server"},
		{"the whole machine", memcg("CONSTRAINT_NONE", "/", "/user.slice/user-1000.slice/session-3.scope"),
			"Out of memory: Killed process " + pid + " (notes-server) total-vm:1kB", "host", "", "", "notes-server"},
		{"a cpuset is the machine's too", memcg("CONSTRAINT_CPUSET", "/", "/x"),
			"Out of memory: Killed process " + pid + " (notes-server)", "host", "", "", "notes-server"},
		{"a docker container", memcg("CONSTRAINT_MEMCG", "/system.slice/docker-"+hex64+".scope", "/system.slice/docker-"+hex64+".scope"),
			"Memory cgroup out of memory: Killed process " + pid + " (notes-server)", "cgroup", "container", hex64[:12], "notes-server"},
		{"a docker container on cgroupfs", memcg("CONSTRAINT_MEMCG", "/docker/"+hex64, "/docker/"+hex64),
			"Memory cgroup out of memory: Killed process " + pid + " (notes-server)", "cgroup", "container", hex64[:12], "notes-server"},
		{"a podman container", memcg("CONSTRAINT_MEMCG", "/machine.slice/libpod-"+hex64+".scope", "/machine.slice/libpod-"+hex64+".scope"),
			"Memory cgroup out of memory: Killed process " + pid + " (notes-server)", "cgroup", "container", hex64[:12], "notes-server"},
		{"a service with a limit", memcg("CONSTRAINT_MEMCG", "/system.slice/foo.service", "/system.slice/foo.service"),
			"Memory cgroup out of memory: Killed process " + pid + " (notes-server)", "cgroup", "service", "foo.service", "notes-server"},
		{"another kind of group", memcg("CONSTRAINT_MEMCG", "/user.slice/user-1000.slice", "/user.slice/user-1000.slice/session-3.scope"),
			"Memory cgroup out of memory: Killed process " + pid + " (notes-server)", "cgroup", "other", "user-1000.slice", "notes-server"},
		{"a line cut short", "oom-kill:constraint=CONSTRAINT_MEMCG,nodemask=(null),oom_mem",
			"Memory cgroup out of memory: Killed process " + pid + " (notes-server)", "cgroup", "", "", "notes-server"},
		{"a task that names itself pid 1", "oom-kill:constraint=CONSTRAINT_MEMCG,nodemask=(null),cpuset=ns,mems_allowed=0,oom_memcg=/lxc/117,task_memcg=/lxc/117/ns,task=x,pid=1,uid=0,pid=" + pid + ",uid=100000",
			"Memory cgroup out of memory: Killed process " + pid + " (x,pid=1,uid=0)", "cgroup", "lxc", "117", "x?pid?1?uid?0"},
		{"a cgroup name with a space and a comma", memcg("CONSTRAINT_MEMCG", "/system.slice/my app,x.service", "/x"),
			"Memory cgroup out of memory: Killed process " + pid + " (notes-server)", "cgroup", "service", "my?app?x.service", "notes-server"},
		{"a cgroup hint never turns the line's own word around", memcg("CONSTRAINT_NONE", "/", "/x"),
			"Memory cgroup out of memory: Killed process " + pid + " (notes-server)", "cgroup", "", "", "notes-server"},
		{"odd characters in the names", memcg("CONSTRAINT_MEMCG", "/system.slice/we\x1b[31mird;rm.service", "/x"),
			"Memory cgroup out of memory: Killed process " + pid + " (a\x1b[31m b)", "cgroup", "service", "we??31mird?rm.service", "a??31m?b"},
		{"a hint for another process is ignored", "oom-kill:constraint=CONSTRAINT_MEMCG,oom_memcg=/lxc/9,pid=1,uid=0",
			"Out of memory: Killed process " + pid + " (notes-server)", "host", "", "", "notes-server"},
		{"an older kernel, no hint", "",
			"Memory cgroup out of memory: Killed process " + pid + " (notes-server)", "cgroup", "", "", "notes-server"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var hint *oomHint
			if tc.hint != "" {
				if h, ok := parseOOMLine(tc.hint); ok {
					hint = &h
				} else if !strings.Contains(tc.name, "cut short") {
					t.Fatalf("the oom-kill line does not parse: %q", tc.hint)
				}
			}
			r, ok := parseRecord("3,500,9000,-;" + tc.kill)
			if !ok {
				t.Fatal("record")
			}
			e, ok := oomEventWith("abcd", r, hint)
			if !ok {
				t.Fatalf("not an event: %q", tc.kill)
			}
			d := e.Detail
			if d["scope"] != tc.scope || d["place_kind"] != tc.kind || d["place"] != tc.place || d["process"] != tc.who {
				t.Errorf("got %v", d)
			}
		})
	}
	// An "oom-kill:" line is not itself an event, and a line that merely starts like one is not a hint.
	if _, ok := parseOOMLine("oom-kill: nothing useful"); ok {
		t.Error("a hint without a constraint")
	}
	if _, ok := parseOOMLine("usb 1-1: oom-kill:constraint=CONSTRAINT_MEMCG,"); ok {
		t.Error("a hint that does not start the line")
	}
	// A line cut before its tail has no pid to pair with: it is no hint.
	long := "oom-kill:constraint=CONSTRAINT_MEMCG,oom_memcg=/" + strings.Repeat("x", 5000) + ",task_memcg=/x,task=a,pid=5,uid=0"
	if h, ok := parseOOMLine(long); ok {
		t.Errorf("a line cut at the limit is a hint: %+v", h)
	}
	if h, ok := parseOOMLine("oom-kill:constraint=CONSTRAINT_MEMCG,oom_memcg=/" + strings.Repeat("x", 400) + ",task_memcg=/x,task=a,pid=5,uid=0"); ok && len(h.cgroup) > 256 {
		t.Errorf("a long cgroup is bounded: %d", len(h.cgroup))
	}
}

// A hint belongs to the kill that follows it. One whose kill was never read does not turn a later
// kill of another cgroup into the whole machine's, or the other way round.
func TestAnOldOOMHintIsForgotten(t *testing.T) {
	tr := newTree(t)
	s := New(tr.opts())
	s.boot = "boot-one"
	lines := []string{
		"6,100,1000,-;oom-kill:constraint=CONSTRAINT_MEMCG,nodemask=(null),oom_memcg=/lxc/117,task_memcg=/lxc/117/ns,task=a,pid=11,uid=0",
		// its kill never arrives; much later another one does, for the same pid by chance
		"6,300,2000,-;Out of memory: Killed process 11 (a) total-vm:1kB",
	}
	i := 0
	s.kmsg = &kmsgReader{rd: func(_ int, p []byte) (int, error) {
		if i == len(lines) {
			return 0, os.ErrClosed
		}
		n := copy(p, lines[i])
		i++
		return n, nil
	}}
	s.readOOM()
	pend := s.Pending()
	if len(pend) != 1 || pend[0].Detail["scope"] != "host" || pend[0].Detail["place"] != "" {
		t.Fatalf("a stale hint was used: %+v", pend)
	}
}

// A busy kernel log (firewall log rules without a limit, AppArmor denials) is read whole each
// round: an OOM kill among a thousand other lines of the minute is not lost.
func TestOOMKillInABusyLogIsRead(t *testing.T) {
	tr := newTree(t)
	s := New(tr.opts())
	s.boot = "boot-one"
	var lines []string
	for i := range 1000 {
		lines = append(lines, fmt.Sprintf("4,%d,1000,-;IN=eth0 OUT= SRC=192.0.2.%d DST=198.51.100.1 PROTO=TCP", 100+i, i%250))
	}
	lines[700] = "3,800,1000,-;oom-kill:constraint=CONSTRAINT_NONE,nodemask=(null),cpuset=/,mems_allowed=0,global_oom,task_memcg=/system.slice/db.service,task=postgres,pid=4242,uid=105"
	lines[701] = "3,801,1000,-;Out of memory: Killed process 4242 (postgres) total-vm:1kB"
	i := 0
	s.kmsg = &kmsgReader{rd: func(_ int, p []byte) (int, error) {
		if i == len(lines) {
			return 0, os.ErrClosed
		}
		n := copy(p, lines[i])
		i++
		return n, nil
	}}
	s.readOOM()
	if p := s.Pending(); len(p) != 1 || p[0].Detail["process"] != "postgres" {
		t.Fatalf("events %+v, want the one kill", p)
	}
}

// With no kernel log to read, the growth of the counter is the event, without a name.
func TestOOMFallsBackToTheVmstatCounter(t *testing.T) {
	tr := newTree(t)
	s := New(tr.opts()) // Kmsg "-": never read
	gather(t, s.System())
	if len(s.Pending()) != 0 {
		t.Fatalf("the first round is a baseline: %+v", s.Pending())
	}
	tr.write("proc/vmstat", "oom_kill 3\n")
	gather(t, s.System())
	p := s.Pending()
	if len(p) != 1 || p[0].Kind != agentproto.EventOOM || p[0].Detail["count"] != "3" || p[0].Detail["process"] != "" {
		t.Errorf("%+v", p)
	}
	gather(t, s.System())
	if len(s.Pending()) != 1 {
		t.Errorf("the same count twice raised another event: %+v", s.Pending())
	}
}

func TestUpdates(t *testing.T) {
	tr := newTree(t)
	tr.write("var/lib/dpkg/status", "")
	tr.write("var/lib/apt/lists/x", "")
	aptOut := `Reading package lists...
Inst libssl3 [3.0.11-1] (3.0.13-1 Debian-Security:12/stable-security [amd64])
Inst nginx [1.22.0-1] (1.22.1-9 Debian:12.5/stable [amd64])
Inst linux-image [6.1.0-17] (6.1.0-18 Debian-Security:12/stable-security [amd64])
Conf libssl3 (3.0.13-1 Debian-Security:12/stable-security [amd64])
`
	var (
		mu    sync.Mutex
		calls [][]string
	)
	seen := func() [][]string { mu.Lock(); defer mu.Unlock(); return slices.Clone(calls) }
	o := tr.opts()
	o.Exec = func(_ context.Context, name string, args ...string) ([]byte, int, error) {
		mu.Lock()
		defer mu.Unlock()
		calls = append(calls, append([]string{name}, args...))
		return []byte(aptOut), 0, nil
	}
	now := t0
	o.Now = func() time.Time { return now }
	s := New(o)
	u := s.Updates()

	// Within the first minute nothing runs, and nothing is reported as zero.
	got := gather(t, u)
	if len(seen()) != 0 || len(got) != 0 {
		t.Fatalf("before the first count: calls %v series %v", seen(), got)
	}
	now = t0.Add(2 * time.Minute)
	gather(t, u) // starts the count in the background, which a round never waits for
	for i := 0; i < 200; i++ {
		s.upd.mu.Lock()
		done := s.upd.res != nil
		s.upd.mu.Unlock()
		if done {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	got = gather(t, u)
	if got["epiak_updates_pending{kind=all}"] != 3 || got["epiak_updates_pending{kind=security}"] != 2 {
		t.Errorf("counts: %v", got)
	}
	if got["epiak_updates_security_since_timestamp_seconds{}"] != float64(now.Unix()) {
		t.Errorf("security since: %v", got)
	}
	if _, ok := got["epiak_system_source{source=updates,state=ok}"]; !ok {
		t.Errorf("source: %v", got)
	}
	// Never the network, never a shell: the one command is the simulation, with fixed arguments.
	want := []string{"apt-get", "-s", "-o", "Debug::NoLocking=1", "upgrade"}
	if c := seen(); len(c) != 1 || !slices.Equal(c[0], want) {
		t.Errorf("command %v, want %v", c, want)
	}

	// Nothing changed on disk: no new count, however long it has been.
	now = t0.Add(5 * time.Hour)
	gather(t, u)
	time.Sleep(20 * time.Millisecond)
	if c := seen(); len(c) != 1 {
		t.Errorf("a count ran with no change on disk: %v", c[1:])
	}
	// A change on disk after the debounce starts one.
	tr.write("var/lib/dpkg/status", "changed")
	if err := os.Chtimes(filepath.Join(tr.root, "var/lib/dpkg/status"), now, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if !s.upd.due(now, apt) {
		t.Error("a change on disk is not due")
	}
}

func TestUpdatesFailureIsNotZero(t *testing.T) {
	tr := newTree(t)
	tr.write("var/lib/dpkg/status", "")
	o := tr.opts()
	o.Exec = func(context.Context, string, ...string) ([]byte, int, error) { return nil, 100, nil }
	s := New(o)
	s.upd.detect()
	s.upd.refresh(context.Background())
	got := gather(t, s.Updates())
	if _, ok := got["epiak_updates_pending{kind=all}"]; ok {
		t.Errorf("a failed count reports a number: %v", got)
	}
	if _, ok := got["epiak_system_source{source=updates,state=error}"]; !ok {
		t.Errorf("no error state: %v", got)
	}
}

func TestNoPackageManagerIsUnsupported(t *testing.T) {
	tr := newTree(t)
	got := gather(t, New(tr.opts()).Updates())
	if _, ok := got["epiak_system_source{source=updates,state=unsupported}"]; !ok {
		t.Errorf("%v", got)
	}
}

func TestParsers(t *testing.T) {
	if all, sec := parseApt("Inst a [1] (2 Ubuntu:22.04/jammy-security [amd64])\nInst b [1] (2 Ubuntu:22.04/jammy-updates [amd64])\nRemv c [1]\n"); all != 2 || sec != 1 {
		t.Errorf("apt: %d %d", all, sec)
	}
	dnf := "\nkernel.x86_64   5.14.0-362.el9   baseos\nopenssl.x86_64   3.0.7-27.el9   baseos\n\nObsoleting Packages\nold.x86_64  1  repo\n"
	if n := parseDnf(dnf); n != 2 {
		t.Errorf("dnf: %d", n)
	}
	if n := parseApk("Installed:  Available:\nmusl-1.2.4-r0  <  1.2.4-r1\nbusybox-1.36-r0  <  1.36-r1\n"); n != 2 {
		t.Errorf("apk: %d", n)
	}
}

// fakeLog is a kernel log a test wrote: the reader from its start gets every line, the one from
// its end the lines added after it was opened.
type fakeLog struct{ lines []string }

func (l *fakeLog) open(start bool) (*kmsgReader, error) {
	i := len(l.lines)
	if start {
		i = 0
	}
	return &kmsgReader{rd: func(_ int, p []byte) (int, error) {
		if i >= len(l.lines) {
			return 0, syscall.EAGAIN
		}
		n := copy(p, l.lines[i])
		i++
		return n, nil
	}}, nil
}

// A warning of the early boot, as the kernel logged it, before the agent started.
var bootWarning = []string{
	"6,410,412000,-;x86/cpu: something ordinary",
	"4,411,413000,-;------------[ cut here ]------------",
	"4,412,413100,-;CPA detected W^X violation: 8000000000000123 -> 0000000000000123 range: 0xffffffffc0400000 - 0xffffffffc0400fff PFN 100e00",
	"4,413,413200,-;WARNING: arch/x86/mm/pat/set_memory.c:721 at __change_page_attr_set_clr+0xdfd/0x1250, CPU#0: swapper/0/0",
	"4,414,413300,-;Modules linked in:",
	"4,415,413400,-;Call Trace:",
}

func kernelFaults(s *Signals) []agentproto.HostEvent {
	var out []agentproto.HostEvent
	for _, e := range s.Pending() {
		if e.Kind == agentproto.EventKernelFault {
			out = append(out, e)
		}
	}
	return out
}

// A fault the kernel logged before the agent started is read from the log of the boot, once: with
// where it happened, the kernel's words and its release. An agent that restarts in the same boot
// does not raise it again, and still finds what was logged while it was down.
func TestKernelFaultOfTheBootIsRead(t *testing.T) {
	tr := newTree(t)
	log := &fakeLog{lines: slices.Clone(bootWarning)}
	start := func() *Signals {
		o := tr.opts()
		o.Kmsg = "fake"
		s := New(o)
		s.logOpener = log.open
		return s
	}
	s := start()
	gather(t, s.System())
	got := kernelFaults(s)
	if len(got) != 1 {
		t.Fatalf("%d kernel faults, want 1: %+v", len(got), s.Pending())
	}
	d := got[0].Detail
	if d["flag"] != "warning" || d["where"] != "arch/x86/mm/pat/set_memory.c:721" || d["func"] != "__change_page_attr_set_clr" ||
		!strings.HasPrefix(d["msg"], "CPA detected W^X violation") || d["release"] != "6.8.12-4-pve" {
		t.Errorf("detail %v", d)
	}
	// One hour of uptime, logged 0.4132 s after the boot.
	if want := t0.Add(-3600500 * time.Millisecond).Add(413200 * time.Microsecond).Truncate(time.Millisecond); !got[0].At.Equal(want) {
		t.Errorf("at %s, want %s", got[0].At, want)
	}
	s.Delivered([]string{got[0].Key})

	// The same boot, the agent restarted: nothing new. Then an oops arrives while it runs.
	s = start()
	gather(t, s.System())
	if got := kernelFaults(s); len(got) != 0 {
		t.Fatalf("a restart raised the fault again: %+v", got)
	}
	log.lines = append(log.lines,
		"1,500,900000000,-;BUG: kernel NULL pointer dereference, address: 0000000000000008",
		"4,501,900000100,-;Oops: Oops: 0002 [#1] SMP NOPTI",
		// A process can write a line that looks like the kernel's; its facility gives it away.
		"12,502,900000200,-;WARNING: kernel/fake.c:1 at nothing+0x1/0x2, CPU#0: evil/1")
	gather(t, s.System())
	got = kernelFaults(s)
	if len(got) != 1 || got[0].Detail["flag"] != "oops" || !strings.HasPrefix(got[0].Detail["msg"], "BUG: kernel NULL pointer dereference") {
		t.Fatalf("got %+v, want one oops", got)
	}

	// Another boot numbers its log from the start: the same warning is that boot's own.
	tr.write("proc/sys/kernel/random/boot_id", "boot-two\n")
	log.lines = slices.Clone(bootWarning)
	s = start()
	gather(t, s.System())
	if got := kernelFaults(s); len(got) != 2 || got[1].Detail["flag"] != "warning" || got[1].Key == "kfault:"+short("boot-one")+":413" {
		t.Fatalf("the next boot's fault was not raised: %+v", got)
	}
}

func TestKernelFaultHeaders(t *testing.T) {
	for _, tc := range []struct {
		line, flag, where, fn, msg string
	}{
		{"4,9,1,-;WARNING: CPU: 3 PID: 1234 at drivers/net/x.c:88 x_poll+0x12/0x34 [x]", "warning", "drivers/net/x.c:88", "x_poll", ""},
		{"2,9,1,-;kernel BUG at mm/slub.c:4242!", "oops", "mm/slub.c:4242", "", ""},
		{"0,9,1,-;watchdog: BUG: soft lockup - CPU#3 stuck for 23s! [kworker/3:1:123]", "soft_lockup", "", "", "CPU#3 stuck for 23s"},
		{"1,9,1,-;BUG: Bad page state in process java  pfn:1a2b3", "bad_page", "", "", "BUG: Bad page state in process java  pfn:1a2b3"},
		{"2,9,1,-;mce: [Hardware Error]: CPU 2: Machine Check Exception: 5 Bank 4: b200000000070005", "machine_check", "", "", "CPU 2: Machine Check Exception: 5 Bank 4: b200000000070005"},
		{"6,9,1,-;mce: [Hardware Error]: Machine check events logged", "", "", "", ""},
		{"4,9,1,-;WARNING: something a driver printed", "", "", "", ""},
		{"6,9,1,-;usb 1-1: WARNING: CPU: 3 PID: 1 at a.c:1 f+0x1/0x2", "", "", "", ""},
	} {
		r, _ := parseRecord(tc.line)
		d, ok := faultOf(r, record{})
		if ok != (tc.flag != "") || d["flag"] != tc.flag || d["where"] != tc.where || d["func"] != tc.fn || d["msg"] != tc.msg {
			t.Errorf("%q: got %v %v", tc.line, d, ok)
		}
	}
	if got := plain("a `b` <c> [d]\x1b*", 64); got != "a ?b? ?c> ?d???" {
		t.Errorf("plain: %q", got)
	}
}
