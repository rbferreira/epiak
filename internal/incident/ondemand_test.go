// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package incident

import (
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/inventory"
)

// Spec 099: a host that is On demand and off is silent through every one of its objects (#322), and
// what closes because of it closes as on_demand, never as "recovered" (#321).

// demandHost is a host with a ping and an agent like agentsrv's: reported once when it falls
// silent, confirmed at once, released for a minute after its parent's incident ends.
func demandHost(onDemand bool) []inventory.Node {
	h := ownedBy(host("build-vm"), "build-vm")
	h.OnDemand = onDemand
	agent := inventory.Node{Key: "agent:build-vm", Name: "build-vm", Parents: []string{"host:build-vm"}, Host: "build-vm",
		Severity: inventory.High, Flapping: true, Reminders: true, ReleaseS: 60}
	return []inventory.Node{h, agent}
}

// series is a threshold series of the host, as the evaluator ensures it.
var series = inventory.Node{Key: "threshold:3/mem", Name: "@linux_memory_available|build-vm", Parents: []string{"host:build-vm"},
	Host: "build-vm", Severity: inventory.High, Quiet: true, Flapping: true, Reminders: true}

func (e *env) resolutions() map[string]string {
	e.t.Helper()
	rows, err := e.db.Read().Query(`SELECT root, IFNULL(resolution, '') FROM incidents ORDER BY id`)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]string{}
	for rows.Next() {
		var root, res string
		if err := rows.Scan(&root, &res); err != nil {
			e.t.Fatal(err)
		}
		out[root] = res
	}
	return out
}

func openRoots(e *env) []string {
	var out []string
	for _, s := range e.eng.Open() {
		out = append(out, s.Root)
	}
	return out
}

func TestOnDemand(t *testing.T) {
	cases := []struct {
		name string
		run  func(t *testing.T, e *env)
	}{
		{"marked while down closes its incidents as on_demand, naming who", func(t *testing.T, e *env) {
			e.report(false, "host:build-vm", "agent:build-vm")
			e.advance(90*time.Second, 10*time.Second, true, "host:build-vm")
			e.report(true, "agent:build-vm") // the agent falls silent once, held by the host's incident
			if open := openRoots(e); len(open) != 1 || open[0] != "host:build-vm" {
				t.Fatalf("open before: %v", open)
			}
			e.eng.OnDemandBy("build-vm", "alex")
			e.reload(demandHost(true)...)
			if open := openRoots(e); len(open) != 0 {
				t.Fatalf("open after marking: %v", open)
			}
			if got := e.resolutions()["host:build-vm"]; got != OnDemand {
				t.Errorf("host closed as %q, want on_demand", got)
			}
			var detail, actor string
			if err := e.db.Read().QueryRow(`SELECT detail, actor FROM incident_events WHERE kind = 'resolved' ORDER BY id DESC LIMIT 1`).Scan(&detail, &actor); err != nil {
				t.Fatal(err)
			}
			if detail != `{"by":"alex","resolution":"on_demand"}` || actor != "alex" {
				t.Errorf("closing line: %s by %q", detail, actor)
			}
			e.advance(5*time.Minute, 10*time.Second, true, "host:build-vm")
			if open := openRoots(e); len(open) != 0 {
				t.Errorf("opened while off: %v", open)
			}
		}},
		{"#322: marked, then the agent's silence confirmed by the tick opens nothing", func(t *testing.T, e *env) {
			// The production sequence: the host is down, its agent silent under the host's incident;
			// marking closes the host's incident, which releases the agent; the agent is never
			// reported again, so only the tick can confirm it.
			e.report(false, "host:build-vm", "agent:build-vm")
			e.advance(90*time.Second, 10*time.Second, true, "host:build-vm")
			e.report(true, "agent:build-vm")
			e.reload(demandHost(true)...)
			e.advance(5*time.Minute, 10*time.Second, true, "host:build-vm")
			if open := openRoots(e); len(open) != 0 {
				t.Fatalf("opened while off: %v", open)
			}
			if got := e.eng.State("agent:build-vm", e.clk.Now()); got != "maintenance" {
				t.Errorf("agent state %q, want maintenance", got)
			}
		}},
		{"marked, the agent then falls silent: nothing opens", func(t *testing.T, e *env) {
			e.reload(demandHost(true)...)
			e.report(false, "host:build-vm", "agent:build-vm")
			e.advance(30*time.Second, 10*time.Second, true, "host:build-vm")
			e.report(true, "agent:build-vm")
			e.advance(5*time.Minute, 10*time.Second, true, "host:build-vm")
			if open := openRoots(e); len(open) != 0 {
				t.Fatalf("opened while off: %v", open)
			}
		}},
		{"the agent silent before the host's ping fails: closed as on_demand once the host is off", func(t *testing.T, e *env) {
			e.reload(demandHost(true)...)
			e.report(false, "host:build-vm", "agent:build-vm")
			e.clk.Advance(10 * time.Second)
			e.report(true, "agent:build-vm") // the host still answers: an ordinary incident
			e.eng.Tick(ctx)
			if open := openRoots(e); len(open) != 1 || open[0] != "agent:build-vm" {
				t.Fatalf("open: %v", open)
			}
			e.advance(90*time.Second, 10*time.Second, true, "host:build-vm") // then it switches off
			if open := openRoots(e); len(open) != 0 {
				t.Fatalf("still open once off: %v", open)
			}
			if got := e.resolutions()["agent:build-vm"]; got != OnDemand {
				t.Errorf("agent closed as %q, want on_demand", got)
			}
		}},
		{"marked and running, a threshold breaches: it opens", func(t *testing.T, e *env) {
			e.reload(demandHost(true)...)
			e.eng.Ensure(series)
			e.report(false, "host:build-vm", "agent:build-vm")
			e.advance(2*time.Minute, 10*time.Second, false, "host:build-vm", "agent:build-vm")
			e.report(true, series.Key)
			if open := openRoots(e); len(open) != 1 || open[0] != series.Key {
				t.Fatalf("open: %v, want the threshold's", open)
			}
		}},
		{"un-marked while stopped: it alerts again", func(t *testing.T, e *env) {
			e.reload(demandHost(true)...)
			e.report(false, "host:build-vm", "agent:build-vm")
			e.advance(90*time.Second, 10*time.Second, true, "host:build-vm")
			e.report(true, "agent:build-vm")
			e.advance(2*time.Minute, 10*time.Second, true, "host:build-vm")
			if open := openRoots(e); len(open) != 0 {
				t.Fatalf("opened while off: %v", open)
			}
			e.reload(demandHost(false)...)
			e.advance(90*time.Second, 10*time.Second, true, "host:build-vm")
			if open := openRoots(e); len(open) != 1 || open[0] != "host:build-vm" {
				t.Fatalf("open after un-marking: %v, want the host's", open)
			}
		}},
		{"on again with its agent still silent: the agent opens after its return time", func(t *testing.T, e *env) {
			e.reload(demandHost(true)...)
			e.report(false, "host:build-vm", "agent:build-vm")
			e.advance(90*time.Second, 10*time.Second, true, "host:build-vm")
			e.report(true, "agent:build-vm")
			e.advance(2*time.Minute, 10*time.Second, true, "host:build-vm")
			e.advance(30*time.Second, 10*time.Second, false, "host:build-vm") // booting: no incident yet
			if open := openRoots(e); len(open) != 0 {
				t.Fatalf("opened while the machine boots: %v", open)
			}
			e.advance(ReturnTime, 10*time.Second, false, "host:build-vm")
			if open := openRoots(e); len(open) != 1 || open[0] != "agent:build-vm" {
				t.Fatalf("open: %v, want the agent's", open)
			}
		}},
		{"on again and its agent reconnects: nothing opens", func(t *testing.T, e *env) {
			e.reload(demandHost(true)...)
			e.report(false, "host:build-vm", "agent:build-vm")
			e.advance(90*time.Second, 10*time.Second, true, "host:build-vm")
			e.report(true, "agent:build-vm")
			e.advance(2*time.Minute, 10*time.Second, true, "host:build-vm")
			e.advance(30*time.Second, 10*time.Second, false, "host:build-vm")
			e.report(false, "agent:build-vm")
			e.advance(3*time.Minute, 10*time.Second, false, "host:build-vm")
			if open := openRoots(e); len(open) != 0 {
				t.Fatalf("opened: %v", open)
			}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t, demandHost(false)...)
			c.run(t, e)
		})
	}
}

