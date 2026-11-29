// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package demo

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"net/netip"
	"time"

	"github.com/rbferreira/epiak/internal/audit"
	"github.com/rbferreira/epiak/internal/cause"
	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/containers"
	"github.com/rbferreira/epiak/internal/coolify"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/discovery"
	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/netscan"
	"github.com/rbferreira/epiak/internal/packages"
	"github.com/rbferreira/epiak/internal/proxmox"
	"github.com/rbferreira/epiak/internal/query"
	"github.com/rbferreira/epiak/internal/secrets"
	"github.com/rbferreira/epiak/internal/statuspages"
	tsstore "github.com/rbferreira/epiak/internal/store"
)

// placeholderToken is the API token the demo's cluster and instance carry. Their readers never run
// in a demo, so nothing ever sends it anywhere.
const placeholderToken = "00000000-0000-4000-8000-000000000000"

// seedReaders stores the Proxmox cluster and the Coolify instance as the settings screens do, and
// brings the inventory in step with what their readers would read: the same sync the readers call,
// so the nodes and guests are linked, depend on what they run on, and the instance's applications
// become hosts. The hosts the demo already made are adopted, as they would be on a real install.
func (d *Demo) seedReaders(ctx context.Context, database *db.DB, inv *inventory.Store, sealer *secrets.Sealer) error {
	sc := d.Scenario
	clk := clock.NewFake(sc.Start.Add(-24 * time.Hour))
	if _, err := proxmox.NewStore(database, clk, sealer).Create(ctx, proxmox.ClusterConfig{Name: clusterName, URL: "https://192.0.2.10:8006",
		TokenID: "epiak@pve!demo", IntervalS: 60, Enabled: true}, placeholderToken); err != nil {
		return fmt.Errorf("demo: cluster: %w", err)
	}
	if _, err := coolify.NewStore(database, clk, sealer).Create(ctx, coolify.InstanceConfig{Name: coolifyName, URL: "https://coolify.example.test",
		IntervalS: 60, Enabled: true}, placeholderToken); err != nil {
		return fmt.Errorf("demo: Coolify instance: %w", err)
	}
	probe := newPVEGen(sc) // not the generator whose totals the history carries on
	probe.attach(d.gen.hosts)
	if _, err := inv.SyncProxmox(ctx, clusterName, inventory.ProxmoxMembers(probe.pveSnapshot(sc.Now, 0))); err != nil {
		return fmt.Errorf("demo: syncing the cluster: %w", err)
	}
	if _, err := inv.SyncCoolify(ctx, coolifyName, inventory.CoolifyMembers(probe.coolSnapshot(sc.Now))); err != nil {
		return fmt.Errorf("demo: syncing the Coolify instance: %w", err)
	}
	for _, h := range sc.hosts {
		if !h.noPing {
			continue
		}
		made, err := inv.GetHost(ctx, h.name)
		if err != nil {
			return fmt.Errorf("demo: application %s: %w", h.name, err)
		}
		made.Labels = h.labels
		if _, err := inv.UpdateHost(ctx, made); err != nil {
			return fmt.Errorf("demo: labels of %s: %w", h.name, err)
		}
		d.Stats.Hosts++
		for _, c := range h.checks {
			ck, err := inv.CreateCheck(ctx, inventory.Check{Host: h.name, Name: c.name, Type: c.typ, Params: c.params, IntervalS: 60,
				ConfirmS: inventory.DefaultConfirmS, Severity: c.severity, Flapping: true, MicroOutages: true, Reminders: true, Enabled: true}, "")
			if err != nil {
				return fmt.Errorf("demo: check %s/%s: %w", h.name, c.name, err)
			}
			d.ids[h.name+"/"+c.name] = ck.ID
			d.Stats.Checks++
		}
	}
	return nil
}

// device is something the scan of the demo network found.
type device struct {
	last  byte // the last byte of the address in 192.0.2.0/24
	names []string
	ports []int
	ping  bool
}

