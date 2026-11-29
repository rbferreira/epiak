// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package demo

import (
	"fmt"
	"math"
	"time"

	"github.com/rbferreira/epiak/internal/checks"
	"github.com/rbferreira/epiak/internal/inventory"
	tsstore "github.com/rbferreira/epiak/internal/store"
)

// mix turns (key, n) into a number in [0, 1): a splitmix64 round, so the generated data needs no
// random source and the same time always gives the same value.
func mix(h uint64, n int64) float64 {
	z := h + uint64(n)*0x9e3779b97f4a7c15
	z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
	z = (z ^ (z >> 27)) * 0x94d049bb133111eb
	z ^= z >> 31
	return float64(z>>11) / (1 << 53)
}

// jit is mix in [-1, 1).
func jit(h uint64, t int64) float64 { return 2*mix(h, t) - 1 }

// smooth is noise in [-1, 1) that changes slowly: random values every period, joined by a curve.
func smooth(h uint64, t time.Time, period time.Duration) float64 {
	p := int64(period.Seconds())
	k, r := t.Unix()/p, float64(t.Unix()%p)/float64(p)
	r = r * r * (3 - 2*r)
	return jit(h, k)*(1-r) + jit(h, k+1)*r
}

func clamp(v, lo, hi float64) float64 { return math.Min(math.Max(v, lo), hi) }

// signals is what one host is doing at one moment; every series of the host is a view of it.
type signals struct {
	u, mem               float64 // CPU busy and memory in use, fractions
	rx, tx, rd, wr, io   float64 // bytes per second; io is the share of time the disk was busy
	temp, nvme           float64
	root, tank           float64 // filesystems used, fractions
	load1, load5, load15 float64
	boot                 float64
	now                  time.Time
	uptime               time.Duration
}

// serie is one series of a host: a counter (the sample is the running total of a rate) or a gauge.
type serie struct {
	l       tsstore.LabelSet
	ref     uint64
	counter int       // index in the host's totals; -1: a gauge
	from    time.Time // the series begins then (zero: with the history), and is sparse before the last day
	f       func(*signals) float64
}

// hostGen makes the series of one host.
type hostGen struct {
	spec   *hostSpec
	p      *profile
	h      uint64
	boot   time.Time
	totals []float64
	series []*serie
}

// checkGen makes the check series of one check.
type checkGen struct {
	host, name string
	up, lat    tsstore.LabelSet
	tls        tsstore.LabelSet
	secs       [4]tsstore.LabelSet // by maintenance (2) and down (1)
	refs       [9]uint64           // up, latency, expiry, then secs, then download and upload
	hasTLS     bool
	speed      bool // a speed check: written every speedEvery, with what it measured
	down, upl  tsstore.LabelSet
}

// Gen writes the metric history and the live samples. It keeps the running totals of counters, so
// the live samples carry on from the history's last one.
type Gen struct {
	sc     *Scenario
	hosts  []*hostGen
	checks []*checkGen
	pve    *pveGen
	last   time.Time
	// Spec 094: the containers' series, the hosts that run an engine, and the website's vantages.
	ctrs     []*ctrGen
	ctrHosts []string
	ctrRefs  [4]uint64
	vant     *vantageGen
}

// NewGen prepares the generators for a scenario.
func NewGen(sc *Scenario) *Gen {
	g := &Gen{sc: sc}
	for i := range sc.hosts {
		h := &sc.hosts[i]
		if h.metrics != nil {
			g.hosts = append(g.hosts, newHostGen(h, sc.agent(h.name), sc.Now))
		}
		names := checkNames(h)
		if !h.noPing {
			names = append([]string{"ping"}, names...)
		}
		for _, name := range names {
			cs, _ := sc.spec(h.name, name)
			g.checks = append(g.checks, newCheckGen(h.name, cs))
		}
	}
	for _, cs := range sc.standalone {
		g.checks = append(g.checks, newCheckGen("", cs))
	}
	g.ctrs = newCtrGens(sc)
	for _, h := range []string{"docker1", "git1"} {
		if sc.hasEngine(h) {
			g.ctrHosts = append(g.ctrHosts, h)
		}
	}
	if cs, ok := sc.spec(vantageCheckHost, vantageCheck); ok {
		g.vant = newVantageGen(vantageCheckHost, cs)
	}
	g.pve = newPVEGen(sc)
	g.pve.attach(g.hosts)
	return g
}

