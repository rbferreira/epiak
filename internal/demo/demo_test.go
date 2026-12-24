// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package demo

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/cause"
	"github.com/rbferreira/epiak/internal/chartevents"
	"github.com/rbferreira/epiak/internal/checks"
	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/containers"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/discovery"
	"github.com/rbferreira/epiak/internal/forecast"
	"github.com/rbferreira/epiak/internal/hostservices"
	"github.com/rbferreira/epiak/internal/i18n"
	"github.com/rbferreira/epiak/internal/incident"
	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/knowledge"
	"github.com/rbferreira/epiak/internal/portwatch"
	"github.com/rbferreira/epiak/internal/query"
	"github.com/rbferreira/epiak/internal/secrets"
	"github.com/rbferreira/epiak/internal/sla"
	"github.com/rbferreira/epiak/internal/statuspages"
	tsstore "github.com/rbferreira/epiak/internal/store"
	"github.com/rbferreira/epiak/locales"
)

// recorder is an appender that keeps what it is given, to compare two runs.
type recorder struct{ rows []string }

func (r *recorder) Append(_ uint64, l tsstore.LabelSet, t int64, v float64) (uint64, error) {
	r.rows = append(r.rows, fmt.Sprintf("%s %d %.9g", l.String(), t, v))
	return 0, nil
}
func (r *recorder) Commit() error   { return nil }
func (r *recorder) Rollback() error { return nil }

func emitHour(t *testing.T, sc *Scenario, from time.Time) []string {
	t.Helper()
	g, rec := NewGen(sc), &recorder{}
	for at := from; at.Before(from.Add(time.Hour)); at = at.Add(time.Minute) {
		if _, err := g.Emit(rec, at, time.Minute, true); err != nil {
			t.Fatal(err)
		}
	}
	return rec.rows
}

func TestGenerationIsDeterministic(t *testing.T) {
	now := time.Date(2026, 11, 14, 12, 0, 0, 0, time.UTC)
	a, b := Build(now, 30*24*time.Hour), Build(now, 30*24*time.Hour)
	if !reflect.DeepEqual(a.outages, b.outages) || !reflect.DeepEqual(a.windows, b.windows) ||
		!reflect.DeepEqual(a.slows, b.slows) || !reflect.DeepEqual(a.surges, b.surges) {
		t.Fatal("two scenarios for the same moment differ")
	}
	from := now.Add(-26 * time.Hour)
	first, second := emitHour(t, a, from), emitHour(t, b, from)
	if len(first) == 0 || !reflect.DeepEqual(first, second) {
		t.Fatalf("the same hour of samples differs between runs (%d and %d samples)", len(first), len(second))
	}
	if other := Build(now.Add(24*time.Hour), 30*24*time.Hour); reflect.DeepEqual(a.outages, other.outages) {
		t.Error("a later moment gave the same outages: the scenario ignores the clock")
	}
}

func TestScenarioIsConsistent(t *testing.T) {
	now := time.Date(2026, 11, 14, 12, 0, 0, 0, time.UTC)
	sc := Build(now, 90*24*time.Hour)
	if !sc.Down("git1", "http", now) || sc.Down("web1", "http", now) {
		t.Error("only git1/http is down now")
	}
	var long *outage
	for i := range sc.outages {
		if o := &sc.outages[i]; o.host == "pve1" && o.check == "" && o.incident {
			long = o
		}
	}
	if long == nil {
		t.Fatal("no long outage of the hypervisor")
	}
	mid := long.from.Add(time.Hour)
	for _, host := range []string{"pve1", "dns1", "web1", "db1", "proxy1"} {
		if !sc.HostDown(host, mid) || !sc.Down(host, "ping", mid) {
			t.Errorf("%s is up while the hypervisor is out", host)
		}
	}
	if sc.HostDown("nas1", mid) || sc.HostDown("media1", mid) || sc.HostDown("git1", mid) || sc.HostDown("pve2", mid) || sc.HostDown("offsite1", mid) {
		t.Error("hosts that do not run on the hypervisor went down with it")
	}
	if !sc.Boot("web1", long.to.Add(time.Minute)).Equal(long.to) {
		t.Error("a guest did not start again when the hypervisor did")
	}
	for _, h := range sc.hosts {
		if h.metrics != nil && h.metrics.cores <= 0 {
			t.Errorf("%s has a profile without cores", h.name)
		}
		for _, d := range h.deps {
			if sc.subtree[d][h.name] != true {
				t.Errorf("%s is not under %s", h.name, d)
			}
		}
	}
}

