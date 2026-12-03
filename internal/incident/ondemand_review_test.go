// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package incident

import (
	"strings"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/inventory"
)

// The review of spec 099: the fail side of the restart race, a held check's confirmation, the other
// mutes, who marked a host, impacts and occurrences closed by the tick.

// After a restart the host's state is unknown until its first result: an agent read as silent before
// it is held, not opened and sent, whether or not a reader can tell.
func TestOnDemandRestartAgentFailsBeforeTheHostIsKnown(t *testing.T) {
	for _, c := range []struct {
		name     string
		muter    *fakeMuter
		hostDown bool // the host's first result after the restart
		want     []string
	}{
		{"no reader, host off", nil, true, nil},
		{"no reader, host on: the agent opens after its minute", nil, false, []string{"agent:build-vm"}},
		{"reader says stopped", &fakeMuter{muted: map[string]bool{"host:build-vm": true}}, true, nil},
		{"reader says running", &fakeMuter{running: map[string]bool{"host:build-vm": true}}, false, []string{"agent:build-vm"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t, demandHost(true)...)
			e.start() // nothing is known of the host
			if c.muter != nil {
				e.eng.SetMuter(c.muter)
			}
			e.clk.Advance(time.Minute)
			e.report(true, "agent:build-vm") // the liveness check speaks first
			e.eng.Tick(ctx)
			if c.muter == nil || c.hostDown {
				if open := openRoots(e); len(open) != 0 {
					t.Fatalf("opened before the host was known: %v", open)
				}
			}
			e.advance(3*time.Minute, 10*time.Second, c.hostDown, "host:build-vm")
			if got := openRoots(e); strings.Join(got, ",") != strings.Join(c.want, ",") {
				t.Errorf("open: %v, want %v", got, c.want)
			}
			if c.want == nil {
				e.expect() // nothing was sent either
			}
		})
	}
}

// A host whose state never becomes known holds its parts' failures for a while, not for ever.
func TestOnDemandUnknownHostHoldsForAWhileOnly(t *testing.T) {
	h := ownedBy(inventory.Node{Key: "host:quiet", Name: "quiet", Severity: inventory.Critical}, "quiet")
	h.OnDemand = true
	agent := inventory.Node{Key: "agent:quiet", Name: "quiet", Parents: []string{"host:quiet"}, Host: "quiet", Severity: inventory.High, ReleaseS: 60}
	e := newEnv(t, h, agent)
	e.report(true, "agent:quiet")
	e.advance(4*time.Minute, 10*time.Second, true)
	if open := openRoots(e); len(open) != 0 {
		t.Fatalf("opened while held: %v", open)
	}
	e.advance(4*time.Minute, 10*time.Second, true)
	if open := openRoots(e); len(open) != 1 {
		t.Fatalf("still held after the bound: %v", open)
	}
}

// A held check with a confirmation time and no release time confirms that long after the machine
// is back, not the instant it boots.
func TestOnDemandHeldCheckConfirmsAfterItsTimeFromBoot(t *testing.T) {
	h := ownedBy(host("build-vm"), "build-vm")
	h.OnDemand = true
	check := ownedBy(svc(7, "build-vm"), "build-vm") // ConfirmS 60, ReleaseS 0
	e := newEnv(t, h, check)
	e.report(false, "host:build-vm", "check:7")
	e.advance(3*time.Minute, 10*time.Second, true, "host:build-vm", "check:7") // off
	if open := openRoots(e); len(open) != 0 {
		t.Fatalf("opened while off: %v", open)
	}
	e.advance(30*time.Second, 10*time.Second, false, "host:build-vm") // booting, the service still fails
	e.advance(30*time.Second, 10*time.Second, true, "check:7")
	if open := openRoots(e); len(open) != 0 {
		t.Fatalf("opened before its confirmation time from boot: %v", open)
	}
	e.advance(40*time.Second, 10*time.Second, true, "check:7")
	if open := openRoots(e); len(open) != 1 || open[0] != "check:7" {
		t.Fatalf("open: %v, want the check's", open)
	}
}

// Only an On-demand host that is off closes as on_demand; any other mute keeps "recovered".
func TestOnlyOnDemandClosesAsOnDemand(t *testing.T) {
	for _, onDemand := range []bool{false, true} {
		h := ownedBy(host("guest1"), "guest1")
		e := newEnv(t, h)
		e.report(false, "host:guest1")
		e.advance(90*time.Second, 10*time.Second, true, "host:guest1")
		h.OnDemand = onDemand
		e.reload(h)
		e.eng.SetMuter(&fakeMuter{muted: map[string]bool{"host:guest1": true}})
		e.advance(10*time.Second, 10*time.Second, true, "host:guest1")
		want := Recovered
		if onDemand {
			want = OnDemand
		}
		if got := e.resolutions()["host:guest1"]; got != want {
			t.Errorf("on demand %v: closed as %q, want %q", onDemand, got, want)
		}
	}
}