func checkNames(h *hostSpec) []string {
	var out []string
	for _, c := range h.checks {
		out = append(out, c.name)
	}
	return out
}

// spec finds a check of a host; "ping" is the host's own.
func (sc *Scenario) spec(host, check string) (checkSpec, bool) {
	if host == "" {
		for _, c := range sc.standalone {
			if c.name == check {
				return c, true
			}
		}
		return checkSpec{}, false
	}
	for i := range sc.hosts {
		h := &sc.hosts[i]
		if h.name != host {
			continue
		}
		if check == "ping" {
			ms := 0.8
			if h.pingMs > 0 {
				ms = h.pingMs
			}
			return checkSpec{name: "ping", typ: inventory.TypePing, severity: inventory.Critical, latencyMs: ms}, true
		}
		for _, c := range h.checks {
			if c.name == check {
				return c, true
			}
		}
	}
	return checkSpec{}, false
}

// LatencyMs is how long the check takes to answer at t when it is up; slower at the busy hours.
func (sc *Scenario) LatencyMs(host, check string, t time.Time) float64 {
	cs, _ := sc.spec(host, check)
	h := hostHash(host + "/" + check)
	hour := float64(t.Hour()) + float64(t.Minute())/60
	day := 0.5 + 0.5*math.Cos(2*math.Pi*(hour-19)/24)
	v := cs.latencyMs * (0.8 + 0.25*day + 0.12*smooth(h, t, 20*time.Minute) + 0.1*jit(h^1, t.Unix()))
	if jit(h^2, t.Unix()/60) > 0.985 { // a slow answer now and then
		v *= 2.5
	}
	for _, sl := range sc.slows {
		if sl.host == host && sl.check == check && !t.Before(sl.from) && t.Before(sl.to) {
			v *= sl.factor
		}
	}
	return math.Max(v, 0.1)
}

// CertExpiry is when the certificate a TLS check sees expires at t: renewed every sixty days, valid
// ninety.
func (sc *Scenario) CertExpiry(host string, t time.Time) time.Time {
	const period = 60 * 24 * time.Hour
	off := time.Duration(hostHash(host)%60) * 24 * time.Hour
	since := (time.Duration(t.Unix())*time.Second - off) % period
	return t.Add(-since).Add(90 * 24 * time.Hour).Truncate(time.Second)
}

func newCheckGen(host string, cs checkSpec) *checkGen {
	pairs := func(name string, extra ...string) tsstore.LabelSet {
		p := []string{"__name__", name, "check", cs.name, "type", cs.typ}
		if host != "" { // a standalone check has no host label
			p = append(p, "host", host)
		}
		return tsstore.Labels(append(p, extra...)...)
	}
	c := &checkGen{host: host, name: cs.name,
		up: pairs(checks.MetricUp), lat: pairs(checks.MetricLatency), hasTLS: cs.typ == inventory.TypeTLS}
	if cs.typ == inventory.TypeSpeed {
		c.speed, c.down, c.upl = true, pairs(checks.MetricDownload), pairs(checks.MetricUpload)
	}
	if c.hasTLS {
		c.tls = pairs(checks.MetricTLSExpiry)
	}
	for i := range c.secs {
		state := "up"
		if i&1 == 1 {
			state = "down"
		}
		c.secs[i] = pairs(checks.MetricSeconds, "maintenance", fmt.Sprint(i&2 == 2), "state", state)
	}
	return c
}