// devices is what the network holds: the machines the demo monitors, found by the scan, and what
// it does not monitor yet.
func devices() []device {
	return []device{
		{last: 1, names: []string{"gateway.example.test"}, ports: []int{53, 80, 443}, ping: true},
		{last: 5, names: []string{"ap-living.example.test"}, ports: []int{22, 443}, ping: true},
		{last: 6, names: []string{"ap-office.example.test"}, ports: []int{22, 443}, ping: true},
		{last: 10, names: []string{"pve1.example.test"}, ports: []int{22, 8006}, ping: true},
		{last: 11, names: []string{"nas1.example.test"}, ports: []int{22, 445, 5001}, ping: true},
		{last: 12, names: []string{"pve2.example.test"}, ports: []int{22, 8006}, ping: true},
		{last: 15, names: []string{"tv-livingroom.example.test"}, ports: []int{8008, 8009}, ping: true},
		{last: 21, names: []string{"dns1.example.test"}, ports: []int{22, 53}, ping: true},
		{last: 22, names: []string{"proxy1.example.test"}, ports: []int{22, 80, 443}, ping: true},
		{last: 23, names: []string{"web1.example.test"}, ports: []int{22, 443}, ping: true},
		{last: 24, names: []string{"db1.example.test"}, ports: []int{22, 5432}, ping: true},
		{last: 25, names: []string{"git1.example.test"}, ports: []int{22, 443}, ping: true},
		{last: 26, names: []string{"media1.example.test"}, ports: []int{22, 8096}, ping: true},
		{last: 27, names: []string{"docker1.example.test"}, ports: []int{22, 8000}, ping: true},
		{last: 40, names: []string{"win1.example.test"}, ports: []int{135, 445, 3389}, ping: true},
		{last: 50, names: []string{"printer-office.example.test"}, ports: []int{80, 443, 515, 631, 9100}, ping: true},
		{last: 61, names: []string{"iphone-ana.example.test"}, ping: true},
		{last: 73, ping: true},
		{last: 88, ports: []int{80}, ping: true}, // seen for the first time by the last scan
	}
}

// seedDiscovery registers the range the demo network is, with two scans of it: the first found the
// machines, the last one found one more. Devices are written by the store's Upsert, as a scan
// writes them; nothing is invented that a scan could not have found, and the registry of vendors,
// which is not part of the binary, stays out of it.
func (d *Demo) seedDiscovery(ctx context.Context, database *db.DB) error {
	sc := d.Scenario
	clk := clock.NewFake(sc.Now.Add(-26 * time.Hour))
	st := &discovery.Store{DB: database, Clock: clk}
	r, err := st.CreateRange(ctx, discovery.Range{Name: "Home network", CIDR: "192.0.2.0/24", IntervalS: discovery.DefaultIntervalS, ScanFrom: "server"})
	if err != nil {
		return fmt.Errorf("demo: discovery range: %w", err)
	}
	found := func(skip byte) []netscan.Found {
		var out []netscan.Found
		for _, dv := range devices() {
			if dv.last == skip {
				continue
			}
			out = append(out, netscan.Found{Address: netip.AddrFrom4([4]byte{192, 0, 2, dv.last}), Names: dv.names,
				MAC: fmt.Sprintf("00:00:5e:00:53:%02x", dv.last), Ports: dv.ports, Pingable: dv.ping})
		}
		return out
	}
	if _, err := st.Upsert(ctx, r.ID, found(88)); err != nil {
		return fmt.Errorf("demo: first scan: %w", err)
	}
	if err := st.RecordScan(ctx, r.ID, clk.Now(), 18, 41*time.Second, ""); err != nil {
		return err
	}
	clk = clock.NewFake(sc.Now.Add(-2 * time.Hour))
	st.Clock = clk
	if _, err := st.Upsert(ctx, r.ID, found(0)); err != nil {
		return fmt.Errorf("demo: last scan: %w", err)
	}
	// Someone has looked at the list since the first scan: what is highlighted as new is what they
	// have not opened, the device the last scan found and one that was never identified.
	devs, err := st.ListDevices(ctx, discovery.ShowAll)
	if err != nil {
		return err
	}
	for _, dv := range devs {
		if dv.New && dv.Address != "192.0.2.88" && dv.Address != "192.0.2.73" {
			if err := st.MarkSeen(ctx, dv.ID); err != nil {
				return err
			}
		}
	}
	return st.RecordScan(ctx, r.ID, clk.Now(), 19, 44*time.Second, "")
}

