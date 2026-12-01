// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package demo is `epiak demo` (spec 041): a fresh data directory with months of generated history
// of a small homelab, and the two things that keep it alive once the normal server runs on it, a
// prober that answers for the fake targets without touching the network and a generator that keeps
// writing host metrics. It reads and writes through the same stores the server uses; nothing in
// the server knows more about it than "demo mode is on". Every name and address is reserved
// (RFC 5737, example.com, .test), so no probe could ever reach a real machine.
package demo

import (
	"cmp"
	"fmt"
	"math/rand/v2"
	"slices"
	"time"

	"github.com/rbferreira/epiak/internal/inventory"
)

// seed makes the generated data the same on every run for the same moment (the tests fix it).
const seed = 20261114

// openSince is how long before the end of the history the incident that is still open began.
const openSince = 47 * time.Minute

// forever ends an outage that is still going on.
const forever = 100 * 365 * 24 * time.Hour

// hostSpec is one host of the demo: its inventory fields and, when an agent or exporter would
// report it, the profile its metrics follow.
type hostSpec struct {
	name, address string
	labels        map[string]string
	deps          []string
	metrics       *profile // nil: only checked, no metrics (a router, a sensor)
	checks        []checkSpec
	pve           *pveSpec  // a node or a guest of the Proxmox cluster (spec 086)
	cool          *coolSpec // the server or an application of the Coolify instance (spec 086)
	noPing        bool      // no host check: its state comes from the reader that found it
	pingMs        float64   // how long its ping takes, when it is not a wired machine next door
}

// pveSpec is how the Proxmox cluster sees a host: a node ("node/pve1") or a guest ("lxc/101") on a
// node.
type pveSpec struct {
	id   string
	node string // a guest's node, by host name
	vmid int
	// notBackedUp: no backup job covers the guest; the others had one last night.
	notBackedUp bool
}

// coolSpec is how the Coolify instance sees a host: its server, or an application on it.
type coolSpec struct {
	id     string
	server string // an application's server, by host name
	// name is how Coolify names it, which the host's name is made of.
	name string
}

// profile is what makes one host's graphs look like its own.
type profile struct {
	cores, memGiB, diskGiB float64
	cpu, swing             float64 // mean utilisation and the daily swing around it, 0..1
	peak                   float64 // hour (UTC) of the daily peak
	weekend                float64 // weekend load relative to a weekday
	mem                    float64 // memory in use, a fraction
	disk, fill             float64 // root filesystem used at the start of the history and added per day, fractions
	net, io                float64 // network and disk throughput at the peak, bytes per second
	sensors                bool    // physical machine: temperatures
	tankGiB                float64 // a second, large filesystem that fills slowly (0: none)
	swapGiB                float64
	// diskEnd, when set, is how full the root filesystem is at the end of the history; the start is
	// worked back from it with fill, so a host that is about to run out does so for any length of history.
	diskEnd float64
	windows bool // a Windows machine: its series are windows_exporter's
	// pveOnly: no agent or exporter on it; only the cluster reads it, which is also what keeps the history
	// as small to write as it was before the cluster joined the demo.
	pveOnly bool
}

// checkSpec is one check besides the host's own ping.
type checkSpec struct {
	name, typ string
	params    inventory.Params
	severity  string
	latencyMs float64 // typical answer time
	// deps are the checks it depends on, as "host/check", made before it (spec 051): what it needs
	// to answer, declared so the probable cause can follow it.
	deps []string
}

// outage is a stretch of time when something fails. An outage of a host takes with it what runs
// on it (the hosts that depend on it and their checks); an outage of one check takes only that.
type outage struct {
	host, check string // check "": the whole host
	from, to    time.Time
	reason      string
	severity    string
	incident    bool // false: an expected reboot inside a maintenance window, which opens nothing
	changes     int  // times it changed state while it lasted (flapping)
	// every and downFor make the outage intermittent: down for downFor at the start of each every.
	every, downFor time.Duration
	unstable       bool // still open as an unstable incident (flapping now)
	// watched: someone took the incident and watched its fix (spec 097); its resolution is written
	// once the watch has started, so its timeline stays in order.
	watched bool
}

