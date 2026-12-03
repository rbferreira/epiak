// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package demo

import (
	"context"
	"encoding/hex"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
	"github.com/rbferreira/epiak/internal/agentsrv"
	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/containers"
	"github.com/rbferreira/epiak/internal/db"
	tsstore "github.com/rbferreira/epiak/internal/store"
	"github.com/rbferreira/epiak/internal/version"
)

// containerSpan is how far back the containers' history goes: a week, which holds the whole story.
// Series that are not rates are written every five minutes before the last day, which keeps the
// number of samples a small share of the demo's (the start time follows the samples written).
const containerSpan = 7 * 24 * time.Hour

// dense says whether a sparse series is written at t: every minute of the last day, and one in five
// before it.
func (sc *Scenario) dense(t time.Time) bool {
	return !t.Before(sc.Now.Add(-24*time.Hour)) || t.Minute()%5 == 0
}

const mib = 1 << 20

// ctrSpec is one container of the demo and what happened to it.
type ctrSpec struct {
	host, name, image string
	project, service  string // a Compose project
	app               string // the Coolify application it runs, by uuid
	ports             []agentproto.ContainerPort
	health            bool              // it has a health check
	cpu               float64           // cores it uses on average
	memMiB, limitMiB  float64           // working set on average, and its limit (0: none)
	net               float64           // bytes per second at the busy hour
	born              time.Time         // created then; zero: before the history
	exits             []time.Time       // stopped by itself, restarted by its policy a minute later
	oom               time.Time         // killed for memory, restarted by its policy two minutes later
	unhealthy         time.Time         // its health check fails from then on
	gone              time.Time         // no longer listed from then on
	stopped           time.Time         // stopped on purpose from then on
	expected          bool              // a person said it must always exist
	labels            map[string]string // Coolify's
}

func pub(port int, ip string) agentproto.ContainerPort {
	return agentproto.ContainerPort{IP: ip, Private: port, Public: port, Proto: "tcp"}
}

// demoContainers is the two hosts' containers, with the week they had.
func demoContainers(now time.Time) []ctrSpec {
	ago := func(d time.Duration) time.Time { return now.Add(-d).Truncate(time.Minute) }
	day, hour := 24*time.Hour, time.Hour
	coolify := func(uuid string) map[string]string {
		return map[string]string{"coolify.managed": "true", "coolify.type": "application", "coolify.applicationUuid": uuid}
	}
	return []ctrSpec{
		{host: "docker1", name: "traefik", image: "traefik:v3.2", ports: []agentproto.ContainerPort{pub(80, "0.0.0.0"), pub(443, "0.0.0.0")},
			cpu: 0.04, memMiB: 62, net: 2.5e6},
		{host: "docker1", name: "postgres", image: "postgres:16-alpine", project: "apps", service: "postgres",
			ports: []agentproto.ContainerPort{pub(5432, "127.0.0.1")}, health: true, cpu: 0.09, memMiB: 410, limitMiB: 1024, net: 0.6e6},
		{host: "docker1", name: "paperless-web-1", image: "ghcr.io/paperless-ngx/paperless-ngx:2.13", project: "paperless", service: "web",
			health: true, cpu: 0.12, memMiB: 880, limitMiB: 2048, net: 0.4e6, unhealthy: ago(70 * time.Minute)},
		{host: "docker1", name: "paperless-broker-1", image: "redis:7-alpine", project: "paperless", service: "broker", cpu: 0.02, memMiB: 18, net: 0.1e6},
		{host: "docker1", name: "adminer", image: "adminer:4", ports: []agentproto.ContainerPort{pub(exposedPort, "0.0.0.0")},
			cpu: 0.01, memMiB: 24, net: 0.05e6, born: ago(5 * hour)},
		{host: "docker1", name: coolApps[0], image: "registry.example.test/blog:5d2f9c1", app: coolApps[0], labels: coolify(coolApps[0]),
			cpu: 0.03, memMiB: 140, limitMiB: 512, net: 1.2e6},
		{host: "docker1", name: coolApps[1], image: "registry.example.test/wiki:a41be07", app: coolApps[1], labels: coolify(coolApps[1]),
			cpu: 0.05, memMiB: 310, limitMiB: 512, net: 0.8e6},
		{host: "docker1", name: coolApps[2], image: "registry.example.test/status-board:77c0d3e", app: coolApps[2], labels: coolify(coolApps[2]),
			cpu: 0.02, memMiB: 95, net: 0.3e6},
		{host: "docker1", name: "image-resizer", image: "registry.example.test/image-resizer:1.8.2", cpu: 0.08, memMiB: 220, limitMiB: 512, net: 0.7e6,
			exits: []time.Time{ago(6*day + 2*hour), ago(6*day + 2*hour - 9*time.Minute), ago(6*day + 2*hour - 19*time.Minute), ago(6*day + 2*hour - 27*time.Minute)}},
		{host: "docker1", name: "report-builder", image: "registry.example.test/report-builder:0.9.4", cpu: 0.06, memMiB: 330, limitMiB: 768, net: 0.2e6,
			oom: ago(4*day + 3*hour)},
		{host: "docker1", name: "ddns-updater", image: "qmcgaw/ddns-updater:2", cpu: 0.005, memMiB: 12, net: 0.01e6,
			expected: true, gone: ago(40 * time.Minute)},
		{host: "docker1", name: "old-staging", image: "registry.example.test/staging:2024.10", cpu: 0.02, memMiB: 150, net: 0.1e6, stopped: ago(9 * day)},
		{host: "git1", name: "gitea", image: "gitea/gitea:1.22", ports: []agentproto.ContainerPort{pub(3000, "0.0.0.0")},
			health: true, cpu: 0.07, memMiB: 380, limitMiB: 1024, net: 1.1e6},
		{host: "git1", name: "gitea-db", image: "postgres:16-alpine", ports: []agentproto.ContainerPort{pub(5432, "127.0.0.1")},
			health: true, cpu: 0.04, memMiB: 190, net: 0.3e6},
	}
}

