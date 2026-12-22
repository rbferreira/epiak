// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package docker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"

	"github.com/rbferreira/epiak/internal/agentproto"
)

// The recorded answers in testdata/api are invented (containers web, db and worker), in the shape
// Docker 27 and Podman 4 answer. They carry an environment variable, a mount, a Traefik label and
// a healthcheck log on purpose: none of it may come out.

var (
	webID    = strings.Repeat("1", 64)
	dbID     = strings.Repeat("2", 64)
	workerID = strings.Repeat("3", 64)
)

// engine is a fake container engine on a unix socket. Its answers are the recorded files, which a
// test may replace one by one; it records every request.
type engine struct {
	t      *testing.T
	socket string

	mu       sync.Mutex
	answers  map[string]string // path without the version prefix -> body
	failing  map[string]int    // path -> status
	requests []string          // "METHOD /path"
	events   []string          // the raw query of each /events request
	slow     time.Duration     // how long each inspect takes
}

func newEngine(t *testing.T) *engine {
	t.Helper()
	dir, err := os.MkdirTemp("", "dk")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	e := &engine{t: t, socket: filepath.Join(dir, "docker.sock"), answers: map[string]string{}, failing: map[string]int{}}
	e.answers["/version"] = read(t, "version.json")
	e.answers["/containers/json"] = read(t, "containers.json")
	e.answers["/containers/"+webID+"/json"] = read(t, "inspect-web.json")
	e.answers["/containers/"+dbID+"/json"] = read(t, "inspect-db.json")
	e.answers["/containers/"+workerID+"/json"] = read(t, "inspect-worker.json")
	e.answers["/events"] = ""
	l, err := net.Listen("unix", e.socket)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(e.serve), ReadHeaderTimeout: time.Second}
	go func() { _ = srv.Serve(l) }()
	t.Cleanup(func() { _ = srv.Close() })
	return e
}

func (e *engine) serve(w http.ResponseWriter, r *http.Request) {
	e.mu.Lock()
	e.requests = append(e.requests, r.Method+" "+r.URL.Path)
	if strings.HasSuffix(r.URL.Path, "/events") {
		e.events = append(e.events, r.URL.Query().Get("since")+" "+r.URL.Query().Get("until"))
	}
	path := r.URL.Path
	if strings.HasPrefix(path, "/v4.0.0/libpod/") {
		path = strings.TrimPrefix(path, "/v4.0.0/libpod")
		path = "/libpod" + path
	} else if strings.HasPrefix(path, "/v1.") {
		_, path, _ = strings.Cut(path[1:], "/")
		path = "/" + path
	}
	body, ok := e.answers[path]
	status := e.failing[path]
	slow := e.slow
	e.mu.Unlock()
	if strings.HasPrefix(path, "/containers/") && path != "/containers/json" {
		time.Sleep(slow)
	}
	switch {
	case status != 0:
		w.WriteHeader(status)
	case !ok:
		http.NotFound(w, r)
	default:
		_, _ = w.Write([]byte(body))
	}
}

func (e *engine) set(path, body string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.answers[path] = body
}

func (e *engine) fail(path string, status int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.failing[path] = status
}

func (e *engine) clearFailures() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.failing = map[string]int{}
}

// take returns the requests since the last take.
func (e *engine) take() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	r := e.requests
	e.requests = nil
	return r
}

func read(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "api", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// clock is a settable time.
type clock struct{ now time.Time }

func (c *clock) Now() time.Time { return c.now }

func newCollector(e *engine, cgroup string, ck *clock, state string) *Collector {
	return New(Options{Sockets: []string{e.socket}, Proc: "testdata/root/proc", Cgroup: cgroup, StateFile: state, Now: ck.Now})
}

// series runs a round and returns "name{label=value,...}" -> value.
func series(t *testing.T, c prometheus.Collector) map[string]float64 {
	t.Helper()
	reg := prometheus.NewRegistry()
	if err := reg.Register(c); err != nil {
		t.Fatal(err)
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
			sort.Strings(ls)
			v := m.GetGauge().GetValue()
			if mf.GetType() == dto.MetricType_COUNTER {
				v = m.GetCounter().GetValue()
			}
			out[mf.GetName()+"{"+strings.Join(ls, ",")+"}"] = v
		}
	}
	return out
}

