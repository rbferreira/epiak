// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package demo

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/knowledge"
	"github.com/rbferreira/epiak/internal/packages"
	"github.com/rbferreira/epiak/internal/panels"
	"github.com/rbferreira/epiak/internal/secrets"
	"github.com/rbferreira/epiak/internal/settings"
	tsstore "github.com/rbferreira/epiak/internal/store"
)

// The history is written at the spacing the data would have on disk at each age (ADR-0003): a
// sample a minute for the last three days, where charts and the 5-minute rate window need it, and
// one every five minutes before. Epiak's own rollups then build the ladder from it, exactly as
// they do for data collected for months.
const (
	fineSpan   = 3 * 24 * time.Hour
	fineStep   = time.Minute
	coarseStep = 5 * time.Minute
	// commitEvery is how many instants go into one write transaction.
	commitEvery = 120
)

// Options say what to generate and where.
type Options struct {
	DataDir string
	Now     time.Time     // the end of the history
	Span    time.Duration // how far back it starts
	Log     *slog.Logger
}

// Stats describe what Seed wrote.
type Stats struct {
	Hosts, Checks, Incidents         int
	Containers                       int // the most listed on one host
	Samples                          int
	History, Settle, Rollups, Causes time.Duration
	Bytes                            int64
}

// Demo is a seeded data directory and what keeps it alive: the scenario, and the generator whose
// running totals carry on from the history's last sample.
type Demo struct {
	Scenario *Scenario
	Stats    Stats
	gen      *Gen
	ids      map[string]int64 // "host/check" → id of the check
	// causeRoots: the object the probable cause of a story incident is looked for on (spec 094).
	causeRoots map[int64]string
	// incidentIDs are the ids of the outages' incidents by "host/check", oldest first.
	incidentIDs map[string][]int64
}

// Seed creates the database, the inventory, the incidents and the metric history in o.DataDir,
// which must hold no database yet. It leaves everything closed, so the server can open it.
func Seed(ctx context.Context, o Options) (*Demo, error) {
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	if err := os.MkdirAll(o.DataDir, 0o700); err != nil {
		return nil, fmt.Errorf("demo: data directory: %w", err)
	}
	if _, err := os.Stat(filepath.Join(o.DataDir, "epiak.db")); err == nil {
		return nil, fmt.Errorf("demo: %s already holds an Epiak database; the demo needs an empty directory", o.DataDir)
	}
	sc := Build(o.Now, o.Span)
	sealer, err := secrets.LoadOrCreate(filepath.Join(o.DataDir, "secret.key"))
	if err != nil {
		return nil, err
	}
	database, err := db.Open(ctx, filepath.Join(o.DataDir, "epiak.db"))
	if err != nil {
		return nil, err
	}
	defer func() { _ = database.Close() }()
	d := &Demo{Scenario: sc, gen: NewGen(sc), ids: map[string]int64{}}
	setup := settings.New(database, clock.NewFake(sc.Start), sealer, filepath.Join(o.DataDir, "backups"))
	if err := d.seedInventory(ctx, database, sealer); err != nil {
		return nil, err
	}
	if err := d.seedSettings(ctx, setup); err != nil {
		return nil, err
	}
	incidentIDs, err := d.seedIncidents(ctx, database)
	if err != nil {
		return nil, err
	}
	d.incidentIDs = incidentIDs
	if err := d.seedWatchedFix(ctx, database, sealer, o.Log); err != nil {
		return nil, err
	}
	if err := d.seedPeople(ctx, database, incidentIDs); err != nil {
		return nil, err
	}
	for _, step := range []func(context.Context, *db.DB) error{d.seedDiscovery, d.seedAudit, d.seedStatusPage, d.seedAgents,
		func(ctx context.Context, database *db.DB) error { return d.seedContainers(ctx, database, o.Log) },
		func(ctx context.Context, database *db.DB) error { return d.seedPorts(ctx, database, o.Log) },
		d.seedServices, // spec 118
		d.seedStory, d.placeDraftCursor} {
		if err := step(ctx, database); err != nil {
			return nil, err
		}
	}
	inv := inventory.New(database, clock.NewFake(sc.Now), sealer)
	if err := d.seedVantages(ctx, inv); err != nil {
		return nil, err
	}
	if err := d.seedSeries(ctx, o, setup, database, inv); err != nil {
		return nil, err
	}
	if err := d.seedAnswer(ctx, database, inv, o.Log); err != nil { // after the causes, which the answer cites
		return nil, err
	}
	d.Stats.Bytes = dirSize(o.DataDir)
	return d, nil
}