// active reports whether the outage is failing at t.
func (o *outage) active(t time.Time) bool {
	if t.Before(o.from) || !t.Before(o.to) {
		return false
	}
	return o.every == 0 || t.Sub(o.from)%o.every < o.downFor
}

// windowSpec is a maintenance window of the demo.
type windowSpec struct {
	object string
	w      inventory.Window
}

// Scenario is everything the generators agree on: the hosts, when each thing failed and when
// each was in maintenance. The metric series and the incidents are both derived from it, so the
// availability report, the incidents list and the graphs tell one story.
type Scenario struct {
	Now, Start time.Time
	hosts      []hostSpec
	outages    []outage
	windows    []windowSpec
	slows      []slowSpec
	agents     []agentSpec     // hosts whose agent the demo enrolls (spec 094)
	ctrs       []ctrSpec       // containers of the two hosts that run Docker
	vantages   []vantageOutage // when the offsite agent saw the website fail and the server did not
	surges     []surgeSpec
	standalone []checkSpec                // checks that belong to no host (the internet speed)
	subtree    map[string]map[string]bool // host → itself and every host that depends on it
}

// slowSpec makes a check answer slower than usual for a while.
type slowSpec struct {
	host, check string
	from, to    time.Time
	factor      float64
}

// surgeSpec is a host working hard for a while: what an incident's probable cause finds in its
// charts.
type surgeSpec struct {
	host     string
	from, to time.Time
	cpu, mem float64 // added to the CPU busy and the memory used, fractions
}

func lab(env, role, site string) map[string]string {
	return map[string]string{"env": env, "role": role, "site": site}
}

