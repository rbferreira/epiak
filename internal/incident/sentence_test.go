// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package incident

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/inventory"
)

// Spec 099, third round: what a closing sentence needs, kept with the closing (MESSAGES.md).

func lastResolved(t *testing.T, e *env) (detail, actor string) {
	t.Helper()
	if err := e.db.Read().QueryRow(`SELECT detail, actor FROM incident_events WHERE kind = 'resolved' ORDER BY id DESC LIMIT 1`).Scan(&detail, &actor); err != nil {
		t.Fatal(err)
	}
	return detail, actor
}

// A recovery keeps the passing result that showed it back, with its value; the list reads it.
func TestRecoveryKeepsWhatCameBack(t *testing.T) {
	e := newEnv(t, host("web1"))
	n := inventory.Node{Key: "threshold:3/mem", Name: "@linux_memory_available|web1", Parents: []string{"host:web1"}, Host: "web1",
		Severity: inventory.High, Quiet: true, RecoverS: 60}
	e.eng.Ensure(n)
	e.eng.Report(n.Key, true, "@threshold|4.2|percent|<|5|linux_memory_available", e.clk.Now())
	e.clk.Advance(time.Minute)
	e.eng.Report(n.Key, false, "@threshold|12.5|percent|<|5|linux_memory_available", e.clk.Now())
	e.clk.Advance(2 * time.Minute)
	e.eng.Tick(ctx)
	detail, _ := lastResolved(t, e)
	var d struct {
		Back      string `json:"back"`
		RecoveryS int64  `json:"recovery_s"`
	}
	if err := json.Unmarshal([]byte(detail), &d); err != nil || d.Back != "@threshold|12.5|percent|<|5|linux_memory_available" || d.RecoveryS != 60 {
		t.Errorf("closing detail: %s", detail)
	}
	list, err := List(ctx, e.db, Filter{State: "all"})
	if err != nil || len(list) != 1 || list[0].EndBack != "@threshold|12.5|percent|<|5|linux_memory_available" || list[0].EndRecoveryS != 60 {
		t.Errorf("list: %+v %v", list, err)
	}
}

// Who removed a host is said on the closing of its incidents.
func TestRemovedByNamesWho(t *testing.T) {
	e := newEnv(t, host("web1"), host("db1"))
	e.report(false, "host:web1", "host:db1")
	e.advance(90*time.Second, 10*time.Second, true, "host:web1")
	e.eng.RemovedBy([]string{"host:web1", "agent:web1"}, "alex")
	e.reload(host("db1"))
	detail, actor := lastResolved(t, e)
	if detail != `{"by":"alex","removed_host":"web1","resolution":"removed"}` || actor != "alex" {
		t.Errorf("closing: %s by %q", detail, actor)
	}
	list, _ := List(ctx, e.db, Filter{State: "all"})
	if len(list) != 1 || list[0].EndBy != "alex" {
		t.Errorf("list: %+v", list)
	}
}

// Data that stopped because the source went quiet is said once on the open incident, and again
// only after the object reported in between.
func TestDataStoppedIsSaidOnce(t *testing.T) {
	e := newEnv(t, host("web1"))
	n := inventory.Node{Key: "threshold:1/disk", Name: "@linux_filesystem_used|web1|/", Parents: []string{"host:web1"}, Host: "web1",
		Severity: inventory.Medium, Quiet: true}
	e.eng.Ensure(n)
	e.eng.Report(n.Key, true, "@threshold|99|percent|>|90|linux_filesystem_used", e.clk.Now())
	for range 3 {
		e.eng.DataStopped(ctx, n.Key, "host_down", e.clk.Now())
	}
	e.eng.Report(n.Key, true, "@threshold|99|percent|>|90|linux_filesystem_used", e.clk.Now())
	e.eng.DataStopped(ctx, n.Key, "agent_silent", e.clk.Now())
	var count int
	if err := e.db.Read().QueryRow(`SELECT COUNT(*) FROM incident_events WHERE kind = 'data_stopped'`).Scan(&count); err != nil || count != 1 {
		t.Errorf("data_stopped events: %d %v (a failing report is not data coming back)", count, err)
	}
	if open := e.eng.Open(); len(open) != 1 {
		t.Errorf("open: %+v", open)
	}
}