func (c *ctrSpec) exists(t time.Time) bool {
	return (c.born.IsZero() || !t.Before(c.born)) && (c.gone.IsZero() || t.Before(c.gone))
}

func (c *ctrSpec) running(t time.Time) bool {
	if !c.exists(t) || !c.stopped.IsZero() && !t.Before(c.stopped) {
		return false
	}
	for _, e := range c.exits {
		if !t.Before(e) && t.Before(e.Add(75*time.Second)) {
			return false
		}
	}
	return c.oom.IsZero() || t.Before(c.oom) || !t.Before(c.oom.Add(2*time.Minute))
}

func (c *ctrSpec) healthy(t time.Time) bool { return c.unhealthy.IsZero() || t.Before(c.unhealthy) }

// exitsAt is how many times it stopped by itself by t, an OOM kill included: the counter
// epiak_container_exits_total.
func (c *ctrSpec) exitsAt(t time.Time) int {
	n := 0
	for _, e := range c.exits {
		if !t.Before(e) {
			n++
		}
	}
	if !c.oom.IsZero() && !t.Before(c.oom) {
		n++
	}
	return n
}

func (c *ctrSpec) startedAt(t time.Time, base time.Time) time.Time {
	s := base
	if !c.born.IsZero() {
		s = c.born
	}
	for _, e := range c.exits {
		if !t.Before(e.Add(75 * time.Second)) {
			s = e.Add(75 * time.Second)
		}
	}
	if !c.oom.IsZero() && !t.Before(c.oom.Add(2*time.Minute)) {
		s = c.oom.Add(2 * time.Minute)
	}
	return s
}

// ctrStart is the first instant of the containers' history.
func (sc *Scenario) ctrStart() time.Time {
	return maxTime(sc.Start.Add(time.Hour), sc.Now.Add(-containerSpan)).Truncate(time.Minute)
}

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