// seedAudit writes what people changed: the entries the probable cause of an incident finds when
// it looks at what happened shortly before, and the marks the charts of a host show.
func (d *Demo) seedAudit(ctx context.Context, database *db.DB) error {
	sc := d.Scenario
	type change struct {
		at     time.Time
		action string
		object string
		detail map[string]any
	}
	var gitOpen, dbFrom time.Time
	for _, o := range sc.outages {
		switch {
		case o.host == "git1" && o.check == "http" && o.to.After(sc.Now):
			gitOpen = o.from
		case o.host == "db1" && o.check == "postgres":
			dbFrom = o.from
		}
	}
	back := func(frac float64) time.Time { return sc.Now.Add(-time.Duration(float64(sc.Now.Sub(sc.Start)) * frac)) }
	changes := []change{
		{gitOpen.Add(-24 * time.Minute), "check.update", fmt.Sprintf("check:%d", d.ids["git1/http"]), map[string]any{"fields": []string{"timeout_s"}}},
		{dbFrom.Add(-33 * time.Minute), "host.update", "host:db1", map[string]any{"fields": []string{"labels"}}},
		{back(0.90), "host.create", "host:win1", nil},
		{back(0.62), "check.update", fmt.Sprintf("check:%d", d.ids["web1/http"]), map[string]any{"fields": []string{"expected_status"}}},
		{back(0.50), "host.update", "host:web1", map[string]any{"fields": []string{"depends_on"}}},
		{back(0.28), "host.update", "host:nas1", map[string]any{"fields": []string{"labels"}}},
		{back(0.12), "check.update", fmt.Sprintf("check:%d", d.ids["media1/jellyfin"]), map[string]any{"fields": []string{"interval_s"}}},
		{back(0.07), "host.update", "host:docker1", map[string]any{"fields": []string{"depends_on"}}},
		{back(0.05), "host.update", "host:git1", map[string]any{"fields": []string{"labels"}}},
		{back(0.03), "host.update", "host:pve2", map[string]any{"fields": []string{"address"}}},
	}
	for _, c := range changes {
		if c.at.Before(sc.Start) {
			continue
		}
		log := audit.New(database, clock.NewFake(c.at))
		if err := log.Record(ctx, audit.Entry{ActorKind: audit.ActorUser, ActorName: "admin", Action: c.action, Object: c.object,
			Detail: c.detail, Source: "web"}); err != nil {
			return fmt.Errorf("demo: audit: %w", err)
		}
	}
	return nil
}

// seedStatusPage publishes the page a customer would see: a few services under their own names.
func (d *Demo) seedStatusPage(ctx context.Context, database *db.DB) error {
	id := func(k string) string { return fmt.Sprint(d.ids[k]) }
	_, _, err := statuspages.New(database, clock.NewFake(d.Scenario.Now.Add(-9*24*time.Hour))).Create(ctx, statuspages.Input{
		Name: statusPageName, Open: true, Entries: []statuspages.Entry{
			{Kind: statuspages.KindCheck, Ref: id("web1/http"), DisplayName: "Website"},
			{Kind: statuspages.KindCheck, Ref: id("git1/http"), DisplayName: "Code hosting"},
			{Kind: statuspages.KindCheck, Ref: id("media1/jellyfin"), DisplayName: "Media library"},
			{Kind: statuspages.KindCheck, Ref: id("blog/http"), DisplayName: "Blog"},
			{Kind: statuspages.KindHost, Ref: "dns1", DisplayName: "Name service"},
		}}, "admin", true)
	if err != nil {
		return fmt.Errorf("demo: status page: %w", err)
	}
	return nil
}

