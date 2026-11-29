// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package demo

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/coolify"
	"github.com/rbferreira/epiak/internal/proxmox"
	tsstore "github.com/rbferreira/epiak/internal/store"
)

// ReadEvery is how often the demo does what a cluster's or an instance's reader does: the readers'
// own default interval.
const ReadEvery = 60 * time.Second

// pveGen makes what the readers of the cluster and of the Coolify instance would read of the demo
// homelab: a snapshot at each moment, which the packages' own series builders turn into series and
// the inventory's own sync turns into hosts. It keeps the running totals of the counters, as Gen
// does for the hosts.
type pveGen struct {
	sc     *Scenario
	hosts  map[string]*hostGen
	totals map[string]*guestTotals
	last   time.Time
	// refs are the series' references in the store by position: the same snapshot gives the same
	// series in the same order.
	pveRefs []uint64
}

// guestTotals are the running totals a guest's counters carry.
type guestTotals struct{ netIn, netOut, read, written float64 }

func newPVEGen(sc *Scenario) *pveGen {
	return &pveGen{sc: sc, hosts: map[string]*hostGen{}, totals: map[string]*guestTotals{}}
}

// attach lets the generator read each host's signals.
func (p *pveGen) attach(hosts []*hostGen) {
	for _, h := range hosts {
		p.hosts[h.spec.name] = h
	}
}

// pveMembers returns the hosts of the cluster: its nodes and its guests.
func (sc *Scenario) pveMembers() (nodes, guests []*hostSpec) {
	for i := range sc.hosts {
		h := &sc.hosts[i]
		switch {
		case h.pve == nil:
		case strings.HasPrefix(h.pve.id, "node/"):
			nodes = append(nodes, h)
		default:
			guests = append(guests, h)
		}
	}
	return nodes, guests
}

// pveSnapshot is the cluster as its reader would read it at t. dt is the time since the last one,
// which the counters add up.
func (p *pveGen) pveSnapshot(t time.Time, dt float64) *proxmox.Snapshot {
	sc := p.sc
	nodes, guests := sc.pveMembers()
	snap := &proxmox.Snapshot{At: t, Version: proxmox.Version{Release: "8.4", RepoID: "7c2a1f1b9d4e", Version: "8.4.1"}}
	snap.Cluster = proxmox.Cluster{Name: clusterName, Nodes: len(nodes), Quorate: true, Version: 3,
		NodeIDs: map[string]int{}, NodeIPs: map[string]string{}}
	for i, n := range nodes {
		snap.Cluster.NodeIDs[n.name], snap.Cluster.NodeIPs[n.name] = i+1, n.address
	}
	usage := func(h *hostSpec, id, typ, node string) proxmox.Resource {
		r := proxmox.Resource{ID: id, Type: typ, Node: node, Name: h.name, Status: "online"}
		if typ != "node" {
			r.Status = "running"
		}
		pr := h.metrics
		hg := p.hosts[h.name]
		s := hg.signals(sc, t)
		r.MaxCPU, r.MaxMem, r.MaxDisk = pr.cores, pr.memGiB*(1<<30), pr.diskGiB*(1<<30)
		if sc.HostDown(h.name, t) {
			if typ == "node" {
				r.Status = "offline"
			} else {
				r.Status = "stopped"
			}
			return r
		}
		r.CPU, r.Mem, r.Disk, r.Uptime = s.u, r.MaxMem*s.mem, r.MaxDisk*s.root, s.uptime.Seconds()
		if typ != "node" {
			g := p.totals[id]
			if g == nil {
				g = &guestTotals{}
				p.totals[id] = g
				up := s.uptime.Seconds() * 0.6 // it has been up for a while: its totals already hold that time
				g.netIn, g.netOut, g.read, g.written = s.rx*up, s.tx*up, s.rd*up, s.wr*up
			}
			g.netIn += s.rx * dt
			g.netOut += s.tx * dt
			g.read += s.rd * dt
			g.written += s.wr * dt
			r.NetIn, r.NetOut, r.DiskRead, r.DiskWrite = g.netIn, g.netOut, g.read, g.written
		}
		return r
	}
	for _, n := range nodes {
		snap.Nodes = append(snap.Nodes, usage(n, n.pve.id, "node", n.name))
	}
	slow := &proxmox.Slow{At: t, OnBoot: map[string]bool{}, Addresses: map[string]string{}, LastBackup: map[int]time.Time{},
		NotBackedUp: map[string]bool{}}
	backup := t.Truncate(24 * time.Hour).Add(2*time.Hour + 30*time.Minute)
	if backup.After(t) {
		backup = backup.Add(-24 * time.Hour)
	}
	for _, g := range guests {
		typ := strings.SplitN(g.pve.id, "/", 2)[0]
		r := usage(g, g.pve.id, typ, g.pve.node)
		r.VMID = g.pve.vmid
		snap.Guests = append(snap.Guests, r)
		slow.OnBoot[g.pve.id], slow.Addresses[g.pve.id] = true, g.address
		if g.pve.notBackedUp {
			slow.NotBackedUp[g.pve.id] = true
		} else {
			slow.LastBackup[g.pve.vmid] = backup
		}
	}
	snap.Slow = slow
	for _, n := range nodes {
		for _, st := range []struct {
			name, typ, content string
			size, used         float64
		}{
			{"local", "dir", "backup,iso,vztmpl", 100, 0.31},
			{"local-zfs", "zfspool", "images,rootdir", 400, 0.48 + 0.0007*t.Sub(sc.Start).Hours()/24},
		} {
			snap.Storages = append(snap.Storages, proxmox.Resource{ID: "storage/" + n.name + "/" + st.name, Type: "storage", Node: n.name,
				Status: "available", Storage: st.name, Content: st.content, PluginType: st.typ,
				MaxDisk: st.size * (1 << 30), Disk: st.size * (1 << 30) * min(st.used, 0.9)})
		}
	}
	return snap
}