func newHostGen(h *hostSpec, agent *agentSpec, now time.Time) *hostGen {
	g := &hostGen{spec: h, p: h.metrics, h: hostHash(h.name)}
	p := g.p
	if p.pveOnly {
		return g
	}
	host := func(name string, extra ...string) tsstore.LabelSet {
		return tsstore.Labels(append([]string{"__name__", name, "host", h.name}, extra...)...)
	}
	gauge := func(name string, f func(*signals) float64, extra ...string) {
		g.series = append(g.series, &serie{l: host(name, extra...), counter: -1, f: f})
	}
	counter := func(name string, f func(*signals) float64, extra ...string) {
		g.series = append(g.series, &serie{l: host(name, extra...), counter: len(g.totals), f: f})
		g.totals = append(g.totals, 0)
	}
	mem := p.memGiB * (1 << 30)
	if p.windows {
		g.windowsSeries(gauge, counter, mem)
		return g
	}
	for _, m := range []struct {
		mode string
		rate func(*signals) float64
	}{
		{"idle", func(s *signals) float64 { return 1 - s.u - 0.003 }},
		{"user", func(s *signals) float64 { return s.u * 0.68 }},
		{"system", func(s *signals) float64 { return s.u * 0.27 }},
		{"iowait", func(s *signals) float64 { return s.u*0.05 + 0.002 }},
		{"steal", func(s *signals) float64 { return s.u * 0.01 }},
	} {
		counter("node_cpu_seconds_total", m.rate, "cpu", "0", "mode", m.mode)
	}
	gauge("node_memory_MemTotal_bytes", func(*signals) float64 { return mem })
	gauge("node_memory_MemAvailable_bytes", func(s *signals) float64 { return mem * (1 - s.mem) })
	gauge("node_memory_MemFree_bytes", func(s *signals) float64 { return mem * (1 - s.mem) * 0.35 })
	gauge("node_memory_Buffers_bytes", func(*signals) float64 { return mem * 0.02 })
	gauge("node_memory_Cached_bytes", func(s *signals) float64 { return mem*(1-s.mem)*0.65 - mem*0.02 })
	if p.swapGiB > 0 {
		swap := p.swapGiB * (1 << 30)
		gauge("node_memory_SwapTotal_bytes", func(*signals) float64 { return swap })
		gauge("node_memory_SwapFree_bytes", func(s *signals) float64 { return swap * (1 - 0.04*s.mem*s.mem) })
	}
	fs := func(mount, device, fstype string, sizeGiB float64, used func(*signals) float64, files bool) {
		size := sizeGiB * (1 << 30)
		x := []string{"mountpoint", mount, "device", device, "fstype", fstype}
		gauge("node_filesystem_size_bytes", func(*signals) float64 { return size }, x...)
		gauge("node_filesystem_avail_bytes", func(s *signals) float64 { return size * (1 - used(s)) }, x...)
		if files {
			n := size / 16384
			gauge("node_filesystem_files", func(*signals) float64 { return n }, x...)
			gauge("node_filesystem_files_free", func(s *signals) float64 { return n * (1 - used(s)*0.35) }, x...)
		}
	}
	fs("/", "/dev/sda1", "ext4", p.diskGiB, func(s *signals) float64 { return s.root }, true)
	if p.tankGiB > 0 {
		fs("/mnt/tank", "tank/data", "zfs", p.tankGiB, func(s *signals) float64 { return s.tank }, false)
	}
	counter("node_disk_read_bytes_total", func(s *signals) float64 { return s.rd }, "device", "sda")
	counter("node_disk_written_bytes_total", func(s *signals) float64 { return s.wr }, "device", "sda")
	counter("node_disk_reads_completed_total", func(s *signals) float64 { return s.rd / 45000 }, "device", "sda")
	counter("node_disk_writes_completed_total", func(s *signals) float64 { return s.wr / 30000 }, "device", "sda")
	counter("node_disk_io_time_seconds_total", func(s *signals) float64 { return s.io }, "device", "sda")
	counter("node_network_receive_bytes_total", func(s *signals) float64 { return s.rx }, "device", "eth0")
	counter("node_network_transmit_bytes_total", func(s *signals) float64 { return s.tx }, "device", "eth0")
	gauge("node_load1", func(s *signals) float64 { return s.load1 })
	gauge("node_load5", func(s *signals) float64 { return s.load5 })
	gauge("node_load15", func(s *signals) float64 { return s.load15 })
	gauge("node_boot_time_seconds", func(s *signals) float64 { return s.boot })
	if agent != nil && !agent.silent {
		n := len(g.series)
		g.factSeries(gauge, agent, now)
		for _, se := range g.series[n:] { // the last day is enough to read them, and the history stays as light as it was
			se.from = now.Add(-24 * time.Hour)
		}
	}
	if p.sensors {
		gauge("node_hwmon_chip_names", func(*signals) float64 { return 1 }, "chip", "platform_coretemp_0", "chip_name", "coretemp")
		gauge("node_hwmon_temp_celsius", func(s *signals) float64 { return s.temp }, "chip", "platform_coretemp_0", "sensor", "temp1")
		gauge("node_hwmon_chip_names", func(*signals) float64 { return 1 }, "chip", "nvme_nvme0", "chip_name", "nvme")
		gauge("node_hwmon_temp_celsius", func(s *signals) float64 { return s.nvme }, "chip", "nvme_nvme0", "sensor", "temp1")
	}
	return g
}