// placeDraftCursor puts the knowledge drafter's cursor just before the last two incidents that
// were long enough to be worth a draft, so the server's own drafter, which runs as soon as it
// starts, writes theirs: the queue of drafts to review is made by the engine, not by hand.
func (d *Demo) placeDraftCursor(ctx context.Context, database *db.DB) error {
	return database.Write(ctx, func(tx *sql.Tx) error {
		var at string
		err := tx.QueryRowContext(ctx, `SELECT resolved_at FROM (SELECT resolved_at FROM incidents WHERE resolution = 'recovered'
			AND root NOT LIKE '%/blips' AND (julianday(resolved_at) - julianday(opened_at)) * 86400 >= 300
			AND root LIKE 'check:%' ORDER BY resolved_at DESC LIMIT 2) ORDER BY resolved_at LIMIT 1`).Scan(&at)
		if err != nil {
			return fmt.Errorf("demo: the incidents to draft: %w", err)
		}
		t, err := db.ParseTime(at)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE knowledge_cursor SET resolved_at = ?, incident_id = 0 WHERE id = 1`, db.FormatTime(t.Add(-time.Second)))
		return err
	})
}

// seedCauses finds the probable cause of each incident of the history with the rules the server
// uses when one opens, over the database and the series just written, and stores it as the server
// does. The incident that is open now has its cause, so does the past one.
func (d *Demo) seedCauses(ctx context.Context, database *db.DB, inv *inventory.Store, series *tsstore.Store, log *slog.Logger) error {
	limits := func(context.Context) (query.Limits, error) {
		return query.Limits{Timeout: time.Minute, MaxSamples: 50_000_000, Concurrency: 4}, nil
	}
	engine := query.New(series.Queryable(), limits, log)
	pkgs, err := packages.Load(query.Parse)
	if err != nil {
		return err
	}
	nodes, err := inv.Nodes(ctx)
	if err != nil {
		return err
	}
	engine2, err := (&containers.Store{DB: database, Clock: clock.NewFake(d.Scenario.Now)}).Nodes(ctx) // the containers are objects too
	if err != nil {
		return err
	}
	nodes = append(nodes, engine2...)
	finder := &cause.Finder{DB: database, Graph: func() []inventory.Node { return nodes }, Query: engine, Log: log,
		Charts: func(ctx context.Context, host string) []packages.Chart {
			h, err := inv.GetHost(ctx, host)
			if err != nil {
				return nil
			}
			id := ""
			if h.Proxmox != nil {
				id = h.Proxmox.ID
			}
			charts := pkgs.ChartsFor(h.Name, h.Package, h.Proxmox != nil, id)
			if h.Coolify != nil {
				charts = append(charts, pkgs.CoolifyCharts(h.Name, h.Coolify.ID)...)
			}
			return charts
		}}
	store := &cause.Store{DB: database, Clock: clock.NewFake(d.Scenario.Now)}
	rows, err := database.Read().QueryContext(ctx, `SELECT id, root, opened_at FROM incidents WHERE root NOT LIKE '%/blips' ORDER BY opened_at`)
	if err != nil {
		return err
	}
	var opens []cause.Opening
	for rows.Next() {
		var o cause.Opening
		var at string
		if err := rows.Scan(&o.ID, &o.Root, &at); err != nil {
			_ = rows.Close()
			return err
		}
		if o.OpenedAt, err = db.ParseTime(at); err != nil {
			_ = rows.Close()
			return err
		}
		opens = append(opens, o)
	}
	_ = rows.Close()
	for _, o := range opens {
		if root, ok := d.causeRoots[o.ID]; ok {
			o.Root = root
		}
		if err := store.Save(ctx, cause.Cause{IncidentID: o.ID, FoundAt: o.OpenedAt, Candidates: finder.Find(ctx, o)}); err != nil {
			return fmt.Errorf("demo: probable cause of incident %d: %w", o.ID, err)
		}
	}
	return nil
}
