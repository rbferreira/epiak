// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package docker

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

// podmanEvent is one event in the shape Podman 4.9 writes: the exit code twice on a die, no stop.
func podmanEvent(action, code string) string {
	attrs := fmt.Sprintf(`"containerExitCode":%q,"image":"docker.io/library/busybox:latest","name":"web","podId":""`, code)
	if action == "die" {
		attrs += fmt.Sprintf(`,"exitCode":%q`, code)
	}
	return fmt.Sprintf(`{"status":%q,"id":%q,"Type":"container","Action":%q,"Actor":{"ID":%q,"Attributes":{%s}}}`+"\n",
		action, webID, action, webID, attrs)
}

// listWith is the list with every container in the given state.
func listWith(t *testing.T, state string) string {
	t.Helper()
	return strings.ReplaceAll(read(t, "containers.json"), `"State":"running"`, `"State":"`+state+`"`)
}

// Podman logs no stop and no kill for podman stop, so a die alone is settled from Podman's own
// record of who stopped the container, and from its restart events (spec 081, "Podman").
func TestPodmanExits(t *testing.T) {
	ev := podmanEvent
	for _, tc := range []struct {
		name      string
		version   string // recorded /version answer
		events    string
		libpod    string // recorded libpod inspect; "" answers 404, as for a container removed
		list      string // the state of the containers after the round
		exits     float64
		requested string // "1", "0" or "" for absent
		libpodGet bool   // whether Podman's inspect is asked
	}{
		{"podman stop", "version-podman-4.9.json", ev("die", "137") + ev("cleanup", "0"), "libpod-inspect-stopped.json", "exited", 0, "1", true},
		{"the recorded stop", "version-podman-4.9.json", read(t, "events-podman-stop.ndjson"), "libpod-inspect-stopped.json", "exited", 0, "1", true},
		{"a crash", "version-podman-4.9.json", ev("die", "3") + ev("cleanup", "0"), "libpod-inspect-crashed.json", "exited", 1, "0", true},
		{"podman kill", "version-podman-4.9.json", ev("kill", "0") + ev("die", "137"), "libpod-inspect-stopped.json", "exited", 0, "1", false},
		{"restart policy", "version-podman-4.9.json", ev("die", "2") + ev("restart", "0") + ev("start", "0"), "libpod-inspect-crashed.json", "running", 1, "", false},
		{"two crashes of a policy", "version-podman-4.9.json", ev("die", "2") + ev("restart", "0") + ev("start", "0") + ev("die", "2") + ev("restart", "0") + ev("start", "0"), "libpod-inspect-crashed.json", "running", 2, "", false},
		{"podman restart", "version-podman-4.9.json", ev("restart", "0") + ev("die", "137") + ev("start", "0"), "libpod-inspect-crashed.json", "running", 0, "", false},
		{"stopped, then started", "version-podman-4.9.json", ev("die", "143") + ev("start", "0"), "libpod-inspect-crashed.json", "running", 0, "", false},
		{"stopped and removed", "version-podman-4.9.json", ev("die", "137") + ev("remove", "0"), "", "exited", 0, "", true},
		{"crashed and removed (--rm)", "version-podman-4.9.json", ev("die", "5") + ev("remove", "0"), "", "exited", 1, "0", true},
		{"Podman before 4.7: stop", "version-podman.json", ev("die", "137"), "libpod-inspect-stopped.json", "exited", 0, "", false},
		{"Podman before 4.7: crash", "version-podman.json", ev("die", "3"), "libpod-inspect-stopped.json", "exited", 1, "0", false},
		{"Podman before 4.7: kill", "version-podman.json", ev("kill", "0") + ev("die", "137"), "libpod-inspect-stopped.json", "exited", 0, "1", false},
		{"Docker's restart event is not a request", "version.json", ev("start", "0") + ev("restart", "0") + ev("die", "1"), "", "exited", 1, "0", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEngine(t)
			e.set("/version", read(t, tc.version))
			ck := &clock{now: time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)}
			c := newCollector(e, "testdata/root/cgroup", ck, "")
			series(t, c)
			e.take()
			e.set("/events", tc.events)
			e.set("/containers/json", listWith(t, tc.list))
			if tc.list == "exited" {
				e.set("/containers/"+webID+"/json", strings.NewReplacer(`"Status":"running","Running":true`, `"Status":"exited","Running":false`,
					`"Pid":4101`, `"Pid":0`, `"FinishedAt":"0001-01-01T00:00:00Z"`, `"FinishedAt":"2026-11-29T10:00:30Z"`).Replace(read(t, "inspect-web.json")))
			}
			if tc.libpod != "" {
				e.set("/libpod/containers/"+webID+"/json", read(t, tc.libpod))
			} else {
				e.fail("/libpod/containers/"+webID+"/json", http.StatusNotFound)
			}
			ck.now = ck.now.Add(time.Minute)
			got := series(t, c)
			if g := got["epiak_container_exits_total{container=web}"]; g != tc.exits {
				t.Errorf("exits = %v, want %v", g, tc.exits)
			}
			r, ok := got["epiak_container_exit_requested{container=web}"]
			switch {
			case tc.requested == "" && ok:
				t.Errorf("exit_requested = %v, want absent", r)
			case tc.requested != "" && (!ok || fmt.Sprint(r) != tc.requested):
				t.Errorf("exit_requested = %v (present %v), want %s", r, ok, tc.requested)
			}
			var libpod []string
			for _, q := range e.take() {
				if strings.Contains(q, "libpod") {
					libpod = append(libpod, q)
				}
			}
			want := []string(nil)
			if tc.libpodGet {
				want = []string{"GET /v4.0.0/libpod/containers/" + webID + "/json"}
			}
			if !slices.Equal(libpod, want) {
				t.Errorf("libpod requests %v, want %v", libpod, want)
			}
		})
	}
}