func TestScheduleEndsAtNowAndNeverRepeats(t *testing.T) {
	now := time.Date(2026, 11, 14, 12, 0, 0, 0, time.UTC)
	for _, span := range []time.Duration{2 * time.Hour, 48 * time.Hour, 90 * 24 * time.Hour} {
		got := schedule(now.Add(-span), now)
		if len(got) == 0 || !got[len(got)-1].Equal(now) {
			t.Fatalf("span %s: does not end at now", span)
		}
		for i := 1; i < len(got); i++ {
			if !got[i].After(got[i-1]) {
				t.Fatalf("span %s: %s is not after %s", span, got[i], got[i-1])
			}
		}
		if !got[0].After(now.Add(-span)) {
			t.Errorf("span %s: starts at or before the start", span)
		}
	}
}

func TestProberAnswersFromTheScenario(t *testing.T) {
	now := time.Date(2026, 11, 14, 12, 0, 0, 0, time.UTC)
	d := &Demo{Scenario: Build(now, 30*24*time.Hour)}
	run := func(host, name, typ string) (up bool, reason string, lat time.Duration) {
		p, err := d.Prober()(inventory.Check{Host: host, Name: name, Type: typ}, "", func() time.Time { return now })
		if err != nil {
			t.Fatal(err)
		}
		r := p.Run(context.Background())
		return r.Up, r.Reason, r.Latency
	}
	if up, reason, _ := run("git1", "http", inventory.TypeHTTP); up || reason != "@http_status|503|200-299" {
		t.Errorf("git1/http: up %v, reason %q", up, reason)
	}
	if up, _, lat := run("web1", "http", inventory.TypeHTTP); !up || lat <= 0 {
		t.Errorf("web1/http: up %v, latency %s", up, lat)
	}
	p, _ := d.Prober()(inventory.Check{Host: "proxy1", Name: "cert", Type: inventory.TypeTLS}, "", func() time.Time { return now })
	if r := p.Run(context.Background()); !r.Up || !r.NotAfter.After(now.AddDate(0, 0, 25)) || r.NoticeDue {
		t.Errorf("proxy1/cert: %+v", r)
	}
}

