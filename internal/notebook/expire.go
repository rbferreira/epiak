// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package notebook

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// Rules of age (FR-005), in days of the installation's zone.
const (
	patternFloor   = 60  // a pattern with a period is never archived sooner
	patternNoEvery = 180 // a pattern without a period
	tentativeLife  = 60
	deletedAfter   = 90 * 24 * time.Hour
)

// ageCodes are the reasons Expire archives with.
var ageCodes = []string{"subject_gone", "pattern_absent", "not_seen"}

// Expire applies the rules of age, before each night and without a model: a note whose subject is
// gone is archived, confirmed or not; then, for notes no person confirmed, a pattern due twice and
// not seen after at least 60 days, a pattern without a period after 180, a tentative note not seen
// for 60. Nothing pinned is touched. Archived notes are deleted 90 days later. It returns how many
// notes it archived or deleted.
func (s *Store) Expire(ctx context.Context, now time.Time) (int, error) {
	loc := s.zone()
	today := date(now.In(loc).Format(time.DateOnly))
	changed := 0
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		notes, err := load(ctx, tx, "", "id")
		if err != nil {
			return err
		}
		alive := map[string]bool{}
		for i := range notes {
			n := &notes[i]
			if n.Pinned {
				continue
			}
			if n.State == Archived {
				if n.ArchivedAt != nil && !now.Before(n.ArchivedAt.Add(deletedAfter)) {
					if _, err := tx.ExecContext(ctx, `DELETE FROM agent_notes WHERE id = ?`, n.ID); err != nil {
						return fmt.Errorf("notebook: expire: %w", err)
					}
					changed++
				}
				continue
			}
			ok, known := alive[n.Subject]
			if !known {
				if ok, err = exists(ctx, tx, n.Subject); err != nil {
					return err
				}
				alive[n.Subject] = ok
			}
			absent := int(today.Sub(date(n.LastSeen)).Hours() / 24)
			why := ""
			switch {
			case !ok:
				why = "subject_gone"
			case n.ConfirmedBy != "" || n.LastSeen == "":
			case n.Kind == Pattern && n.EveryS > 0 && absent >= patternFloor && dueTwice(n, now, loc):
				why = "pattern_absent"
			case n.Kind == Pattern && n.EveryS == 0 && absent >= patternNoEvery:
				why = "not_seen"
			case n.State == Tentative && absent >= tentativeLife:
				why = "not_seen"
			}
			if why == "" {
				continue
			}
			n.State, n.ArchivedAt, n.WhyArchived, n.UpdatedAt = Archived, &now, why, now
			n.Version++
			if err := put(ctx, tx, n); err != nil {
				return err
			}
			changed++
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return changed, nil
}

// date is a day as midnight UTC, so that days subtract to whole days whatever the zone does.
func date(day string) time.Time {
	t, _ := time.Parse(time.DateOnly, day)
	return t
}

// dueTwice: two periods have passed since the end of the last day it was seen.
func dueTwice(n *Note, now time.Time, loc *time.Location) bool {
	d := date(n.LastSeen)
	end := time.Date(d.Year(), d.Month(), d.Day()+1, 0, 0, 0, 0, loc)
	return !now.Before(end.Add(2 * time.Duration(n.EveryS) * time.Second))
}

// Settled returns the settled notes of these subjects and of the installation that fit in limit
// bytes of text: pinned first, then the most seen, then the most recently seen. One that does not
// fit is passed over for the next.
func (s *Store) Settled(ctx context.Context, subjects []string, limit int) ([]Note, error) {
	args := []any{Installation}
	for _, sub := range subjects {
		args = append(args, sub)
	}
	notes, err := load(ctx, s.db.Read(), `WHERE state = 'settled' AND subject IN (?`+strings.Repeat(", ?", len(subjects))+`)`,
		`pinned DESC, seen DESC, last_seen DESC, id`, args...)
	if err != nil {
		return nil, err
	}
	out := []Note{}
	used := 0
	for _, n := range notes {
		if used+len(n.Text) <= limit {
			used += len(n.Text)
			out = append(out, n)
		}
	}
	return out, nil
}
