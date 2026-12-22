// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package docker

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
)

// events builds the engine's answer for /events: "<action> <id> <name>" per line.
func events(lines ...string) string {
	var out []string
	for i, l := range lines {
		f := strings.Fields(l)
		out = append(out, fmt.Sprintf(`{"Type":"container","Action":%q,"Actor":{"ID":%q,"Attributes":{"name":%q}},"timeNano":%d}`,
			f[0], f[1], f[2], int64(1764403240)*1e9+int64(i)))
	}
	return strings.Join(out, "\n")
}

var exitedState = strings.NewReplacer(`"Status":"running","Running":true`, `"Status":"exited","Running":false`,
	`"Pid":4102,"ExitCode":0`, `"Pid":0,"ExitCode":0`, `"Pid":4101,"ExitCode":0`, `"Pid":0,"ExitCode":1`,
	`"FinishedAt":"0001-01-01T00:00:00Z"`, `"FinishedAt":"2026-11-29T10:00:40Z"`)

// An exit is counted once, in the round that saw it, wherever the restart lands (spec 081 FR-011):
// a requested stop followed by a start in a later round is no exit, and a crash whose restart
// policy starts it in a later round is one exit, not two.
func TestRestartInALaterRound(t *testing.T) {
	e := newEngine(t)
	ck := &clock{now: time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)}
	c := newCollector(e, "testdata/root/cgroup", ck, "")
	series(t, c)

	listWith := func(webState, dbState string) string {
		l := read(t, "containers.json")
		if webState != "" {
			l = strings.Replace(l, `"State":"running","Status":"Up 2 hours (healthy)"`, `"State":"`+webState+`","Status":"Exited (1) 1 minute ago"`, 1)
		}
		if dbState != "" {
			l = strings.Replace(l, `"State":"running","Status":"Up 3 hours"`, `"State":"`+dbState+`","Status":"Exited (0) 1 minute ago"`, 1)
		}
		return l
	}

	// Round 2: db stopped on request; web crashed and waits for its restart policy.
	ck.now = ck.now.Add(time.Minute)
	e.set("/events", events("kill "+dbID+" db", "die "+dbID+" db", "stop "+dbID+" db", "die "+webID+" web"))
	e.set("/containers/"+dbID+"/json", exitedState.Replace(read(t, "inspect-db.json")))
	e.set("/containers/"+webID+"/json", exitedState.Replace(read(t, "inspect-web.json")))
	e.set("/containers/json", listWith("exited", "exited"))
	got := series(t, c)
	if got["epiak_container_exits_total{container=db}"] != 0 || got["epiak_container_exits_total{container=web}"] != 1 {
		t.Fatalf("round 2: db %v web %v", got["epiak_container_exits_total{container=db}"], got["epiak_container_exits_total{container=web}"])
	}

	// Round 3: both started again, the events of this round say only start.
	ck.now = ck.now.Add(time.Minute)
	e.set("/events", events("start "+dbID+" db", "start "+webID+" web"))
	e.set("/containers/"+dbID+"/json", strings.Replace(read(t, "inspect-db.json"), "07:00:00Z", "10:01:30Z", 1))
	e.set("/containers/"+webID+"/json", strings.Replace(read(t, "inspect-web.json"), "08:00:00.000000001Z", "10:01:35Z", 1))
	e.set("/containers/json", read(t, "containers.json"))
	got = series(t, c)
	if g := got["epiak_container_exits_total{container=db}"]; g != 0 {
		t.Errorf("a requested stop then a start counted %v exits", g)
	}
	if g := got["epiak_container_exits_total{container=web}"]; g != 1 {
		t.Errorf("a crash restarted a round later counted %v exits, want 1", g)
	}
}

