// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package notify

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/incident"
)

// Spec 080: what quiet hours does to the queue. A delivery of an incident that is below the
// channel's line is held when it is due during the window; when the window is over the held ones
// become one digest, a message already written like the health report's.

// Quiet hours add two delivery states to pending, sent and failed: "held" (kept until the window
// ends) and "digested" (held, and carried by a digest).

// EventDigest is the event of a digest.
const EventDigest = "digest"

// maxDigestLines keeps a digest readable; the rest is counted.
const maxDigestLines = 15

// location is Epiak's time zone, the one quiet hours are written in.
func (s *Service) location() *time.Location {
	if s.Renderer != nil && s.Renderer.Location != nil {
		if loc := s.Renderer.Location(); loc != nil {
			return loc
		}
	}
	return time.Local
}

// quietNow says whether ch is inside its quiet window now.
func (s *Service) quietNow(ch Resolved) bool {
	return ch.QuietHours != nil && ch.QuietHours.Active(s.Clock.Now(), s.location())
}

// holds says whether d is to be held now: an incident message below the line, in the window.
func (s *Service) holds(ch Resolved, d *Delivery) bool {
	if d.payload.Incident == nil || !s.quietNow(ch) {
		return false
	}
	return ch.QuietHours.Holds(d.payload.Incident.Severity)
}

// hold sets d aside until the window is over.
func (s *Service) hold(ctx context.Context, d *Delivery) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), dbTimeout)
	defer cancel()
	return s.DB.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE deliveries SET state = 'held' WHERE id = ? AND state = 'pending'`, d.ID)
		return err
	})
}

// heldUntil is when the digest of ch is due, or zero when nothing is held or the window is not
// on (a digest is then queued at the next drain).
func (s *Service) heldUntil(ctx context.Context, ch Resolved) time.Time {
	if ch.QuietHours == nil {
		return time.Time{}
	}
	now := s.Clock.Now()
	_, end, ok := ch.QuietHours.Window(now, s.location())
	if !ok {
		return time.Time{}
	}
	var n int
	if err := s.DB.Read().QueryRowContext(ctx, `SELECT COUNT(*) FROM deliveries WHERE channel_id = ? AND state = 'held'`, ch.ID).Scan(&n); err != nil || n == 0 {
		return time.Time{}
	}
	return end
}

// releaseDigest turns what ch held into one digest once its window is over.
func (s *Service) releaseDigest(ctx context.Context, ch Resolved) error {
	if s.quietNow(ch) {
		return nil
	}
	var n int
	if err := s.DB.Read().QueryRowContext(ctx, `SELECT COUNT(*) FROM deliveries WHERE channel_id = ? AND state = 'held'`, ch.ID).Scan(&n); err != nil {
		return fmt.Errorf("notify: held: %w", err)
	}
	if n == 0 {
		return nil
	}
	var held, incidents int
	err := s.DB.Write(ctx, func(tx *sql.Tx) error {
		var err error
		held, incidents, err = s.digest(ctx, tx, ch)
		return err
	})
	if err != nil {
		return fmt.Errorf("notify: digest: %w", err)
	}
	if incidents > 0 && s.Digested != nil { // a digest was queued; held notices that said nothing are not one
		s.Digested(ctx, ch.Name, held, incidents)
	}
	return nil
}

type digestItem struct {
	snap  incident.Snapshot
	event string
}

// digest queues the digest of ch inside tx and marks what it carries; it returns how many
// notices were held and how many incidents the digest covers.
func (s *Service) digest(ctx context.Context, tx *sql.Tx, ch Resolved) (held, incidents int, err error) {
	rows, err := tx.QueryContext(ctx, `SELECT id, event, payload FROM deliveries WHERE channel_id = ? AND state = 'held' ORDER BY id`, ch.ID)
	if err != nil {
		return 0, 0, err
	}
	latest := map[int64]*digestItem{}
	var order []int64
	for rows.Next() {
		var id int64
		var event, body string
		if err := rows.Scan(&id, &event, &body); err != nil {
			_ = rows.Close()
			return 0, 0, err
		}
		held++
		var p payload
		if err := json.Unmarshal([]byte(body), &p); err != nil || p.Incident == nil || event == incident.EventCause {
			continue // the model's edit of an opening that was held says nothing a digest needs
		}
		snap := p.snapshot()
		if _, seen := latest[snap.ID]; !seen {
			order = append(order, snap.ID)
		}
		latest[snap.ID] = &digestItem{snap: snap, event: event}
	}
	if err := rows.Close(); err != nil {
		return 0, 0, err
	}
	if err := rows.Err(); err != nil {
		return 0, 0, err
	}
	var open, resolved []digestItem
	for _, id := range order {
		it := latest[id]
		kind := it.event
		if kind != incident.EventMerged && kind != incident.EventResolved {
			// The channel may have missed the closing (it was off, or routed elsewhere): the incident's
			// own state says whether it is still open.
			var state string
			var at sql.NullString
			var merged bool
			err := tx.QueryRowContext(ctx, `SELECT state, resolved_at, merged_into IS NOT NULL FROM incidents WHERE id = ?`, id).Scan(&state, &at, &merged)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return 0, 0, err
			}
			if err == nil && state == "resolved" {
				if t, perr := db.ParseTime(at.String); perr == nil {
					it.snap.ResolvedAt = &t
				}
				kind = incident.EventMerged
				if !merged {
					kind = incident.EventResolved
				}
			}
		}
		switch kind {
		case incident.EventMerged: // its target carries the story
		case incident.EventResolved:
			resolved = append(resolved, *it)
		default:
			open = append(open, *it)
		}
	}
	incidents = len(open) + len(resolved)
	slices.SortStableFunc(open, func(a, b digestItem) int { return b.snap.OpenedAt.Compare(a.snap.OpenedAt) })
	slices.SortStableFunc(resolved, func(a, b digestItem) int { return b.snap.OpenedAt.Compare(a.snap.OpenedAt) })

	if incidents > 0 {
		texts := map[string]string{}
		for _, lang := range s.Renderer.Catalog.Languages() {
			texts[lang] = s.digestText(lang, open, resolved)
		}
		body, err := json.Marshal(payload{Event: EventDigest, At: s.Clock.Now(), Texts: texts})
		if err != nil {
			return 0, 0, err
		}
		now := db.FormatTime(s.Clock.Now())
		if _, err := tx.ExecContext(ctx, `INSERT INTO deliveries (channel_id, incident_id, event, payload, state, next_at, created_at)
			VALUES (?, NULL, ?, ?, 'pending', ?, ?)`, ch.ID, EventDigest, string(body), now, now); err != nil {
			return 0, 0, err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE deliveries SET state = 'digested' WHERE channel_id = ? AND state = 'held'`, ch.ID); err != nil {
		return 0, 0, err
	}
	return held, incidents, nil
}

