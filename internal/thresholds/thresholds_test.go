// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package thresholds

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/incident"
	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/query"
)

var ctx = context.Background()

type fakeQuery struct {
	mu     sync.Mutex
	values map[string][]query.Sample // expression → samples
}

func (f *fakeQuery) Vector(_ context.Context, expr string, _ time.Time) ([]query.Sample, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.values[expr], nil
}

func (f *fakeQuery) set(expr string, s ...query.Sample) {
	f.mu.Lock()
	f.values[expr] = s
	f.mu.Unlock()
}

type report struct {
	key     string
	failing bool
	reason  string
}

type fakeEngine struct {
	nodes   map[string]inventory.Node
	reports []report
	forgot  map[string]string
	stopped []string
}

func (f *fakeEngine) Ensure(n inventory.Node) { f.nodes[n.Key] = n }
func (f *fakeEngine) Report(key string, failing bool, reason string, _ time.Time) {
	f.reports = append(f.reports, report{key, failing, reason})
}
func (f *fakeEngine) Forget(_ context.Context, key, resolution string) { f.forgot[key] = resolution }
func (f *fakeEngine) ForgetBy(_ context.Context, key, resolution, by string) {
	f.forgot[key] = resolution + " by " + by
}
func (f *fakeEngine) DataStopped(_ context.Context, key, why string, _ time.Time) {
	f.stopped = append(f.stopped, key+" "+why)
}

// state is the last reported state of key: "", "failing" or "ok".
func (f *fakeEngine) state(key string) string {
	for i := len(f.reports) - 1; i >= 0; i-- {
		if f.reports[i].key == key {
			if f.reports[i].failing {
				return "failing"
			}
			return "ok"
		}
	}
	return ""
}

