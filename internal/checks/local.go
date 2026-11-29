// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package checks

import (
	"context"
	"fmt"
	"time"

	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/store"
)

// Record takes a result of a local check, which its host's agent ran (spec 003, research R12).
// Like a run of the server's own checks, it goes to the incident engine, becomes the check's
// status and is written as the same series; a number the command printed is written too.
func (s *Scheduler) Record(ctx context.Context, c inventory.Check, up bool, reason string, took time.Duration,
	value *float64, at time.Time) {
	key := c.Key()
	s.reporter.Report(key, !up, reason, at)
	ms := float64(took.Microseconds()) / 1000
	st := Status{State: "up", LastResultAt: &at, LatencyMs: &ms, LastError: reason}
	state, upValue := "up", 1.0
	if !up {
		st.State, state, upValue = "down", "down", 0
	}
	s.mu.Lock()
	s.external[c.ID] = &st
	s.mu.Unlock()
	maintenance := s.reporter.Excused(key, at)
	ts := at.UnixMilli()
	app := s.sink.Appender(ctx)
	_, _ = app.Append(0, store.Labels(labelsOf(c, MetricUp)...), ts, upValue)
	_, _ = app.Append(0, store.Labels(labelsOf(c, MetricLatency)...), ts, took.Seconds())
	_, _ = app.Append(0, store.Labels(labelsOf(c, MetricSeconds, "maintenance", fmt.Sprint(maintenance), "state", state)...),
		ts, c.Interval().Seconds())
	if value != nil {
		_, _ = app.Append(0, store.Labels("__name__", MetricLocalValue, "host", c.Host, "check", c.Name), ts, *value)
	}
	if err := app.Commit(); err != nil {
		s.log.Warn("writing local check results failed", "check", c.DisplayName(), "err", err)
	}
}
