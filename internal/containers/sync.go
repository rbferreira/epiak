// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package containers

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/rbferreira/epiak/internal/agentproto"
	"github.com/rbferreira/epiak/internal/db"
)

// Kinds of the host events a container leaves (spec 081, FR-026).
const (
	EventImageChanged = "container_image_changed"
	EventExited       = "container_exited"
	EventOOMKill      = "container_oom_kill"
	EventVanished     = "container_vanished"
)

// EventKinds are the kinds above, for the readers of host_events.
var EventKinds = []string{EventImageChanged, EventExited, EventOOMKill, EventVanished}

// Limits on the events containers leave, shared with the agent's own (spec 087, FR-011).
const (
	maxEventsPerHour = 60
	maxEventsKept    = 500
	maxText          = 255
)

// eventsDropped is agentsrv.EventsDropped: the row that counts what the hourly cap left out.
const eventsDropped = "events_dropped"

// row is what Sync compares of a stored container.
type row struct {
	id       int64
	imageID  string
	state    string
	started  string
	restarts int
	gone     bool
}

// SyncAll applies the stored list of every host that has one not applied yet: at start, so an
// installation upgraded from part 1 has its containers before any agent reconnects.
func (s *Store) SyncAll(ctx context.Context) (bool, error) {
	rows, err := s.DB.Read().QueryContext(ctx, `SELECT h.name FROM agent_containers a JOIN hosts h ON h.id = a.host_id
		LEFT JOIN container_hosts x ON x.host_id = a.host_id WHERE x.applied_at IS NULL OR x.applied_at != a.received_at`)
	if err != nil {
		return false, fmt.Errorf("containers: sync all: %w", err)
	}
	var hosts []string
	for rows.Next() {
		var h string
		if err := rows.Scan(&h); err != nil {
			_ = rows.Close()
			return false, err
		}
		hosts = append(hosts, h)
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return false, err
	}
	changed := false
	for _, h := range hosts {
		c, err := s.Sync(ctx, h)
		if err != nil {
			return changed, err
		}
		changed = changed || c
	}
	return changed, nil
}

