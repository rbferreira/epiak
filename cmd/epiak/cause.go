// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/cause"
	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/events"
	"github.com/rbferreira/epiak/internal/incident"
	"github.com/rbferreira/epiak/internal/knowledge"
	"github.com/rbferreira/epiak/internal/notify"
)

// causeWait is how long after an incident opens its opening message waits for the rules (FR-018).
const causeWait = 2 * time.Second

// causeLate is how old an opening may be when its event arrives and still get candidates: an
// incident opened before an upgrade or a restart is not explained with today's data (FR-015).
const causeLate = 2 * time.Minute

// causes runs the probable cause rules when incidents open (spec 010, research R5) and gives the
// cause to messages and the API.
type causes struct {
	store  *cause.Store
	finder *cause.Finder
	words  cause.Words
	db     *db.DB
	clock  clock.Clock
	log    *slog.Logger
	// found is told when an incident's candidates are stored; nil: nobody.
	found func(ctx context.Context, id int64)

	queue chan int64
}

func newCauses(s *cause.Store, f *cause.Finder, w cause.Words, d *db.DB, clk clock.Clock, log *slog.Logger) *causes {
	return &causes{store: s, finder: f, words: w, db: d, clock: clk, log: log, queue: make(chan int64, 256)}
}

// observe takes the engine's events; it never blocks, since the engine is locked while it runs.
func (c *causes) observe(ev events.Event) {
	ch, ok := ev.Data.(incident.IncidentChange)
	if !ok || ch.State == "resolved" || strings.HasSuffix(ch.Root, "/blips") {
		return
	}
	select {
	case c.queue <- ch.ID:
	default:
		c.log.Warn("probable cause queue full; incident left without candidates", "incident", ch.ID)
	}
}

// run finds the candidates of each incident that opened, once.
func (c *causes) run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case id := <-c.queue:
			if err := c.find(ctx, id); err != nil && ctx.Err() == nil {
				c.log.Error("probable cause failed", "incident", id, "err", err)
			}
		}
	}
}

func (c *causes) find(ctx context.Context, id int64) error {
	if _, err := c.store.Get(ctx, id); !errors.Is(err, cause.ErrNotFound) {
		return err // already found (an incident changes many times), or a failure
	}
	var root, opened string
	var merged sql.NullInt64
	err := c.db.Read().QueryRowContext(ctx, `SELECT root, opened_at, merged_into FROM incidents WHERE id = ?`, id).Scan(&root, &opened, &merged)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	at, err := db.ParseTime(opened)
	if err != nil {
		return err
	}
	if merged.Valid || c.clock.Now().Sub(at) > causeLate {
		return nil
	}
	cands := c.finder.Find(ctx, cause.Opening{ID: id, Root: root, OpenedAt: at})
	if err := c.store.Save(ctx, cause.Cause{IncidentID: id, FoundAt: c.clock.Now(), Candidates: cands}); err != nil {
		return err
	}
	if c.found != nil {
		c.found(ctx, id)
	}
	return nil
}

// text is the probable cause of an incident in lang, for messages: the model's text when there is
// one, else the first candidate. wait waits for the rules until causeWait after the opening.
func (c *causes) text(ctx context.Context, lang string, s incident.Snapshot, wait bool) string {
	var (
		got cause.Cause
		err error
	)
	if wait {
		got, err = c.store.Wait(ctx, s.ID, s.OpenedAt.Add(causeWait))
	} else {
		got, err = c.store.Get(ctx, s.ID)
	}
	if err != nil {
		return ""
	}
	if got.ModelText != nil {
		return *got.ModelText
	}
	if len(got.Candidates) == 0 {
		return ""
	}
	return c.words.Text(lang, got.Candidates[0])
}

// signal is an incident's probable cause for the context bundle (FR-017).
func (c *causes) signal(ctx context.Context, id int64, lang string) *knowledge.CauseSignal {
	got, err := c.store.Get(ctx, id)
	if err != nil {
		return nil
	}
	s := &knowledge.CauseSignal{Candidates: []knowledge.CauseLine{}}
	if got.ModelText != nil {
		s.ModelText, s.Model = *got.ModelText, *got.Model
	}
	for _, cand := range got.Candidates {
		s.Candidates = append(s.Candidates, knowledge.CauseLine{Fact: cand.Ref, Kind: cand.Kind, At: cand.At.UTC(), Text: c.words.Text(lang, cand), Ref: cand.Ref})
	}
	return s
}

// causeEdit queues the edit of an incident's opening message once the model's cause is stored.
func causeEdit(ctx context.Context, d *db.DB, n *notify.Service, id int64, log *slog.Logger) {
	det, err := incident.Get(ctx, d, id)
	if err != nil {
		log.Error("reading the incident for its cause failed", "incident", id, "err", err)
		return
	}
	var notified bool
	if err := d.Read().QueryRowContext(ctx, `SELECT notified FROM incidents WHERE id = ?`, id).Scan(&notified); err != nil {
		log.Error("reading the incident for its cause failed", "incident", id, "err", err)
		return
	}
	snap := det.Snapshot
	for _, imp := range det.Impacted { // the opening lists what still fails, as the engine's snapshots do
		if imp.RecoveredAt == nil {
			snap.Impacted = append(snap.Impacted, imp)
		}
	}
	if err := n.EnqueueCause(ctx, snap, notified); err != nil {
		log.Error("queuing the cause edit failed", "incident", id, "err", err)
	}
}

// watchMessage queues what a watch of a fix says (spec 090) as a reply to the incident's opening;
// an incident never announced gets nothing.
func watchMessage(ctx context.Context, d *db.DB, n *notify.Service, id int64, texts map[string]string, log *slog.Logger) {
	det, err := incident.Get(ctx, d, id)
	if err != nil {
		log.Error("reading the incident for its watch failed", "incident", id, "err", err)
		return
	}
	var notified bool
	if err := d.Read().QueryRowContext(ctx, `SELECT notified FROM incidents WHERE id = ?`, id).Scan(&notified); err != nil || !notified {
		return
	}
	if err := n.EnqueueWatch(ctx, det.Snapshot, texts); err != nil {
		log.Error("queuing the watch message failed", "incident", id, "err", err)
	}
}

// publishIncident tells live pages that an incident changed, in the shape the engine uses.
func publishIncident(ctx context.Context, d *db.DB, hub *events.Hub, id int64) {
	det, err := incident.Get(ctx, d, id)
	if err != nil {
		return
	}
	s := det.Snapshot
	hub.Publish(events.Event{Type: events.Incident, Data: incident.IncidentChange{ID: s.ID, Root: s.Root, RootName: s.RootName, State: s.State,
		Severity: s.Severity, ImpactedCount: s.ImpactedCount, AcknowledgedBy: s.AcknowledgedBy}})
}