func (d *Demo) seedSettings(ctx context.Context, store *settings.Store) error {
	s, err := store.Get(ctx)
	if err != nil {
		return err
	}
	s.Timezone = "UTC" // the weekly window and the daily curves are laid out in UTC
	s.BackupEnabled = false
	if _, err := store.Update(ctx, s); err != nil {
		return fmt.Errorf("demo: settings: %w", err)
	}
	return nil
}

func (d *Demo) seedInventory(ctx context.Context, database *db.DB, sealer *secrets.Sealer) error {
	sc := d.Scenario
	inv := inventory.New(database, clock.NewFake(sc.Start.Add(-24*time.Hour)), sealer)
	for _, h := range sc.hosts {
		if h.noPing { // the Coolify reader makes the hosts of its applications
			continue
		}
		if _, err := inv.CreateHost(ctx, inventory.Host{Name: h.name, Address: h.address, Labels: h.labels, DependsOn: h.deps}, true); err != nil {
			return fmt.Errorf("demo: host %s: %w", h.name, err)
		}
		d.Stats.Hosts++
		d.Stats.Checks++
		for _, c := range h.checks {
			var deps []string
			for _, dep := range c.deps {
				deps = append(deps, inventory.CheckDepRef(d.ids[dep]))
			}
			made, err := inv.CreateCheck(ctx, inventory.Check{Host: h.name, Name: c.name, Type: c.typ, Params: c.params, IntervalS: 60,
				ConfirmS: inventory.DefaultConfirmS, Severity: c.severity, Flapping: true, MicroOutages: true, Reminders: true, Enabled: true,
				DependsOn: deps}, "")
			if err != nil {
				return fmt.Errorf("demo: check %s/%s: %w", h.name, c.name, err)
			}
			d.ids[h.name+"/"+c.name] = made.ID
			d.Stats.Checks++
		}
		if h.metrics != nil && !h.metrics.pveOnly { // the metrics are written by the demo, so the package is chosen here
			pkg := packages.Linux
			if h.metrics.windows {
				pkg = packages.Windows
			}
			err := database.Write(ctx, func(tx *sql.Tx) error { return inv.SetPackageTx(ctx, tx, h.name, &pkg, false) })
			if err != nil {
				return fmt.Errorf("demo: package of %s: %w", h.name, err)
			}
		}
	}
	for _, c := range []inventory.LabelColor{
		{Key: "env", Value: "prod", Color: "blue"}, {Key: "env", Value: "lab", Color: "violet"},
		{Key: "site", Value: "offsite", Color: "teal"}, {Key: "role", Value: "hypervisor", Color: "indigo"},
		{Key: "role", Value: "storage", Color: "slate"}, {Key: "role", Value: "iot", Color: "#b5651d"},
	} {
		if err := inv.SetLabelColor(ctx, c); err != nil {
			return fmt.Errorf("demo: label colour: %w", err)
		}
	}
	windows := inventory.NewWindows(inv, func() *time.Location { return time.UTC })
	for _, w := range sc.windows {
		w.w.Object, w.w.CreatedBy = w.object, "admin"
		if _, err := windows.Create(ctx, w.w); err != nil {
			return fmt.Errorf("demo: maintenance window on %s: %w", w.object, err)
		}
	}
	if err := d.seedReaders(ctx, database, inv, sealer); err != nil {
		return err
	}
	for _, c := range sc.standalone { // the internet speed check belongs to no host
		made, err := inv.CreateCheck(ctx, inventory.Check{Name: c.name, Type: c.typ, Params: c.params, IntervalS: int64(speedEvery.Seconds()),
			ConfirmS: inventory.DefaultConfirmS, Severity: c.severity, Flapping: true, MicroOutages: true, Reminders: true, Enabled: true}, "")
		if err != nil {
			return fmt.Errorf("demo: check %s: %w", c.name, err)
		}
		d.ids["/"+c.name] = made.ID
		d.Stats.Checks++
	}
	return nil
}