// Spec 099: an occurrence (an image changed, a reboot without a clean shutdown) ends as "noted"; a
// condition still ends as "recovered".
func TestOccurrenceClosesAsNoted(t *testing.T) {
	for _, c := range []struct {
		occurrence bool
		want       string
	}{{true, Noted}, {false, Recovered}} {
		e := newEnv(t, host("web1"))
		n := inventory.Node{Key: "threshold:9/img", Name: "@linux_container_image_changed|web1|blog", Parents: []string{"host:web1"},
			Host: "web1", Severity: inventory.Info, Quiet: true, Occurrence: c.occurrence}
		e.eng.Ensure(n)
		e.report(true, n.Key)
		e.clk.Advance(time.Hour)
		e.report(false, n.Key)
		if got := e.resolutions()[n.Key]; got != c.want {
			t.Errorf("occurrence %v: closed as %q, want %q", c.occurrence, got, c.want)
		}
	}
}

// The coordinator's two orders, live (#322): marked and then the agent's own incident; the agent's own
// incident open and then the host marked. And a restart while the host is off: the agent read as
// not silent yet at start closes as on_demand, not "recovered".
func TestOnDemandAgentIncidentOrders(t *testing.T) {
	t.Run("agent incident open, then the host marked", func(t *testing.T) {
		e := newEnv(t, demandHost(false)...)
		e.report(false, "host:build-vm", "agent:build-vm")
		e.clk.Advance(10 * time.Second)
		e.report(true, "agent:build-vm") // the host still answers: the agent's own incident
		e.eng.Tick(ctx)
		e.advance(6*time.Minute, 10*time.Second, false, "host:build-vm") // older than the host's outage: not merged
		e.advance(10*time.Minute, 10*time.Second, true, "host:build-vm") // then the machine goes off
		if open := openRoots(e); len(open) != 2 {
			t.Fatalf("open before marking: %v", open)
		}
		e.eng.OnDemandBy("build-vm", "alex")
		e.reload(demandHost(true)...)
		if open := openRoots(e); len(open) != 0 {
			t.Fatalf("open after marking: %v", open)
		}
		for root, res := range e.resolutions() {
			if res != OnDemand {
				t.Errorf("%s closed as %q, want on_demand", root, res)
			}
		}
	})
	t.Run("restart while off", func(t *testing.T) {
		e := newEnv(t, demandHost(false)...)
		e.report(false, "host:build-vm", "agent:build-vm")
		e.clk.Advance(10 * time.Second)
		e.report(true, "agent:build-vm")
		e.eng.Tick(ctx)
		e.advance(6*time.Minute, 10*time.Second, false, "host:build-vm")
		e.nodes = demandHost(true)
		e.advance(90*time.Second, 10*time.Second, true, "host:build-vm")
		e.start() // the server restarts with the agent's incident open
		e.advance(20*time.Second, 10*time.Second, true, "host:build-vm")
		e.report(false, "agent:build-vm") // at start, the agent is not silent yet
		e.advance(20*time.Second, 10*time.Second, true, "host:build-vm")
		if open := openRoots(e); len(open) != 0 {
			t.Fatalf("open: %v", open)
		}
		if got := e.resolutions()["agent:build-vm"]; got != OnDemand {
			t.Errorf("agent closed as %q, want on_demand", got)
		}
	})
}