// windowsSeries is what windows_exporter reports of a Windows machine: the series the Windows
// package's charts and thresholds read.
func (g *hostGen) windowsSeries(gauge func(string, func(*signals) float64, ...string),
	counter func(string, func(*signals) float64, ...string), mem float64) {
	p := g.p
	for _, m := range []struct {
		mode string
		rate func(*signals) float64
	}{
		{"idle", func(s *signals) float64 { return 1 - s.u - 0.003 }},
		{"user", func(s *signals) float64 { return s.u * 0.7 }},
		{"privileged", func(s *signals) float64 { return s.u*0.3 + 0.003 }},
	} {
		counter("windows_cpu_time_seconds_total", func(s *signals) float64 { return m.rate(s) }, "core", "0,0", "mode", m.mode)
	}
	gauge("windows_os_info", func(*signals) float64 { return 1 }, "product", "Microsoft Windows 11 Pro", "version", "10.0.26100")
	gauge("windows_memory_physical_total_bytes", func(*signals) float64 { return mem })
	gauge("windows_memory_available_bytes", func(s *signals) float64 { return mem * (1 - s.mem) })
	gauge("windows_system_boot_time_timestamp", func(s *signals) float64 { return s.boot })
	gauge("windows_system_processor_queue_length", func(s *signals) float64 { return math.Max(s.load1-p.cores*0.8, 0) })
	size := p.diskGiB * (1 << 30)
	gauge("windows_logical_disk_size_bytes", func(*signals) float64 { return size }, "volume", "C:")
	gauge("windows_logical_disk_free_bytes", func(s *signals) float64 { return size * (1 - s.root) }, "volume", "C:")
	counter("windows_logical_disk_read_bytes_total", func(s *signals) float64 { return s.rd }, "volume", "C:")
	counter("windows_logical_disk_write_bytes_total", func(s *signals) float64 { return s.wr }, "volume", "C:")
	counter("windows_logical_disk_idle_seconds_total", func(s *signals) float64 { return 1 - s.io }, "volume", "C:")
	counter("windows_net_bytes_received_total", func(s *signals) float64 { return s.rx }, "nic", "Ethernet")
	counter("windows_net_bytes_sent_total", func(s *signals) float64 { return s.tx }, "nic", "Ethernet")
}

