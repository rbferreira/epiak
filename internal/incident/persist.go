// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package incident

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/events"
	"github.com/rbferreira/epiak/internal/inventory"
)

// ErrNotOpen is returned when acknowledging an incident that is not open.
var ErrNotOpen = errors.New("incident: not open")

// writer records the engine's changes in one transaction, begun only when there is something to
// record: most results change nothing, and the database is not touched for them.
type writer struct {
	ctx    context.Context
	db     *db.DB
	t      *sql.Tx
	notify Notifier
	queued bool // a notification was queued in t

	touched map[int64]*incident // incidents written in t, announced to the observer after the commit
	held    map[string]bool     // objects that joined or left an incident's impacts in t
	// undo puts back what fn changed in memory beyond the incidents (which restore reloads) when
	// the write fails: the settling, for one (#386).
	undo []func()
	// together is the closings that one event of a host caused in t, by resolution, host and who:
	// each group is one message, queued when the pass ends (issue 832).
	together []*closing
}

// closing is the incidents one event of a host closed.
type closing struct {
	key   string
	snaps []Snapshot
}

// closeTogether keeps snap's closing message to be said with the others of key.
func (w *writer) closeTogether(key string, snap Snapshot) {
	for _, c := range w.together {
		if c.key == key {
			c.snaps = append(c.snaps, snap)
			return
		}
	}
	w.together = append(w.together, &closing{key: key, snaps: []Snapshot{snap}})
}

// sendTogether queues one closing message for each group: the most severe incident's, the oldest
// of them, so that it takes the route of the one that matters most, naming the others.
func (w *writer) sendTogether() error {
	for _, c := range w.together {
		first := 0
		for i, s := range c.snaps {
			if severityRank[s.Severity] < severityRank[c.snaps[first].Severity] {
				first = i
			}
		}
		snap := c.snaps[first]
		for i, s := range c.snaps {
			if i != first {
				snap.EndWith = append(snap.EndWith, Peer{Root: s.Root, RootName: s.RootName})
			}
		}
		if err := w.enqueue(EventResolved, snap); err != nil {
			return err
		}
	}
	w.together = nil
	return nil
}

// rollBack runs the undo steps, the last first.
func (w *writer) rollBack() {
	for i := len(w.undo) - 1; i >= 0; i-- {
		w.undo[i]()
	}
}

// hold records that key's impacted state may have changed: an object becomes impacted when its
// ancestor's incident takes it in, not by a result of its own.
func (w *writer) hold(key string) {
	if w.held == nil {
		w.held = map[string]bool{}
	}
	w.held[key] = true
}

func (w *writer) touch(inc *incident) {
	if w.touched == nil {
		w.touched = map[int64]*incident{}
	}
	w.touched[inc.id] = inc
}

func (w *writer) tx() (*sql.Tx, error) {
	if w.t == nil {
		t, err := w.db.Begin(w.ctx)
		if err != nil {
			return nil, err
		}
		w.t = t
	}
	return w.t, nil
}

// exec runs one statement in the writer's transaction.
func (w *writer) exec(query string, args ...any) (sql.Result, error) {
	tx, err := w.tx()
	if err != nil {
		return nil, err
	}
	return tx.ExecContext(w.ctx, query, args...)
}

// writeTimeout bounds a write that no longer follows its caller's context.
const writeTimeout = 30 * time.Second

// write runs fn and commits what it recorded. Notifications queued by fn commit with the incident
// changes, so neither exists without the other.
//
// A write is not abandoned because the caller's context ended (a client hanging up, a shutdown):
// half of a change applied in memory and rolled back in the database is worse than finishing it, so
// it runs on a detached context with its own limit. If it still fails, fn has already changed the
// engine's memory, so the incidents are read back from the database (see restore).
func (e *Engine) write(ctx context.Context, fn func(*writer) error) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), writeTimeout)
	defer cancel()
	w := &writer{ctx: ctx, db: e.db, notify: e.notify}
	err := fn(w)
	if err == nil {
		err = w.sendTogether()
	}
	if w.t == nil && err == nil {
		return nil
	}
	if err != nil {
		if w.t != nil {
			err = errors.Join(err, w.t.Rollback())
		}
		w.rollBack()
		e.restore(ctx)
		return err
	}
	if err := w.t.Commit(); err != nil {
		w.rollBack()
		e.restore(ctx)
		return fmt.Errorf("incident: commit: %w", err)
	}
	if w.queued {
		e.notify.Committed()
	}
	if e.observe != nil {
		for _, inc := range w.touched {
			s := e.snapshot(inc)
			e.observe(events.Event{Type: events.Incident, Data: IncidentChange{ID: s.ID, Root: s.Root, RootName: s.RootName,
				State: s.State, Severity: s.Severity, ImpactedCount: s.ImpactedCount, AcknowledgedBy: s.AcknowledgedBy}})
		}
		now := e.clock.Now()
		for key := range w.held {
			o := e.objectState(key, now)
			e.observe(events.Event{Type: events.State, Data: StateChange{Key: key, State: o.State, Since: o.Since}})
		}
	}
	return nil
}