// open reopens what Seed wrote the way the server does.
func open(t *testing.T, dir string) (*db.DB, *tsstore.Store, *query.Engine) {
	t.Helper()
	ctx := context.Background()
	database, err := db.Open(ctx, filepath.Join(dir, "epiak.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	series, err := tsstore.Open(tsstore.Config{RawDir: filepath.Join(dir, "tsdb"), ArchiveDir: filepath.Join(dir, "rollups")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = series.Close() })
	limits := func(context.Context) (query.Limits, error) {
		return query.Limits{Timeout: time.Minute, MaxSamples: 100_000_000, Concurrency: 4}, nil
	}
	return database, series, query.New(series.Queryable(), limits, slog.New(slog.DiscardHandler))
}

func TestSeedWritesWhatTheQueryLayerAndAvailabilityRead(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	now := time.Now().UTC().Truncate(time.Minute)
	span := 48 * time.Hour
	d, err := Seed(ctx, Options{DataDir: dir, Now: now, Span: span})
	if err != nil {
		t.Fatal(err)
	}
	if d.Stats.Hosts != len(d.Scenario.hosts) || d.Stats.Samples == 0 || d.Stats.Incidents < 12 {
		t.Errorf("stats: %+v", d.Stats)
	}
	database, series, engine := open(t, dir)

	withMetrics := 0
	for _, h := range d.Scenario.hosts {
		if h.metrics != nil && !h.metrics.windows && !h.metrics.pveOnly { // a Windows machine has no node_boot_time_seconds
			withMetrics++
		}
	}
	got, err := engine.Vector(ctx, `count by (host) (node_boot_time_seconds)`, now)
	if err != nil || len(got) != withMetrics {
		t.Fatalf("hosts with metrics: %d (%v), want %d", len(got), err, withMetrics)
	}
	cpu, err := engine.Vector(ctx, `1 - avg by (host) (rate(node_cpu_seconds_total{host="web1",mode="idle"}[5m]))`, now.Add(-24*time.Hour))
	if err != nil || len(cpu) != 1 || cpu[0].Value <= 0 || cpu[0].Value >= 1 {
		t.Errorf("web1 CPU a day ago: %v %v", cpu, err)
	}
	temp, err := engine.Vector(ctx, `max by (host) (node_hwmon_temp_celsius{host="pve1"})`, now)
	if err != nil || len(temp) != 1 || temp[0].Value < 30 || temp[0].Value > 95 {
		t.Errorf("pve1 temperature: %v %v", temp, err)
	}
	if over := series.Overview(); over.RawOldest == nil || over.RawOldest.After(now.Add(-span).Add(time.Hour)) {
		t.Errorf("raw history starts at %v, want about %s", over.RawOldest, now.Add(-span))
	}

	subject := sla.Subject{Host: "web1", Check: "http", Key: fmt.Sprintf("check:%d", d.ids["web1/http"])}
	r, err := sla.Compute(ctx, engine, database, subject, now.Add(-span), now, false)
	if err != nil {
		t.Fatal(err)
	}
	// Down for the hypervisor's outage (4 h 20 min) and two short failures of its own (7 min); in
	// maintenance for its own deploy window (45 min) and the hypervisor's (2 h).
	near := func(name string, got, want float64) {
		t.Helper()
		if got < want-180 || got > want+180 {
			t.Errorf("%s: %.0f s, want about %.0f", name, got, want)
		}
	}
	near("down", r.DownS, 260*60+7*60)
	near("maintenance", r.MaintenanceS, 45*60+120*60)
	if r.Percent == nil || *r.Percent < 85 || *r.Percent > 95 {
		t.Errorf("availability %v", r.Percent)
	}
	if len(r.Incidents) != 3 {
		t.Errorf("web1/http is in %d incidents, want 3 (the hypervisor's and its two own)", len(r.Incidents))
	}

	// Open now: the git server's check, the sensor (flapping, so unstable), and the story of spec 094:
	// a new reachable port, an unhealthy container and an expected one that vanished.
	open, err := incident.List(ctx, database, incident.Filter{State: "open"})
	var names []string
	for _, o := range open {
		names = append(names, o.RootName+":"+o.State)
	}
	slices.Sort(names)
	if err != nil || !reflect.DeepEqual(names, []string{"@container|docker1|ddns-updater:open",
		"@linux_container_unhealthy|docker1|paperless-web-1:open", "@linux_port_exposed|docker1|tcp|8080:open", "git1/http:open", "sensor1:unstable"}) {
		t.Errorf("open incidents now: %v %v", names, err)
	}
	all, err := incident.List(ctx, database, incident.Filter{State: "all", Limit: 1000})
	if err != nil || len(all) != d.Stats.Incidents {
		t.Errorf("incidents in history: %d (%v), want %d", len(all), err, d.Stats.Incidents)
	}
}

func TestSeedKeepsLongHistoryInRollups(t *testing.T) {
	if testing.Short() {
		t.Skip("writes three weeks of samples")
	}
	ctx := context.Background()
	dir := t.TempDir()
	now := time.Now().UTC().Truncate(time.Minute)
	span := 21 * 24 * time.Hour
	d, err := Seed(ctx, Options{DataDir: dir, Now: now, Span: span})
	if err != nil {
		t.Fatal(err)
	}
	database, series, engine := open(t, dir)
	if levels := series.Overview().Levels; levels[0].Blocks == 0 {
		t.Errorf("no rollup of the oldest days: %+v", levels)
	}
	subject := sla.Subject{Host: "pve1", Check: "ping", Key: "host:pve1"}
	r, err := sla.Compute(ctx, engine, database, subject, now.Add(-span), now, false)
	if err != nil {
		t.Fatal(err)
	}
	if r.Percent == nil || *r.Percent >= 100 || r.MaintenanceS == 0 || r.DownS == 0 {
		t.Errorf("pve1 over three weeks: %+v", r)
	}
	if r.NoDataS > 3600 {
		t.Errorf("%.0f s of the period have no data", r.NoDataS)
	}
	_ = d
}

var (
	shared struct {
		d   *Demo
		dir string
		now time.Time
		err error
	}
	sharedOnce sync.Once
)

// TestMain removes the fortnight the showcase tests share.
func TestMain(m *testing.M) {
	code := m.Run()
	if shared.dir != "" {
		_ = os.RemoveAll(shared.dir)
	}
	os.Exit(code)
}

// showcase seeds a fortnight once, which is what the rules need to find a probable cause (a day of
// history before the hour that is looked at, and a week to compare it with), and opens it.
func showcase(t *testing.T) (*Demo, *db.DB, *inventory.Store, *query.Engine, time.Time) {
	t.Helper()
	if testing.Short() {
		t.Skip("writes two weeks of samples")
	}
	sharedOnce.Do(func() {
		shared.dir, shared.err = os.MkdirTemp("", "epiak-demo-test-")
		if shared.err != nil {
			return
		}
		shared.now = time.Now().UTC().Truncate(time.Minute)
		shared.d, shared.err = Seed(context.Background(), Options{DataDir: shared.dir, Now: shared.now, Span: 14 * 24 * time.Hour})
	})
	if shared.err != nil {
		t.Fatal(shared.err)
	}
	database, _, engine := open(t, shared.dir)
	sealer, err := secrets.LoadOrCreate(filepath.Join(shared.dir, "secret.key"))
	if err != nil {
		t.Fatal(err)
	}
	return shared.d, database, inventory.New(database, clock.NewFake(shared.now), sealer), engine, shared.now
}

func TestShowcaseClusterGuestsAndCoolify(t *testing.T) {
	ctx := context.Background()
	d, _, inv, engine, now := showcase(t)
	hosts, err := inv.ListHosts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	by := map[string]inventory.Host{}
	for _, h := range hosts {
		by[h.Name] = h
	}
	if len(hosts) != len(d.Scenario.hosts) {
		t.Errorf("%d hosts in the inventory, %d in the scenario", len(hosts), len(d.Scenario.hosts))
	}
	for _, n := range []string{"pve1", "pve2"} {
		if h := by[n]; h.Proxmox == nil || h.Proxmox.Cluster != "homelab" || h.Proxmox.ID != "node/"+n {
			t.Errorf("%s is not a node of the cluster: %+v", n, h.Proxmox)
		}
	}
	perNode := map[string]int{}
	for _, h := range hosts {
		if h.Proxmox != nil && !strings.HasPrefix(h.Proxmox.ID, "node/") {
			perNode[h.RunsOn]++
			if !slices.Contains(h.DependsOn, h.RunsOn) {
				t.Errorf("guest %s does not depend on its node %s", h.Name, h.RunsOn)
			}
		}
	}
	if perNode["pve1"] < 3 || perNode["pve2"] < 2 {
		t.Errorf("guests per node: %v", perNode)
	}
	if h := by["docker1"]; h.Coolify == nil || h.Proxmox == nil || h.Coolify.ID != "server/"+coolServer {
		t.Errorf("docker1 is a guest and Coolify's server: %+v %+v", h.Proxmox, h.Coolify)
	}
	apps := 0
	for _, h := range hosts {
		if h.Coolify != nil && strings.HasPrefix(h.Coolify.ID, "application/") {
			apps++
			if h.RunsOn != "docker1" || !h.Coolify.Created || h.HostCheck != nil {
				t.Errorf("application %s: runs on %q, created %v, host check %v", h.Name, h.RunsOn, h.Coolify.Created, h.HostCheck)
			}
		}
	}
	if apps != 3 {
		t.Errorf("%d Coolify applications, want 3", apps)
	}
	// What their readers write: the hypervisor's, Coolify's and the Windows machine's series.
	for q, want := range map[string]int{
		`pve_up{cluster="homelab",id=~"(node|lxc|qemu)/.*"}`:       9, // two nodes and seven guests
		`pve_cpu_usage_ratio{host="git1"}`:                         1,
		`coolify_up{coolify="apps"}`:                               4,
		`windows_memory_physical_total_bytes{host="win1"}`:         1,
		`last_over_time(epiak_check_download_bits_per_second[7h])`: 1,
		`node_hwmon_temp_celsius{host="pve2",sensor="temp1"}`:      2,
		`pve_not_backed_up_info{host="proxy1"}`:                    1,
		`pve_guest_last_backup_timestamp_seconds{host="db1"}`:      1,
	} {
		got, err := engine.Vector(ctx, q, now)
		if err != nil || len(got) != want {
			t.Errorf("%s: %d series (%v), want %d", q, len(got), err, want)
		}
	}
}

func TestShowcaseDiscovery(t *testing.T) {
	ctx := context.Background()
	_, database, _, _, now := showcase(t)
	st := &discovery.Store{DB: database, Clock: clock.NewFake(now)}
	devs, err := st.ListDevices(ctx, discovery.ShowAll)
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]int{}
	var unknownNew, monitored int
	for _, dv := range devs {
		if dv.Host != "" {
			monitored++
			continue
		}
		kinds[dv.Type]++
		if dv.Type == discovery.TypeUnknown && dv.New {
			unknownNew++
		}
	}
	if kinds[discovery.TypeAccessPoint] != 2 || kinds[discovery.TypePrinter] != 1 || unknownNew == 0 || monitored < 12 {
		t.Errorf("found devices not monitored: %v (%d unknown and new), %d monitored", kinds, unknownNew, monitored)
	}
	for _, dv := range devs {
		if dv.Address == "192.0.2.1" && (dv.Type != discovery.TypeRouter || dv.Host != "gateway") {
			t.Errorf("the gateway: %+v", dv)
		}
		if dv.Host == "" && dv.Type == discovery.TypeAccessPoint && len(dv.Suggestion.Checks) == 0 {
			t.Errorf("%s has no suggestion", dv.Address)
		}
	}
	ranges, err := st.ListRanges(ctx)
	if err != nil || len(ranges) != 1 || ranges[0].LastScanAt == nil || ranges[0].ScheduleEnabled {
		t.Errorf("ranges: %+v %v", ranges, err)
	}
}

func TestShowcaseCauseAndLastTime(t *testing.T) {
	ctx := context.Background()
	_, database, inv, _, _ := showcase(t)
	open, err := incident.List(ctx, database, incident.Filter{State: "open"})
	if err != nil {
		t.Fatal(err)
	}
	var git incident.Snapshot
	for _, o := range open {
		if o.RootName == "git1/http" {
			git = o
		}
	}
	if git.ID == 0 {
		t.Fatal("the open incident of git1/http is missing")
	}
	store := &cause.Store{DB: database, Clock: clock.NewFake(time.Now())}
	c, err := store.Get(ctx, git.ID)
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]int{}
	for _, cand := range c.Candidates {
		kinds[cand.Kind]++
	}
	if kinds[cause.Change] == 0 || kinds[cause.Metric] == 0 {
		t.Errorf("probable cause of the open incident: %v", kinds)
	}
	// A past one has its own: the media server failed minutes after the file server, whose share its
	// check depends on, refused. The rules name the dependency's incident (spec 097, review).
	all, err := incident.List(ctx, database, incident.Filter{State: "resolved", Limit: 1000})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, in := range all {
		if in.RootName != "media1/jellyfin" {
			continue
		}
		if pc, err := store.Get(ctx, in.ID); err == nil && len(pc.Candidates) > 0 && pc.Candidates[0].Kind == cause.Dependency &&
			pc.Candidates[0].Params["name"] == "nas1/smb" {
			found = true
		}
	}
	if !found {
		t.Error("no past incident has a probable cause")
	}
	// "Last time, this fixed it": the resolution written for the two earlier failures of the check.
	nodes, err := inv.Nodes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	r := &knowledge.Retriever{Store: &knowledge.Store{DB: database, Clock: clock.NewFake(time.Now())},
		Graph: func() []inventory.Node { return nodes }}
	res, err := r.ForIncident(ctx, git.ID)
	if err != nil || len(res.LastTime) != 1 {
		t.Errorf("last time: %v %v", res.LastTime, err)
	}
}