func inspects(reqs []string) []string {
	var out []string
	for _, r := range reqs {
		if strings.HasSuffix(r, "/json") && !strings.HasSuffix(r, "/containers/json") {
			out = append(out, r[strings.LastIndex(r, "/containers/")+12:][:1])
		}
	}
	slices.Sort(out)
	return out
}

// The first round is a silent baseline; later rounds inspect only what changed, count the exits
// nobody asked for, tell a docker stop from a crash, and read usage from the cgroup files
// (spec 081, US1).
func TestRounds(t *testing.T) {
	e := newEngine(t)
	ck := &clock{now: time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)}
	state := filepath.Join(t.TempDir(), "docker.json")
	c := newCollector(e, "testdata/root/cgroup", ck, state)

	got := series(t, c)
	want := map[string]float64{
		"epiak_docker_up{}":                 1,
		"epiak_docker_containers{}":         3,
		"epiak_docker_containers_omitted{}": 0,
		"epiak_container_info{compose_project=shop,compose_service=web,container=web,image=nginx:1.27}":        1,
		"epiak_container_info{compose_project=,compose_service=,container=worker,image=example.test/worker:2}": 1,
		"epiak_container_running{container=web}":                                                               1,
		"epiak_container_running{container=worker}":                                                            0,
		"epiak_container_healthy{container=web}":                                                               1,
		"epiak_container_exits_total{container=web}":                                                           0,
		"epiak_container_exits_total{container=worker}":                                                        0,
		"epiak_container_last_exit_code{container=worker}":                                                     1,
		"epiak_container_oom_kills_total{container=web}":                                                       0, // 1 in memory.events, before the baseline
		"epiak_container_cpu_seconds_total{container=web,mode=user}":                                           60,
		"epiak_container_cpu_seconds_total{container=web,mode=system}":                                         32.5,
		"epiak_container_cpu_limit_cpus{container=web}":                                                        1.5,
		"epiak_container_memory_working_set_bytes{container=web}":                                              73400320 - 20971520,
		"epiak_container_memory_limit_bytes{container=web}":                                                    268435456,
		"epiak_container_swap_bytes{container=web}":                                                            0,
		"epiak_container_pids{container=web}":                                                                  9,
		"epiak_container_network_receive_bytes_total{container=web}":                                           1200000,
		"epiak_container_network_transmit_bytes_total{container=web}":                                          340000,
		"epiak_container_started_timestamp_seconds{container=web}":                                             float64(time.Date(2026, 11, 29, 8, 0, 0, 0, time.UTC).Unix()),
		"epiak_container_memory_working_set_bytes{container=db}":                                               104857600 - 4194304,
	}
	for k, v := range want {
		if g, ok := got[k]; !ok || g != v {
			t.Errorf("round 1: %s = %v (present %v), want %v", k, g, ok, v)
		}
	}
	for _, absent := range []string{
		"epiak_container_exit_requested{container=worker}",              // it exited before the agent looked
		"epiak_container_cpu_limit_cpus{container=db}",                  // cpu.max is "max"
		"epiak_container_memory_limit_bytes{container=db}",              // memory.max is "max"
		"epiak_container_healthy{container=db}",                         // no healthcheck
		"epiak_container_network_receive_bytes_total{container=worker}", // host network, and not running
		"epiak_container_image_changed_timestamp_seconds{container=web}",
	} {
		if _, ok := got[absent]; ok {
			t.Errorf("round 1: %s is present", absent)
		}
	}
	if n := countLabel(got, "container=web"); n != 15 {
		t.Errorf("round 1: %d series for a running container, want 15: %v", n, got)
	}
	if ins := inspects(e.take()); !slices.Equal(ins, []string{"1", "2", "3"}) {
		t.Errorf("round 1 inspected %v", ins)
	}
	rep := c.Pending()
	if rep == nil || len(rep.Containers) != 3 || rep.Engine != agentproto.EngineDocker || rep.EngineVersion != "27.3.1" || !rep.CgroupV2 {
		t.Fatalf("round 1 list: %+v", rep)
	}
	c.MarkSent(rep)

	// Nothing changed: the list and the events, no inspect, and no list to send.
	ck.now = ck.now.Add(time.Minute)
	series(t, c)
	reqs := e.take()
	if ins := inspects(reqs); len(ins) != 0 {
		t.Errorf("an unchanged round inspected %v (%v)", ins, reqs)
	}
	if !slices.Contains(reqs, "GET /v1.47/events") || !slices.Contains(reqs, "GET /v1.47/containers/json") {
		t.Errorf("an unchanged round asked %v", reqs)
	}
	if c.Pending() != nil {
		t.Error("an unchanged list is pending")
	}

	// web crashed and its restart policy started it again; db was stopped with docker stop.
	ck.now = ck.now.Add(time.Minute)
	e.set("/events", read(t, "events.ndjson"))
	e.set("/containers/"+webID+"/json", strings.Replace(read(t, "inspect-web.json"), "08:00:00.000000001Z", "10:01:31Z", 1))
	stopped := strings.NewReplacer(`"Status":"running","Running":true`, `"Status":"exited","Running":false`,
		`"Pid":4102,"ExitCode":0`, `"Pid":0,"ExitCode":0`, `"FinishedAt":"0001-01-01T00:00:00Z"`, `"FinishedAt":"2026-11-29T10:01:41Z"`)
	e.set("/containers/"+dbID+"/json", stopped.Replace(read(t, "inspect-db.json")))
	list3 := strings.Replace(read(t, "containers.json"), `"State":"running","Status":"Up 3 hours"`,
		`"State":"exited","Status":"Exited (0) 10 seconds ago"`, 1)
	e.set("/containers/json", list3)
	got = series(t, c)
	if ins := inspects(e.take()); !slices.Equal(ins, []string{"1", "2"}) {
		t.Errorf("round 3 inspected %v, want web and db", ins)
	}
	for k, v := range map[string]float64{
		"epiak_container_exits_total{container=web}":   1, // the crash
		"epiak_container_exits_total{container=db}":    0, // asked for
		"epiak_container_running{container=db}":        0,
		"epiak_container_last_exit_code{container=db}": 0,
		"epiak_container_exit_requested{container=db}": 1,
		"epiak_container_running{container=web}":       1,
	} {
		if got[k] != v {
			t.Errorf("round 3: %s = %v, want %v", k, got[k], v)
		}
	}
	if _, ok := got["epiak_container_cpu_seconds_total{container=db,mode=user}"]; ok {
		t.Error("a stopped container still has usage")
	}
	rep = c.Pending()
	if rep == nil {
		t.Fatal("a changed list is not pending")
	}
	db := find(rep, "db")
	if db == nil || db.State != "exited" || db.ExitRequested == nil || !*db.ExitRequested || db.ExitCode == nil || *db.ExitCode != 0 {
		t.Errorf("round 3 db: %+v", db)
	}
	c.MarkSent(rep)

	// The image behind web's name changed (a pull and a recreate): when, in a series.
	ck.now = ck.now.Add(time.Minute)
	e.set("/events", "")
	e.set("/containers/"+webID+"/json", strings.Replace(read(t, "inspect-web.json"), "aaaa000000000000000000000000000000000000000000000000000000000001",
		"aaaa000000000000000000000000000000000000000000000000000000000009", 1))
	e.set("/containers/json", strings.Replace(list3, `"Up 2 hours (healthy)"`, `"Up 2 seconds (health: starting)"`, 1))
	got = series(t, c)
	if got["epiak_container_image_changed_timestamp_seconds{container=web}"] != float64(ck.now.Unix()) {
		t.Errorf("image change: %v", got["epiak_container_image_changed_timestamp_seconds{container=web}"])
	}

	// A new agent on the same state file knows how db exited and when web's image changed.
	ck.now = ck.now.Add(time.Minute)
	again := newCollector(e, "testdata/root/cgroup", ck, state)
	got = series(t, again)
	if got["epiak_container_exit_requested{container=db}"] != 1 {
		t.Errorf("after a restart, db's exit: %v", got)
	}
	if _, ok := got["epiak_container_image_changed_timestamp_seconds{container=web}"]; !ok {
		t.Error("after a restart, web's image change is forgotten")
	}
}

