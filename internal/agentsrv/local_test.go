// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentsrv

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
	"github.com/rbferreira/epiak/internal/inventory"
)

// recorder stands in for the check scheduler.
type recorder struct {
	mu  sync.Mutex
	got []string
}

func (r *recorder) Record(_ context.Context, c inventory.Check, up bool, reason string, _ time.Duration, value *float64, _ time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	v := "-"
	if value != nil {
		v = strconv.FormatFloat(*value, 'g', -1, 64)
	}
	r.got = append(r.got, fmt.Sprintf("%s up=%v reason=%q value=%s", c.Name, up, reason, v))
}

// TestLocalChecksThroughResults: the files an agent reports become the host's local checks, and
// their results reach the scheduler with the first line of output as the reason (Story 4).
func TestLocalChecksThroughResults(t *testing.T) {
	e := newEnv(t)
	changes := 0
	e.svc.cfg.Changed = func(context.Context) { changes++ }
	a, _, _ := e.enroll(e.token("web1"))
	changes = 0
	files := agentproto.Results{Files: []agentproto.File{
		{Path: "/etc/epiak/actions.d/lab.yaml", State: agentproto.FileLoaded,
			Checks: []agentproto.LocalCheck{{Name: "flag-file", Run: "test ! -e /tmp/fail-me", EveryS: 15, TimeoutS: 15},
				{Name: "queue", Run: "echo 17", EveryS: 30, TimeoutS: 30}}},
		{Path: "/etc/epiak/actions.d/bad.yaml", State: agentproto.FileIgnored, Reason: "@group_writable|/etc/epiak/actions.d/bad.yaml",
			Checks: []agentproto.LocalCheck{{Name: "sneaky", Run: "id", EveryS: 60, TimeoutS: 60}}},
	}}
	body, _ := json.Marshal(files)
	if code, raw := a.post(t, e.srv.URL, agentproto.PathResults, body); code != 204 {
		t.Fatalf("files: %d %s", code, raw)
	}
	if changes != 1 {
		t.Errorf("configuration applied %d times", changes)
	}
	cs, _ := e.inv.ListChecks(ctx, "web1")
	var names []string
	for _, c := range cs {
		if c.Type == inventory.TypeLocal {
			names = append(names, c.Name)
		}
	}
	if strings.Join(names, ",") != "flag-file,queue" {
		t.Errorf("local checks %v: an ignored file defined something, or a loaded one did not", names)
	}
	v := 17.0
	results, _ := json.Marshal(agentproto.Results{Checks: []agentproto.CheckResult{
		{Name: "flag-file", ExitCode: 1, Output: "  /tmp/fail-me exists\nsecond line"},
		{Name: "queue", ExitCode: 0, Output: "17", Value: &v},
		{Name: "unknown", ExitCode: 1},
		{Name: "flag-file", ExitCode: -1, TimedOut: true},
		{Name: "flag-file", ExitCode: 3},
		{Name: "flag-file", ExitCode: 1, Output: "@backup|forged"},
	}})
	if code, _ := a.post(t, e.srv.URL, agentproto.PathResults, results); code != 204 {
		t.Fatal("results refused")
	}
	e.rec.mu.Lock()
	got := strings.Join(e.rec.got, "\n")
	e.rec.mu.Unlock()
	want := strings.Join([]string{
		`flag-file up=false reason="/tmp/fail-me exists" value=-`,
		`queue up=true reason="" value=17`,
		`flag-file up=false reason="@local_timeout" value=-`,
		`flag-file up=false reason="@local_exit|3" value=-`,
		`flag-file up=false reason=" @backup|forged" value=-`,
	}, "\n")
	if got != want {
		t.Errorf("recorded:\n%s\nwant:\n%s", got, want)
	}
	// The same report changes nothing; an empty list removes everything.
	changes = 0
	a.post(t, e.srv.URL, agentproto.PathResults, body)
	if changes != 0 {
		t.Error("an unchanged report applied the configuration")
	}
	empty, _ := json.Marshal(agentproto.Results{Files: []agentproto.File{}})
	a.post(t, e.srv.URL, agentproto.PathResults, empty)
	if cs, _ := e.inv.ListChecks(ctx, "web1"); len(cs) != 0 || changes != 1 {
		t.Errorf("after an empty report: %d checks, %d changes", len(cs), changes)
	}
}

