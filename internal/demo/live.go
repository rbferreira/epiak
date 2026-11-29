// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package demo

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/checks"
	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/probe"
	tsstore "github.com/rbferreira/epiak/internal/store"
)

// LiveStep is how often the demo writes new host samples, so the charts move.
const LiveStep = 30 * time.Second

// maxCatchUp bounds how much of the time between the end of the history and the server's start
// is filled in; beyond it the gap stays a gap.
const maxCatchUp = 30 * time.Minute

// Failure says why a check fails at t, and whether it does. The reason is that of the outage that
// covers it; a check that fails only because what it runs on is out times out.
func (sc *Scenario) Failure(host, check string, t time.Time) (string, bool) {
	for i := range sc.outages {
		o := &sc.outages[i]
		if !sc.covers(o, host, check, t) {
			continue
		}
		if o.check != "" || o.host == host {
			return o.reason, true
		}
		return "@timeout", true
	}
	return "", false
}

// Prober answers for the fake targets without touching the network: what the scenario says the
// check sees at that moment. Give it to checks.Scheduler.SetProber.
func (d *Demo) Prober() checks.ProberFunc {
	return func(c inventory.Check, _ string, now func() time.Time) (probe.Prober, error) {
		return &answer{sc: d.Scenario, host: c.Host, check: c.Name, tls: c.Type == inventory.TypeTLS, speed: c.Type == inventory.TypeSpeed, now: now}, nil
	}
}

type answer struct {
	sc          *Scenario
	host, check string
	tls, speed  bool
	now         func() time.Time
}

func (a *answer) Run(context.Context) probe.Result {
	t := a.now()
	lat := time.Duration(a.sc.LatencyMs(a.host, a.check, t) * float64(time.Millisecond))
	r := probe.Result{Up: true, Latency: lat}
	if a.tls {
		r.NotAfter = a.sc.CertExpiry(a.host, t)
	}
	if a.speed {
		r.DownloadBps, r.UploadBps = a.sc.SpeedDown(t), a.sc.SpeedUp(t)
	}
	if reason, down := a.sc.Failure(a.host, a.check, t); down {
		r.Up, r.Reason, r.Latency = false, reason, failureLatency(reason, lat)
	}
	return r
}

// failureLatency is how long a failing check takes: an error answer is quick, anything else times
// out.
func failureLatency(reason string, normal time.Duration) time.Duration {
	if strings.HasPrefix(reason, "@http_status") {
		return normal * 12 / 10
	}
	if strings.HasPrefix(reason, "@speed_") { // it ran and measured: the time is the normal one
		return normal
	}
	return 10 * time.Second
}

// Writer is where the live samples go: the time-series store.
type Writer interface {
	Appender(ctx context.Context) tsstore.Appender
}

// RunLive keeps writing host samples every LiveStep until ctx ends, after filling in the time
// between the end of the history and now. The checks are written by the scheduler as usual.
func (d *Demo) RunLive(ctx context.Context, w Writer, clk clock.Clock, log *slog.Logger) {
	write := func(at time.Time, step time.Duration) {
		app := w.Appender(ctx)
		if _, err := d.gen.Emit(app, at, step, false); err != nil {
			_ = app.Rollback()
			log.Warn("demo: writing live samples failed", "err", err)
			return
		}
		if err := app.Commit(); err != nil {
			log.Warn("demo: writing live samples failed", "err", err)
		}
	}
	now := clk.Now().Truncate(time.Second)
	if gap := now.Sub(d.gen.last); gap > 0 && gap <= maxCatchUp {
		for t := d.gen.last.Add(fineStep); !t.After(now); t = t.Add(fineStep) {
			write(t, fineStep)
		}
	} else if gap > maxCatchUp {
		d.gen.last = now.Add(-LiveStep)
	}
	tick := clk.NewTicker(LiveStep)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C():
			write(clk.Now().Truncate(time.Second), LiveStep)
		}
	}
}
