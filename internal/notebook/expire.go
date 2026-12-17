// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package notebook

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"time"
	"unicode/utf8"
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

// Settled returns the settled notes that fit in limit bytes of text, what bears most on a question
// first: the ones of these subjects, then the ones that share words with the question, then the rest.
// People ask about jellyfin and not about the host it runs on, so a notebook that fits goes whole
// (#463). Between equals: the team's, pinned, about the installation, the most seen and the most
// recent. One that does not fit is passed over for the next.
func (s *Store) Settled(ctx context.Context, subjects []string, question string, limit int) ([]Note, error) {
	notes, err := load(ctx, s.db.Read(), `WHERE state = 'settled'`,
		`(written_by = 'person' OR confirmed_by IS NOT NULL) DESC, pinned DESC, subject = 'installation' DESC, seen DESC, last_seen DESC, id`)
	if err != nil {
		return nil, err
	}
	asked := telling(question)
	bears := make(map[int64]int, len(notes))
	for _, n := range notes {
		for w := range telling(n.Subject + " " + n.Text) {
			if asked[w] {
				bears[n.ID]++
			}
		}
		if slices.Contains(subjects, n.Subject) {
			bears[n.ID] += 1000
		}
	}
	slices.SortStableFunc(notes, func(a, b Note) int { return bears[b.ID] - bears[a.ID] })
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

// telling are the words of a text long enough to say what it is about.
func telling(text string) map[string]bool {
	out := map[string]bool{}
	for _, w := range words(text) {
		if utf8.RuneCountInString(w) >= 4 {
			out[w] = true
		}
	}
	return out
}