// Each new gap in the data is said with its own start, and a restart does not say the last one
// again (review of spec 099).
func TestDataStoppedEachGapOnceAcrossRestarts(t *testing.T) {
	e := newEnv(t, host("web1"))
	n := inventory.Node{Key: "threshold:1/disk", Name: "@linux_filesystem_used|web1|/", Parents: []string{"host:web1"}, Host: "web1",
		Severity: inventory.Medium, Quiet: true}
	e.eng.Ensure(n)
	e.eng.Report(n.Key, true, "@threshold|99|percent|>|90|linux_filesystem_used", e.clk.Now())
	first := e.clk.Now()
	e.eng.DataStopped(ctx, n.Key, "host_down", first)
	e.start() // a restart: the gap already said is known again
	e.eng.Ensure(n)
	e.eng.DataStopped(ctx, n.Key, "host_down", first)
	e.clk.Advance(time.Hour)
	e.eng.Report(n.Key, true, "@threshold|99|percent|>|90|linux_filesystem_used", e.clk.Now()) // data again, still failing
	e.eng.DataStopped(ctx, n.Key, "host_down", e.clk.Now())                                    // a second gap
	rows, err := e.db.Read().Query(`SELECT detail FROM incident_events WHERE kind = 'data_stopped' ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var sinces []string
	for rows.Next() {
		var d string
		_ = rows.Scan(&d)
		var v struct {
			Since string `json:"since"`
		}
		_ = json.Unmarshal([]byte(d), &v)
		sinces = append(sinces, v.Since)
	}
	if len(sinces) != 2 || sinces[0] == sinces[1] {
		t.Errorf("gaps said: %v, want two with their own times", sinces)
	}
}

// Removing a host names who did it on the closing of everything of that host: its own incident,
// its agent's, a container's at the reload, a limit's when the evaluator lets it go.
func TestRemovingAHostNamesWhoOnItsChildren(t *testing.T) {
	h := ownedBy(host("docker1"), "docker1")
	agent := inventory.Node{Key: "agent:docker1", Name: "docker1", Parents: []string{"host:docker1"}, Host: "docker1", Severity: inventory.High}
	ctr := inventory.Node{Key: "container:docker1/blog", Name: "@container|docker1|blog", Parents: []string{"host:docker1"}, Host: "docker1", Severity: inventory.High, ConfirmS: 0}
	lim := inventory.Node{Key: "threshold:3/m", Name: "@linux_memory_available|docker1", Parents: []string{"host:docker1"}, Host: "docker1", Severity: inventory.High}
	e := newEnv(t, h, agent, ctr, host("db1"))
	e.eng.Ensure(lim)
	e.report(false, "host:docker1")
	for _, k := range []string{"agent:docker1", "container:docker1/blog", lim.Key} {
		e.eng.Report(k, true, "x", e.clk.Now())
	}
	if open := e.eng.Open(); len(open) != 3 {
		t.Fatalf("open: %+v", open)
	}
	e.eng.RemovedBy([]string{"host:docker1"}, "alex")
	e.reload(host("db1")) // another reload before the handler's own is the same: the mark is kept
	e.eng.Forget(ctx, lim.Key, Removed)
	rows, err := e.db.Read().Query(`SELECT detail, actor FROM incident_events WHERE kind = 'resolved' ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	n := 0
	for rows.Next() {
		var d, actor string
		_ = rows.Scan(&d, &actor)
		n++
		if actor != "alex" || !strings.Contains(d, `"removed_host":"docker1"`) {
			t.Errorf("closing %s by %q", d, actor)
		}
	}
	if n != 3 {
		t.Errorf("%d closings, want 3", n)
	}
	// A failed removal forgets the mark.
	e.eng.RemovedBy([]string{"host:db1"}, "sam")
	e.eng.RemovedBy([]string{"host:db1"}, "")
	e.eng.mu.Lock()
	by, _ := e.eng.removedActor("host:db1", "db1", e.clk.Now())
	e.eng.mu.Unlock()
	if by != "" {
		t.Errorf("a failed removal still names %q", by)
	}
}