// signals works out what the host is doing at t. Its load follows the hour and the day of the week,
// its memory grows with its uptime and falls when it restarts, and its disks fill a little each day.
func (g *hostGen) signals(sc *Scenario, t time.Time) signals {
	p := g.p
	hour := float64(t.Hour()) + float64(t.Minute())/60
	day := 0.5 + 0.5*math.Cos(2*math.Pi*(hour-p.peak)/24)
	wk := 1.0
	if wd := t.Weekday(); wd == time.Saturday || wd == time.Sunday {
		wk = p.weekend
	}
	boot := sc.Boot(g.spec.name, t)
	up := t.Sub(boot)
	u := (p.cpu + p.swing*(2*day-1)) * wk
	u += 0.3*p.cpu*smooth(g.h, t, 25*time.Minute) + 0.1*p.cpu*jit(g.h^1, t.Unix())
	if mix(g.h^2, t.Unix()/3600) < 0.04 { // a busy hour now and then
		u += 0.18 * mix(g.h^3, t.Unix()/3600)
	}
	surgeMem := 0.0
	for _, sg := range sc.surges {
		if sg.host == g.spec.name && !t.Before(sg.from) && t.Before(sg.to) {
			r := math.Min(t.Sub(sg.from).Minutes()/15, 1) // it builds up over a quarter of an hour
			u += sg.cpu * r * (0.85 + 0.15*smooth(g.h^13, t, 7*time.Minute))
			surgeMem += sg.mem * r
		}
	}
	u = clamp(u, 0.004, 0.97)
	days := t.Sub(sc.Start).Hours() / 24
	frac := math.Mod(days, 1)
	traffic := func(salt uint64, peak float64) float64 {
		return peak * (0.08 + 0.92*day*wk) * (0.75 + 0.5*mix(g.h^salt, t.Unix()/60)) * (0.8 + 0.2*smooth(g.h^salt, t, time.Hour))
	}
	s := signals{u: u, boot: float64(boot.Unix()), uptime: up, now: t}
	s.mem = clamp(p.mem-0.04+0.04*math.Min(up.Hours()/(24*30), 1)+0.03*(2*day-1)+0.015*smooth(g.h^4, t, 6*time.Hour)+surgeMem, 0.05, 0.96)
	s.rx, s.tx = traffic(5, p.net), traffic(6, p.net)*0.45
	s.rd, s.wr = traffic(7, p.io)*0.6, traffic(8, p.io)*0.4
	s.io = clamp(u*0.5+0.01+0.02*jit(g.h^9, t.Unix()/60), 0.001, 1)
	saw := 0.003 // a little is cleaned up each day, unless the disk is the one filling up for the forecast
	if p.diskEnd > 0 {
		saw = 0
	}
	s.root = clamp(p.disk+p.fill*days-saw*frac, 0, 0.99)
	s.tank = clamp(0.58+0.0009*days, 0, 0.99)
	s.temp = 36 + 26*u + 2.5*day + 0.8*jit(g.h^10, t.Unix()/30)
	s.nvme = 31 + 18*u + 2*day + 0.5*jit(g.h^11, t.Unix()/30)
	s.load1 = math.Max(p.cores*u*1.05+0.12*p.cores*jit(g.h^12, t.Unix()/60), 0)
	s.load5 = math.Max(p.cores*(0.7*u+0.3*(p.cpu+p.swing*(2*day-1)))*1.02, 0)
	s.load15 = math.Max(p.cores*(p.cpu+p.swing*(2*day-1))*wk*1.0, 0)
	return s
}

// Emit appends the samples of every host at t, and of the checks when withChecks. step is the
// spacing of the samples, which the check series add up as seconds. A host that is out at t
// writes nothing, as an unreachable machine would. It returns how many samples it appended.
func (g *Gen) Emit(app tsstore.Appender, t time.Time, step time.Duration, withChecks bool) (int, error) {
	dt := step.Seconds()
	if !g.last.IsZero() {
		dt = t.Sub(g.last).Seconds()
	}
	g.last = t
	ms, n := t.UnixMilli(), 0
	put := func(ref *uint64, l tsstore.LabelSet, v float64) error {
		r, err := app.Append(*ref, l, ms, v)
		if err != nil {
			return fmt.Errorf("demo: append %s: %w", l.Get("__name__"), err)
		}
		*ref = r
		n++
		return nil
	}
	for _, h := range g.hosts {
		s := h.signals(g.sc, t)
		first := h.boot.IsZero()
		if boot := time.Unix(int64(s.boot), 0); !boot.Equal(h.boot) { // started: running totals begin again
			h.boot = boot
			for i := range h.totals {
				h.totals[i] = 0
			}
		}
		down := g.sc.HostDown(h.spec.name, t)
		for _, se := range h.series {
			if !se.from.IsZero() && (t.Before(se.from) || !g.sc.dense(t)) {
				continue
			}
			v := se.f(&s)
			if se.counter >= 0 {
				if first { // the host has been up for a while: its totals already hold that time
					h.totals[se.counter] = v * s.uptime.Seconds() * 0.6
				}
				h.totals[se.counter] += v * dt
				v = h.totals[se.counter]
			}
			if down {
				continue
			}
			if err := put(&se.ref, se.l, v); err != nil {
				return n, err
			}
		}
	}
	cn, err := g.emitContainers(put, t, dt)
	n += cn
	if err != nil {
		return n, err
	}
	if !withChecks {
		return n, nil
	}
	m, err := g.pve.emit(app, t)
	n += m
	if err != nil {
		return n, err
	}
	for _, c := range g.checks {
		if c.speed {
			sample, scheduled := g.sc.speedAt(t)
			if !sample {
				continue
			}
			if err := g.emitSpeed(put, c, t, scheduled); err != nil {
				return n, err
			}
			n += 5
			continue
		}
		down := g.sc.Down(c.host, c.name, t)
		maint := g.sc.Maintenance(c.host, t)
		up, lat := 1.0, g.sc.LatencyMs(c.host, c.name, t)/1000
		if down {
			reason, _ := g.sc.Failure(c.host, c.name, t)
			up, lat = 0, failureLatency(reason, time.Duration(lat*float64(time.Second))).Seconds()
		}
		idx := 0
		if down {
			idx |= 1
		}
		if maint {
			idx |= 2
		}
		if err := put(&c.refs[0], c.up, up); err != nil {
			return n, err
		}
		if err := put(&c.refs[1], c.lat, lat); err != nil {
			return n, err
		}
		if err := put(&c.refs[3+idx], c.secs[idx], dt); err != nil {
			return n, err
		}
		if g.vant != nil && c.host == vantageCheckHost && c.name == vantageCheck && t.After(g.sc.Now.Add(-containerSpan)) && g.sc.dense(t) {
			if err := g.vant.emit(put, g.sc, t); err != nil {
				return n, err
			}
			n += 4
		}
		if c.hasTLS && !down {
			if err := put(&c.refs[2], c.tls, float64(g.sc.CertExpiry(c.host, t).Unix())); err != nil {
				return n, err
			}
		}
	}
	return n, nil
}