// Sync applies the host's stored list (agent_containers) to its containers, once per list. It says
// whether the set of objects changed (a container appeared or went, an engine appeared), which the
// incident engine must learn. The first list of a host is a baseline: no timeline entries.
func (s *Store) Sync(ctx context.Context, host string) (changed bool, err error) {
	now := s.Clock.Now()
	err = s.DB.Write(ctx, func(tx *sql.Tx) error {
		var hostID int64
		var raw, received string
		var applied sql.NullString
		err := tx.QueryRowContext(ctx, `SELECT a.host_id, a.report, a.received_at, x.applied_at FROM agent_containers a
			JOIN hosts h ON h.id = a.host_id LEFT JOIN container_hosts x ON x.host_id = a.host_id WHERE h.name = ?`, host).
			Scan(&hostID, &raw, &received, &applied)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if applied.Valid && applied.String == received {
			return nil
		}
		var r agentproto.ContainerReport
		if err := json.Unmarshal([]byte(raw), &r); err != nil || r.Version != agentproto.ContainerReportVersion {
			return nil // a list this server cannot read changes nothing
		}
		first := !applied.Valid
		changed = first
		known, err := stored(ctx, tx, hostID)
		if err != nil {
			return err
		}
		ev := &events{ctx: ctx, tx: tx, host: hostID, now: now, quiet: first}
		listed := map[string]bool{}
		for _, c := range r.Containers {
			if c.Name == "" || len(c.Name) > maxText || listed[c.Name] {
				continue
			}
			listed[c.Name] = true
			prev, ok := known[c.Name]
			if !ok || prev.gone {
				changed = true
			}
			if ok && !prev.gone {
				if err := ev.compare(prev, c); err != nil {
					return err
				}
			}
			if err := upsert(ctx, tx, hostID, c, now); err != nil {
				return err
			}
		}
		for name, prev := range known {
			if listed[name] || prev.gone {
				continue
			}
			if r.Omitted > 0 { // left out by the agent's cap: not known to be gone
				if _, err := tx.ExecContext(ctx, `UPDATE containers SET state = ? WHERE id = ?`, StateUnknown, prev.id); err != nil {
					return err
				}
				continue
			}
			changed = true
			if _, err := tx.ExecContext(ctx, `UPDATE containers SET state = ?, gone_at = ? WHERE id = ?`,
				StateGone, db.FormatTime(now), prev.id); err != nil {
				return err
			}
			var image string
			_ = tx.QueryRowContext(ctx, `SELECT image FROM containers WHERE id = ?`, prev.id).Scan(&image)
			if err := ev.add(EventVanished, name, now, map[string]string{"container": name, "image": image}); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO container_hosts (host_id, engine, engine_version, cgroup_v2, omitted, applied_at, seen_at, up)
			VALUES (?, ?, ?, ?, ?, ?, ?, 1) ON CONFLICT (host_id) DO UPDATE SET engine = excluded.engine,
			engine_version = excluded.engine_version, cgroup_v2 = excluded.cgroup_v2, omitted = excluded.omitted,
			applied_at = excluded.applied_at, seen_at = excluded.seen_at, up = 1`,
			hostID, cut(r.Engine), cut(r.EngineVersion), r.CgroupV2, max(r.Omitted, 0), received, db.FormatTime(now))
		if err != nil {
			return err
		}
		return ev.trim()
	})
	if err != nil {
		return false, fmt.Errorf("containers: sync %s: %w", host, err)
	}
	return changed, nil
}

func stored(ctx context.Context, tx *sql.Tx, hostID int64) (map[string]row, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id, name, image_id, state, IFNULL(started_at, ''), restart_count, gone_at IS NOT NULL
		FROM containers WHERE host_id = ?`, hostID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]row{}
	for rows.Next() {
		var r row
		var name string
		if err := rows.Scan(&r.id, &name, &r.imageID, &r.state, &r.started, &r.restarts, &r.gone); err != nil {
			return nil, err
		}
		out[name] = r
	}
	return out, rows.Err()
}

// upsert writes one listed container; a gone one is back.
func upsert(ctx context.Context, tx *sql.Tx, hostID int64, c agentproto.Container, now time.Time) error {
	ports, _ := json.Marshal(c.Ports)
	if c.Ports == nil {
		ports = []byte("[]")
	}
	kind, uuid := coolifyOf(c.Labels)
	var requested any
	if c.ExitRequested != nil {
		requested = *c.ExitRequested
	}
	var exit any
	if c.ExitCode != nil {
		exit = *c.ExitCode
	}
	engineName := c.EngineName
	if engineName == c.Name {
		engineName = ""
	}
	at := db.FormatTime(now)
	_, err := tx.ExecContext(ctx, `INSERT INTO containers (host_id, name, engine_name, container_id, image, image_id, compose_project,
		compose_service, coolify_kind, coolify_uuid, ports, state, health, started_at, finished_at, exit_code, exit_requested,
		oom_killed, restart_count, first_seen, last_seen) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (host_id, name) DO UPDATE SET engine_name = excluded.engine_name, container_id = excluded.container_id,
		image = excluded.image, image_id = excluded.image_id, compose_project = excluded.compose_project,
		compose_service = excluded.compose_service, coolify_kind = excluded.coolify_kind, coolify_uuid = excluded.coolify_uuid,
		ports = excluded.ports, state = excluded.state, health = excluded.health, started_at = excluded.started_at,
		finished_at = excluded.finished_at, exit_code = excluded.exit_code, exit_requested = excluded.exit_requested,
		oom_killed = excluded.oom_killed, restart_count = excluded.restart_count, last_seen = excluded.last_seen, gone_at = NULL`,
		hostID, c.Name, cut(engineName), cut(c.ID), cut(c.Image), cut(c.ImageID), cut(c.Labels["com.docker.compose.project"]),
		cut(c.Labels["com.docker.compose.service"]), kind, uuid, string(ports), cut(c.State), cut(c.Health),
		timeOrNil(c.StartedAt), timeOrNil(c.FinishedAt), exit, requested, c.OOMKilled, max(c.RestartCount, 0), at, at)
	return err
}

// coolifyOf is the Coolify resource a container's labels name: the kind from coolify.type, or the
// first of application, service and database whose uuid label is set. Anything else is no link.
func coolifyOf(labels map[string]string) (kind, uuid string) {
	if labels["coolify.managed"] != "true" {
		return "", ""
	}
	kinds := []string{"application", "service", "database"}
	if t := labels["coolify.type"]; t != "" {
		for _, k := range kinds {
			if k == t {
				kinds = []string{k}
			}
		}
	}
	for _, k := range kinds {
		if u := labels["coolify."+k+"Uuid"]; validUUID(u) {
			return k, u
		}
	}
	return "", ""
}

// validUUID accepts the identifiers Coolify gives (letters and digits, a few dashes).
func validUUID(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	for _, r := range s {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '-' {
			return false
		}
	}
	return true
}

func timeOrNil(t *time.Time) any {
	if t == nil || t.IsZero() {
		return nil
	}
	return db.FormatTime(*t)
}

// cut bounds a text the agent sent.
func cut(s string) string {
	if len(s) <= maxText {
		return s
	}
	n := maxText
	for n > 0 && !utf8.RuneStart(s[n]) { // never half a character
		n--
	}
	return s[:n]
}

// events writes the timeline entries of one sync into host_events.
type events struct {
	ctx    context.Context
	tx     *sql.Tx
	host   int64
	now    time.Time
	quiet  bool // the baseline: nothing to compare with
	inHour int
	read   bool
}

// compare records what changed between the stored container and the listed one: its image, an
// exit nobody asked for, restarts by its restart policy.
func (e *events) compare(prev row, c agentproto.Container) error {
	if prev.imageID != "" && c.ImageID != "" && prev.imageID != c.ImageID {
		if err := e.add(EventImageChanged, c.Name, e.now, map[string]string{"container": c.Name, "image": c.Image}); err != nil {
			return err
		}
	}
	stopped := c.State == "exited" || c.State == "dead"
	asked := c.ExitRequested == nil || *c.ExitRequested // unknown (a reboot, the agent away) is not "nobody asked"
	code := ""
	if c.ExitCode != nil {
		code = strconv.Itoa(*c.ExitCode)
	}
	switch {
	case Running(prev.state) && stopped && !asked:
		at := e.now
		if c.FinishedAt != nil && !c.FinishedAt.After(e.now) && c.FinishedAt.After(e.now.Add(-time.Hour)) {
			at = *c.FinishedAt
		}
		kind := EventExited
		if c.OOMKilled {
			kind = EventOOMKill
		}
		return e.add(kind, c.Name, at, map[string]string{"container": c.Name, "exit_code": code})
	case c.RestartCount > prev.restarts && prev.started != "":
		kind := EventExited
		if c.OOMKilled {
			kind = EventOOMKill
		}
		return e.add(kind, c.Name, e.now, map[string]string{"container": c.Name, "restarts": strconv.Itoa(c.RestartCount - prev.restarts)})
	}
	return nil
}

// add stores one entry: at most one per container, kind and hour (a later one counts in it), and
// at most maxEventsPerHour a host an hour with the agent's own.
func (e *events) add(kind, name string, at time.Time, detail map[string]string) error {
	if e.quiet {
		return nil
	}
	key := "c:" + kind + ":" + name + ":" + e.now.UTC().Format("2006010215")
	var raw string
	err := e.tx.QueryRowContext(e.ctx, `SELECT detail FROM host_events WHERE host_id = ? AND dedupe = ?`, e.host, key).Scan(&raw)
	if err == nil {
		var d map[string]string
		_ = json.Unmarshal([]byte(raw), &d)
		n, _ := strconv.Atoi(d["count"])
		detail["count"] = strconv.Itoa(max(n, 1) + 1)
		b, _ := json.Marshal(detail)
		_, err = e.tx.ExecContext(e.ctx, `UPDATE host_events SET detail = ? WHERE host_id = ? AND dedupe = ?`, string(b), e.host, key)
		return err
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if !e.read {
		if err := e.tx.QueryRowContext(e.ctx, `SELECT COUNT(*) FROM host_events WHERE host_id = ? AND kind != ? AND recorded_at >= ?`,
			e.host, eventsDropped, db.FormatTime(e.now.Add(-time.Hour))).Scan(&e.inHour); err != nil {
			return err
		}
		e.read = true
	}
	if e.inHour >= maxEventsPerHour {
		return e.dropped()
	}
	b, _ := json.Marshal(detail)
	_, err = e.tx.ExecContext(e.ctx, `INSERT INTO host_events (host_id, at, kind, dedupe, detail, recorded_at) VALUES (?, ?, ?, ?, ?, ?)`,
		e.host, db.FormatTime(at), kind, key, string(b), db.FormatTime(e.now))
	if err == nil {
		e.inHour++
	}
	return err
}

// dropped counts one entry the hourly cap left out, in the row agentsrv keeps for that.
func (e *events) dropped() error {
	key := "dropped:" + e.now.UTC().Format("2006010215")
	var raw string
	n := 0
	err := e.tx.QueryRowContext(e.ctx, `SELECT detail FROM host_events WHERE host_id = ? AND dedupe = ?`, e.host, key).Scan(&raw)
	if err == nil {
		var d map[string]string
		_ = json.Unmarshal([]byte(raw), &d)
		n, _ = strconv.Atoi(d["count"])
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	b, _ := json.Marshal(map[string]string{"count": strconv.Itoa(n + 1)})
	_, err = e.tx.ExecContext(e.ctx, `INSERT INTO host_events (host_id, at, kind, dedupe, detail, recorded_at) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (host_id, dedupe) DO UPDATE SET detail = excluded.detail`,
		e.host, db.FormatTime(e.now), eventsDropped, key, string(b), db.FormatTime(e.now))
	return err
}

// trim keeps the newest maxEventsKept entries of the host, as agentsrv does.
func (e *events) trim() error {
	if e.quiet || !e.read {
		return nil
	}
	_, err := e.tx.ExecContext(e.ctx, `DELETE FROM host_events WHERE host_id = ? AND id NOT IN
		(SELECT id FROM host_events WHERE host_id = ? ORDER BY id DESC LIMIT ?)`, e.host, e.host, maxEventsKept)
	return err
}