func TestShowcaseDraftsAreWrittenByTheDrafter(t *testing.T) {
	ctx := context.Background()
	_, database, inv, _, now := showcase(t)
	cat, err := i18n.Load(locales.FS)
	if err != nil {
		t.Fatal(err)
	}
	nodes, err := inv.Nodes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	k := &knowledge.Store{DB: database, Clock: clock.NewFake(now)}
	dr := &knowledge.Drafter{Store: k, Catalog: cat, Graph: func() []inventory.Node { return nodes }, Log: slog.New(slog.DiscardHandler),
		Threshold: func(context.Context) (time.Duration, error) { return 5 * time.Minute, nil }}
	if n, err := dr.Step(ctx); err != nil || n < 2 {
		t.Errorf("the drafter wrote %d drafts (%v), want at least 2", n, err)
	}
	drafts, _, err := k.List(ctx, knowledge.Filter{Status: knowledge.Draft})
	if err != nil || len(drafts) < 2 {
		t.Errorf("drafts to review: %d (%v)", len(drafts), err)
	}
}

func TestShowcaseMarksMaintenanceForecastAndPublishedViews(t *testing.T) {
	ctx := context.Background()
	d, database, inv, engine, now := showcase(t)
	windows := inventory.NewWindows(inv, func() *time.Location { return time.UTC })
	ws, err := windows.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var running, planned int
	for _, w := range ws {
		switch {
		case w.Active(now, time.UTC):
			running++
		case w.Kind == inventory.MaintOnce && w.StartsAt != nil && w.StartsAt.After(now), w.Kind == inventory.MaintWeekly:
			planned++
		}
	}
	if running == 0 || planned == 0 {
		t.Errorf("maintenance windows: %d running, %d planned", running, planned)
	}
	// What is drawn on the charts of a host: its incidents, its window, the changes made to it.
	col := chartevents.Collector{DB: database, Windows: windows}
	from := now.Add(-14 * 24 * time.Hour)
	kinds := func(object string) map[string]int {
		es, err := col.Collect(ctx, object, from, now, true)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]int{}
		for _, e := range es {
			out[e.Kind]++
		}
		return out
	}
	if k := kinds("host:dns1"); k[chartevents.IncidentOpened] == 0 || k[chartevents.IncidentResolved] == 0 {
		t.Errorf("events on dns1: %v", k)
	}
	if k := kinds("host:pve1"); k[chartevents.Maintenance] == 0 {
		t.Errorf("events on pve1: %v", k)
	}
	if k := kinds("host:git1"); k[chartevents.ConfigChange] == 0 {
		t.Errorf("events on git1: %v", k)
	}
	// The disk of docker1 is filling: the forecast, not the scenario, says when it is full.
	const expr = `100 * (1 - node_filesystem_avail_bytes{fstype!~"nfs.*|cifs|smb3?|9p|ceph|glusterfs"} / node_filesystem_size_bytes{fstype!~"nfs.*|cifs|smb3?|9p|ceph|glusterfs"})`
	f := &forecast.Forecaster{Query: engine, Clock: clock.NewFake(now), Log: slog.New(slog.DiscardHandler),
		Watches: func(context.Context) ([]forecast.Watch, error) {
			return []forecast.Watch{{Package: "linux", Name: "filesystem_used", Expr: expr, Limit: 90, Labels: []string{"mountpoint"}}}, nil
		}}
	f.Once(ctx)
	fs := f.List("")
	if len(fs) != 1 || fs[0].Host != "docker1" || fs[0].CrossesAt.Sub(now) > forecast.Horizon || fs[0].CrossesAt.Sub(now) < 24*time.Hour {
		t.Errorf("forecasts: %+v", fs)
	}
	// A page is published, with the services under their own names.
	pages, err := statuspages.New(database, clock.NewFake(now)).List(ctx)
	if err != nil || len(pages) != 1 || !pages[0].Open || len(pages[0].Entries) < 4 {
		t.Errorf("status pages: %+v %v", pages, err)
	}
	// The one agent is old and has not been heard from.
	var seen string
	if err := database.Read().QueryRowContext(ctx, `SELECT last_seen_at FROM agents`).Scan(&seen); err != nil {
		t.Fatal(err)
	}
	if at, _ := db.ParseTime(seen); now.Sub(at) < 7*24*time.Hour {
		t.Errorf("agent last seen %s", seen)
	}
	// The internet link has weeks of measurements, and one run below its plan.
	got, err := engine.Matrix(ctx, `epiak_check_download_bits_per_second{check="`+internetSpeed+`"}`, now.Add(-14*24*time.Hour), now, 5*time.Minute)
	if err != nil || len(got) != 1 {
		t.Fatalf("speed series: %d (%v)", len(got), err)
	}
	below, normal := 0, 0
	for _, v := range got[0].Values {
		if v < speedPlanDown*1e6*speedMinPct/100 {
			below++
		} else {
			normal++
		}
	}
	if normal < 40 || below == 0 {
		t.Errorf("speed measurements: %d near the plan, %d below it", normal, below)
	}
	_ = d
}