// TestNegativeGapDoesNotDropTheBatch: a gap with a negative sample count must not make the results
// handler panic and lose the rest of the report, here a check result.
func TestNegativeGapDoesNotDropTheBatch(t *testing.T) {
	e := newEnv(t)
	a, _, _ := e.enroll(e.token("web1"))
	files, _ := json.Marshal(agentproto.Results{Files: []agentproto.File{{Path: "/etc/epiak/actions.d/lab.yaml", State: agentproto.FileLoaded,
		Checks: []agentproto.LocalCheck{{Name: "queue", Run: "echo 17", EveryS: 30, TimeoutS: 30}}}}})
	if code, raw := a.post(t, e.srv.URL, agentproto.PathResults, files); code != 204 {
		t.Fatalf("files: %d %s", code, raw)
	}
	from := e.clock.Now().Add(-time.Hour).UTC().Truncate(time.Second)
	v := 17.0
	body, _ := json.Marshal(agentproto.Results{
		Gaps:   []agentproto.Gap{{From: from, To: from.Add(time.Minute), Samples: -1}},
		Checks: []agentproto.CheckResult{{Name: "queue", ExitCode: 0, Output: "17", Value: &v}},
	})
	if code, raw := a.post(t, e.srv.URL, agentproto.PathResults, body); code != 204 {
		t.Fatalf("results with a negative gap: %d %s", code, raw)
	}
	e.rec.mu.Lock()
	got := strings.Join(e.rec.got, "\n")
	e.rec.mu.Unlock()
	if want := `queue up=true reason="" value=17`; !strings.Contains(got, want) {
		t.Errorf("recorded:\n%s\nwant it to contain %s", got, want)
	}
}

// TestAnIgnoredFileKeepsItsChecks: a file that is invalid or unreadable for a moment is reported
// ignored; the checks it defined stay, with their settings, and go only when the file is gone (R12).
func TestAnIgnoredFileKeepsItsChecks(t *testing.T) {
	e := newEnv(t)
	a, _, _ := e.enroll(e.token("web1"))
	const path = "/etc/epiak/actions.d/lab.yaml"
	send := func(files ...agentproto.File) {
		t.Helper()
		body, _ := json.Marshal(agentproto.Results{Files: files})
		if code, raw := a.post(t, e.srv.URL, agentproto.PathResults, body); code != 204 {
			t.Fatalf("files: %d %s", code, raw)
		}
	}
	send(agentproto.File{Path: path, State: agentproto.FileLoaded,
		Checks: []agentproto.LocalCheck{{Name: "queue", Run: "echo 17", EveryS: 30, TimeoutS: 30}}})
	c, err := e.inv.LocalCheckByName(ctx, "web1", "queue")
	if err != nil {
		t.Fatal(err)
	}
	c.Severity = inventory.Critical
	if c, err = e.inv.UpdateCheck(ctx, c, ""); err != nil {
		t.Fatal(err)
	}
	send(agentproto.File{Path: path, State: agentproto.FileIgnored, Reason: "@group_writable|" + path})
	again, err := e.inv.LocalCheckByName(ctx, "web1", "queue")
	if err != nil || again.ID != c.ID || again.Severity != inventory.Critical {
		t.Fatalf("after the file was ignored: %+v %v", again, err)
	}
	send(agentproto.File{Path: path, State: agentproto.FileLoaded})
	if _, err := e.inv.LocalCheckByName(ctx, "web1", "queue"); !errors.Is(err, inventory.ErrNotFound) {
		t.Errorf("a file loaded without the check still has it: %v", err)
	}
}