// The unit of a Podman version that records StoppedByUser, and what it does not read.
func TestPodmanVersion(t *testing.T) {
	for _, tc := range []struct {
		file  string
		known bool
	}{{"version-podman.json", false}, {"version-podman-4.9.json", true}, {"version.json", false}} {
		var v version
		if err := json.Unmarshal([]byte(read(t, tc.file)), &v); err != nil {
			t.Fatal(err)
		}
		if got := v.stoppedByUserKnown(); got != tc.known {
			t.Errorf("%s: stoppedByUserKnown = %v", tc.file, got)
		}
	}
	for ver, want := range map[string]bool{"4.6.2": false, "4.7.0": true, "4.9.3": true, "5.0.1": true, "3.4.4": false, "": false} {
		v := version{Version: ver, Components: []struct {
			Name    string `json:"Name"`
			Version string `json:"Version"`
		}{{Name: "Podman Engine", Version: ver}}}
		if got := v.stoppedByUserKnown(); got != want {
			t.Errorf("Podman %q: %v, want %v", ver, got, want)
		}
	}
}

// The libpod answer is decoded to one flag: nothing else of it is read.
func TestLibpodInspectIsProjected(t *testing.T) {
	e := newEngine(t)
	e.set("/version", read(t, "version-podman-4.9.json"))
	e.set("/libpod/containers/"+webID+"/json", read(t, "libpod-inspect-stopped.json"))
	cl := newClient(e.socket)
	got, err := cl.stoppedByUser(t.Context(), webID)
	if err != nil || !got {
		t.Errorf("stoppedByUser = %v, %v", got, err)
	}
	if _, err := cl.stoppedByUser(t.Context(), "web"); err == nil {
		t.Error("a name was sent to the libpod path")
	}
}

// With Docker stopped on purpose and Podman running, Podman is the engine read; with both running
// and Docker holding containers, Docker is; with Docker empty and Podman holding containers,
// Podman is (spec 081, "Podman").
func TestEngineChoice(t *testing.T) {
	docker, podman := newEngine(t), newEngine(t)
	podman.set("/version", read(t, "version-podman-4.9.json"))
	podman.set("/containers/json", `[]`)
	stopped := false
	mk := func() *Collector {
		old := DefaultSockets
		DefaultSockets = []string{docker.socket, podman.socket}
		t.Cleanup(func() { DefaultSockets = old })
		return New(Options{Sockets: DefaultSockets, Proc: "testdata/root/proc", Cgroup: "testdata/root/cgroup",
			UnitState: func(context.Context, string) (string, string, error) {
				if stopped {
					return "loaded", "inactive", nil
				}
				return "loaded", "active", nil
			}})
	}
	c := mk()
	// Both answer, Docker has containers, Podman none: Docker.
	got := series(t, c)
	if r := c.Pending(); r == nil || r.Engine != "docker" || got["epiak_container_engine_up{engine=docker}"] != 1 || got["epiak_container_engine_up{engine=podman}"] != 1 {
		t.Errorf("both up: %+v %v", r, got)
	}
	// Docker stopped on purpose: Podman, and Docker is not touched. epiak_docker_up says containers are read.
	stopped = true
	docker.take()
	podman.set("/containers/json", read(t, "containers.json"))
	got = series(t, c)
	if r := c.Pending(); r == nil || r.Engine != "podman" {
		t.Errorf("docker stopped: %+v", r)
	}
	if got["epiak_docker_up{}"] != 1 || got["epiak_container_engine_up{engine=docker}"] != 0 || got["epiak_container_engine_up{engine=podman}"] != 1 {
		t.Errorf("docker stopped series: %v", got)
	}
	if reqs := docker.take(); len(reqs) != 0 {
		t.Errorf("a stopped Docker was touched: %v", reqs)
	}
	// Docker back with containers too: Podman keeps its place while it has containers.
	stopped = false
	series(t, c)
	if r := c.Pending(); r != nil && r.Engine != "podman" {
		t.Errorf("docker back: %+v", r)
	}
	if c.sel.socket != podman.socket {
		t.Errorf("read %s, want Podman kept", c.sel.socket)
	}
	// Podman emptied, Docker with containers: Docker.
	podman.set("/containers/json", `[]`)
	series(t, c)
	if c.sel.socket != docker.socket {
		t.Errorf("read %s, want Docker", c.sel.socket)
	}
	// Both fail: down, per engine.
	docker.fail("/version", http.StatusInternalServerError)
	podman.fail("/containers/json", http.StatusInternalServerError)
	c2 := mk()
	got = series(t, c2)
	if got["epiak_docker_up{}"] != 0 || got["epiak_container_engine_up{engine=docker}"] != 0 || got["epiak_container_engine_up{engine=podman}"] != 0 {
		t.Errorf("both down: %v", got)
	}
}