// countLabel counts the series that carry label, "container=web".
func countLabel(m map[string]float64, label string) int {
	n := 0
	for k := range m {
		for _, l := range strings.Split(strings.Trim(k[strings.Index(k, "{"):], "{}"), ",") {
			if l == label {
				n++
			}
		}
	}
	return n
}

func find(r *agentproto.ContainerReport, name string) *agentproto.Container {
	for i := range r.Containers {
		if r.Containers[i].Name == name {
			return &r.Containers[i]
		}
	}
	return nil
}

// What the list carries: the allow-listed labels and nothing of the environment, the mounts, the
// free text or the other labels (FR-005).
func TestListCarriesNoSecret(t *testing.T) {
	e := newEngine(t)
	c := newCollector(e, "testdata/root/cgroup", &clock{now: time.Now()}, "")
	series(t, c)
	b, err := json.Marshal(c.Pending())
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"SECRET", "PATH=", "traefik", "maintainer", "config-hash", "free text", "curl output", "/srv/"} {
		if strings.Contains(string(b), secret) {
			t.Errorf("the list carries %q: %s", secret, b)
		}
	}
	web := find(c.Pending(), "web")
	if web == nil || len(web.Labels) != 2 || web.Labels["com.docker.compose.service"] != "web" || len(web.Ports) != 2 || web.Health != "healthy" {
		t.Errorf("web: %+v", web)
	}
	// The decoded values themselves hold nothing more.
	for _, cc := range c.cache {
		if strings.Contains(fmt.Sprintf("%+v", cc.in), "SECRET") {
			t.Errorf("an inspect kept a secret: %+v", cc.in)
		}
	}
}

