// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package docker

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// The allow-list is the whole of what the agent may ask (FR-004): four read-only paths, and a
// container id only in its full form.
func TestAllowList(t *testing.T) {
	id := strings.Repeat("ab", 32)
	for path, want := range map[string]bool{
		"/version":                    true,
		"/containers/json":            true,
		"/events":                     true,
		"/containers/" + id + "/json": true,
		"/v4.0.0/libpod/containers/" + id + "/json":                  true,
		"/v5.0.0/libpod/containers/" + id + "/json":                  true,
		"/v4.0.0/libpod/containers/" + id + "/stop":                  false,
		"/v4.0.0/libpod/containers/" + id + "/kill":                  false,
		"/v4.0.0/libpod/containers/" + id + "/logs":                  false,
		"/v4.0.0/libpod/containers/" + id + "/json/../../x":          false,
		"/v4.0.0/libpod/containers/json":                             false,
		"/v4.0.0/libpod/containers/web/json":                         false,
		"/v4.0.0/libpod/containers/" + id[:12] + "/json":             false,
		"/v4.0.0/libpod/containers/" + strings.ToUpper(id) + "/json": false,
		"/v4.0.0/libpod/pods/" + id + "/json":                        false,
		"/v4.0.0/libpod/events":                                      false,
		"/v4.0.0/libpod/images/" + id + "/json":                      false,
		"/vx/libpod/containers/" + id + "/json":                      false,
		"/v/libpod/containers/" + id + "/json":                       false,
		"/v4.0.0/libpod/libpod/containers/" + id + "/json":           false,
		"/libpod/containers/" + id + "/json":                         false,
		"/v4.0.0/libpod/containers/" + id + "/json?x=1":              false,
		"/_ping":                                       false,
		"/containers/" + id + "/stats":                 false,
		"/containers/" + id + "/exec":                  false,
		"/containers/" + id + "/start":                 false,
		"/containers/" + id + "/kill":                  false,
		"/containers/" + id + "/attach":                false,
		"/containers/" + id + "/logs":                  false,
		"/containers/" + id + "/archive":               false,
		"/containers/web/json":                         false, // a name, not an id
		"/containers/" + id[:12] + "/json":             false,
		"/containers/" + id + "/json/../exec":          false,
		"/containers/" + strings.ToUpper(id) + "/json": false,
		"/containers/create":                           false,
		"/images/json":                                 false,
		"/exec/" + id + "/start":                       false,
		"/v1.47/containers/json":                       false, // the version is the client's to add
		"/system/df":                                   false,
		"":                                             false,
	} {
		if got := allowed(path); got != want {
			t.Errorf("allowed(%q) = %v, want %v", path, got, want)
		}
	}
}

// A path outside the allow-list is refused before anything is sent, and every request the
// client sends is a GET.
func TestClientSendsOnlyAllowedGets(t *testing.T) {
	e := newEngine(t)
	cl := newClient(e.socket)
	var v any
	for _, path := range []string{"/containers/" + webID + "/exec", "/containers/create", "/images/json"} {
		if err := cl.get(context.Background(), path, nil, smallAnswer, &v); !errors.Is(err, errNotAllowed) {
			t.Errorf("%s: %v", path, err)
		}
	}
	if reqs := e.take(); len(reqs) != 0 {
		t.Errorf("refused paths reached the engine: %v", reqs)
	}
	if _, err := cl.negotiate(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.list(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.inspectOne(context.Background(), webID); err != nil {
		t.Fatal(err)
	}
	for _, r := range e.take() {
		if !strings.HasPrefix(r, "GET ") {
			t.Errorf("a request that is not a GET: %s", r)
		}
	}
	// An answer past its cap is an error, not a partial read.
	if err := cl.get(context.Background(), "/containers/json", nil, 100, &v); err == nil {
		t.Error("an answer past its cap was read")
	}
}

// The version spoken is the engine's, within what the projections were written for.
func TestNegotiate(t *testing.T) {
	for _, tc := range []struct {
		api, min, want string
		ok             bool
	}{
		{"1.47", "1.24", "1.47", true},
		{"1.52", "1.44", "1.47", true}, // Docker 29: newer, and 1.47 is still served
		{"1.43", "1.12", "1.43", true},
		{"1.41", "1.24", "1.41", true},
		{"1.55", "1.50", "1.50", true}, // a daemon past maxAPI: its oldest
		{"1.40", "1.12", "", false},
		{"", "", "", false},
	} {
		e := newEngine(t)
		e.set("/version", `{"Version":"x","ApiVersion":"`+tc.api+`","MinAPIVersion":"`+tc.min+`"}`)
		cl := newClient(e.socket)
		_, err := cl.negotiate(context.Background())
		if (err == nil) != tc.ok || cl.api != tc.want {
			t.Errorf("api %s min %s: spoke %q, err %v", tc.api, tc.min, cl.api, err)
		}
	}
	if !apiLess("1.9", "1.41") || apiLess("1.41", "1.41") || !apiLess("1.41", "2.0") {
		t.Error("apiLess")
	}
}

// Events: oldest first, the detail of an action cut off, only the name of the attributes kept.
func TestEvents(t *testing.T) {
	e := newEngine(t)
	e.set("/events", read(t, "events.ndjson"))
	cl := newClient(e.socket)
	evs, err := cl.events(context.Background(), clock{}.now, clock{}.now)
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, ev := range evs {
		kinds = append(kinds, ev.kind()+":"+ev.Actor.Attributes.Name)
	}
	if strings.Join(kinds, " ") != "die:web start:web kill:db die:db stop:db health_status:web" {
		t.Errorf("events: %v", kinds)
	}
	if !strings.Contains(eventFilter, `"health_status"`) || !strings.Contains(eventFilter, `"type":["container"]`) {
		t.Errorf("filter: %s", eventFilter)
	}
}

// The cgroup files and the network counters (FR-006).
func TestCgroupFiles(t *testing.T) {
	dir, err := cgroupDir("testdata/root/proc", "testdata/root/cgroup", 4101)
	if err != nil || !strings.HasSuffix(dir, "docker-"+webID+".scope") {
		t.Fatalf("cgroupDir: %s %v", dir, err)
	}
	if _, err := cgroupDir("testdata/root/proc", "testdata/root/cgroup", 4999); err == nil {
		t.Error("a process that is gone has a cgroup")
	}
	u := readUsage(dir)
	if !u.hasCPU || u.cpuUser != 60 || u.cpuLimit != 1.5 || u.workingSet != 73400320-20971520 || !u.hasOOM || u.oomKills != 1 {
		t.Errorf("usage: %+v", u)
	}
	if u := readUsage("testdata/root/cgroup/absent"); u.hasCPU || u.hasMem || u.hasPids || u.hasSwap || u.hasOOM {
		t.Errorf("no files, yet: %+v", u)
	}
	rx, tx, err := netDev("testdata/root/proc", 4101)
	if err != nil || rx != 1200000 || tx != 340000 {
		t.Errorf("netDev: %v %v %v", rx, tx, err)
	}
	if !cgroupV2("testdata/root/cgroup") || cgroupV2("testdata/root/cgroup-v1") {
		t.Error("cgroupV2")
	}
}