// restore brings the engine's incidents back to what the database holds, after a write that
// failed: the handlers change maps and structs before the commit, and only the SQL rolls back.
// Without it an incident that was never stored would stay open in memory, and its id would be
// handed to the next insert.
//
// What it repairs: open, byRoot and impactOf, with every incident's fields. What it reconciles in
// the per-object state, which it cannot restore exactly:
//   - a failure marked confirmed that has no incident, impact or hold is unconfirmed again, so the
//     next Tick confirms it and retries the write;
//   - an open incident whose root was marked recovered is marked failing again, so the next passing
//     result retries the recovery.
//
// What stays as the failed handler left it: the flapping history (changes), micro-outage counts,
// and the waiting and held flags of objects behind the one that failed. They only make the next
// decision a little earlier or later than it would have been; they never hold an incident open.
// If the database cannot be read either, nothing is changed and the error is logged.
func (e *Engine) restore(ctx context.Context) {
	open, byRoot, impactOf := e.open, e.byRoot, e.impactOf
	e.open, e.byRoot, e.impactOf = map[int64]*incident{}, map[string]*incident{}, map[string]*incident{}
	if err := e.loadIncidents(ctx); err != nil {
		e.open, e.byRoot, e.impactOf = open, byRoot, impactOf
		e.log.Error("incident engine: restoring memory after a failed write", "err", err)
		return
	}
	for id, inc := range e.open {
		if old := open[id]; old != nil {
			inc.restoredAt = old.restoredAt
		}
	}
	for key, s := range e.state {
		if s.confirmed && !s.held && !s.waiting && e.byRoot[key] == nil && e.impactOf[key] == nil {
			s.confirmed = false
		}
	}
	for _, inc := range e.open {
		if s := e.state[inc.root]; s != nil && s.seen && !s.failing && inc.state == "open" {
			s.failing, s.confirmed = true, true
		}
	}
}

func nullTime(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return db.FormatTime(t)
}