// Without cgroup v2 the usage is unknown: no series, never zeros (FR-007).
func TestCgroupV1(t *testing.T) {
	e := newEngine(t)
	c := newCollector(e, "testdata/root/cgroup-v1", &clock{now: time.Now()}, "")
	got := series(t, c)
	if got["epiak_container_running{container=web}"] != 1 {
		t.Errorf("state is still read: %v", got)
	}
	for k := range got {
		if strings.Contains(k, "cpu_seconds") || strings.Contains(k, "memory_") || strings.Contains(k, "pids") {
			t.Errorf("cgroup v1 gives %s", k)
		}
	}
	if c.Pending().CgroupV2 {
		t.Error("the list says cgroup v2")
	}
}

// An engine that cannot be read gives epiak_docker_up 0 and nothing else; no socket gives nothing
// at all (FR-008).
func TestEngineDown(t *testing.T) {
	e := newEngine(t)
	ck := &clock{now: time.Now()}
	c := newCollector(e, "testdata/root/cgroup", ck, "")
	series(t, c)
	c.MarkSent(c.Pending())
	e.fail("/containers/json", http.StatusInternalServerError)
	ck.now = ck.now.Add(time.Minute)
	if got := series(t, c); len(got) != 1 || got["epiak_docker_up{}"] != 0 {
		t.Errorf("a failing engine: %v", got)
	}
	if c.Pending() != nil {
		t.Error("a failed round sends a list")
	}
	// Every container listed and none inspectable is a failing engine, not an empty host.
	e.clearFailures()
	for _, id := range []string{webID, dbID, workerID} {
		e.fail("/containers/"+id+"/json", http.StatusInternalServerError)
	}
	c2 := newCollector(e, "testdata/root/cgroup", ck, "")
	if got := series(t, c2); len(got) != 1 || got["epiak_docker_up{}"] != 0 {
		t.Errorf("nothing inspectable: %v", got)
	}
	none := New(Options{Sockets: []string{filepath.Join(t.TempDir(), "absent.sock")}})
	if got := series(t, none); len(got) != 0 {
		t.Errorf("no socket: %v", got)
	}
	// An old engine is refused.
	e.clearFailures()
	e.set("/version", strings.ReplaceAll(read(t, "version.json"), `"ApiVersion":"1.47"`, `"ApiVersion":"1.40"`))
	c3 := newCollector(e, "testdata/root/cgroup", ck, "")
	if got := series(t, c3); got["epiak_docker_up{}"] != 0 {
		t.Errorf("API 1.40: %v", got)
	}
}

