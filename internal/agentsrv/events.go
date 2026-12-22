// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentsrv

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/rbferreira/epiak/internal/agentproto"
	"github.com/rbferreira/epiak/internal/db"
)

// Limits on what an agent can put in host_events (spec 087, FR-011). An agent is trusted with its
// own host's facts, not with the server's disk.
const (
	maxEventsKept    = 500 // per host, the newest
	maxEventsPerHour = 60  // per host; the rest of an hour is counted in one events_dropped row
	maxEventKey      = 96
	maxEventKind     = 32
	maxEventDetail   = 8  // keys
	maxEventValue    = 64 // characters of a value
	eventPast        = 30 * 24 * time.Hour
	eventFuture      = 5 * time.Minute
)

// EventsDropped is the kind of the row that counts what the hourly cap left out.
const EventsDropped = "events_dropped"

// agentEvents leaves out what an agent may not send: the events_dropped row and its keys are the
// server's own count of what the hourly cap left out, and are not under that cap.
func agentEvents(evs []agentproto.HostEvent) []agentproto.HostEvent {
	out := make([]agentproto.HostEvent, 0, len(evs))
	for _, e := range evs {
		if e.Kind != EventsDropped && !strings.HasPrefix(e.Key, "dropped:") {
			out = append(out, e)
		}
	}
	return out
}

// RecordEventsTx stores events the server raised about a host (a port opened, the firewall changed)
// with the caps of an agent's: once each, at most sixty an hour. It writes in the caller's
// transaction.
func (s *Service) RecordEventsTx(ctx context.Context, tx *sql.Tx, host string, evs []agentproto.HostEvent) error {
	return s.saveEventsTx(ctx, tx, host, evs)
}

// saveEvents stores an agent's events: each once whatever the times it is sent, with its detail cut
// to short plain strings, at most maxEventsPerHour an hour.
func (s *Service) saveEvents(ctx context.Context, host string, evs []agentproto.HostEvent) error {
	return s.cfg.DB.Write(ctx, func(tx *sql.Tx) error { return s.saveEventsTx(ctx, tx, host, evs) })
}

func (s *Service) saveEventsTx(ctx context.Context, tx *sql.Tx, host string, evs []agentproto.HostEvent) error {
	if len(evs) > agentproto.MaxEvents {
		evs = evs[:agentproto.MaxEvents]
	}
	now := s.cfg.Clock.Now()
	id, err := hostID(ctx, tx, host)
	if err != nil {
		return err
	}
	var inHour int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM host_events WHERE host_id = ? AND kind != ? AND recorded_at >= ?`,
		id, EventsDropped, db.FormatTime(now.Add(-time.Hour))).Scan(&inHour); err != nil {
		return err
	}
	for _, e := range evs {
		if !validEventName(e.Key, maxEventKey) || !validEventName(e.Kind, maxEventKind) {
			continue
		}
		at := e.At
		if at.IsZero() || at.Before(now.Add(-eventPast)) || at.After(now.Add(eventFuture)) {
			at = now
		}
		detail, _ := json.Marshal(cleanDetail(e.Detail))
		if inHour >= maxEventsPerHour {
			if err := s.countDropped(ctx, tx, id, now); err != nil {
				return err
			}
			continue
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO host_events (host_id, at, kind, dedupe, detail, recorded_at)
			VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT (host_id, dedupe) DO NOTHING`,
			id, db.FormatTime(at), e.Kind, e.Key, string(detail), db.FormatTime(now))
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			inHour++
		}
	}
	_, err = tx.ExecContext(ctx, `DELETE FROM host_events WHERE host_id = ? AND id NOT IN
		(SELECT id FROM host_events WHERE host_id = ? ORDER BY id DESC LIMIT ?)`, id, id, maxEventsKept)
	return err
}

// countDropped adds one to the hour's events_dropped row.
func (s *Service) countDropped(ctx context.Context, tx *sql.Tx, hostID int64, now time.Time) error {
	key := "dropped:" + now.UTC().Format("2006010215")
	var raw string
	err := tx.QueryRowContext(ctx, `SELECT detail FROM host_events WHERE host_id = ? AND dedupe = ?`, hostID, key).Scan(&raw)
	n := 0
	if err == nil {
		var d map[string]string
		_ = json.Unmarshal([]byte(raw), &d)
		n, _ = strconv.Atoi(d["count"])
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	detail, _ := json.Marshal(map[string]string{"count": strconv.Itoa(n + 1)})
	_, err = tx.ExecContext(ctx, `INSERT INTO host_events (host_id, at, kind, dedupe, detail, recorded_at) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (host_id, dedupe) DO UPDATE SET detail = excluded.detail`,
		hostID, db.FormatTime(now), EventsDropped, key, string(detail), db.FormatTime(now))
	return err
}

// validEventName accepts the characters of a key or kind an agent has reason to send.
func validEventName(s string, max int) bool {
	if s == "" || len(s) > max {
		return false
	}
	for _, r := range s {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && !strings.ContainsRune("_:-.", r) {
			return false
		}
	}
	return true
}

// cleanDetail keeps at most maxEventDetail short entries with plain keys and printable values.
func cleanDetail(d map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range d {
		if len(out) == maxEventDetail {
			break
		}
		if !validEventName(k, 32) {
			continue
		}
		var b strings.Builder
		n := 0
		for _, r := range v {
			if n == maxEventValue {
				break
			}
			if unicode.IsPrint(r) {
				b.WriteRune(r)
				n++
			}
		}
		out[k] = b.String()
	}
	return out
}