// coolSnapshot is the Coolify instance as its reader would read it at t.
func (p *pveGen) coolSnapshot(t time.Time) *coolify.Snapshot {
	sc := p.sc
	snap := &coolify.Snapshot{At: t, Version: "v4.0.0-beta.420"}
	yes := true
	for i := range sc.hosts {
		h := &sc.hosts[i]
		if h.cool == nil {
			continue
		}
		if strings.HasPrefix(h.cool.id, "server/") {
			reach := !sc.HostDown(h.name, t)
			snap.Servers = append(snap.Servers, coolify.Server{UUID: strings.TrimPrefix(h.cool.id, "server/"), Name: h.cool.name,
				IP: h.address, CoolifyHost: true, Reachable: &reach, Usable: &yes})
			continue
		}
		r := coolify.Resource{UUID: strings.TrimPrefix(h.cool.id, "application/"), Name: h.cool.name, Kind: coolify.KindApplication,
			ServerUUID: coolServer, LastOnline: t}
		if sc.Down(h.name, "ping", t) {
			r.Status, r.State = "exited", "exited"
		} else {
			r.Status = "running:healthy"
			r.State, r.Health = coolify.ParseStatus(r.Status)
		}
		snap.Resources = append(snap.Resources, r)
	}
	return snap
}

// sample is a series' labels and value, whichever reader made it.
type sample struct {
	labels []string
	v      float64
}

// series turns the snapshots into the series the real readers write: the cluster's and the instance's.
func (p *pveGen) series(t time.Time, dt float64, hostOf func(cluster, id string) string) (pve, cool []sample) {
	snap := p.pveSnapshot(t, dt)
	for _, s := range snap.Series(clusterName, func(id string) string { return hostOf(clusterName, id) }) {
		pve = append(pve, sample{s.Labels, s.Value})
	}
	csnap := p.coolSnapshot(t)
	for _, s := range csnap.Series(coolifyName, func(id string) string { return hostOf(coolifyName, id) }) {
		cool = append(cool, sample{s.Labels, s.Value})
	}
	return pve, cool
}

// writeSamples appends the samples. With refs, the series are known by position (the cluster's
// are always the same, in the same order) and their labels are built once; without, every sample
// carries its labels (the instance's count of resources by state comes in any order).
func writeSamples(app tsstore.Appender, ms int64, refs *[]uint64, samples []sample) (int, error) {
	if refs != nil && len(*refs) != len(samples) {
		*refs = make([]uint64, len(samples))
	}
	for i, s := range samples {
		var ref uint64
		var l tsstore.LabelSet
		if refs == nil || (*refs)[i] == 0 {
			l = tsstore.Labels(s.labels...)
		} else {
			ref = (*refs)[i]
		}
		ref, err := app.Append(ref, l, ms, s.v)
		if err != nil {
			return i, fmt.Errorf("demo: append %s: %w", s.labels[1], err)
		}
		if refs != nil {
			(*refs)[i] = ref
		}
	}
	return len(samples), nil
}

