// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package investigate

import (
	"context"
	"time"

	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/hostaccess"
)

// autoWindow: only incidents opened this recently start a session by themselves, so switching the
// feature on never sends the AI into old incidents.
const autoWindow = time.Hour

// RunAuto starts a session by itself (User Story 4) for each incident that opened on a host whose
// access repairs by itself: once the incident was confirmed (its first notification went out),
// never while it is in maintenance, and only when eligible says so (not from the settling of spec
// 101, not a host On demand or disabled). An incident gets one session by itself at most.
func (s *Service) RunAuto(ctx context.Context, every time.Duration, eligible func(ctx context.Context, incidentID int64, host string) bool) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.AutoStep(ctx, eligible)
		}
	}
}

// AutoStep is one round of RunAuto.
func (s *Service) AutoStep(ctx context.Context, eligible func(ctx context.Context, incidentID int64, host string) bool) {
	if s.Enabled != nil && !s.Enabled(ctx) {
		return
	}
	if s.CapReached != nil && s.CapReached(ctx) { // past the cap a session would end at once, after an SSH login and a timeline line
		return
	}
	rows, err := s.DB.Read().QueryContext(ctx, `SELECT i.id, i.root FROM incidents i WHERE i.state = 'open' AND i.notified = 1
		AND i.maintenance = 0 AND i.merged_into IS NULL AND i.opened_at >= ?
		AND NOT EXISTS (SELECT 1 FROM investigations v WHERE v.incident_id = i.id AND v.trigger = 'auto') ORDER BY i.id`,
		db.FormatTime(s.Clock.Now().Add(-autoWindow)))
	if err != nil {
		return
	}
	type cand struct {
		id   int64
		root string
	}
	var cands []cand
	for rows.Next() {
		var c cand
		if rows.Scan(&c.id, &c.root) == nil {
			cands = append(cands, c)
		}
	}
	_ = rows.Close()
	for _, c := range cands {
		host, ok := s.HostOf(c.root)
		if !ok || host == "" {
			continue
		}
		t, err := s.Access.For(ctx, host)
		if err != nil || t.Mode != hostaccess.RepairAuto || eligible != nil && !eligible(ctx, c.id, host) {
			continue
		}
		if _, err := s.Start(ctx, c.id, "auto"); err != nil && s.Log != nil {
			s.Log.Info("the AI did not start by itself", "incident", c.id, "err", err)
		}
	}
}