// A docker.service stopped on purpose is not started again through its socket (FR-003).
func TestStoppedOnPurpose(t *testing.T) {
	e := newEngine(t)
	for _, tc := range []struct {
		load, active string
		err          error
		connects     bool
	}{
		{"loaded", "inactive", nil, false},
		{"loaded", "failed", nil, false},
		{"loaded", "active", nil, true},
		{"not-found", "inactive", nil, true}, // Docker not managed by that unit (a snap, say)
		{"", "", errors.New("no systemd"), true},
	} {
		c := New(Options{Sockets: []string{e.socket}, Proc: "testdata/root/proc", Cgroup: "testdata/root/cgroup",
			UnitState: func(context.Context, string) (string, string, error) { return tc.load, tc.active, tc.err }})
		// The fake listens on a path that is not DefaultSockets[0]: pretend it is.
		saved := DefaultSockets
		DefaultSockets = []string{e.socket}
		got := series(t, c)
		DefaultSockets = saved
		reqs := e.take()
		if connected := len(reqs) > 0; connected != tc.connects {
			t.Errorf("%s/%s: connected %v (%v)", tc.load, tc.active, connected, reqs)
		}
		if !tc.connects && (len(got) != 1 || got["epiak_docker_up{}"] != 0) {
			t.Errorf("%s/%s: %v", tc.load, tc.active, got)
		}
	}
}

// When the events cannot be read, a restart is still counted from the start time (FR-011).
func TestExitsWithoutEvents(t *testing.T) {
	e := newEngine(t)
	ck := &clock{now: time.Now()}
	c := newCollector(e, "testdata/root/cgroup", ck, "")
	series(t, c)
	e.fail("/events", http.StatusNotImplemented)
	e.set("/containers/"+webID+"/json", strings.Replace(read(t, "inspect-web.json"), "08:00:00.000000001Z", "09:59:00Z", 1))
	e.set("/containers/json", strings.Replace(read(t, "containers.json"), `"Up 2 hours (healthy)"`, `"Up 1 second (health: starting)"`, 1))
	ck.now = ck.now.Add(time.Minute)
	if got := series(t, c); got["epiak_container_exits_total{container=web}"] != 1 || got["epiak_docker_up{}"] != 1 {
		t.Errorf("without events: %v", got)
	}
}

// Podman's Docker API is read the same way and named as Podman.
func TestPodman(t *testing.T) {
	e := newEngine(t)
	e.set("/version", read(t, "version-podman.json"))
	c := newCollector(e, "testdata/root/cgroup", &clock{now: time.Now()}, "")
	if got := series(t, c); got["epiak_container_running{container=web}"] != 1 {
		t.Errorf("podman: %v", got)
	}
	if r := c.Pending(); r.Engine != agentproto.EnginePodman || r.EngineVersion != "4.3.1" {
		t.Errorf("podman list: %+v", r)
	}
	if reqs := e.take(); !slices.Contains(reqs, "GET /v1.41/containers/json") {
		t.Errorf("podman spoken to in %v", reqs)
	}
}

// Past the cap, the stopped containers are left out first and counted (FR-012).
func TestCap(t *testing.T) {
	e := newEngine(t)
	var list []string
	for i := range agentproto.MaxContainers + 10 {
		id := fmt.Sprintf("%064x", i+1)
		state, status := "running", "Up 1 hour"
		if i%2 == 1 {
			state, status = "exited", "Exited (0) 1 hour ago"
		}
		list = append(list, fmt.Sprintf(`{"Id":"%s","Names":["/c%03d"],"Image":"busybox","ImageID":"sha256:01","Created":1764400000,"State":"%s","Status":"%s","Labels":{}}`,
			id, i, state, status))
		e.set("/containers/"+id+"/json", fmt.Sprintf(`{"Id":"%s","Name":"/c%03d","Image":"sha256:01","State":{"Status":"%s","Pid":0,"StartedAt":"2026-11-29T08:00:00Z","FinishedAt":"2026-11-29T09:00:00Z"}}`,
			id, i, state))
	}
	e.set("/containers/json", "["+strings.Join(list, ",")+"]")
	c := newCollector(e, "testdata/root/cgroup", &clock{now: time.Now()}, "")
	got := series(t, c)
	if got["epiak_docker_containers{}"] != float64(agentproto.MaxContainers+10) || got["epiak_docker_containers_omitted{}"] != 10 {
		t.Errorf("counts: %v %v", got["epiak_docker_containers{}"], got["epiak_docker_containers_omitted{}"])
	}
	r := c.Pending()
	running := 0
	for _, x := range r.Containers {
		if x.State == "running" {
			running++
		}
	}
	if len(r.Containers) != agentproto.MaxContainers || r.Omitted != 10 || running != (agentproto.MaxContainers+10)/2 {
		t.Errorf("list: %d containers, %d running, omitted %d", len(r.Containers), running, r.Omitted)
	}
}