func TestScenarioShowcaseFacts(t *testing.T) {
	now := time.Date(2026, 11, 14, 12, 0, 0, 0, time.UTC)
	for _, span := range []time.Duration{30 * 24 * time.Hour, 90 * 24 * time.Hour, 365 * 24 * time.Hour} {
		sc := Build(now, span)
		nodes, guests := sc.pveMembers()
		if len(nodes) != 2 || len(guests) < 6 {
			t.Errorf("%d nodes and %d guests", len(nodes), len(guests))
		}
		// The disk that fills ends where the scenario says, whatever the length of the history.
		for i := range sc.hosts {
			h := &sc.hosts[i]
			if h.metrics == nil || h.metrics.diskEnd == 0 {
				continue
			}
			g := newHostGen(h, nil, time.Time{})
			if s := g.signals(sc, now); s.root < h.metrics.diskEnd-0.005 || s.root > h.metrics.diskEnd+0.005 {
				t.Errorf("span %s: %s is %.3f full now, want %.3f", span, h.name, s.root, h.metrics.diskEnd)
			}
		}
		if !sc.Maintenance("offsite1", now) {
			t.Errorf("span %s: no maintenance running now", span)
		}
		// Flapping: the sensor goes down and up again for as long as the demo runs.
		var ups, downs int
		for m := 0; m < 120; m++ {
			if sc.Down("sensor1", "ping", now.Add(time.Duration(m)*time.Minute)) {
				downs++
			} else {
				ups++
			}
		}
		if downs < 20 || ups < 60 {
			t.Errorf("span %s: sensor1 down %d and up %d of the next 120 minutes", span, downs, ups)
		}
		// The speed run that failed delivered less than 70% of the plan, and the others did not.
		slow := 0
		for at := sc.Start; at.Before(now); at = at.Add(speedEvery) {
			if sc.SpeedDown(at) < speedPlanDown*1e6*speedMinPct/100 {
				slow++
			}
		}
		if slow != 1 {
			t.Errorf("span %s: %d runs below the plan, want 1", span, slow)
		}
	}
}