// A Coolify rolling update runs the new container beside the old one until it is healthy: the name
// goes to the new one, and its start is no exit, since the old one never exited. A replacement
// whose predecessor is gone and no event told how it ended is still one exit at least.
func TestRollingUpdateIsNoExit(t *testing.T) {
	oldID, newID := strings.Repeat("4", 64), strings.Repeat("5", 64)
	oldName, newName := "k4c8s0w4o-20261129T080000", "k4c8s0w4o-20261129T100030"
	ctr := func(id, name string, created int64) string {
		return fmt.Sprintf(`{"Id":%q,"Names":["/%s"],"Image":"web:1","ImageID":"sha256:01","Created":%d,"State":"running","Status":"Up","Labels":{"coolify.managed":"true"}}`,
			id, name, created)
	}
	insp := func(id, started string) string {
		return fmt.Sprintf(`{"Id":%q,"Image":"sha256:01","State":{"Status":"running","Running":true,"Pid":0,"StartedAt":%q,"FinishedAt":"0001-01-01T00:00:00Z"},"HostConfig":{"NetworkMode":"host"}}`,
			id, started)
	}
	for _, tc := range []struct {
		name      string
		oldListed bool
		want      float64
	}{
		{"side by side", true, 0},
		{"the old one gone, no event says how", false, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEngine(t)
			ck := &clock{now: time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)}
			c := newCollector(e, "testdata/root/cgroup", ck, "")
			e.set("/containers/json", "["+ctr(oldID, oldName, 1764403200)+"]")
			e.set("/containers/"+oldID+"/json", insp(oldID, "2026-11-29T08:00:00Z"))
			series(t, c)

			ck.now = ck.now.Add(time.Minute)
			list := ctr(newID, newName, 1764410430)
			if tc.oldListed {
				list = ctr(oldID, oldName, 1764403200) + "," + list
			}
			e.set("/containers/json", "["+list+"]")
			e.set("/containers/"+newID+"/json", insp(newID, "2026-11-29T10:00:30Z"))
			e.set("/events", events("start "+newID+" "+newName))
			if g := series(t, c)["epiak_container_exits_total{container=k4c8s0w4o}"]; g != tc.want {
				t.Fatalf("exits %v, want %v", g, tc.want)
			}
			if !tc.oldListed {
				return
			}
			// Coolify then stops and removes the old one: asked for, so still no exit.
			ck.now = ck.now.Add(time.Minute)
			e.set("/containers/json", "["+ctr(newID, newName, 1764410430)+"]")
			e.set("/events", events("kill "+oldID+" "+oldName, "die "+oldID+" "+oldName, "stop "+oldID+" "+oldName))
			if g := series(t, c)["epiak_container_exits_total{container=k4c8s0w4o}"]; g != 0 {
				t.Errorf("after the old one stopped: exits %v, want 0", g)
			}
		})
	}
}

// The engine's since and until are both inclusive: each round starts a nanosecond after the end of
// the one before, so an event exactly on the boundary is in one round only.
func TestEventsRangesDoNotOverlap(t *testing.T) {
	e := newEngine(t)
	ck := &clock{now: time.Date(2026, 11, 29, 10, 0, 0, 123456789, time.UTC)}
	c := newCollector(e, "testdata/root/cgroup", ck, "")
	series(t, c)
	first := ck.now
	for range 2 {
		ck.now = ck.now.Add(time.Minute)
		series(t, c)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.events) != 2 {
		t.Fatalf("events asked %v", e.events)
	}
	for i, q := range e.events {
		prev := first.Add(time.Duration(i) * time.Minute)
		want := unixNano(prev.Add(time.Nanosecond)) + " " + unixNano(prev.Add(time.Minute))
		if q != want {
			t.Errorf("round %d asked events %q, want %q", i+2, q, want)
		}
	}
}