func nullString(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func (w *writer) insert(inc *incident) error {
	res, err := w.exec(`INSERT INTO incidents (root, root_name, severity, state, reason, maintenance,
		notified, opened_at, changes) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		inc.root, inc.rootName, inc.severity, inc.state, inc.reason, inc.maintenance, inc.notified,
		db.FormatTime(inc.openedAt), inc.changes)
	if err != nil {
		return fmt.Errorf("incident: insert: %w", err)
	}
	inc.id, err = res.LastInsertId()
	w.touch(inc)
	return err
}

func (w *writer) update(inc *incident) error {
	w.touch(inc)
	_, err := w.exec(`UPDATE incidents SET state = ?, reason = ?, maintenance = ?, notified = ?,
		acknowledged_by = ?, acknowledged_at = ?, last_reminder_at = ?, changes = ? WHERE id = ?`,
		inc.state, inc.reason, inc.maintenance, inc.notified, nullString(inc.ackBy), nullTime(inc.ackAt),
		nullTime(inc.lastReminder), inc.changes, inc.id)
	if err != nil {
		return fmt.Errorf("incident: update %d: %w", inc.id, err)
	}
	return nil
}

func (w *writer) resolve(inc *incident, at time.Time, resolution string, mergedInto int64) error {
	w.touch(inc)
	var into any
	if mergedInto != 0 {
		into = mergedInto
	}
	_, err := w.exec(`UPDATE incidents SET state = 'resolved', resolved_at = ?, resolution = ?,
		merged_into = ?, changes = ? WHERE id = ?`, db.FormatTime(at), resolution, into, inc.changes, inc.id)
	if err != nil {
		return fmt.Errorf("incident: resolve %d: %w", inc.id, err)
	}
	return nil
}

func (w *writer) impact(inc *incident, imp *Impact) error {
	w.touch(inc)
	w.hold(imp.Object)
	_, err := w.exec(`INSERT INTO incident_impacts (incident_id, object, name, since, recovered_at)
		VALUES (?, ?, ?, ?, NULL) ON CONFLICT (incident_id, object) DO UPDATE SET recovered_at = NULL`,
		inc.id, imp.Object, imp.Name, db.FormatTime(imp.Since))
	if err != nil {
		return fmt.Errorf("incident: impact: %w", err)
	}
	return nil
}

func (w *writer) impactRecovered(inc *incident, key string, at time.Time) error {
	w.touch(inc)
	w.hold(key)
	_, err := w.exec(`UPDATE incident_impacts SET recovered_at = ? WHERE incident_id = ? AND object = ?
		AND recovered_at IS NULL`, db.FormatTime(at), inc.id, key)
	if err != nil {
		return fmt.Errorf("incident: impact: %w", err)
	}
	return nil
}

func (w *writer) event(inc *incident, at time.Time, kind, actor string, detail map[string]any) error {
	d := []byte("{}")
	if detail != nil {
		d, _ = json.Marshal(detail)
	}
	_, err := w.exec(`INSERT INTO incident_events (incident_id, at, kind, actor, detail) VALUES (?, ?, ?, ?, ?)`,
		inc.id, db.FormatTime(at), kind, actor, string(d))
	if err != nil {
		return fmt.Errorf("incident: event: %w", err)
	}
	return nil
}

func (w *writer) enqueue(kind string, snap Snapshot) error {
	if w.notify == nil {
		return nil
	}
	if snap.ResolvedAt != nil {
		snap.State = "resolved"
	}
	tx, err := w.tx()
	if err != nil {
		return err
	}
	w.queued = true
	return w.notify.Enqueue(w.ctx, tx, kind, snap)
}

// Load reads the open incidents, so a restart neither loses nor re-notifies them (FR-018).
func (e *Engine) Load(ctx context.Context) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := e.loadIncidents(ctx); err != nil {
		return err
	}
	now := e.clock.Now()
	for _, inc := range e.open {
		inc.restoredAt = now
	}
	return nil
}

// loadIncidents reads the open incidents and their impacts into the engine, which is locked by
// the caller.
func (e *Engine) loadIncidents(ctx context.Context) error {
	rows, err := e.db.Read().QueryContext(ctx, `SELECT id, root, root_name, severity, state, reason, maintenance,
		notified, IFNULL(acknowledged_by, ''), acknowledged_at, opened_at, last_reminder_at, changes,
		IFNULL((SELECT e.detail FROM incident_events e WHERE e.incident_id = incidents.id AND e.kind = 'data_stopped'
			ORDER BY e.id DESC LIMIT 1), '')
		FROM incidents WHERE state != 'resolved' ORDER BY id`)
	if err != nil {
		return fmt.Errorf("incident: load: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		inc := &incident{impacts: map[string]*Impact{}}
		var ackAt, lastRem sql.NullString
		var opened, stopped string
		if err := rows.Scan(&inc.id, &inc.root, &inc.rootName, &inc.severity, &inc.state, &inc.reason, &inc.maintenance,
			&inc.notified, &inc.ackBy, &ackAt, &opened, &lastRem, &inc.changes, &stopped); err != nil {
			return fmt.Errorf("incident: load: %w", err)
		}
		if stopped != "" { // the last gap in its data that was said, so a restart does not say it again (spec 099)
			var d struct {
				Since string `json:"since"`
			}
			if json.Unmarshal([]byte(stopped), &d) == nil {
				inc.stoppedSince = d.Since
			}
		}
		if inc.openedAt, err = db.ParseTime(opened); err != nil {
			return err
		}
		if ackAt.Valid {
			inc.ackAt, _ = db.ParseTime(ackAt.String)
		}
		if lastRem.Valid {
			inc.lastReminder, _ = db.ParseTime(lastRem.String)
		}
		e.open[inc.id] = inc
		e.byRoot[inc.root] = inc
		// An object that appears on its own (a threshold's series) is known again only once its
		// evaluator runs; until then its open incident keeps it, so a restart does not close the
		// incident as removed and open it again a minute later. One the evaluator ensured already
		// keeps what it said (restore, #648).
		if _, known := e.nodes[inc.root]; strings.HasPrefix(inc.root, SelfAppearing) && !known {
			n := inventory.Node{Key: inc.root, Name: inc.rootName, Severity: inc.severity, Flapping: true, Reminders: true}
			e.extra[n.Key] = n
			e.nodes[n.Key] = n
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	irows, err := e.db.Read().QueryContext(ctx, `SELECT i.incident_id, i.object, i.name, i.since FROM incident_impacts i
		JOIN incidents n ON n.id = i.incident_id WHERE n.state != 'resolved' AND i.recovered_at IS NULL`)
	if err != nil {
		return fmt.Errorf("incident: load impacts: %w", err)
	}
	defer func() { _ = irows.Close() }()
	for irows.Next() {
		var id int64
		var imp Impact
		var since string
		if err := irows.Scan(&id, &imp.Object, &imp.Name, &since); err != nil {
			return fmt.Errorf("incident: load impacts: %w", err)
		}
		imp.Since, _ = db.ParseTime(since)
		if inc := e.open[id]; inc != nil {
			inc.impacts[imp.Object] = &imp
			e.impactOf[imp.Object] = inc
		}
	}
	return irows.Err()
}

// pruneBatch is how many incidents one transaction deletes, so a long history never holds the write
// lock for long.
const pruneBatch = 1000

// Prune deletes the history of incidents resolved before before: their impacts, events, messages,
// causes, ratings, deliveries and knowledge links, then the incidents, and the old deliveries that
// belong to no incident. It keeps an incident while a
// pending delivery refers to it or an incident merged into it still exists, so open incidents and
// what they need are never touched. It returns how many incidents it deleted.
func Prune(ctx context.Context, d *db.DB, before time.Time) (int64, error) {
	cutoff := db.FormatTime(before)
	// Deliveries that belong to no incident (reports, check-ups, digests, Epiak's own messages) are
	// kept for the same time; a pending one is still to be sent.
	if err := d.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `DELETE FROM deliveries WHERE incident_id IS NULL AND state IN ('sent', 'failed', 'digested') AND created_at < ?`, cutoff)
		return err
	}); err != nil {
		return 0, fmt.Errorf("incident: prune: %w", err)
	}
	var total int64
	for {
		var n int
		err := d.Write(ctx, func(tx *sql.Tx) error {
			ids, err := prunable(ctx, tx, cutoff)
			if err != nil {
				return err
			}
			n = len(ids)
			return deleteIncidents(ctx, tx, ids)
		})
		if err != nil {
			return total, fmt.Errorf("incident: prune: %w", err)
		}
		if n == 0 {
			return total, nil
		}
		total += int64(n)
	}
}

// prunable lists up to pruneBatch resolved incidents resolved before cutoff that nothing keeps.
// The newest incident always stays: ids have no AUTOINCREMENT, so deleting the highest one would
// hand its id to the next incident, which the knowledge and summary cursors would then skip.
func prunable(ctx context.Context, tx *sql.Tx, cutoff string) ([]int64, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id FROM incidents
		WHERE state = 'resolved' AND resolved_at < ?
		AND NOT EXISTS (SELECT 1 FROM deliveries WHERE incident_id = incidents.id AND state = 'pending')
		AND NOT EXISTS (SELECT 1 FROM incidents AS child WHERE child.merged_into = incidents.id)
		AND id < (SELECT MAX(id) FROM incidents)
		ORDER BY id LIMIT ?`, cutoff, pruneBatch)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// deleteIncidents removes the incidents and every row that refers to them, children first. The
// foreign keys cascade most of these, but the order is written out so it does not rely on them.
func deleteIncidents(ctx context.Context, tx *sql.Tx, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	args := make([]any, len(ids))
	marks := make([]string, len(ids))
	for i, id := range ids {
		args[i], marks[i] = id, "?"
	}
	in := "(" + strings.Join(marks, ",") + ")"
	for _, table := range []string{"incident_messages", "incident_events", "incident_impacts", "cause_ratings", "incident_watches",
		"incident_causes", "knowledge_incidents", "deliveries"} {
		if _, err := tx.ExecContext(ctx, fmt.Sprintf("DELETE FROM %s WHERE incident_id IN %s", table, in), args...); err != nil {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, "DELETE FROM incidents WHERE id IN "+in, args...)
	return err
}