// objects are what an outage of host takes down besides the host: what runs on it and the checks
// of all of them, as the key and the name the incident lists.
type object struct{ key, name string }

func (d *Demo) impacted(o *outage) []object {
	var out []object
	checksOf := func(host string) {
		h := d.hostSpec(host)
		for _, c := range h.checks {
			out = append(out, object{fmt.Sprintf("check:%d", d.ids[host+"/"+c.name]), host + "/" + c.name})
		}
	}
	if o.check != "" {
		return nil
	}
	checksOf(o.host)
	for _, h := range d.Scenario.hosts {
		if h.name != o.host && d.Scenario.subtree[o.host][h.name] {
			out = append(out, object{"host:" + h.name, h.name})
			checksOf(h.name)
		}
	}
	return out
}

func (d *Demo) hostSpec(name string) *hostSpec {
	for i := range d.Scenario.hosts {
		if d.Scenario.hosts[i].name == name {
			return &d.Scenario.hosts[i]
		}
	}
	return nil
}

// seedIncidents writes the history the engine would have written for the outages that opened an
// incident, and returns each incident's id by "host/check" ("host/" for a host).
func (d *Demo) seedIncidents(ctx context.Context, database *db.DB) (map[string][]int64, error) {
	sc := d.Scenario
	ids := map[string][]int64{}
	err := database.Write(ctx, func(tx *sql.Tx) error {
		for i := range sc.outages {
			o := &sc.outages[i]
			if !o.incident {
				continue
			}
			root, name := "host:"+o.host, o.host
			if o.check != "" {
				root, name = fmt.Sprintf("check:%d", d.ids[o.host+"/"+o.check]), o.host+"/"+o.check
				if o.host == "" {
					name = o.check
				}
			}
			opened := o.from.Add(inventory.DefaultConfirmS * time.Second)
			open := o.to.After(sc.Now)
			state := "resolved"
			if open {
				state = "open"
				if o.unstable {
					state = "unstable"
				}
			}
			if o.watched {
				state = "open" // until seedWatchedFix resolves it
			}
			res, err := tx.ExecContext(ctx, `INSERT INTO incidents (root, root_name, severity, state, reason, maintenance, notified,
				opened_at, changes) VALUES (?, ?, ?, ?, ?, 0, 0, ?, ?)`, root, name, o.severity, state, o.reason, db.FormatTime(opened), o.changes)
			if err != nil {
				return fmt.Errorf("demo: incident: %w", err)
			}
			id, _ := res.LastInsertId()
			ids[o.host+"/"+o.check] = append(ids[o.host+"/"+o.check], id)
			d.Stats.Incidents++
			event := func(at time.Time, kind string, detail map[string]any) error {
				b, _ := json.Marshal(detail)
				_, err := tx.ExecContext(ctx, `INSERT INTO incident_events (incident_id, at, kind, actor, detail) VALUES (?, ?, ?, '', ?)`,
					id, db.FormatTime(at), kind, string(b))
				return err
			}
			if err := event(opened, "opened", map[string]any{"reason": o.reason}); err != nil {
				return err
			}
			imps := d.impacted(o)
			for _, im := range imps {
				var recovered any
				if !open {
					recovered = db.FormatTime(o.to)
				}
				if _, err := tx.ExecContext(ctx, `INSERT INTO incident_impacts (incident_id, object, name, since, recovered_at) VALUES (?, ?, ?, ?, ?)`,
					id, im.key, im.name, db.FormatTime(opened), recovered); err != nil {
					return err
				}
				if err := event(opened, "impacted", map[string]any{"object": im.key}); err != nil {
					return err
				}
			}
			if o.watched { // resolved by seedWatchedFix, after its watch started
				continue
			}
			if open {
				if o.unstable { // flapping: it went unstable at the fourth change, and each one since is on its timeline
					for i := range o.changes {
						at := opened.Add(time.Duration(i/2)*o.every + time.Duration(i%2)*o.downFor)
						kind := "change"
						if i == 3 {
							kind = "unstable"
						}
						if err := event(at, kind, map[string]any{"failing": i%2 == 0}); err != nil {
							return err
						}
					}
				}
				continue
			}
			for _, im := range imps {
				if err := event(o.to, "impact_recovered", map[string]any{"object": im.key}); err != nil {
					return err
				}
			}
			if _, err := tx.ExecContext(ctx, `UPDATE incidents SET resolved_at = ?, resolution = 'recovered' WHERE id = ?`, db.FormatTime(o.to), id); err != nil {
				return err
			}
			if err := event(o.to, "resolved", map[string]any{"resolution": "recovered"}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return ids, nil
}

// seedPeople writes what people did: a panel on the wall and some knowledge.
func (d *Demo) seedPeople(ctx context.Context, database *db.DB, incidentIDs map[string][]int64) error {
	sc := d.Scenario
	pstore := panels.New(database, clock.NewFake(sc.Now))
	p, code, err := pstore.Create(ctx, "Wall display", "admin", panels.ContentChartsAlerts)
	if err != nil {
		return fmt.Errorf("demo: panel: %w", err)
	}
	if _, _, err := pstore.Claim(ctx, code); err != nil {
		return fmt.Errorf("demo: panel %d: %w", p.ID, err)
	}
	var outage time.Time
	for _, o := range sc.outages {
		if o.host == "pve1" && o.incident {
			outage = o.to
		}
	}
	k := &knowledge.Store{DB: database, Clock: clock.NewFake(outage.Add(3 * time.Hour))}
	admin := knowledge.Actor{Name: "admin"}
	until := sc.Now.AddDate(0, 0, 30).Format(time.DateOnly)
	pve, media, git := incidentIDs["pve1/"], incidentIDs["media1/jellyfin"], incidentIDs["git1/http"]
	entries := []knowledge.Input{
		{Type: knowledge.Postmortem, Title: "Power cut took down the hypervisor", Subjects: []string{"host:pve1"}, Incidents: pve,
			Fields: map[string]string{
				"summary":    "A power cut stopped pve1 and every guest on it for over four hours.",
				"impact":     "DNS, the proxy, the website, the database and the git server were unreachable.",
				"cause":      "The UPS battery no longer held the load; it ended its run in under two minutes.",
				"fix":        "Started pve1 by hand, then the guests in dependency order.",
				"follow_ups": "Replace the UPS battery. Set the guests to start with the host.",
			}},
		{Type: knowledge.Runbook, Title: "Start order after a power cut", Subjects: []string{"host:pve1", "label:role=hypervisor"},
			Fields: map[string]string{
				"when":  "pve1 is back after a power loss and the guests are still stopped.",
				"steps": "1. Check the UPS and the switch.\n2. Start dns1, then db1.\n3. Start proxy1, web1 and git1.\n4. Confirm the open incidents resolved.",
			}},
		{Type: knowledge.KnownIssue, Title: "Jellyfin answers 502 during a library scan", Subjects: []string{"host:media1"},
			Fields: map[string]string{
				"symptom":    "The health check fails for 15 to 30 minutes after a scan starts.",
				"workaround": "Wait; the scan ends by itself. Do not restart the container.",
				"until":      until,
			}},
		{Type: knowledge.Resolution, Title: "Jellyfin 502: a scan held the database", Subjects: []string{"host:media1"}, Incidents: media[:min(len(media), 1)], // the scan, not the share
			Fields: map[string]string{
				"symptom": "media1/jellyfin returned 502 for twenty minutes.",
				"cause":   "A scheduled library scan held the SQLite database.",
				"fix":     "Moved the scan to 04:00, when nobody watches.",
			}},
	}
	if len(git) >= 2 { // the two it failed before the one that is open now
		entries = append(entries, knowledge.Input{Type: knowledge.Resolution, Title: "Git 503 after a restart: the migration was still running",
			Subjects: []string{fmt.Sprintf("check:%d", d.ids["git1/http"])}, Incidents: git[:2],
			Fields: map[string]string{
				"symptom": "git1/http answered 503 for about ten minutes after the service restarted.",
				"cause":   "The application had not finished its database migration; the health check was asked too soon.",
				"fix":     "Waited for the migration to end. The check now allows two minutes before it counts.",
			}})
	}
	for _, e := range entries {
		if _, err := k.Create(ctx, admin, e); err != nil {
			return fmt.Errorf("demo: knowledge %q: %w", e.Title, err)
		}
	}
	return nil
}

// schedule lists the instants of the history: every five minutes up to three days before the end,
// every minute from there to the end.
func schedule(start, end time.Time) []time.Time {
	var out []time.Time
	coarseEnd := end.Add(-fineSpan).Truncate(coarseStep)
	for t := start.Truncate(coarseStep); t.Before(coarseEnd); t = t.Add(coarseStep) {
		if t.After(start) {
			out = append(out, t)
		}
	}
	for t := coarseEnd; !t.After(end); t = t.Add(fineStep) {
		if t.After(start) {
			out = append(out, t)
		}
	}
	return out
}

// seedSeries writes the history into the time-series store and lets the store roll up what is old
// enough, so the demo starts with the same ladder of resolutions a long-running server has.
func (d *Demo) seedSeries(ctx context.Context, o Options, setup *settings.Store, database *db.DB, inv *inventory.Store) error {
	retention := func(ctx context.Context) (tsstore.Retention, error) {
		s, err := setup.Get(ctx)
		if err != nil {
			return tsstore.Retention{}, err
		}
		return tsstore.Retention{RawDays: int(s.RawRetentionDays), TotalDays: int(s.TotalRetentionDays)}, nil
	}
	cfg := tsstore.Config{RawDir: filepath.Join(o.DataDir, "tsdb"), ArchiveDir: filepath.Join(o.DataDir, "rollups"),
		Log: o.Log, Retention: retention}
	began := time.Now()
	// Spec 097: everything older than what a running server's head holds is written as one raw
	// block a day, before the store opens; only the last hours go through the head. Written through
	// the head, the months were compacted into two-hour blocks at once, which took minutes.
	instants := schedule(d.Scenario.Start, d.Scenario.Now)
	cutoff := headFrom(d.Scenario.Now)
	prev := d.Scenario.Start
	emit := func(app tsstore.Appender, t time.Time) error {
		n, err := d.gen.Emit(app, t, t.Sub(prev), true)
		prev = t
		d.Stats.Samples += n
		return err
	}
	// A day's block is flushed to disk while the next day is generated: the generator carries
	// running totals from one sample to the next, so the days themselves are made in order.
	var flushing chan error
	flushed := func() error {
		if flushing == nil {
			return nil
		}
		err := <-flushing
		flushing = nil
		return err
	}
	i := 0
	for i < len(instants) && instants[i].Before(cutoff) {
		day := instants[i].Truncate(blockSpan)
		end := day.Add(blockSpan)
		if end.After(cutoff) {
			end = cutoff
		}
		j := i
		for j < len(instants) && instants[j].Before(end) {
			j++
		}
		blk, err := d.fillBlock(ctx, cfg.RawDir, o.Log, instants[i:j], emit)
		if err == nil {
			err = flushed()
		}
		if err != nil {
			_ = flushed()
			if blk != nil {
				_ = blk.Close()
			}
			return err
		}
		done := make(chan error, 1)
		go func() { done <- blk.Flush(ctx) }()
		flushing = done
		i = j
	}
	if err := flushed(); err != nil {
		return err
	}
	series, err := tsstore.Open(cfg)
	if err != nil {
		return err
	}
	app := series.Appender(ctx)
	for j, t := range instants[i:] {
		if err := emit(app, t); err != nil {
			_ = app.Rollback()
			_ = series.Close()
			return err
		}
		if (j+1)%commitEvery == 0 {
			if err := app.Commit(); err != nil {
				_ = series.Close()
				return fmt.Errorf("demo: writing history: %w", err)
			}
			app = series.Appender(ctx)
		}
	}
	if err := app.Commit(); err != nil {
		_ = series.Close()
		return fmt.Errorf("demo: writing history: %w", err)
	}
	d.Stats.History = time.Since(began)
	began = time.Now()
	// The head is written to blocks before the rollups read it: left to the background compactor,
	// it raced the rollups, which built some windows empty and then let their raw blocks go.
	if err := series.Settle(ctx); err != nil {
		_ = series.Close()
		return fmt.Errorf("demo: settling the history: %w", err)
	}
	d.Stats.Settle = time.Since(began)
	began = time.Now()
	if err := series.RollupOnce(ctx); err != nil {
		_ = series.Close()
		return fmt.Errorf("demo: rollups: %w", err)
	}
	d.Stats.Rollups = time.Since(began)
	began = time.Now()
	// What the rules find of each incident needs the history, so it is found here, before it closes.
	if err := d.seedCauses(ctx, database, inv, series, o.Log); err != nil {
		_ = series.Close()
		return err
	}
	d.Stats.Causes = time.Since(began)
	return series.Close()
}

// blockSpan is the span of one block of the history: a day, the largest block the store makes.
const blockSpan = 24 * time.Hour

// headFrom is where the history stops being written as blocks: the start of the two-hour range now
// is in, so the head the store opens with holds less than its compaction waits for.
func headFrom(now time.Time) time.Time { return now.Truncate(2 * time.Hour) }

// fillBlock writes the samples of the instants given, all in one day, into a new raw block, and
// returns it to be flushed.
func (d *Demo) fillBlock(ctx context.Context, dir string, log *slog.Logger, instants []time.Time,
	emit func(tsstore.Appender, time.Time) error) (*tsstore.RawBlock, error) {
	blk, err := tsstore.NewRawBlock(dir, log, blockSpan)
	if err != nil {
		return nil, err
	}
	app := blk.Appender(ctx)
	for i, t := range instants {
		if err := emit(app, t); err != nil {
			_ = app.Rollback()
			_ = blk.Close()
			return nil, err
		}
		if (i+1)%commitEvery == 0 {
			if err := app.Commit(); err != nil {
				_ = blk.Close()
				return nil, fmt.Errorf("demo: writing history: %w", err)
			}
			app = blk.Appender(ctx)
		}
	}
	if err := app.Commit(); err != nil {
		_ = blk.Close()
		return nil, fmt.Errorf("demo: writing history: %w", err)
	}
	return blk, nil
}

func dirSize(dir string) int64 {
	var n int64
	_ = filepath.WalkDir(dir, func(_ string, e fs.DirEntry, err error) error {
		if err == nil && !e.IsDir() {
			if info, err := e.Info(); err == nil {
				n += info.Size()
			}
		}
		return nil
	})
	return n
}