// The state file stays under its read cap however many containers came and went, and one that
// cannot be read is said so (it once outgrew a 64 KiB cap and was dropped without a word).
func TestStateFileStaysReadable(t *testing.T) {
	e := newEngine(t)
	now := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	ck := &clock{now: now}
	state := filepath.Join(t.TempDir(), "docker.json")
	var sb strings.Builder
	sb.WriteString(`{"containers":{`)
	const old = 3 * stateMax
	for i := range old {
		if i > 0 {
			sb.WriteString(",")
		}
		fmt.Fprintf(&sb, `"ci-%06d-with-a-fairly-long-random-name-%s":{"image_id":"sha256:%064x","seen":%q}`,
			i, strings.Repeat("x", 60), i, now.Add(-time.Duration(i+1)*time.Minute).Format(time.RFC3339))
	}
	sb.WriteString(`,"db":{"image_id":"sha256:old","exit":{"finished_at":"2026-11-29T09:00:00Z","requested":true},"seen":"2026-11-29T00:00:00Z"}}}`)
	if err := os.WriteFile(state, []byte(sb.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	if len(sb.String()) <= maxFile {
		t.Fatal("the fixture is not larger than the old cap")
	}
	c := newCollector(e, "testdata/root/cgroup", ck, state)
	if len(c.saved.Containers) != old+1 {
		t.Fatalf("a state file over 64 KiB was dropped: %d entries", len(c.saved.Containers))
	}
	series(t, c)
	if n := len(c.saved.Containers); n > stateMax {
		t.Errorf("%d entries kept, the cap is %d", n, stateMax)
	}
	for _, live := range []string{"web", "db", "worker"} {
		if c.saved.Containers[live] == nil {
			t.Errorf("%s, a container of this round, was forgotten", live)
		}
	}
	if sv := c.saved.Containers["db"]; sv.ImageChangedAt == nil {
		t.Error("db's recorded image was lost: its change is not seen")
	}
	b, err := os.ReadFile(state)
	if err != nil || len(b) > maxStateFile {
		t.Errorf("state file: %d bytes, %v", len(b), err)
	}
	if _, err := readAtMost(state, maxStateFile); err != nil {
		t.Errorf("the state file cannot be read back: %v", err)
	}

	// An unreadable file is logged, not silently dropped.
	var logs strings.Builder
	bad := filepath.Join(t.TempDir(), "bad.json")
	_ = os.WriteFile(bad, []byte("{not json"), 0o600)
	New(Options{StateFile: bad, Log: slog.New(slog.NewTextHandler(&logs, nil))})
	if !strings.Contains(logs.String(), "not understood") {
		t.Errorf("a bad state file was not logged: %q", logs.String())
	}
}

// Reports do not overlap and a stale one never marks a newer list as sent: an older list landing
// after a newer one would leave the server with the stale one (a post that outlives its tick).
func TestReportsDoNotOverlap(t *testing.T) {
	e := newEngine(t)
	ck := &clock{now: time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)}
	c := newCollector(e, "testdata/root/cgroup", ck, "")
	series(t, c)
	r1 := c.Pending()

	// A slow send of r1 is in flight while a round makes r2 and a second report is attempted.
	started, release := make(chan struct{}), make(chan struct{})
	done := make(chan struct{})
	var sent []*agentproto.ContainerReport
	var mu sync.Mutex
	slow := false
	send := func(_ context.Context, r *agentproto.ContainerReport) error {
		mu.Lock()
		sent = append(sent, r)
		first := !slow
		slow = true
		mu.Unlock()
		if first {
			close(started)
			<-release
		}
		return nil
	}
	go func() { c.Report(context.Background(), send); close(done) }()
	<-started
	ck.now = ck.now.Add(time.Minute)
	e.set("/containers/json", strings.Replace(read(t, "containers.json"), `"State":"running","Status":"Up 3 hours"`, `"State":"exited","Status":"Exited (0) 1 second ago"`, 1))
	e.set("/containers/"+dbID+"/json", exitedState.Replace(read(t, "inspect-db.json")))
	series(t, c)
	r2 := c.Pending()
	if r2 == nil || r2 == r1 {
		t.Fatal("the round did not make a new list")
	}
	c.Report(context.Background(), send) // returns at once: one is in flight
	mu.Lock()
	n := len(sent)
	mu.Unlock()
	if n != 1 {
		t.Fatalf("%d reports in flight", n)
	}
	close(release)
	<-done
	if p := c.Pending(); p != r2 {
		t.Errorf("r1 marked sent over r2: pending %p, want %p", p, r2)
	}
	c.Report(context.Background(), send)
	if c.Pending() != nil {
		t.Error("r2 is still pending after it was sent")
	}

	// After a connection the list goes again.
	sent = nil
	c.Reconnected(context.Background(), send)
	if len(sent) != 1 || sent[0] != r2 {
		t.Errorf("a connection resent %v", sent)
	}
}