func newEnv(t *testing.T) (*Evaluator, *fakeQuery, *fakeEngine, *clock.Fake) {
	t.Helper()
	d, err := db.Open(ctx, filepath.Join(t.TempDir(), "epiak.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	clk := clock.NewFake(time.Date(2026, 10, 14, 12, 0, 0, 0, time.UTC))
	st := NewStore(d, clk)
	for _, def := range []Definition{
		{Package: "linux", Name: "Disk usage", Expr: "disk_used_percent", Op: ">", Unit: Percent, Value: 90, ForS: 300, Severity: inventory.High},
		{Package: "linux", Name: "Temperature", Expr: "temp_celsius", Op: ">", Unit: "°C", Value: 80, ForS: 300, Severity: inventory.Medium},
	} {
		if err := st.Define(ctx, def); err != nil {
			t.Fatal(err)
		}
	}
	q := &fakeQuery{values: map[string][]query.Sample{}}
	eng := &fakeEngine{nodes: map[string]inventory.Node{}, forgot: map[string]string{}}
	ev := &Evaluator{Store: st, Query: q, Engine: eng, Clock: clk, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		HostOf: func(context.Context) map[string]string { return map[string]string{"node-web1": "web1"} }, Interval: 30 * time.Second}
	return ev, q, eng, clk
}

func step(ev *Evaluator, clk *clock.Fake, d time.Duration) {
	for elapsed := time.Duration(0); elapsed < d; elapsed += 30 * time.Second {
		clk.Advance(30 * time.Second)
		ev.Once(ctx)
	}
}

func TestMarginsOfADR0005(t *testing.T) {
	ev, q, eng, clk := newEnv(t)
	disk := map[string]string{"__name__": "disk_used_percent", "job": "node-web1", "instance": "192.0.2.10:9100", "mountpoint": "/"}
	temp := map[string]string{"job": "node-x", "instance": "192.0.2.11:9100", "sensor": "cpu"}
	dk, tk := Key(1, disk), Key(2, temp)
	q.set("disk_used_percent", query.Sample{Labels: disk, Value: 95})
	q.set("temp_celsius", query.Sample{Labels: temp, Value: 81})
	step(ev, clk, 4*time.Minute+30*time.Second)
	if eng.state(dk) != "" || eng.state(tk) != "" {
		t.Fatal("fired before the 5-minute duration")
	}
	step(ev, clk, time.Minute)
	if eng.state(dk) != "failing" || eng.state(tk) != "failing" {
		t.Fatalf("not fired after 5 minutes: %v", eng.reports)
	}
	n := eng.nodes[dk]
	if n.Name != "Disk usage · web1 · mountpoint=/" || len(n.Parents) != 1 || n.Parents[0] != "host:web1" || !n.Quiet || n.Severity != inventory.High || n.ReleaseS != 300 {
		t.Errorf("disk node (held by its host, released after its 300 s again): %+v", n)
	}
	if n.Host != "web1" || eng.nodes[tk].Host != "" {
		t.Errorf("a host's series belong to it, so disabling it silences them (spec 020): %q and %q", n.Host, eng.nodes[tk].Host)
	}
	if n := eng.nodes[tk]; n.Name != "Temperature · 192.0.2.11:9100 · sensor=cpu" || n.Quiet || n.ReleaseS != 0 {
		t.Errorf("temperature node: %+v", n)
	}
	for _, c := range []struct {
		disk, temp float64
		want       string
	}{
		{89, 79, "failing"},   // inside the margins
		{88, 78.4, "failing"}, // on the margin: not past it
		{87.9, 78.3, "ok"},    // past it: closed
	} {
		q.set("disk_used_percent", query.Sample{Labels: disk, Value: c.disk})
		q.set("temp_celsius", query.Sample{Labels: temp, Value: c.temp})
		step(ev, clk, 30*time.Second)
		if eng.state(dk) != c.want || eng.state(tk) != c.want {
			t.Errorf("disk %v, temperature %v: %s and %s, want %s", c.disk, c.temp, eng.state(dk), eng.state(tk), c.want)
		}
	}
}

// After a restart, a series whose incident is open resumes as firing: still past the limit it
// keeps the incident, back under it resolves it, and gone it closes as no data.
func TestResume(t *testing.T) {
	ev, q, eng, clk := newEnv(t)
	a, b, c := map[string]string{"job": "node-web1", "mountpoint": "/a"}, map[string]string{"job": "node-web1", "mountpoint": "/b"},
		map[string]string{"job": "node-web1", "mountpoint": "/c"}
	ev.Resume(map[string]string{Key(1, a): "disk a", Key(1, b): "disk b", Key(1, c): "disk c"})
	q.set("disk_used_percent", query.Sample{Labels: a, Value: 99}, query.Sample{Labels: b, Value: 50})
	step(ev, clk, 30*time.Second)
	if eng.state(Key(1, a)) != "failing" || eng.state(Key(1, b)) != "ok" {
		t.Errorf("resumed: a %s, b %s", eng.state(Key(1, a)), eng.state(Key(1, b)))
	}
	step(ev, clk, 6*time.Minute)
	if eng.forgot[Key(1, c)] != incident.NoData || eng.forgot[Key(1, a)] != "" {
		t.Errorf("forgot = %v", eng.forgot)
	}
}

func TestNoDataAndDisabled(t *testing.T) {
	ev, q, eng, clk := newEnv(t)
	disk := map[string]string{"job": "node-web1", "mountpoint": "/"}
	dk := Key(1, disk)
	q.set("disk_used_percent", query.Sample{Labels: disk, Value: 99})
	step(ev, clk, 6*time.Minute)
	q.set("disk_used_percent")
	step(ev, clk, 4*time.Minute)
	if _, gone := eng.forgot[dk]; gone {
		t.Fatal("closed before the duration without data")
	}
	step(ev, clk, 2*time.Minute)
	if eng.forgot[dk] != incident.NoData {
		t.Errorf("no data: %v", eng.forgot)
	}

	// Disabling a threshold closes its incidents; adjusting it applies at the next evaluation.
	temp := map[string]string{"job": "node-x"}
	q.set("temp_celsius", query.Sample{Labels: temp, Value: 85})
	step(ev, clk, 6*time.Minute)
	th, err := ev.Store.Get(ctx, 2)
	if err != nil {
		t.Fatal(err)
	}
	th.Value = 90
	th, err = ev.Store.Update(ctx, th)
	if err != nil || th.EffectiveMargin() != 1.8 || th.Defaults.Value != 80 {
		t.Fatalf("adjusted: %+v %v", th, err)
	}
	step(ev, clk, 30*time.Second)
	if eng.state(Key(2, temp)) != "ok" {
		t.Errorf("a raised threshold must close the incident at 85 (< 90 - 1.8): %s", eng.state(Key(2, temp)))
	}
	th.Enabled = false
	if _, err := ev.Store.Update(ctx, th); err != nil {
		t.Fatal(err)
	}
	step(ev, clk, 30*time.Second)
	if eng.forgot[Key(2, temp)] != incident.Removed {
		t.Errorf("disabled: %v", eng.forgot)
	}
	// A package update keeps the user's adjustments.
	if err := ev.Store.Define(ctx, Definition{Package: "linux", Name: "Temperature", Expr: "temp_celsius2", Op: ">", Unit: "°C",
		Value: 75, ForS: 600, Severity: inventory.Medium}); err != nil {
		t.Fatal(err)
	}
	th, _ = ev.Store.Get(ctx, 2)
	if th.Value != 90 || th.Enabled || th.Expr != "temp_celsius2" || th.Defaults.Value != 75 {
		t.Errorf("after a package update: %+v", th)
	}
}

// A package's threshold watches only its own hosts, finds an agent's host by its label, and names
// its objects so they read in the reader's language (spec 005, research R7).
func TestPackageThresholds(t *testing.T) {
	ev, q, eng, clk := newEnv(t)
	ev.PackageOf = func(context.Context) map[string][]string {
		return map[string][]string{"web1": {"linux"}, "web2": {"linux"}}
	}
	ev.Describe = func(pkg, name string) []string {
		if pkg == "linux" && name == "Disk usage" {
			return []string{"mountpoint"}
		}
		return nil
	}
	web1 := map[string]string{"job": "node", "host": "web1", "mountpoint": "/var", "device": "/dev/sda1"}
	other := map[string]string{"job": "node", "host": "db1", "mountpoint": "/"} // db1 has no package
	noHost := map[string]string{"job": "node-x", "mountpoint": "/"}
	q.set("disk_used_percent", query.Sample{Labels: web1, Value: 95}, query.Sample{Labels: other, Value: 95}, query.Sample{Labels: noHost, Value: 95})
	step(ev, clk, 6*time.Minute)
	if eng.state(Key(1, web1)) != "failing" {
		t.Fatalf("web1 did not fire: %v", eng.reports)
	}
	if eng.state(Key(1, other)) != "" || eng.state(Key(1, noHost)) != "" {
		t.Errorf("a host outside the package fired: %v", eng.reports)
	}
	n := eng.nodes[Key(1, web1)]
	if n.Name != "@linux_Disk usage|web1|/var" || len(n.Parents) != 1 || n.Parents[0] != "host:web1" {
		t.Errorf("node: %+v", n)
	}
	for _, r := range eng.reports {
		if r.failing && !strings.HasSuffix(r.reason, "|linux_Disk usage") {
			t.Errorf("reason without the threshold's id: %q", r.reason)
		}
	}
}

// A host's own values for a threshold: only that host changes; disabled for it, its incident
// closes; given back, the package's values return (spec 005, FR-005).
func TestOverrides(t *testing.T) {
	ev, q, eng, clk := newEnv(t)
	if err := ev.Store.db.Write(ctx, func(tx *sql.Tx) error {
		for _, h := range []string{"web1", "db1"} {
			if _, err := tx.Exec(`INSERT INTO hosts (name, address, created_at, updated_at) VALUES (?, '192.0.2.1', 'x', 'x')`, h); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	web1 := map[string]string{"job": "node", "host": "web1", "mountpoint": "/"}
	db1 := map[string]string{"job": "node", "host": "db1", "mountpoint": "/"}
	q.set("disk_used_percent", query.Sample{Labels: web1, Value: 95}, query.Sample{Labels: db1, Value: 95})
	// db1 is a database server: its disk alerts at 98 only.
	v := 98.0
	o, err := ev.Store.SetOverride(ctx, Override{ThresholdID: 1, Host: "db1", Value: &v, Enabled: true})
	if err != nil || o.Version != 1 || *o.Value != 98 {
		t.Fatalf("set: %+v, err %v", o, err)
	}
	if _, err := ev.Store.SetOverride(ctx, Override{ThresholdID: 1, Host: "db1", Value: &v, Enabled: true}); !errors.Is(err, ErrVersionConflict) {
		t.Errorf("a second creation: %v", err)
	}
	if _, err := ev.Store.SetOverride(ctx, Override{ThresholdID: 1, Host: "nobody", Enabled: true}); !errors.Is(err, ErrNoHost) {
		t.Errorf("unknown host: %v", err)
	}
	step(ev, clk, 6*time.Minute)
	if eng.state(Key(1, web1)) != "failing" || eng.state(Key(1, db1)) != "" {
		t.Fatalf("web1 fires, db1 does not: %v", eng.reports)
	}
	// Disabled for web1: its incident closes.
	o2, err := ev.Store.SetOverride(ctx, Override{ThresholdID: 1, Host: "web1", Enabled: false})
	if err != nil {
		t.Fatal(err)
	}
	step(ev, clk, time.Minute)
	if eng.forgot[Key(1, web1)] != incident.Removed {
		t.Errorf("disabled for web1: %v", eng.forgot)
	}
	// Back to the package's values for both.
	if err := ev.Store.DeleteOverride(ctx, 1, "web1", o2.Version); err != nil {
		t.Fatal(err)
	}
	if err := ev.Store.DeleteOverride(ctx, 1, "db1", o.Version); err != nil {
		t.Fatal(err)
	}
	if err := ev.Store.DeleteOverride(ctx, 1, "db1", o.Version); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleting twice: %v", err)
	}
	step(ev, clk, 6*time.Minute)
	if eng.state(Key(1, db1)) != "failing" {
		t.Errorf("db1 with the package's values: %v", eng.reports)
	}
}

func TestReadable(t *testing.T) {
	for v, want := range map[float64]string{95.40663176265271: "95.4", 3.2711: "3.27", 0.012345: "0.0123", 12345.6: "12346", 0: "0", -42.25: "-42.2"} {
		if got := readable(v); got != want {
			t.Errorf("%v: %s, want %s", v, got, want)
		}
	}
}

// A condition that is 1 or 0, "> 0" without a margin, closes when it is 0 again (found with the
// Linux package's filesystem_error and Proxmox's binary thresholds, 2026-10-26).
func TestABinaryThresholdRecovers(t *testing.T) {
	ev, q, eng, clk := newEnv(t)
	if err := ev.Store.Define(ctx, Definition{Package: "linux", Name: "Read-only", Expr: "fs_readonly", Op: ">",
		Value: 0, ForS: 60, Severity: inventory.High}); err != nil {
		t.Fatal(err)
	}
	ts, err := ev.Store.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var id int64
	for _, th := range ts {
		if th.Name == "Read-only" {
			id = th.ID
		}
	}
	fs := map[string]string{"job": "node-web1", "mountpoint": "/"}
	q.set("fs_readonly", query.Sample{Labels: fs, Value: 1})
	step(ev, clk, 90*time.Second)
	if eng.state(Key(id, fs)) != "failing" {
		t.Fatalf("not fired: %v", eng.reports)
	}
	q.set("fs_readonly", query.Sample{Labels: fs, Value: 0})
	step(ev, clk, 30*time.Second)
	if eng.state(Key(id, fs)) != "ok" {
		t.Fatalf("still %q at 0", eng.state(Key(id, fs)))
	}
}

// A container's series is held by its container object; while the guard says Docker is down its
// missing series keeps its incident open, and once Docker is back and the series still missing, it
// closes as the package says (spec 081, FR-022). Without an Absence it closes as "no data".
func TestMissingSeriesHeldAndResolved(t *testing.T) {
	ev, q, eng, clk := newEnv(t)
	if err := ev.Store.Define(ctx, Definition{Package: "linux", Name: "container_exited", Expr: "exited", Op: ">", Value: 0,
		ForS: 60, Severity: inventory.High}); err != nil {
		t.Fatal(err)
	}
	ev.Describe = func(pkg, name string) []string {
		if name == "container_exited" {
			return []string{"container"}
		}
		return nil
	}
	ev.PackageOf = func(context.Context) map[string][]string { return map[string][]string{"web1": {"linux"}} }
	ev.Absent = func(pkg, name string) Absence {
		if name == "container_exited" {
			return Absence{Resolution: incident.Removed, HeldWhile: "docker_down"}
		}
		return Absence{}
	}
	labels := map[string]string{"host": "web1", "container": "web"}
	key := Key(3, labels)
	q.set("exited", query.Sample{Labels: labels, Value: 137})
	step(ev, clk, 90*time.Second)
	if eng.state(key) != "failing" {
		t.Fatalf("not failing: %v", eng.reports)
	}
	if n := eng.nodes[key]; strings.Join(n.Parents, ",") != "container:web1/web,host:web1" || !n.Quiet {
		t.Errorf("node: %+v", n)
	}
	// Docker stops: the agent sends nothing but the engine's state.
	q.set("exited")
	q.set("docker_down", query.Sample{Labels: map[string]string{"__name__": "epiak_docker_up", "host": "web1"}, Value: 0})
	step(ev, clk, 10*time.Minute)
	if _, gone := eng.forgot[key]; gone {
		t.Fatalf("closed while Docker was down: %v", eng.forgot)
	}
	// Another host's Docker being down holds nothing here.
	q.set("docker_down", query.Sample{Labels: map[string]string{"host": "web2"}, Value: 0})
	step(ev, clk, 90*time.Second)
	if eng.forgot[key] != incident.Removed {
		t.Errorf("after Docker came back without the container: %v", eng.forgot)
	}
}

// containerEnv is TestMissingSeriesHeldAndResolved's set-up: a container rule of the linux package
// whose missing series is held while "docker_down" returns the host, and closes as removed.
func containerEnv(t *testing.T) (*Evaluator, *fakeQuery, *fakeEngine, *clock.Fake) {
	t.Helper()
	ev, q, eng, clk := newEnv(t)
	if err := ev.Store.Define(ctx, Definition{Package: "linux", Name: "container_exited", Expr: "exited", Op: ">", Value: 0,
		ForS: 60, Severity: inventory.High}); err != nil {
		t.Fatal(err)
	}
	ev.Describe = func(pkg, name string) []string { return []string{"container"} }
	ev.PackageOf = func(context.Context) map[string][]string { return map[string][]string{"web1": {"linux"}} }
	ev.Absent = func(pkg, name string) Absence {
		return Absence{Resolution: incident.Removed, HeldWhile: "docker_down"}
	}
	return ev, q, eng, clk
}

// The guard's series are an agent's (job, instance and host) and a rule aggregated by host and
// container has neither job nor instance: the host and the labels both carry decide (review of
// spec 081, finding 1).
func TestHeldByAGuardWithTheAgentsLabels(t *testing.T) {
	ev, q, eng, clk := containerEnv(t)
	labels := map[string]string{"host": "web1", "container": "web"}
	key := Key(3, labels)
	q.set("exited", query.Sample{Labels: labels, Value: 137})
	step(ev, clk, 90*time.Second)
	q.set("exited")
	down := func(host string) query.Sample {
		return query.Sample{Labels: map[string]string{"__name__": "epiak_docker_up", "job": "node", "instance": host, "host": host}}
	}
	q.set("docker_down", down("web1"))
	step(ev, clk, 10*time.Minute)
	if _, gone := eng.forgot[key]; gone {
		t.Fatalf("closed while Docker was down: %v", eng.forgot)
	}
	q.set("docker_down", down("web2"))
	step(ev, clk, 90*time.Second)
	if eng.forgot[key] != incident.Removed {
		t.Errorf("another host's Docker held it: %v", eng.forgot)
	}
}

// After a restart the series' labels are not known, only its incident's name: the host it names
// is enough for the guard, so Docker still down keeps the incident open, and Docker back without
// the container closes it as removed (review of spec 081, finding 1).
func TestResumedSeriesHeldWhileDockerIsDown(t *testing.T) {
	ev, q, eng, clk := containerEnv(t)
	key := Key(3, map[string]string{"host": "web1", "container": "web"})
	ev.Resume(map[string]string{key: "@linux_container_exited|web1|web"})
	q.set("docker_down", query.Sample{Labels: map[string]string{"job": "node", "instance": "web1", "host": "web1"}})
	step(ev, clk, 10*time.Minute)
	if _, gone := eng.forgot[key]; gone {
		t.Fatalf("a resumed series closed while Docker was down: %v", eng.forgot)
	}
	q.set("docker_down")
	step(ev, clk, 90*time.Second)
	if eng.forgot[key] != incident.Removed {
		t.Errorf("Docker back, the container gone: %v", eng.forgot)
	}
}

// Until a sample of a resumed series comes back, which a series held by its guard may not do for as
// long as Docker is down, the engine would not know whose it is: its incident would be missing from
// its host's row (spec 096). Resume tells it the host the incident's name carries.
func TestResumeKnowsTheHostBeforeAnySample(t *testing.T) {
	ev, _, eng, _ := containerEnv(t)
	key := Key(3, map[string]string{"host": "web1", "container": "web"})
	other := Key(4, map[string]string{"job": "node-web1", "mountpoint": "/a"})
	ev.Resume(map[string]string{key: "@linux_container_exited|web1|web", other: "Disk usage · web1 · mountpoint=/a"})
	if n, ok := eng.nodes[key]; !ok || n.Host != "web1" || len(n.Parents) != 1 || n.Parents[0] != "host:web1" {
		t.Errorf("a coded name names its host: %+v", eng.nodes[key])
	}
	if _, ok := eng.nodes[other]; ok {
		t.Error("a plain name does not say which part is the host: it waits for its sample")
	}
}

func TestHostOfCodedName(t *testing.T) {
	for name, want := range map[string]string{"@linux_container_exited|web1|web": "web1", "@linux_load|db1": "db1",
		"Disk used web1 /": "", "@x": "", "": ""} {
		if got := hostOfCodedName(name); got != want {
			t.Errorf("%q: %q, want %q", name, got, want)
		}
	}
}

// Spec 099: silence is not a recovery. A series missing because its host stopped answering keeps
// its incident open, and says so once; once the host answers and the series is still missing, it
// closes as no data. A recovery carries the value that showed it back.
func TestSilenceIsNotARecovery(t *testing.T) {
	ev, q, eng, clk := newEnv(t)
	down := true
	ev.SourceQuiet = func(host string) string {
		if host == "web1" && down {
			return "host_down"
		}
		return ""
	}
	disk := map[string]string{"job": "node-web1", "mountpoint": "/"}
	dk := Key(1, disk)
	q.set("disk_used_percent", query.Sample{Labels: disk, Value: 99})
	step(ev, clk, 6*time.Minute)
	q.set("disk_used_percent")
	step(ev, clk, 20*time.Minute)
	if _, gone := eng.forgot[dk]; gone {
		t.Fatalf("closed while its host was down: %v", eng.forgot)
	}
	if len(eng.stopped) == 0 || eng.stopped[0] != dk+" host_down" {
		t.Errorf("said: %v", eng.stopped)
	}
	down = false
	step(ev, clk, 30*time.Second)
	if eng.forgot[dk] != incident.NoData {
		t.Errorf("once the host answers: %v", eng.forgot)
	}
	q.set("disk_used_percent", query.Sample{Labels: disk, Value: 99})
	step(ev, clk, 6*time.Minute)
	q.set("disk_used_percent", query.Sample{Labels: disk, Value: 40})
	step(ev, clk, 30*time.Second)
	last := eng.reports[len(eng.reports)-1]
	if last.key != dk || last.failing || !strings.HasPrefix(last.reason, "@threshold|40.0|percent|>|") {
		t.Errorf("the recovery carries its value: %+v", last)
	}
}

// A package's new value reaches a limit nobody adjusted; an adjusted one keeps the user's value and
// only learns the new default.
func TestAPackagesNewValueReachesWhatNobodyAdjusted(t *testing.T) {
	ev, _, _, _ := newEnv(t)
	st := ev.Store
	find := func(name string) Threshold {
		t.Helper()
		all, err := st.List(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, th := range all {
			if th.Name == name {
				return th
			}
		}
		t.Fatalf("no %s", name)
		return Threshold{}
	}
	temp := find("Temperature")
	temp.Value = 70
	if _, err := st.Update(ctx, temp); err != nil {
		t.Fatal(err)
	}
	for _, def := range []Definition{
		{Package: "linux", Name: "Disk usage", Expr: "disk_used_percent", Op: ">", Unit: Percent, Value: 85, ForS: 600, Severity: inventory.Medium},
		{Package: "linux", Name: "Temperature", Expr: "temp_celsius", Op: ">", Unit: "°C", Value: 75, ForS: 300, Severity: inventory.Medium},
	} {
		if err := st.Define(ctx, def); err != nil {
			t.Fatal(err)
		}
	}
	if d := find("Disk usage"); d.Value != 85 || d.ForS != 600 || d.Severity != inventory.Medium {
		t.Errorf("a limit nobody adjusted follows its package: %+v", d)
	}
	if got := find("Temperature"); got.Value != 70 || got.Defaults.Value != 75 {
		t.Errorf("an adjusted value stays, the default moves: %+v", got)
	}
}

// Spec 121: a series someone accepted as known is not watched, and its open incident closes as
// accepted, naming who; when the acceptance no longer holds it is watched again.
func TestAcceptedSeriesIsNotWatched(t *testing.T) {
	ev, q, eng, clk := newEnv(t)
	web1 := map[string]string{"job": "node", "host": "web1", "mountpoint": "/"}
	db1 := map[string]string{"job": "node", "host": "db1", "mountpoint": "/"}
	q.set("disk_used_percent", query.Sample{Labels: web1, Value: 95}, query.Sample{Labels: db1, Value: 95})
	accepted := false
	ev.Accepted = func(context.Context) (func(pkg, name, host string, labels map[string]string) (string, bool), error) {
		return func(pkg, name, host string, labels map[string]string) (string, bool) {
			return "alex", accepted && pkg == "linux" && name == "Disk usage" && host == "web1" && labels["mountpoint"] == "/"
		}, nil
	}
	step(ev, clk, 6*time.Minute)
	if eng.state(Key(1, web1)) != "failing" || eng.state(Key(1, db1)) != "failing" {
		t.Fatalf("both fire: %v", eng.reports)
	}
	accepted = true
	n := len(eng.reports)
	step(ev, clk, time.Minute)
	if eng.forgot[Key(1, web1)] != incident.Accepted+" by alex" || eng.forgot[Key(1, db1)] != "" {
		t.Fatalf("web1 closes as accepted, db1 stays: %v", eng.forgot)
	}
	for _, r := range eng.reports[n:] {
		if r.key == Key(1, web1) {
			t.Fatalf("an accepted series was reported: %+v", r)
		}
	}
	// The acceptance ends: the series crosses for its duration again.
	accepted = false
	delete(eng.forgot, Key(1, web1))
	n = len(eng.reports)
	step(ev, clk, 6*time.Minute)
	fired := false
	for _, r := range eng.reports[n:] {
		fired = fired || r.key == Key(1, web1) && r.failing
	}
	if !fired {
		t.Fatal("watched again, it did not fire")
	}
	// A failed question accepts nothing.
	ev.Accepted = func(context.Context) (func(string, string, string, map[string]string) (string, bool), error) {
		return nil, errors.New("no database")
	}
	step(ev, clk, time.Minute)
	if eng.forgot[Key(1, web1)] != "" {
		t.Fatalf("closed on a failed question: %v", eng.forgot)
	}
}