// hosts is the inventory of the demo. Parents come before their dependents.
func demoHosts() []hostSpec {
	http := func(name, url string, ms float64) checkSpec {
		return checkSpec{name: name, typ: inventory.TypeHTTP, params: inventory.Params{URL: url}, severity: inventory.High, latencyMs: ms}
	}
	tcp := func(name string, port int, ms float64) checkSpec {
		return checkSpec{name: name, typ: inventory.TypeTCP, params: inventory.Params{Port: port}, severity: inventory.High, latencyMs: ms}
	}
	cert := func(name, server string) checkSpec {
		return checkSpec{name: name, typ: inventory.TypeTLS, severity: inventory.Medium, latencyMs: 70,
			params: inventory.Params{Port: 443, ServerName: server, NoticeDays: 21, AlertDays: 7}}
	}
	guest := func(id, node string, vmid int) *pveSpec { return &pveSpec{id: id, node: node, vmid: vmid} }
	return []hostSpec{
		{name: "gateway", address: "192.0.2.1", labels: lab("prod", "network", "home")},
		{name: "pve1", address: "192.0.2.10", labels: lab("prod", "hypervisor", "home"), pve: &pveSpec{id: "node/pve1"},
			metrics: &profile{cores: 8, memGiB: 64, diskGiB: 500, cpu: 0.22, swing: 0.10, peak: 20, weekend: 1.1, mem: 0.62,
				disk: 0.31, fill: 0.0006, net: 18e6, io: 22e6, sensors: true, swapGiB: 8},
			checks: []checkSpec{tcp("web-ui", 8006, 4)}},
		{name: "pve2", address: "192.0.2.12", labels: lab("prod", "hypervisor", "home"), pve: &pveSpec{id: "node/pve2"},
			metrics: &profile{cores: 6, memGiB: 32, diskGiB: 250, cpu: 0.17, swing: 0.08, peak: 21, weekend: 1.2, mem: 0.58,
				disk: 0.27, fill: 0.0005, net: 9e6, io: 12e6, sensors: true, swapGiB: 8},
			checks: []checkSpec{tcp("web-ui", 8006, 4)}},
		{name: "nas1", address: "192.0.2.11", labels: lab("prod", "storage", "home"),
			metrics: &profile{cores: 4, memGiB: 32, diskGiB: 120, cpu: 0.08, swing: 0.05, peak: 22, weekend: 1.3, mem: 0.71,
				disk: 0.22, fill: 0.0004, net: 60e6, io: 90e6, sensors: true, tankGiB: 14000, swapGiB: 4},
			checks: []checkSpec{tcp("smb", 445, 3)}},
		{name: "dns1", address: "192.0.2.21", labels: lab("prod", "dns", "home"), deps: []string{"pve1"}, pve: guest("lxc/101", "pve1", 101),
			metrics: &profile{cores: 1, memGiB: 1, diskGiB: 8, cpu: 0.03, swing: 0.02, peak: 19, weekend: 1.2, mem: 0.38,
				disk: 0.34, fill: 0.0003, net: 0.4e6, io: 0.2e6, pveOnly: true},
			checks: []checkSpec{{name: "resolve", typ: inventory.TypeDNS, severity: inventory.High, latencyMs: 12,
				params: inventory.Params{Name: "example.com", RecordType: "A", Server: "192.0.2.21:53"}}}},
		{name: "proxy1", address: "192.0.2.22", labels: lab("prod", "proxy", "home"), deps: []string{"pve1"},
			pve: &pveSpec{id: "lxc/102", node: "pve1", vmid: 102, notBackedUp: true},
			metrics: &profile{cores: 2, memGiB: 2, diskGiB: 16, cpu: 0.06, swing: 0.05, peak: 20, weekend: 1.2, mem: 0.45,
				disk: 0.28, fill: 0.0008, net: 4e6, io: 0.5e6, pveOnly: true},
			checks: []checkSpec{http("https", "https://proxy.example.com/", 45), cert("cert", "proxy.example.com")}},
		{name: "web1", address: "192.0.2.23", labels: lab("prod", "web", "home"), deps: []string{"pve1"}, pve: guest("qemu/103", "pve1", 103),
			metrics: &profile{cores: 2, memGiB: 4, diskGiB: 32, cpu: 0.14, swing: 0.12, peak: 17, weekend: 0.6, mem: 0.52,
				disk: 0.41, fill: 0.0012, net: 2e6, io: 1.5e6, swapGiB: 2},
			checks: []checkSpec{http("http", "https://www.example.com/", 95)}},
		{name: "db1", address: "192.0.2.24", labels: lab("prod", "database", "home"), deps: []string{"pve1"}, pve: guest("qemu/104", "pve1", 104),
			metrics: &profile{cores: 4, memGiB: 8, diskGiB: 100, cpu: 0.18, swing: 0.10, peak: 16, weekend: 0.5, mem: 0.74,
				disk: 0.46, fill: 0.0021, net: 3e6, io: 14e6, swapGiB: 2, pveOnly: true},
			checks: []checkSpec{tcp("postgres", 5432, 2)}},
		{name: "git1", address: "192.0.2.25", labels: lab("prod", "devtools", "home"), deps: []string{"pve2"}, pve: guest("lxc/201", "pve2", 201),
			metrics: &profile{cores: 2, memGiB: 4, diskGiB: 64, cpu: 0.09, swing: 0.08, peak: 17, weekend: 0.5, mem: 0.48,
				disk: 0.37, fill: 0.0015, net: 1.5e6, io: 3e6},
			checks: []checkSpec{http("http", "https://git.example.com/", 140)}},
		{name: "media1", address: "192.0.2.26", labels: lab("prod", "media", "home"), deps: []string{"nas1", "pve2"}, pve: guest("lxc/202", "pve2", 202),
			metrics: &profile{cores: 4, memGiB: 8, diskGiB: 60, cpu: 0.16, swing: 0.22, peak: 23, weekend: 1.5, mem: 0.55,
				disk: 0.44, fill: 0.0010, net: 24e6, io: 30e6, pveOnly: true},
			checks: []checkSpec{withDeps(http("jellyfin", "https://media.example.com/health", 60), "nas1/smb")}},
		// The Coolify server is also a guest of the cluster, and its disk is the one that fills: the
		// forecast finds it (diskEnd: where it stands now, whatever the length of the history).
		{name: "docker1", address: "192.0.2.27", labels: lab("lab", "containers", "home"), deps: []string{"pve2"}, pve: guest("qemu/203", "pve2", 203),
			cool: &coolSpec{id: "server/" + coolServer, name: "docker1"},
			metrics: &profile{cores: 4, memGiB: 16, diskGiB: 200, cpu: 0.30, swing: 0.15, peak: 21, weekend: 1.1, mem: 0.58,
				diskEnd: 0.862, fill: 0.0062, net: 6e6, io: 9e6, swapGiB: 4},
			checks: []checkSpec{tcp("ssh", 22, 2)}},
		// The applications Coolify runs on it. The reader makes their hosts; they have no host check, and
		// their state is what Coolify says.
		{name: "blog", address: "blog", labels: lab("prod", "web", "home"), deps: []string{"docker1"}, noPing: true,
			cool:   &coolSpec{id: "application/" + coolApps[0], server: "docker1", name: "Blog"},
			checks: []checkSpec{http("http", "https://blog.example.test/", 70)}},
		{name: "wiki", address: "wiki", labels: lab("prod", "web", "home"), deps: []string{"docker1"}, noPing: true,
			cool:   &coolSpec{id: "application/" + coolApps[1], server: "docker1", name: "Wiki"},
			checks: []checkSpec{http("http", "https://wiki.example.test/", 110)}},
		{name: "status-board", address: "status-board", labels: lab("lab", "web", "home"), deps: []string{"docker1"}, noPing: true,
			cool:   &coolSpec{id: "application/" + coolApps[2], server: "docker1", name: "Status board"},
			checks: []checkSpec{http("http", "https://board.example.test/", 55)}},
		{name: "win1", address: "192.0.2.40", labels: lab("lab", "workstation", "home"), pingMs: 7,
			metrics: &profile{cores: 8, memGiB: 32, diskGiB: 953, cpu: 0.12, swing: 0.14, peak: 15, weekend: 0.5, mem: 0.57,
				disk: 0.48, fill: 0.0007, net: 3e6, io: 6e6, windows: true},
			checks: []checkSpec{tcp("rdp", 3389, 3)}},
		{name: "offsite1", address: "198.51.100.20", labels: lab("prod", "vps", "offsite"), pingMs: 28,
			metrics: &profile{cores: 1, memGiB: 2, diskGiB: 40, cpu: 0.07, swing: 0.04, peak: 14, weekend: 1, mem: 0.50,
				disk: 0.29, fill: 0.0007, net: 1e6, io: 0.4e6},
			checks: []checkSpec{http("status", "https://status.example.org/", 180), cert("cert", "status.example.org")}},
		{name: "sensor1", address: "203.0.113.30", labels: lab("lab", "iot", "home"),
			checks: []checkSpec{tcp("mqtt", 1883, 9)}},
	}
}