// quietReporter is an incident engine that only listens.
type quietReporter struct{}

func (*quietReporter) Report(string, bool, string, time.Time) {}
func (*quietReporter) Excused(string, time.Time) bool         { return false }

func TestContainersHaveEveryViewAndTheirStory(t *testing.T) {
	ctx := context.Background()
	_, database, _, engine, now := showcase(t)
	store := &containers.Store{DB: database, Clock: clock.NewFake(now)}
	all, err := store.List(ctx, containers.Filter{})
	if err != nil {
		t.Fatal(err)
	}
	var attention, running, stopped int
	byName := map[string]containers.Container{}
	hosts := map[string]bool{}
	for _, c := range all {
		byName[c.Name], hosts[c.Host] = c, true
		switch {
		case c.Attention():
			attention++
		case containers.Running(c.State):
			running++
		default:
			stopped++
		}
	}
	if len(all) < 10 || len(all) > 14 || len(hosts) != 2 || attention < 2 || running < 8 || stopped < 1 {
		t.Fatalf("%d containers on %d hosts: %d need attention, %d running, %d stopped", len(all), len(hosts), attention, running, stopped)
	}
	if c := byName["paperless-web-1"]; c.Health != "unhealthy" {
		t.Errorf("paperless-web-1 health = %q", c.Health)
	}
	if c := byName["ddns-updater"]; !c.Expected || c.State != containers.StateGone {
		t.Errorf("ddns-updater: expected %v, state %s", c.Expected, c.State)
	}
	if c := byName["image-resizer"]; c.RestartCount != 4 {
		t.Errorf("image-resizer restarted %d times", c.RestartCount)
	}
	if c := byName[coolApps[0]]; c.Coolify == "" {
		t.Errorf("a Coolify application's container is not linked to its host: %+v", c)
	}
	// What happened is on the host's timeline, made by the sync and not written by hand.
	evs, err := store.Events(ctx, now.Add(-14*24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]bool{}
	for _, e := range evs {
		kinds[e.Kind+"/"+e.Container] = true
	}
	for _, want := range []string{containers.EventVanished + "/ddns-updater", containers.EventOOMKill + "/report-builder", containers.EventExited + "/image-resizer"} {
		if !kinds[want] {
			t.Errorf("no timeline entry %s (have %v)", want, kinds)
		}
	}
	// A container's charts have weeks of series.
	v, err := engine.Vector(ctx, `count_over_time(epiak_container_memory_working_set_bytes{host="docker1",container="postgres"}[7d])`, now)
	if err != nil || len(v) != 1 || v[0].Value < 1000 {
		t.Fatalf("postgres memory series: %v %v", v, err)
	}
	// The kill for memory is in the series, and the container is up again.
	v, err = engine.Vector(ctx, `max_over_time(epiak_container_oom_kills_total{container="report-builder"}[14d])`, now)
	if err != nil || len(v) != 1 || v[0].Value != 1 {
		t.Fatalf("report-builder oom kills: %v %v", v, err)
	}
}

func TestStoryIncidentsAreOpenAtStartWithTheEnginesKeys(t *testing.T) {
	ctx := context.Background()
	_, database, _, _, _ := showcase(t)
	rows, err := database.Read().QueryContext(ctx, `SELECT root, root_name, state FROM incidents WHERE root LIKE 'threshold:%' OR root LIKE 'container:%'`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	open, resolved := map[string]bool{}, 0
	for rows.Next() {
		var root, name, state string
		if err := rows.Scan(&root, &name, &state); err != nil {
			t.Fatal(err)
		}
		if state == "resolved" {
			resolved++
		} else {
			open[name] = true
		}
	}
	for _, want := range []string{"@linux_port_exposed|docker1|tcp|8080", "@linux_container_unhealthy|docker1|paperless-web-1",
		"@container|docker1|ddns-updater"} {
		if !open[want] {
			t.Errorf("no open incident %q (have %v)", want, open)
		}
	}
	if resolved != 2 {
		t.Errorf("%d resolved container incidents, want 2", resolved)
	}
	// The kill for memory is the probable cause of its incident.
	var found int
	err = database.Read().QueryRowContext(ctx, `SELECT COUNT(*) FROM incident_causes c JOIN incidents i ON i.id = c.incident_id
		WHERE i.root_name = '@linux_container_oom_killed|docker1|report-builder' AND c.candidates LIKE '%container_oom_kill%'`).Scan(&found)
	if err != nil || found != 1 {
		t.Errorf("the OOM incident's probable cause names the kill: %d %v", found, err)
	}
}

func TestPortsAndFirewallOfDocker1(t *testing.T) {
	ctx := context.Background()
	_, database, _, _, now := showcase(t)
	st := &portwatch.Store{DB: database, Clock: clock.NewFake(now)}
	v, err := st.Ports(ctx, "docker1")
	if err != nil || !v.HasReport {
		t.Fatalf("ports: %+v %v", v, err)
	}
	var fresh, accepted, loopback, baseline int
	for _, l := range v.Listeners {
		switch {
		case l.Accepted:
			accepted++
		case l.Scope == portwatch.ScopeLoopback:
			loopback++
		case l.New && l.Port == exposedPort:
			fresh++
		case l.Baseline:
			baseline++
		}
	}
	if fresh == 0 || accepted == 0 || loopback != 1 || baseline < 4 {
		t.Errorf("new %d, accepted %d, loopback %d, baseline %d", fresh, accepted, loopback, baseline)
	}
	active := 0
	for _, h := range []string{"docker1", "web1", "git1", "offsite1"} {
		fw, err := st.Firewall(ctx, h)
		if err != nil || fw == nil {
			t.Fatalf("firewall of %s: %v", h, err)
		}
		if fw.Active != nil && *fw.Active {
			active++
		}
	}
	if active != 2 {
		t.Errorf("%d firewalls active, want 2", active)
	}
	// The watcher's connect is answered by the demo: only what the host listens on for others.
	d := shared.d
	if !d.Dial(ctx, "192.0.2.27", exposedPort) || d.Dial(ctx, "192.0.2.27", 5432) || d.Dial(ctx, "192.0.2.27", 4444) {
		t.Error("the demo's dial does not follow the listeners")
	}
}

// Spec 118: the hosts with an agent list their services, one started by a timer, none failed.
func TestDemoHostsHaveServices(t *testing.T) {
	ctx := context.Background()
	_, database, _, _, now := showcase(t)
	st := &hostservices.Store{DB: database, Clock: clock.NewFake(now)}
	for _, h := range []string{"docker1", "web1", "git1", "offsite1"} {
		v, err := st.List(ctx, h)
		if err != nil || !v.HasReport || len(v.Services) < 5 {
			t.Fatalf("services of %s: %+v %v", h, v, err)
		}
		scheduled, failed := 0, 0
		for _, s := range v.Services {
			if s.Scheduled {
				scheduled++
			}
			if s.State == "failed" {
				failed++
			}
		}
		if scheduled != 1 || failed != 0 {
			t.Errorf("%s: %d scheduled, %d failed", h, scheduled, failed)
		}
	}
}

func TestAgentsReportWhatTheirMachinesWould(t *testing.T) {
	ctx := context.Background()
	_, _, _, engine, now := showcase(t)
	for _, name := range []string{"epiak_updates_pending", "epiak_reboot_required", "node_timex_sync_status", "epiak_system_source"} {
		v, err := engine.Vector(ctx, `count(`+name+`{host=~"docker1|web1|git1|offsite1"})`, now)
		if err != nil || len(v) != 1 || v[0].Value < 4 {
			t.Errorf("%s: %v %v", name, v, err)
		}
	}
	// No rule's window is crossed: nothing opens by itself.
	v, err := engine.Vector(ctx, `(time() - epiak_updates_security_since_timestamp_seconds) / 86400 > 7`, now)
	if err != nil || len(v) != 0 {
		t.Errorf("a security window is crossed: %v %v", v, err)
	}
	// The silent agent is nas1's; the others are heard.
	if a := shared.d.Scenario.agent("docker1"); a == nil || a.silent {
		t.Error("docker1's agent must report")
	}
}

func TestWebsiteRunsFromTwoVantages(t *testing.T) {
	ctx := context.Background()
	_, database, inv, engine, now := showcase(t)
	c, err := inv.GetCheck(ctx, shared.d.ids["web1/http"])
	if err != nil || !c.FromServer() || len(c.AgentVantages()) != 1 {
		t.Fatalf("vantages: %+v %v", c.Vantages, err)
	}
	// The agent's vantage failed, the server's did not, and the check kept its state.
	for vantage, wantDown := range map[string]bool{"offsite1": true, "server": false} {
		v, err := engine.Vector(ctx, `min_over_time(epiak_check_vantage_up{host="web1",check="http",vantage="`+vantage+`"}[7d])`, now)
		if err != nil || len(v) != 1 || (v[0].Value == 0) != wantDown {
			t.Errorf("vantage %s: %v %v", vantage, v, err)
		}
	}
	v, err := engine.Vector(ctx, `min_over_time(epiak_check_up{host="web1",check="http"}[2d])`, now)
	if err != nil || len(v) != 1 {
		t.Fatalf("check series: %v %v", v, err)
	}
	var raw string
	if err := database.Read().QueryRowContext(ctx, `SELECT probe_policy FROM agents a JOIN hosts h ON h.id = a.host_id WHERE h.name = 'offsite1'`).Scan(&raw); err != nil || !strings.Contains(raw, `"on"`) {
		t.Errorf("what offsite1's file allows: %q %v", raw, err)
	}
}

func TestEveryCheckHasAStateOnceTheDemoIsUp(t *testing.T) {
	ctx := context.Background()
	d, _, inv, _, _ := showcase(t)
	dir := t.TempDir()
	series, err := tsstore.Open(tsstore.Config{RawDir: filepath.Join(dir, "tsdb"), ArchiveDir: filepath.Join(dir, "rollups")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = series.Close() })
	sched := checks.New(inv, series, &quietReporter{}, clock.Real(), slog.New(slog.DiscardHandler),
		func(context.Context) time.Duration { return 10 * time.Second })
	sched.SetProber(d.Prober())
	sched.SetStartOffset(d.StartOffset)
	sched.SetProbes(d.ProbeSender())
	if err := sched.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(sched.Stop)
	time.Sleep(5 * time.Second)
	all, err := inv.Enabled(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var up, down int
	for _, c := range all {
		switch st := sched.Status(c.ID); st.State {
		case "up":
			up++
		case "down":
			down++
			if n := c.DisplayName(); n != "git1/http" && !strings.HasPrefix(n, "sensor1/") {
				t.Errorf("%s is down at start", n)
			}
		default:
			t.Errorf("%s has no state (%q) five seconds after the demo started", c.DisplayName(), st.State)
		}
	}
	if len(all) < 30 || up < len(all)-3 {
		t.Errorf("%d checks: %d up, %d down", len(all), up, down)
	}
}
