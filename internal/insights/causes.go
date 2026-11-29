// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package insights

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/rbferreira/epiak/internal/db"
)

// HitRate is how many probable causes were rated, how many of those were right, and how many
// were never rated.
type HitRate struct {
	Rated   int `json:"rated"`
	Right   int `json:"right"`
	Unrated int `json:"unrated"`
}

// CauseRates splits the probable cause's hit rate by who wrote it: the rules, or a model.
type CauseRates struct {
	Rules HitRate `json:"rules"`
	Model HitRate `json:"model"`
}

// causeRates counts each author over the incidents opened in the period where it said something
// (spec 090): the rules over those with candidates, the model over those with its text. An incident
// with both counts for both, each with its own rating. Incidents without a cause are not counted.
func causeRates(ctx context.Context, d *db.DB, rows []row, cur period) (CauseRates, error) {
	in := map[int64]bool{}
	for _, r := range rows {
		if cur.has(r.opened) {
			in[r.id] = true
		}
	}
	var out CauseRates
	if len(in) == 0 {
		return out, nil
	}
	res, err := d.Read().QueryContext(ctx, `SELECT c.incident_id, c.candidates != '[]', c.model_text IS NOT NULL, rr.verdict, rm.verdict
		FROM incident_causes c JOIN incidents i ON i.id = c.incident_id
		LEFT JOIN cause_ratings rr ON rr.incident_id = c.incident_id AND rr.of = 'rules'
		LEFT JOIN cause_ratings rm ON rm.incident_id = c.incident_id AND rm.of = 'model'
		WHERE i.opened_at >= ? AND i.opened_at < ? AND (c.candidates != '[]' OR c.model_text IS NOT NULL)`,
		db.FormatTime(cur.from), db.FormatTime(cur.to))
	if err != nil {
		return out, fmt.Errorf("insights: causes: %w", err)
	}
	defer func() { _ = res.Close() }()
	count := func(h *HitRate, verdict sql.NullString) {
		switch {
		case !verdict.Valid:
			h.Unrated++
		case verdict.String == "up":
			h.Rated++
			h.Right++
		default:
			h.Rated++
		}
	}
	for res.Next() {
		var id int64
		var rules, model bool
		var rulesVerdict, modelVerdict sql.NullString
		if err := res.Scan(&id, &rules, &model, &rulesVerdict, &modelVerdict); err != nil {
			return out, err
		}
		if !in[id] {
			continue // filtered out by search or label
		}
		if rules {
			count(&out.Rules, rulesVerdict)
		}
		if model {
			count(&out.Model, modelVerdict)
		}
	}
	return out, res.Err()
}