// withDeps makes a check depend on others, named "host/check".
func withDeps(c checkSpec, deps ...string) checkSpec {
	c.deps = deps
	return c
}

// The ids Coolify gives its server and applications, and the instance's and the cluster's names.
const (
	coolServer     = "q0k4gos0kwgcw"
	clusterName    = "homelab"
	coolifyName    = "apps"
	internetSpeed  = "internet-speed"
	speedPlanDown  = 500.0
	speedPlanUp    = 100.0
	speedEvery     = 6 * time.Hour
	speedMinPct    = 70
	wallDisplay    = "Wall display"
	statusPageName = "Services"
)

var coolApps = [3]string{"jc8wo4cwg4ks", "z4k0s8cc4o4w", "x0wk4c0ocgg4"}

// Build lays out the scenario for a history of span ending at now. The same now and span always
// give the same scenario.
func Build(now time.Time, span time.Duration) *Scenario {
	now = now.UTC().Truncate(time.Minute)
	sc := &Scenario{Now: now, Start: now.Add(-span), hosts: demoHosts()}
	for i := range sc.hosts {
		if p := sc.hosts[i].metrics; p != nil && p.diskEnd > 0 {
			p.disk = p.diskEnd - p.fill*span.Hours()/24
		}
	}
	sc.standalone = []checkSpec{{name: internetSpeed, typ: inventory.TypeSpeed, severity: inventory.High, latencyMs: 180,
		params: inventory.Params{URL: "https://speed.example.test", PlanDownMbps: speedPlanDown, PlanUpMbps: speedPlanUp, MinPercent: speedMinPct}}}
	sc.agents, sc.ctrs = demoAgents(), demoContainers(now)
	night := now.Add(-2 * 24 * time.Hour).Truncate(24 * time.Hour).Add(3*time.Hour + 10*time.Minute)
	sc.vantages = []vantageOutage{{from: night, to: night.Add(9 * time.Minute), vantage: vantageAgentHost}}
	sc.subtree = map[string]map[string]bool{}
	for _, h := range sc.hosts {
		sc.subtree[h.name] = map[string]bool{h.name: true}
	}
	for _, h := range sc.hosts { // parents are listed before dependents, so one pass reaches every depth
		for _, d := range h.deps {
			for anc := range sc.subtree {
				if sc.subtree[anc][d] {
					sc.subtree[anc][h.name] = true
				}
			}
		}
	}
	rng := rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))
	back := func(frac float64) time.Time {
		return now.Add(-time.Duration(float64(span) * frac)).Truncate(time.Minute)
	}
	add := func(o outage) {
		o.from, o.to = o.from.Truncate(time.Minute), o.to.Truncate(time.Minute)
		sc.outages = append(sc.outages, o)
	}
	// The long outage: the hypervisor loses power, and everything on it with it.
	long := min(4*time.Hour+20*time.Minute, span/8)
	from := back(0.45)
	add(outage{host: "pve1", from: from, to: from.Add(long), reason: "@timeout", severity: inventory.Critical, incident: true})
	// The planned work on the hypervisor: a reboot inside a window, which opens nothing.
	end := back(0.20)
	winFrom, winTo := end.Add(-2*time.Hour), end
	reboot := winFrom.Add(40 * time.Minute)
	add(outage{host: "pve1", from: reboot, to: reboot.Add(7 * time.Minute), reason: "@timeout", severity: inventory.Critical})
	sc.windows = append(sc.windows,
		windowSpec{"host:pve1", inventory.Window{Kind: inventory.MaintOnce, StartsAt: &winFrom, EndsAt: &winTo, Note: "Kernel update and reboot"}},
		windowSpec{"host:nas1", inventory.Window{Kind: inventory.MaintWeekly, Weekdays: []string{"sun"}, LocalStart: "03:00", DurationS: 4 * 3600, Note: "Monthly ZFS scrub"}})
	deploy := back(0.52)
	deployEnd := deploy.Add(45 * time.Minute)
	sc.windows = append(sc.windows, windowSpec{"host:web1", inventory.Window{Kind: inventory.MaintOnce, StartsAt: &deploy, EndsAt: &deployEnd, Note: "Site redeploy"}})
	// One running now (the offsite provider's work: the host fails nothing the demo reports), one
	// planned.
	provFrom, provTo := now.Add(-25*time.Minute), now.Add(95*time.Minute)
	updFrom, updTo := now.Add(50*time.Hour).Truncate(time.Hour), now.Add(52*time.Hour).Truncate(time.Hour)
	sc.windows = append(sc.windows,
		windowSpec{"host:offsite1", inventory.Window{Kind: inventory.MaintOnce, StartsAt: &provFrom, EndsAt: &provTo, Note: "Provider network maintenance"}},
		windowSpec{"host:win1", inventory.Window{Kind: inventory.MaintOnce, StartsAt: &updFrom, EndsAt: &updTo, Note: "Monthly Windows updates"}})
	// Services that failed on their own. The file server refused connections for four minutes; the
	// media server, whose check depends on the share (it keeps its library there), lost it, and once
	// the share was back answered 502 until its library was mounted again: the probable cause of the
	// second is the first. It fails after the share recovered, so it opens its own incident rather
	// than being listed under the share's (spec 097, review: the nearby rule of spec 096 follows the
	// declared dependency).
	smb := back(0.58)
	add(outage{host: "nas1", check: "smb", from: smb, to: smb.Add(4 * time.Minute), reason: "@refused", severity: inventory.High, incident: true})
	add(outage{host: "media1", check: "jellyfin", from: smb.Add(5 * time.Minute), to: smb.Add(27 * time.Minute), reason: "@http_status|502|200-299", severity: inventory.High, incident: true})
	add(outage{host: "media1", check: "jellyfin", from: back(0.72), to: back(0.72).Add(18 * time.Minute), reason: "@http_status|502|200-299", severity: inventory.High, incident: true})
	add(outage{host: "web1", check: "http", from: back(0.15), to: back(0.15).Add(4 * time.Minute), reason: "@timeout", severity: inventory.High, incident: true})
	add(outage{host: "web1", check: "http", from: back(0.85), to: back(0.85).Add(3 * time.Minute), reason: "@http_status|503|200-299", severity: inventory.High, incident: true})
	// The git server answered 503 twice before, each time right after a restart, and has the same
	// check failing now: what was learned the last time is on the incident.
	add(outage{host: "git1", check: "http", from: back(0.66), to: back(0.66).Add(11 * time.Minute), reason: "@http_status|503|200-299", severity: inventory.High, incident: true})
	add(outage{host: "git1", check: "http", from: back(0.37), to: back(0.37).Add(9 * time.Minute), reason: "@http_status|503|200-299", severity: inventory.High, incident: true})
	// The database stopped accepting connections after a spell of heavy work; the proxy answered 502
	// for a while. Both are recent and long enough for the drafter to write a draft of each.
	dbFrom := back(0.08)
	add(outage{host: "db1", check: "postgres", from: dbFrom, to: dbFrom.Add(38 * time.Minute), reason: "@refused", severity: inventory.High, incident: true,
		watched: true})
	sc.surges = append(sc.surges, surgeSpec{host: "db1", from: dbFrom.Add(-55 * time.Minute), to: dbFrom.Add(38 * time.Minute), cpu: 0.45, mem: 0.16})
	add(outage{host: "proxy1", check: "https", from: back(0.04), to: back(0.04).Add(18 * time.Minute), reason: "@http_status|502|200-299", severity: inventory.High, incident: true})
	// An application Coolify runs failed to come back from a deploy.
	add(outage{host: "wiki", from: back(0.25), to: back(0.25).Add(14 * time.Minute), reason: "@coolify_status|exited", severity: inventory.Critical, incident: true})
	// The link delivered less than the plan once, one evening.
	slowAt := back(0.33).Truncate(speedEvery)
	if slowAt.Before(sc.Start.Add(speedEvery)) {
		slowAt = sc.Start.Add(2 * speedEvery).Truncate(speedEvery)
	}
	add(outage{check: internetSpeed, from: slowAt, to: slowAt.Add(25 * time.Minute), severity: inventory.High, incident: true,
		reason: fmt.Sprintf("@speed_down_below|%.1f|%.1f|%.0f", speedBelow(slowAt)/1e6, speedPlanDown*speedMinPct/100, speedPlanDown)})
	// The Windows machine, on wifi, has answered slowly for the last hour and a half: not down, and
	// the health score says so.
	sc.slows = append(sc.slows, slowSpec{host: "win1", check: "ping", from: now.Add(-95 * time.Minute), to: now.Add(forever), factor: 3.4})
	// A sensor on a poor connection: short flaps, spread through the history.
	days := span.Hours() / 24
	n := int(min(max(days/6, 3), 14))
	var last time.Time
	for _, f := range slices.Sorted(func(yield func(float64) bool) {
		for range n {
			if !yield(0.04 + 0.92*rng.Float64()) {
				return
			}
		}
	}) {
		at := back(f)
		if !last.IsZero() && at.Sub(last) < 3*time.Hour { // not on top of the last one
			continue
		}
		last = at
		add(outage{host: "sensor1", from: at, to: at.Add(time.Duration(2+rng.IntN(5)) * time.Minute), reason: "@ping_no_reply",
			severity: inventory.Critical, incident: true, changes: 2})
	}
	// The sensor is flapping now: down two minutes of every eight, and its incident is unstable, still
	// open, with the changes counted.
	flapFrom := now.Add(-80 * time.Minute)
	add(outage{host: "sensor1", from: flapFrom, to: now.Add(forever), reason: "@ping_no_reply", severity: inventory.Critical,
		incident: true, unstable: true, every: 8 * time.Minute, downFor: 2 * time.Minute, changes: 20})
	// The one that is open now, and stays open while the demo runs. The git server was busy for the
	// half hour before it began to fail, and someone had changed the check a little earlier.
	since := min(openSince, span/4)
	add(outage{host: "git1", check: "http", from: now.Add(-since), to: now.Add(forever), reason: "@http_status|503|200-299",
		severity: inventory.High, incident: true})
	sc.surges = append(sc.surges, surgeSpec{host: "git1", from: now.Add(-since - 38*time.Minute), to: now.Add(forever), cpu: 0.5, mem: 0.2})
	slices.SortStableFunc(sc.outages, func(a, b outage) int { return cmp.Compare(a.from.Unix(), b.from.Unix()) })
	return sc
}