// A container's name survives a recreation: Swarm tasks by service and slot, Coolify's
// application containers without their deployment stamp; during a rolling update the newest
// holds the name (FR-009).
func TestIdentity(t *testing.T) {
	sum := func(id, name string, created int64, labels labels) summary {
		return summary{ID: id, Names: []string{"/" + name}, Created: created, Labels: labels}
	}
	coolify := map[string]string{"coolify.managed": "true"}
	views := []view{
		{s: sum(strings.Repeat("a", 64), "web", 1, nil)},
		{s: sum(strings.Repeat("b", 64), "api.2.x7k2p9q", 1, labels{labelSwarmService: "api", labelSwarmTaskName: "api.2.x7k2p9q", labelSwarmTaskID: "x7k2p9q"})},
		{s: sum(strings.Repeat("9", 64), "api.2.m3n4o5p", 9, labels{labelSwarmService: "api", labelSwarmTaskName: "api.2.m3n4o5p", labelSwarmTaskID: "m3n4o5p"})}, // its replacement
		{s: sum(strings.Repeat("c", 64), "k4c8s0w4o-20261129T101530", 10, coolify)},
		{s: sum(strings.Repeat("d", 64), "k4c8s0w4o-20261128T090000", 5, coolify)},
		{s: sum(strings.Repeat("e", 64), "backup-20261129T101530", 1, nil)}, // not Coolify's: kept
		{s: sum(strings.Repeat("f", 64), "k4c8s0w4o-pr-12", 1, coolify)},
	}
	name(views)
	var got []string
	for _, v := range views {
		got = append(got, v.name)
	}
	want := []string{"web", "api.2.x7k2p9q", "api.2", "k4c8s0w4o", "k4c8s0w4o-20261128T090000", "backup-20261129T101530", "k4c8s0w4o-pr-12"}
	if !slices.Equal(got, want) {
		t.Errorf("names:\n got %v\nwant %v", got, want)
	}
}

// An engine too slow to inspect every container within one round's budget is read over a few
// rounds: what was inspected is kept, so a big Podman host does not read as down for good.
func TestSlowEngineIsReadOverAFewRounds(t *testing.T) {
	defer func(b time.Duration) { budget = b }(budget)
	budget = 300 * time.Millisecond
	e := newEngine(t)
	e.slow = 10 * time.Millisecond // a second for the hundred: more than three rounds' budget
	var list []string
	for i := range 100 {
		id := fmt.Sprintf("%064x", i+1)
		list = append(list, fmt.Sprintf(`{"Id":"%s","Names":["/c%03d"],"Image":"busybox","ImageID":"sha256:01","Created":1764400000,"State":"exited","Status":"Exited (0) 1 hour ago","Labels":{}}`,
			id, i))
		e.set("/containers/"+id+"/json", fmt.Sprintf(`{"Id":"%s","Name":"/c%03d","Image":"sha256:01","State":{"Status":"exited","Pid":0,"StartedAt":"2026-11-29T08:00:00Z","FinishedAt":"2026-11-29T09:00:00Z"}}`,
			id, i))
	}
	e.set("/containers/json", "["+strings.Join(list, ",")+"]")
	ck := &clock{now: time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)}
	c := newCollector(e, "testdata/root/cgroup", ck, "")
	for round := 1; round <= 20; round++ {
		if got := series(t, c); got["epiak_docker_up{}"] == 1 {
			if got["epiak_docker_containers{}"] != 100 {
				t.Errorf("round %d: %v containers", round, got["epiak_docker_containers{}"])
			}
			return
		}
		ck.now = ck.now.Add(time.Minute)
	}
	t.Error("the engine still reads as down after 20 rounds")
}