// ctrGen writes the series of one container (spec 081, FR-010).
type ctrGen struct {
	spec                         *ctrSpec
	h                            uint64
	info, running, exits, oom    tsstore.LabelSet
	healthy, started, code, reqd tsstore.LabelSet
	cpuU, cpuS, mem, lim, rx, tx tsstore.LabelSet
	refs                         [18]uint64
	totals                       [4]float64 // cpu user, cpu system, rx, tx
	last                         time.Time  // when it was last written
}

func newCtrGen(c *ctrSpec) *ctrGen {
	g := &ctrGen{spec: c, h: hostHash(c.host + "/" + c.name)}
	l := func(name string, extra ...string) tsstore.LabelSet {
		return tsstore.Labels(append([]string{"__name__", name, "host", c.host, "container", c.name}, extra...)...)
	}
	g.info = l("epiak_container_info", "image", c.image, "compose_project", c.project, "compose_service", c.service)
	g.running, g.exits, g.oom = l("epiak_container_running"), l("epiak_container_exits_total"), l("epiak_container_oom_kills_total")
	g.healthy, g.started = l("epiak_container_healthy"), l("epiak_container_started_timestamp_seconds")
	g.code, g.reqd = l("epiak_container_last_exit_code"), l("epiak_container_exit_requested")
	g.cpuU, g.cpuS = l("epiak_container_cpu_seconds_total", "mode", "user"), l("epiak_container_cpu_seconds_total", "mode", "system")
	g.mem, g.lim = l("epiak_container_memory_working_set_bytes"), l("epiak_container_memory_limit_bytes")
	g.rx, g.tx = l("epiak_container_network_receive_bytes_total"), l("epiak_container_network_transmit_bytes_total")
	for i := range g.totals { // it has run for days: its counters already hold that
		g.totals[i] = (0.5 + mix(g.h, int64(i))) * 4e5
	}
	return g
}

// ctrGens makes the generators of a scenario's containers.
func newCtrGens(sc *Scenario) []*ctrGen {
	var out []*ctrGen
	for i := range sc.ctrs {
		out = append(out, newCtrGen(&sc.ctrs[i]))
	}
	return out
}

func (sc *Scenario) hasEngine(host string) bool {
	return slices.ContainsFunc(sc.ctrs, func(c ctrSpec) bool { return c.host == host })
}

