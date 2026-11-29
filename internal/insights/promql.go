// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package insights

import (
	"context"
	"fmt"

	"github.com/rbferreira/epiak/internal/db"
)

// promqlRates is how many PromQL suggestions were rated in the period, how many were right, and how
// many answers were not rated: the calls answered in the period less those rated (spec 072, FR-014).
// Suggestions are not about an object, so search and label filters do not apply to them.
func promqlRates(ctx context.Context, d *db.DB, cur period) (HitRate, error) {
	var h HitRate
	from, to := db.FormatTime(cur.from), db.FormatTime(cur.to)
	var answered int
	if err := d.Read().QueryRowContext(ctx, `SELECT COUNT(*) FROM ai_calls
		WHERE feature = 'promql_assist' AND outcome = 'done' AND at >= ? AND at < ?`, from, to).Scan(&answered); err != nil {
		return h, fmt.Errorf("insights: promql calls: %w", err)
	}
	rows, err := d.Read().QueryContext(ctx, `SELECT verdict FROM promql_ratings WHERE rated_at >= ? AND rated_at < ?`, from, to)
	if err != nil {
		return h, fmt.Errorf("insights: promql ratings: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var verdict string
		if err := rows.Scan(&verdict); err != nil {
			return h, err
		}
		h.Rated++
		if verdict == "up" {
			h.Right++
		}
	}
	if err := rows.Err(); err != nil {
		return h, err
	}
	h.Unrated = max(answered-h.Rated, 0)
	return h, nil
}
