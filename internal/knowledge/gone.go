// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package knowledge

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"
)

// MarkGone fills what an entry points at that no longer exists: hosts, checks and targets removed
// from the inventory, and incidents no longer in history (spec FR-006). Other subjects (labels,
// agents, thresholds, Epiak's objects) are never marked.
func (s *Store) MarkGone(ctx context.Context, e *Entry) error {
	exists := func(q string, arg any) (bool, error) {
		var one int
		err := s.DB.Read().QueryRowContext(ctx, q, arg).Scan(&one)
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		return err == nil, err
	}
	for _, sub := range e.Subjects {
		kind, rest, _ := strings.Cut(sub, ":")
		var ok bool
		var err error
		switch kind {
		case "host":
			ok, err = exists(`SELECT 1 FROM hosts WHERE name = ?`, rest)
		case "check":
			id, perr := strconv.ParseInt(strings.SplitN(rest, "/", 2)[0], 10, 64)
			if perr != nil {
				continue
			}
			ok, err = exists(`SELECT 1 FROM checks WHERE id = ?`, id)
		case "target":
			ok, err = exists(`SELECT 1 FROM targets WHERE name = ?`, rest)
		default:
			continue
		}
		if err != nil {
			return err
		}
		if !ok {
			e.SubjectsGone = append(e.SubjectsGone, sub)
		}
	}
	for _, id := range e.Incidents {
		ok, err := exists(`SELECT 1 FROM incidents WHERE id = ?`, id)
		if err != nil {
			return err
		}
		if !ok {
			e.IncidentsGone = append(e.IncidentsGone, id)
		}
	}
	return nil
}