// speedAt says whether the speed check writes a sample at t, and whether it is a scheduled run: one
// every speedEvery, and the re-tests of a run that failed, at 5, 15 and 35 minutes and when it
// passes (spec 075, story 4).
func (sc *Scenario) speedAt(t time.Time) (sample, scheduled bool) {
	if t.Unix()%int64(speedEvery.Seconds()) == 0 {
		return true, true
	}
	for i := range sc.outages {
		o := &sc.outages[i]
		if o.host != "" || o.check != internetSpeed {
			continue
		}
		for _, after := range []time.Duration{5 * time.Minute, 15 * time.Minute, 35 * time.Minute} {
			if t.Equal(o.from.Add(after)) && t.Before(o.to) {
				return true, false
			}
		}
		if t.Equal(o.to) {
			return true, false
		}
	}
	return false, false
}

// speedBelow is what the link delivers during its bad hour: well under the plan.
func speedBelow(t time.Time) float64 {
	return speedPlanDown * 1e6 * (0.52 + 0.06*smooth(0x5eed, t, time.Hour))
}

// SpeedDown is the download speed the check measures at t, in bits per second: near the plan, a
// little less in the evening, and under it while the link is bad.
func (sc *Scenario) SpeedDown(t time.Time) float64 {
	if sc.Down("", internetSpeed, t) {
		return speedBelow(t)
	}
	hour := float64(t.Hour()) + float64(t.Minute())/60
	evening := 0.5 + 0.5*math.Cos(2*math.Pi*(hour-20.5)/24)
	return speedPlanDown * 1e6 * (0.97 - 0.12*evening + 0.03*smooth(0x5eed^1, t, 5*time.Hour))
}

// SpeedUp is the upload speed, the same way.
func (sc *Scenario) SpeedUp(t time.Time) float64 {
	return speedPlanUp * 1e6 * (0.95 + 0.04*smooth(0x5eed^2, t, 5*time.Hour)) * math.Min(sc.SpeedDown(t)/(speedPlanDown*1e6*0.9), 1.05)
}

// emitSpeed writes one run of the speed check as the scheduler does: up, the latency, the time
// (only a scheduled run says how long the state lasted) and what it measured.
func (g *Gen) emitSpeed(put func(*uint64, tsstore.LabelSet, float64) error, c *checkGen, t time.Time, scheduled bool) error {
	down := g.sc.Down(c.host, c.name, t)
	maint := g.sc.Maintenance(c.host, t)
	up := 1.0
	if down {
		up = 0
	}
	idx := 0
	if down {
		idx |= 1
	}
	if maint {
		idx |= 2
	}
	if err := put(&c.refs[0], c.up, up); err != nil {
		return err
	}
	if err := put(&c.refs[1], c.lat, g.sc.LatencyMs(c.host, c.name, t)/1000); err != nil {
		return err
	}
	if scheduled {
		if err := put(&c.refs[3+idx], c.secs[idx], speedEvery.Seconds()); err != nil {
			return err
		}
	}
	if err := put(&c.refs[7], c.down, g.sc.SpeedDown(t)); err != nil {
		return err
	}
	return put(&c.refs[8], c.upl, g.sc.SpeedUp(t))
}