// covers reports whether o is going on at t and takes host's check down: an outage of a host takes
// every check of every host that runs on it; an outage of a check only that check.
func (sc *Scenario) covers(o *outage, host, check string, t time.Time) bool {
	if !o.active(t) {
		return false
	}
	if o.check == "" {
		return sc.subtree[o.host][host]
	}
	return o.host == host && o.check == check
}

// Down reports whether a check fails at t. A host's own check is named "ping".
func (sc *Scenario) Down(host, check string, t time.Time) bool {
	for i := range sc.outages {
		if sc.covers(&sc.outages[i], host, check, t) {
			return true
		}
	}
	return false
}

// HostDown reports whether the host itself is out at t: no metrics come from it.
func (sc *Scenario) HostDown(host string, t time.Time) bool {
	for i := range sc.outages {
		o := &sc.outages[i]
		if o.check == "" && o.active(t) && sc.subtree[o.host][host] {
			return true
		}
	}
	return false
}

// Maintenance reports whether a window covers the host at t, directly or through what it runs on.
func (sc *Scenario) Maintenance(host string, t time.Time) bool {
	for _, w := range sc.windows {
		root := w.object[len("host:"):]
		if sc.subtree[root][host] && w.w.Active(t, time.UTC) {
			return true
		}
	}
	return false
}

// Boot is when the host last started before t: after every outage of itself or of what it runs
// on that had ended, else a start long before the history.
func (sc *Scenario) Boot(host string, t time.Time) time.Time {
	boot := sc.Start.Add(-time.Duration(20+hostHash(host)%40) * 24 * time.Hour)
	for i := range sc.outages {
		o := &sc.outages[i]
		if o.check == "" && !o.to.After(t) && o.to.After(boot) && sc.subtree[o.host][host] {
			boot = o.to
		}
	}
	return boot
}

// hostHash spreads per-host choices without a random source.
func hostHash(s string) uint64 {
	h := uint64(14695981039346656037)
	for i := 0; i < len(s); i++ {
		h = (h ^ uint64(s[i])) * 1099511628211
	}
	return h
}
