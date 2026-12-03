// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package packages

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"

	"github.com/rbferreira/epiak/internal/query"
	"github.com/rbferreira/epiak/internal/store"
)

// Spec 101, FR-019 and acceptance 9: a container's exits in its host's first 10 minutes after a
// boot do not make a restart loop; a container that keeps exiting after them does, and so does one
// on a host up for long.
func TestRestartLoopIgnoresTheFirstMinutesAfterABoot(t *testing.T) {
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	dir := t.TempDir()
	s, err := store.Open(store.Config{RawDir: dir + "/raw", ArchiveDir: dir + "/rollups", Log: log})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	now := time.Now().Truncate(time.Minute)
	// exits is a container's exit count at a time since its host booted.
	hosts := map[string]struct {
		boot  time.Time
		exits func(since time.Duration) float64
	}{
		// Four exits in the first minute while its database starts, then it runs.
		"web1": {now.Add(-15 * time.Minute), func(d time.Duration) float64 { return min(4, float64(d/(15*time.Second))) }},
		// Exits every minute, past the first ten.
		"git1": {now.Add(-15 * time.Minute), func(d time.Duration) float64 { return float64(d / time.Minute) }},
		// Up for two hours, four exits in the last half hour.
		"nas1": {now.Add(-2 * time.Hour), func(d time.Duration) float64 {
			return min(4, max(0, float64((d-100*time.Minute)/(5*time.Minute))))
		}},
		// Booted five minutes ago and already fell three times.
		"media1": {now.Add(-5 * time.Minute), func(d time.Duration) float64 { return min(3, float64(d/time.Minute)) }},
	}
	app := s.Appender(ctx)
	for at := now.Add(-45 * time.Minute); !at.After(now); at = at.Add(30 * time.Second) {
		for host, h := range hosts {
			if at.Before(h.boot) {
				// Before the power cut the host had been up for hours and the container had never
				// fallen; the last samples are 7 minutes before the boot. The half hour the rule
				// reads still holds them.
				if (host == "web1" || host == "git1") && at.Before(h.boot.Add(-7*time.Minute)) {
					before := h.boot.Add(-6 * time.Hour)
					for _, smp := range []struct {
						l labels.Labels
						v float64
					}{
						{labels.FromStrings("__name__", "node_boot_time_seconds", "host", host), float64(before.Unix())},
						{labels.FromStrings("__name__", "epiak_container_exits_total", "host", host, "container", "app"), 0},
					} {
						if _, err := app.Append(0, smp.l, at.UnixMilli(), smp.v); err != nil {
							t.Fatal(err)
						}
					}
				}
				continue
			}
			for _, smp := range []struct {
				l labels.Labels
				v float64
			}{
				{labels.FromStrings("__name__", "node_boot_time_seconds", "host", host), float64(h.boot.Unix())},
				{labels.FromStrings("__name__", "epiak_container_exits_total", "host", host, "container", "app"), h.exits(at.Sub(h.boot))},
			} {
				if _, err := app.Append(0, smp.l, at.UnixMilli(), smp.v); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	if err := app.Commit(); err != nil {
		t.Fatal(err)
	}
	e := query.New(s.Queryable(), func(context.Context) (query.Limits, error) {
		return query.Limits{Timeout: 10 * time.Second, MaxSamples: 1_000_000, Concurrency: 2}, nil
	}, log)
	set, err := Load(query.Parse)
	if err != nil {
		t.Fatal(err)
	}
	var th *Threshold
	for i, x := range set.Get(Linux).Thresholds {
		if x.Name == "container_restart_loop" {
			th = &set.Get(Linux).Thresholds[i]
		}
	}
	if th == nil {
		t.Fatal("no container_restart_loop")
	}
	got, err := e.Vector(ctx, th.Expr, now)
	if err != nil {
		t.Fatal(err)
	}
	loops := map[string]bool{}
	for _, smp := range got {
		loops[smp.Labels["host"]] = smp.Value > th.Value
	}
	want := map[string]bool{"web1": false, "git1": true, "nas1": true, "media1": false}
	for host, w := range want {
		if v, ok := loops[host]; !ok || v != w {
			t.Errorf("%s: loop %v (present %v), want %v; all %v", host, v, ok, w, got)
		}
	}
}