// hostOfMember names the host of a member from the scenario: what the inventory's links say once
// the members are synced.
func (sc *Scenario) hostOfMember(_, id string) string {
	for i := range sc.hosts {
		h := &sc.hosts[i]
		if h.pve != nil && h.pve.id == id || h.cool != nil && h.cool.id == id {
			return h.name
		}
	}
	return ""
}

// emit writes the history's samples of the readers at t (the seed; a running demo uses RunReaders).
func (p *pveGen) emit(app tsstore.Appender, t time.Time) (int, error) {
	dt := 60.0
	if !p.last.IsZero() {
		dt = t.Sub(p.last).Seconds()
	}
	p.last = t
	pve, cool := p.series(t, dt, p.sc.hostOfMember)
	ms := t.UnixMilli()
	n, err := writeSamples(app, ms, &p.pveRefs, pve)
	if err != nil {
		return n, err
	}
	m, err := writeSamples(app, ms, nil, cool)
	return n + m, err
}

// ReaderHooks are what the demo needs of the server to do what the readers do: the sync functions
// the real readers call, which keep the inventory in step and report the state of members no
// ping decides, and the engine's report of whether each API answers.
type ReaderHooks struct {
	PVESync    func(ctx context.Context, cluster string, s *proxmox.Snapshot) error
	PVEHostOf  func(cluster, id string) string
	CoolSync   func(ctx context.Context, instance string, s *coolify.Snapshot) error
	CoolHostOf func(instance, id string) string
	Report     func(key string, failing bool, reason string, at time.Time)
}

// RunReaders does, until ctx ends, what the readers of the cluster and of the Coolify instance do
// every ReadEvery: sync the inventory with what they read, write its series, and say that the API
// answers. The readers' HTTP clients never run in a demo, so nothing leaves the machine; what they
// would read is made by the scenario. It first fills in the time since the history ended.
func (d *Demo) RunReaders(ctx context.Context, w Writer, clk clock.Clock, h ReaderHooks, log *slog.Logger) {
	p := d.gen.pve
	write := func(at time.Time, sync bool) {
		dt := ReadEvery.Seconds()
		if !p.last.IsZero() {
			dt = at.Sub(p.last).Seconds()
		}
		p.last = at
		if sync {
			if err := h.PVESync(ctx, clusterName, p.pveSnapshot(at, 0)); err != nil && ctx.Err() == nil {
				log.Warn("demo: syncing the cluster failed", "err", err)
			}
			if err := h.CoolSync(ctx, coolifyName, p.coolSnapshot(at)); err != nil && ctx.Err() == nil {
				log.Warn("demo: syncing the Coolify instance failed", "err", err)
			}
		}
		pve, cool := p.series(at, dt, func(cluster, id string) string {
			if cluster == clusterName {
				return h.PVEHostOf(cluster, id)
			}
			return h.CoolHostOf(cluster, id)
		})
		app := w.Appender(ctx)
		ms := at.UnixMilli()
		_, err := writeSamples(app, ms, &p.pveRefs, pve)
		if err == nil {
			_, err = writeSamples(app, ms, nil, cool)
		}
		if err != nil {
			_ = app.Rollback()
			log.Warn("demo: writing the readers' series failed", "err", err)
			return
		}
		if err := app.Commit(); err != nil {
			log.Warn("demo: writing the readers' series failed", "err", err)
			return
		}
		if sync && h.Report != nil {
			h.Report("proxmox:"+clusterName, false, "", at)
			h.Report("coolify:"+coolifyName, false, "", at)
		}
	}
	now := clk.Now().Truncate(time.Second)
	if gap := now.Sub(p.last); gap > ReadEvery && gap <= maxCatchUp {
		for t := p.last.Add(ReadEvery); t.Before(now); t = t.Add(ReadEvery) {
			write(t, false)
		}
	}
	tick := clk.NewTicker(ReadEvery)
	defer tick.Stop()
	for {
		write(clk.Now().Truncate(time.Second), true)
		select {
		case <-ctx.Done():
			return
		case <-tick.C():
		}
	}
}