// digestText writes the digest in lang: what is open, then what came and went while it was quiet.
func (s *Service) digestText(lang string, open, resolved []digestItem) string {
	r := s.Renderer
	msg := func(code string, params map[string]any) string { return r.Catalog.Message(lang, code, params) }
	loc := s.location()
	var b strings.Builder
	b.WriteString(msg("notify_digest_title", map[string]any{"open": len(open), "resolved": len(resolved)}))
	budget := maxDigestLines
	section := func(title string, items []digestItem, line func(digestItem) string) {
		if len(items) == 0 {
			return
		}
		fmt.Fprintf(&b, "\n\n%s", title)
		for _, it := range items {
			if budget == 0 {
				break
			}
			budget--
			fmt.Fprintf(&b, "\n%s", line(it))
		}
	}
	section(msg("notify_digest_open", map[string]any{"count": len(open)}), open, func(it digestItem) string {
		parts := []string{markers[it.snap.Severity] + " " + r.Title(lang, it.snap), r.ReasonOf(lang, it.snap),
			msg("notify_digest_since", map[string]any{"at": Stamp(it.snap.OpenedAt, loc)})}
		if it.snap.AcknowledgedBy != nil {
			parts = append(parts, msg("notify_digest_ack", map[string]any{"by": *it.snap.AcknowledgedBy}))
		}
		if link := r.Link(it.snap.ID); link != "" {
			parts = append(parts, link)
		}
		return strings.Join(parts, " · ")
	})
	section(msg("notify_digest_resolved", map[string]any{"count": len(resolved)}), resolved, func(it digestItem) string {
		end := it.snap.OpenedAt
		if it.snap.ResolvedAt != nil {
			end = *it.snap.ResolvedAt
		}
		return "✓ " + r.Title(lang, it.snap) + " · " + msg("notify_digest_for", map[string]any{"duration": Duration(end.Sub(it.snap.OpenedAt))})
	})
	if more := len(open) + len(resolved) - (maxDigestLines - budget); more > 0 {
		fmt.Fprintf(&b, "\n\n%s", msg("notify_digest_more", map[string]any{"count": more}))
	}
	return b.String()
}