// emitContainers appends the container series at t, as the agents of the two hosts would. The two
// that nothing reads (epiak_container_info and the start time) are left out: each series costs the
// rollups of the demo's history, and this is a week of them.
func (g *Gen) emitContainers(put func(*uint64, tsstore.LabelSet, float64) error, t time.Time, dt float64) (int, error) {
	sc := g.sc
	if t.Before(sc.ctrStart()) {
		return 0, nil
	}
	n := 0
	p := func(ref *uint64, l tsstore.LabelSet, v float64) error {
		n++
		return put(ref, l, v)
	}
	for _, cg := range g.ctrs {
		c := cg.spec
		if sc.HostDown(c.host, t) || !c.exists(t) {
			continue
		}
		if !sc.dense(t) {
			continue
		}
		step := dt
		if !cg.last.IsZero() {
			step = t.Sub(cg.last).Seconds()
		}
		cg.last = t
		run := c.running(t)
		hour := float64(t.Hour()) + float64(t.Minute())/60
		day := 0.5 + 0.5*math.Cos(2*math.Pi*(hour-20)/24)
		use := 0.55 + 0.45*day + 0.15*smooth(cg.h, t, 20*time.Minute) + 0.08*jit(cg.h^1, t.Unix())
		b2f := map[bool]float64{true: 1, false: 0}
		if err := p(&cg.refs[1], cg.running, b2f[run]); err != nil {
			return n, err
		}
		if err := p(&cg.refs[2], cg.exits, float64(c.exitsAt(t))); err != nil {
			return n, err
		}
		oom := 0.0
		if !c.oom.IsZero() && !t.Before(c.oom) {
			oom = 1
		}
		if err := p(&cg.refs[3], cg.oom, oom); err != nil {
			return n, err
		}
		if !run {
			if !c.stopped.IsZero() && !t.Before(c.stopped) {
				if err := p(&cg.refs[4], cg.code, 0); err != nil {
					return n, err
				}
				if err := p(&cg.refs[5], cg.reqd, 1); err != nil {
					return n, err
				}
			}
			continue
		}
		if c.health {
			if err := p(&cg.refs[6], cg.healthy, b2f[c.healthy(t)]); err != nil {
				return n, err
			}
		}
		cpu := c.cpu * use
		cg.totals[0] += cpu * 0.7 * step
		cg.totals[1] += cpu * 0.3 * step
		cg.totals[2] += c.net * use * (0.8 + 0.4*mix(cg.h^2, t.Unix()/60)) * step
		cg.totals[3] += c.net * use * 0.4 * (0.8 + 0.4*mix(cg.h^3, t.Unix()/60)) * step
		mem := c.memMiB * mib * (0.96 + 0.05*smooth(cg.h^4, t, 3*time.Hour) + 0.03*day)
		if !c.oom.IsZero() && t.Before(c.oom) && t.After(c.oom.Add(-25*time.Minute)) { // it climbs until the kernel steps in
			mem += (c.limitMiB*mib - mem) * t.Sub(c.oom.Add(-25*time.Minute)).Minutes() / 25
		}
		for _, s := range []struct {
			ref *uint64
			l   tsstore.LabelSet
			v   float64
		}{{&cg.refs[8], cg.cpuU, cg.totals[0]}, {&cg.refs[9], cg.cpuS, cg.totals[1]}, {&cg.refs[10], cg.mem, mem},
			{&cg.refs[11], cg.rx, cg.totals[2]}, {&cg.refs[12], cg.tx, cg.totals[3]}} {
			if err := p(s.ref, s.l, s.v); err != nil {
				return n, err
			}
		}
		if c.limitMiB > 0 {
			if err := p(&cg.refs[13], cg.lim, c.limitMiB*mib); err != nil {
				return n, err
			}
		}
	}
	for i, host := range g.ctrHosts {
		if sc.HostDown(host, t) {
			continue
		}
		running := 0.0
		for _, cg := range g.ctrs {
			if cg.spec.host == host && cg.spec.running(t) {
				running++
			}
		}
		if err := p(&g.ctrRefs[2*i], tsstore.Labels("__name__", "epiak_docker_up", "host", host), 1); err != nil {
			return n, err
		}
		if err := p(&g.ctrRefs[2*i+1], tsstore.Labels("__name__", "epiak_docker_containers", "host", host), running); err != nil {
			return n, err
		}
	}
	return n, nil
}

// ctrID is a container's 64-hex id, made from its name.
func ctrID(host, name string) string {
	h := hostHash(host + "/" + name)
	b := make([]byte, 32)
	for i := range b {
		h = h*6364136223846793005 + 1442695040888963407
		b[i] = byte(h >> 56)
	}
	return hex.EncodeToString(b)
}