// The production order after the upgrade: the server restarts with the agent's incident open, and
// the liveness check reads the agent as not silent before the host's state is known.
func TestOnDemandRestartBeforeTheHostIsKnown(t *testing.T) {
	for _, running := range []bool{false, true} {
		e := newEnv(t, demandHost(false)...)
		e.report(false, "host:build-vm", "agent:build-vm")
		e.clk.Advance(10 * time.Second)
		e.report(true, "agent:build-vm")
		e.eng.Tick(ctx)
		e.advance(6*time.Minute, 10*time.Second, false, "host:build-vm")
		e.nodes = demandHost(true)
		e.start()
		e.clk.Advance(5 * time.Second)
		e.report(false, "agent:build-vm") // before the host's first result
		e.eng.Tick(ctx)
		if open := openRoots(e); len(open) != 1 {
			t.Fatalf("running %v: decided before the host was known: %v", running, open)
		}
		e.advance(20*time.Second, 10*time.Second, !running, "host:build-vm")
		want := OnDemand
		if running {
			want = Recovered
		}
		if got := e.resolutions()["agent:build-vm"]; got != want {
			t.Errorf("running %v: agent closed as %q, want %q", running, got, want)
		}
	}
}

// #359: On demand works on any host with a host check, with no reader: while marked On demand a
// failing host check opens no incident, an already open incident closes as on_demand, and once the
// host answers again and On demand is turned off a new failure opens an incident.
func TestOnDemandHostWithoutReader(t *testing.T) {
	pi := func(on bool) inventory.Node {
		h := ownedBy(host("pi1"), "pi1")
		h.OnDemand = on
		return h
	}
	t.Run("failing while marked opens nothing", func(t *testing.T) {
		e := newEnv(t, pi(true))
		e.report(false, "host:pi1")
		e.advance(5*time.Minute, 10*time.Second, true, "host:pi1")
		if open := openRoots(e); len(open) != 0 {
			t.Fatalf("opened while off: %v", open)
		}
		if got := e.eng.State("host:pi1", e.clk.Now()); got != "maintenance" {
			t.Errorf("state while off: %q, want maintenance", got)
		}
	})
	t.Run("open incident closes as on_demand; passes again, un-marked, fails: opens", func(t *testing.T) {
		e := newEnv(t, pi(false))
		e.report(false, "host:pi1")
		e.advance(90*time.Second, 10*time.Second, true, "host:pi1")
		if open := openRoots(e); len(open) != 1 || open[0] != "host:pi1" {
			t.Fatalf("open before marking: %v", open)
		}
		e.reload(pi(true))
		if open := openRoots(e); len(open) != 0 {
			t.Fatalf("open after marking: %v", open)
		}
		if got := e.resolutions()["host:pi1"]; got != OnDemand {
			t.Errorf("closed as %q, want %q", got, OnDemand)
		}
		e.advance(2*time.Minute, 10*time.Second, true, "host:pi1")
		if open := openRoots(e); len(open) != 0 {
			t.Fatalf("reopened while off: %v", open)
		}
		e.advance(30*time.Second, 10*time.Second, false, "host:pi1")
		if got := e.eng.State("host:pi1", e.clk.Now()); got != "up" {
			t.Errorf("state when answering: %q, want up", got)
		}
		e.reload(pi(false))
		e.advance(90*time.Second, 10*time.Second, true, "host:pi1")
		if open := openRoots(e); len(open) != 1 || open[0] != "host:pi1" {
			t.Fatalf("open after un-marking and failing: %v, want [host:pi1]", open)
		}
	})
}
