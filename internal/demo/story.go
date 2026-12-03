// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package demo

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/incident"
	"github.com/rbferreira/epiak/internal/packages"
	"github.com/rbferreira/epiak/internal/query"
	"github.com/rbferreira/epiak/internal/thresholds"
)

// defineThresholds stores the packages' thresholds as the server does at every start, so that an
// incident the story opens can be stored under the key the engine will use for it. The server's
// own pass later finds them defined and changes nothing a person set.
func (d *Demo) defineThresholds(ctx context.Context, database *db.DB) (map[string]int64, error) {
	set, err := packages.Load(query.Parse)
	if err != nil {
		return nil, err
	}
	store := thresholds.NewStore(database, clock.NewFake(d.Scenario.Start))
	for _, p := range set.All() {
		for _, t := range p.Thresholds {
			if err := store.Define(ctx, thresholds.Definition{Package: p.ID, Name: t.Name, Expr: t.Expr, Op: t.Op,
				Unit: t.Unit, Severity: t.Severity, Value: t.Value, ForS: t.ForS}); err != nil {
				return nil, fmt.Errorf("demo: package %s, threshold %s: %w", p.ID, t.Name, err)
			}
		}
	}
	ids := map[string]int64{}
	rows, err := database.Read().QueryContext(ctx, `SELECT id, name FROM thresholds WHERE package = 'linux'`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id int64
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, err
		}
		ids[name] = id
	}
	return ids, rows.Err()
}

// thresholdKey is the object key of one series of a package's threshold, as the evaluator makes it
// (internal/thresholds): a hash of the series' labels, the metric's name among them when the
// expression keeps it.
func thresholdKey(id int64, labels map[string]string) string {
	names := make([]string, 0, len(labels))
	for k := range labels {
		names = append(names, k)
	}
	sort.Strings(names)
	h := sha256.New()
	for _, k := range names {
		_, _ = fmt.Fprintf(h, "%s=%s\x00", k, labels[k])
	}
	return fmt.Sprintf("threshold:%d/%s", id, hex.EncodeToString(h.Sum(nil))[:16])
}

// storyIncident is an incident of the containers' and ports' story.
type storyIncident struct {
	root, name, reason, severity string
	opened                       time.Time
	resolved                     time.Time // zero: still open
	// causeRoot is the object the probable cause is looked for on: a threshold's series is not an
	// object of the dependency graph, the container or the host it measures is.
	causeRoot string
	// How it ended, as the engine records it (spec 099): "noted" for something that only happened,
	// and the passing result a recovery closed on.
	resolution, back string
}

// storyIncidents are the incidents the containers and the ports have: the three that are open now, which the engine would otherwise open a minute or two after the server starts,
// and two from last week. They are stored with the root, name and reason the engine writes, so it
// carries them on and nothing new opens by itself.
func (d *Demo) storyIncidents(ids map[string]int64) []storyIncident {
	sc := d.Scenario
	spec := func(name string) *ctrSpec {
		for i := range sc.ctrs {
			if sc.ctrs[i].name == name {
				return &sc.ctrs[i]
			}
		}
		return nil
	}
	ctr := func(rule, name string, value, limit string, sev string, opened, resolved time.Time) storyIncident {
		return storyIncident{root: thresholdKey(ids[rule], map[string]string{"host": "docker1", "container": name}),
			name: fmt.Sprintf("@linux_%s|docker1|%s", rule, name), severity: sev, opened: opened, resolved: resolved,
			reason: fmt.Sprintf("@threshold|%s||>|%s|linux_%s", value, limit, rule), causeRoot: "container:docker1/" + name}
	}
	adminer, unhealthy, gone := spec("adminer"), spec("paperless-web-1"), spec("ddns-updater")
	loop, oom := spec("image-resizer"), spec("report-builder")
	lastExit := loop.exits[len(loop.exits)-1]
	out := []storyIncident{
		{root: thresholdKey(ids["port_exposed"], map[string]string{"__name__": "epiak_port_exposed", "host": "docker1", "proto": "tcp", "port": fmt.Sprint(exposedPort)}),
			name: fmt.Sprintf("@linux_port_exposed|docker1|tcp|%d", exposedPort), severity: "medium", opened: adminer.born.Add(time.Minute),
			reason: "@threshold|1.00||>|0|linux_port_exposed", causeRoot: "host:docker1"},
		ctr("container_unhealthy", "paperless-web-1", "1.00", "0", "high", unhealthy.unhealthy.Add(2*time.Minute), time.Time{}),
		{root: "container:docker1/ddns-updater", name: "@container|docker1|ddns-updater", severity: "high", opened: gone.gone.Add(2 * time.Minute),
			reason: "@container_vanished", causeRoot: "container:docker1/ddns-updater"},
		ctr("container_restart_loop", "image-resizer", "4.00", "3", "high", lastExit.Add(time.Minute), lastExit.Add(31*time.Minute)),
		ctr("container_oom_killed", "report-builder", "1.00", "0", "medium", oom.oom.Add(time.Minute), oom.oom.Add(16*time.Minute)),
	}
	out[3].back = "@threshold|0.00||>|3|linux_container_restart_loop"
	out[4].resolution = incident.Noted // a kill for lack of memory only happened
	return out
}

// seedStory defines the thresholds and stores the story's incidents.
func (d *Demo) seedStory(ctx context.Context, database *db.DB) error {
	ids, err := d.defineThresholds(ctx, database)
	if err != nil {
		return err
	}
	d.causeRoots = map[int64]string{}
	return database.Write(ctx, func(tx *sql.Tx) error {
		for _, in := range d.storyIncidents(ids) {
			if in.opened.Before(d.Scenario.Start) {
				in.opened = d.Scenario.Start.Add(time.Hour)
			}
			state := "open"
			if !in.resolved.IsZero() {
				state = "resolved"
			}
			res, err := tx.ExecContext(ctx, `INSERT INTO incidents (root, root_name, severity, state, reason, maintenance, notified, opened_at, changes)
				VALUES (?, ?, ?, ?, ?, 0, 0, ?, 0)`, in.root, in.name, in.severity, state, in.reason, db.FormatTime(in.opened))
			if err != nil {
				return fmt.Errorf("demo: incident %s: %w", in.root, err)
			}
			id, _ := res.LastInsertId()
			d.Stats.Incidents++
			d.causeRoots[id] = in.causeRoot
			ev := func(at time.Time, kind, detail string) error {
				_, err := tx.ExecContext(ctx, `INSERT INTO incident_events (incident_id, at, kind, actor, detail) VALUES (?, ?, ?, '', ?)`,
					id, db.FormatTime(at), kind, detail)
				return err
			}
			if err := ev(in.opened, "opened", fmt.Sprintf(`{"reason":%q}`, in.reason)); err != nil {
				return err
			}
			if in.resolved.IsZero() {
				continue
			}
			resolution := in.resolution
			if resolution == "" {
				resolution = incident.Recovered
			}
			if _, err := tx.ExecContext(ctx, `UPDATE incidents SET resolved_at = ?, resolution = ? WHERE id = ?`, db.FormatTime(in.resolved), resolution, id); err != nil {
				return err
			}
			detail := map[string]string{"resolution": resolution}
			if in.back != "" {
				detail["back"] = in.back
			}
			b, _ := json.Marshal(detail)
			if err := ev(in.resolved, "resolved", string(b)); err != nil {
				return err
			}
		}
		return nil
	})
}