// containerReport is the list host's agent would send at t.
func (sc *Scenario) containerReport(host string, t time.Time) *agentproto.ContainerReport {
	r := &agentproto.ContainerReport{Version: agentproto.ContainerReportVersion, Engine: agentproto.EngineDocker, EngineVersion: "27.3.1", At: t, CgroupV2: true}
	base := sc.Now.Add(-20 * 24 * time.Hour)
	for i := range sc.ctrs {
		c := &sc.ctrs[i]
		if c.host != host || !c.exists(t) {
			continue
		}
		started := c.startedAt(t, base)
		ct := agentproto.Container{Name: c.name, ID: ctrID(host, c.name), Image: c.image, ImageID: "sha256:" + ctrID("image", c.image),
			Created: started.Add(-time.Hour), RestartPolicy: "unless-stopped", NetworkMode: "bridge", Ports: c.ports, Labels: map[string]string{}}
		for k, v := range c.labels {
			ct.Labels[k] = v
		}
		if c.project != "" {
			ct.Labels["com.docker.compose.project"], ct.Labels["com.docker.compose.service"] = c.project, c.service
		}
		restarts := c.exitsAt(t)
		if !c.oom.IsZero() && !t.Before(c.oom) {
			restarts = len(c.exits) + 1
			if t.Before(c.oom.Add(2 * time.Minute)) {
				restarts-- // the policy has not restarted it yet
			}
		}
		ct.RestartCount = restarts
		zero, one, asked, notAsked := 0, 137, true, false
		switch {
		case !c.stopped.IsZero() && !t.Before(c.stopped):
			fin := c.stopped
			ct.State, ct.ExitCode, ct.ExitRequested, ct.FinishedAt = "exited", &zero, &asked, &fin
			ct.StartedAt = &started
		case !c.running(t) && !c.oom.IsZero() && !t.Before(c.oom):
			fin := c.oom
			ct.State, ct.ExitCode, ct.ExitRequested, ct.OOMKilled, ct.FinishedAt = "exited", &one, &notAsked, true, &fin
			ct.StartedAt = &started
		default:
			ct.State, ct.StartedAt = "running", &started
			if !c.running(t) { // between a stop and the policy's restart
				ct.State = "restarting"
			}
		}
		if c.health && ct.State == "running" {
			ct.Health = "healthy"
			if !c.healthy(t) {
				ct.Health = "unhealthy"
			}
		}
		r.Containers = append(r.Containers, ct)
	}
	return r
}

// ctrTimes are the moments a host's agent would have sent a different list: the first, the ones
// after each thing that happened, and the last. Sent at the second of the event, a list is read
// as the agent reads it a round later.
func (sc *Scenario) ctrTimes(host string) []time.Time {
	ts := []time.Time{sc.ctrStart(), sc.Now}
	add := func(t time.Time) {
		if t.After(sc.ctrStart()) && t.Before(sc.Now) {
			ts = append(ts, t)
		}
	}
	for i := range sc.ctrs {
		c := &sc.ctrs[i]
		if c.host != host {
			continue
		}
		if !c.born.IsZero() {
			add(c.born.Add(time.Minute))
		}
		for _, e := range c.exits {
			add(e.Add(30 * time.Second)) // stopped
			add(e.Add(90 * time.Second))
		}
		if !c.oom.IsZero() {
			add(c.oom.Add(30 * time.Second))
			add(c.oom.Add(150 * time.Second))
		}
		add(c.unhealthy.Add(time.Minute))
		add(c.gone.Add(time.Minute))
		add(c.stopped.Add(time.Minute))
	}
	slices.SortFunc(ts, func(a, b time.Time) int { return a.Compare(b) })
	return slices.CompactFunc(ts, func(a, b time.Time) bool { return a.Equal(b) })
}

// seedContainers sends each host's lists at the moments they were received, through the agent
// service's save and the containers store's sync, with a clock set to each moment: the first list
// is the baseline, and the restarts, the kill for memory, the container that vanished and the
// events they leave are what the product makes of them (spec 081).
func (d *Demo) seedContainers(ctx context.Context, database *db.DB, log *slog.Logger) error {
	sc := d.Scenario
	for _, host := range []string{"docker1", "git1"} {
		for i, t := range sc.ctrTimes(host) {
			clk := clock.NewFake(t)
			svc := agentsrv.New(agentsrv.Config{DB: database, Clock: clk, Log: log, Version: version.Version})
			if err := svc.SaveContainers(ctx, host, sc.containerReport(host, t)); err != nil {
				return fmt.Errorf("demo: containers of %s: %w", host, err)
			}
			store := &containers.Store{DB: database, Clock: clk}
			if _, err := store.Sync(ctx, host); err != nil {
				return fmt.Errorf("demo: containers of %s: %w", host, err)
			}
			if i == 0 { // somebody told Epiak that the updater must always run
				for _, c := range sc.ctrs {
					if c.host == host && c.expected {
						if _, err := store.SetExpected(ctx, host, c.name, true); err != nil {
							return fmt.Errorf("demo: expecting %s: %w", c.name, err)
						}
					}
				}
			}
			d.Stats.Containers = max(d.Stats.Containers, len(sc.containerReport(host, t).Containers))
		}
	}
	return nil
}