// Who marked a host: kept across a reload with the nodes of before the change, moved with a rename,
// and never given to a closing timed before the mark.
func TestOnDemandMarkNamesWho(t *testing.T) {
	e := newEnv(t, demandHost(false)...)
	e.report(false, "host:build-vm")
	e.advance(90*time.Second, 10*time.Second, true, "host:build-vm")
	e.eng.OnDemandBy("build-vm", "alex")
	e.reload(demandHost(false)...) // another change reloads first, with the nodes of before
	e.reload(demandHost(true)...)
	var by string
	if err := e.db.Read().QueryRow(`SELECT actor FROM incident_events WHERE kind = 'resolved'`).Scan(&by); err != nil || by != "alex" {
		t.Errorf("closing named %q (%v), want alex", by, err)
	}
	e.eng.OnDemandBy("old", "sam")
	e.eng.HostRenamed(ctx, "old", "new")
	e.eng.mu.Lock()
	defer e.eng.mu.Unlock()
	now := e.clk.Now()
	if got := e.eng.onDemandActor("new", now); got != "sam" {
		t.Errorf("after the rename: %q, want sam", got)
	}
	if got := e.eng.onDemandActor("new", now.Add(-time.Second)); got != "" {
		t.Errorf("a closing before the mark named %q", got)
	}
	if got := e.eng.onDemandActor("new", now.Add(11*time.Minute)); got != "" {
		t.Errorf("a closing long after the mark named %q", got)
	}
}

// An object held as an impact that passes first after a restart waits for its host, and leaves the
// incident saying why: its machine is off on purpose.
func TestOnDemandImpactLeavesSayingWhy(t *testing.T) {
	pve := host("pve")
	vm := ownedBy(host("vm7", "pve"), "vm7")
	agent := inventory.Node{Key: "agent:vm7", Name: "vm7", Parents: []string{"host:vm7"}, Host: "vm7", Severity: inventory.High, ReleaseS: 60}
	e := newEnv(t, pve, vm, agent)
	e.report(false, "host:pve", "host:vm7", "agent:vm7")
	e.advance(90*time.Second, 10*time.Second, true, "host:pve", "host:vm7")
	e.report(true, "agent:vm7")
	open := e.eng.Open()
	if len(open) != 1 || open[0].Root != "host:pve" {
		t.Fatalf("open: %+v", open)
	}
	vm.OnDemand = true
	e.nodes = []inventory.Node{pve, vm, agent} // marked while Epiak was stopped
	e.start()
	e.clk.Advance(5 * time.Second)
	e.report(false, "agent:vm7") // read as not silent yet, before vm7 is known
	e.eng.Tick(ctx)
	e.advance(20*time.Second, 10*time.Second, true, "host:pve", "host:vm7")
	var detail string
	if err := e.db.Read().QueryRow(`SELECT detail FROM incident_events WHERE kind = 'impact_recovered' AND detail LIKE '%agent:vm7%'`).Scan(&detail); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(detail, `"reason":"on_demand"`) {
		t.Errorf("the agent left the incident as %s", detail)
	}
}

// The real path of an occurrence's end: the tick ends its recovery window, and it closes as noted,
// while a condition closed the same way is back to normal.
func TestOccurrenceClosedByTheTick(t *testing.T) {
	e := newEnv(t, host("web1"))
	occ := inventory.Node{Key: "threshold:9/img", Name: "@linux_container_image_changed|web1|blog", Parents: []string{"host:web1"},
		Host: "web1", Severity: inventory.Info, Quiet: true, Occurrence: true, RecoverS: 60}
	cond := inventory.Node{Key: "threshold:3/mem", Name: "@linux_memory_available|web1", Parents: []string{"host:web1"},
		Host: "web1", Severity: inventory.High, Quiet: true, RecoverS: 60}
	e.eng.Ensure(occ)
	e.eng.Ensure(cond)
	e.report(true, occ.Key, cond.Key)
	e.clk.Advance(time.Hour)
	e.report(false, occ.Key, cond.Key) // the windows start; only the tick ends them
	e.clk.Advance(2 * time.Minute)
	e.eng.Tick(ctx)
	got := e.resolutions()
	if got[occ.Key] != Noted || got[cond.Key] != Recovered {
		t.Errorf("closed as %v", got)
	}
}
