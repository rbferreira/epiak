// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package healthscore

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/rbferreira/epiak/internal/query"
)

// Querier runs an instant query: query.Engine.
type Querier interface {
	Vector(ctx context.Context, expr string, ts time.Time) ([]query.Sample, error)
}

// Subject is a host and the check that decides its state, whose series the score reads.
type Subject struct {
	Host  string
	Check string // "" when the host has no host check: only its temperature is read
}

// Measures are the figures read from the series, per host. A nil one is "no data".
type Measures struct {
	AvailabilityPct *float64
	LatencyNowS     *float64
	LatencyUsualS   *float64
	TempC           *float64
}

// What could not be read: the answer says so, and a score without it costs nothing for it.
const (
	PartialLatency     = "latency"
	PartialTemperature = "temperature"
	// PartialIncidents: an open incident whose threshold could not be read was not charged (spec 100).
	PartialIncidents = "incidents"
)

// How long figures are reused. The week of latency is the expensive read, so it has its own, longer
// life; a failed read is tried again after retryAfter, not at every request.
const (
	FastTTL    = time.Minute
	SlowTTL    = time.Hour
	retryAfter = 5 * time.Minute
	// timeoutBackoff is the shorter wait after a read that ran out of time; failTTL is how long a
	// failed availability read is remembered.
	timeoutBackoff = 2 * time.Minute
	failTTL        = 10 * time.Second
	// readTimeout bounds one refresh. A refresh does not belong to the request that started it (a
	// request that goes away must not spoil what the next one reads), so it has a limit of its own.
	readTimeout = 45 * time.Second
)

// quote makes a value a PromQL string.
func quote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(s) + `"`
}

// Reader reads the figures of the score and keeps them: the day of availability, the hour of
// latency and the temperature for a minute, the week of latency for an hour. One refresh runs at a
// time; whoever asks meanwhile waits for it, as long as its own request lasts, and shares its answer.
type Reader struct {
	Query Querier
	Log   *slog.Logger

	once    sync.Once
	sem     chan struct{} // one refresh at a time; a channel, so a waiter can give up
	fast    fastFigures
	slow    slowFigures
	slowTry time.Time // the next time a failed week may be tried again
	failAt  time.Time // when the required read last failed, and with what
	failErr error
}

// acquire waits for its turn, or for ctx to end.
func (r *Reader) acquire(ctx context.Context) error {
	r.once.Do(func() { r.sem = make(chan struct{}, 1) })
	// A free turn is taken even by a request that is already cancelled (select would pick at random
	// between the two ready cases): the refresh is not tied to it, and the next request finds it.
	select {
	case r.sem <- struct{}{}:
		return nil
	default:
	}
	select {
	case r.sem <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (r *Reader) release() { <-r.sem }

type fastFigures struct {
	at       time.Time
	measures map[string]Measures
	partial  []string
	ok       bool
}

// slowFigures is the usual latency of each host, over the last 7 days.
type slowFigures struct {
	at    time.Time
	usual map[string]float64 // host → median; only hosts with enough history
	ok    bool
}

func (r *Reader) log() *slog.Logger {
	if r.Log != nil {
		return r.Log
	}
	return slog.Default()
}

// Read returns the figures of every subject at now, and what could not be read. Only the
// availability is required: a failed read of the others leaves their figures out and says so.
func (r *Reader) Read(ctx context.Context, subjects []Subject, now time.Time) (map[string]Measures, []string, error) {
	if err := r.acquire(ctx); err != nil {
		return nil, nil, err
	}
	defer r.release()
	// A clock that stands still or steps back (a frozen test clock, a correction) finds the figures
	// fresh: only a full TTL ahead makes them old.
	if r.fast.ok && now.Sub(r.fast.at) < FastTTL {
		return r.merge(subjects), r.partialNow(), nil
	}
	// A required read that just failed is not tried again at every request.
	if r.failErr != nil && now.Sub(r.failAt) < failTTL {
		return nil, nil, r.failErr
	}
	// Detached: if the request that got here is cancelled, the refresh still finishes and the next
	// request finds it.
	dctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), readTimeout)
	defer cancel()
	fast, canceled, err := r.readFast(dctx, subjects, now)
	if err != nil {
		r.failAt, r.failErr = now, err
		return nil, nil, err
	}
	r.failErr = nil
	if (!r.slow.ok || now.Sub(r.slow.at) >= SlowTTL) && !now.Before(r.slowTry) {
		usual, err := r.readSlow(dctx, subjects, now)
		switch {
		case err == nil:
			r.slow = slowFigures{at: now, usual: usual, ok: true}
		case isCancel(err):
			// Out of time: not kept, and not tried at every request either.
			r.slowTry = now.Add(timeoutBackoff)
			r.log().Warn("health score: the week of latency was not read in time", "err", err)
		default:
			r.slowTry = now.Add(retryAfter)
			r.log().Warn("health score: the week of latency could not be read", "err", err)
		}
	}
	r.fast = fast
	r.fast.ok = !canceled // what failed by running out of time is not kept: the next request tries again
	r.fast.at = now
	return r.merge(subjects), r.partialNow(), nil
}

// merge puts the usual latency, where there is one, with the figures of the hour.
func (r *Reader) merge(subjects []Subject) map[string]Measures {
	out := make(map[string]Measures, len(subjects))
	for _, s := range subjects {
		m := r.fast.measures[s.Host]
		if u, ok := r.slow.usual[s.Host]; ok && m.LatencyNowS != nil {
			m.LatencyUsualS = &u
		} else {
			m.LatencyNowS = nil // a figure with nothing to compare to costs nothing
		}
		out[s.Host] = m
	}
	return out
}

// partialNow is what the kept figures lack: the hour's or the week's latency, the temperature.
func (r *Reader) partialNow() []string {
	p := slices.Clone(r.fast.partial)
	if !r.slow.ok && !slices.Contains(p, PartialLatency) {
		p = append(p, PartialLatency)
	}
	slices.Sort(p)
	return p
}

// hostCheckSelector matches the series of the host checks only, by name: the checks of a service
// are not the host's.
func hostCheckSelector(subjects []Subject) (sel string, checkOf map[string]string) {
	checkOf = map[string]string{}
	var names []string
	for _, s := range subjects {
		if s.Check == "" {
			continue
		}
		checkOf[s.Host] = s.Check
		if !slices.Contains(names, s.Check) {
			names = append(names, s.Check)
		}
	}
	if len(names) == 0 {
		return "", checkOf
	}
	slices.Sort(names)
	for i, n := range names {
		names[i] = regexp.QuoteMeta(n)
	}
	return fmt.Sprintf(`{host!="",check=~%s`, quote(strings.Join(names, "|"))), checkOf
}

// okLatency is the latency of the runs that succeeded: a failed run's latency is its timeout, and
// what is down is already paid for by availability and by "down now".
//
// The subqueries look at the series one instant at a time, and an instant only sees the last
// sample of the 5 minutes before it, so a host check that runs less often than that would never
// show. Each selector is wrapped in last_over_time over lookback, which holds a check up to a run
// every 15 minutes.
func okLatency(sel string) string {
	return `(last_over_time(epiak_check_latency_seconds` + sel + `}[` + lookback + `]) and on (host, check) ` +
		`(last_over_time(epiak_check_up` + sel + `}[` + lookback + `]) == 1))`
}

const lookback = "15m"

// isCancel says that a read failed because time ran out or it was cancelled, which says nothing of
// the figures: the context's own errors, and the query layer's wrapping of them (the engine turns a
// context error into a query.Error of kind timeout or unavailable).
func isCancel(err error) bool {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var qe *query.Error
	return errors.As(err, &qe) && (qe.Kind == query.KindTimeout || qe.Kind == query.KindUnavailable)
}

// readFast reads what changes within the hour: availability (required), the hour's latency and the
// temperature. canceled says that an optional read failed because time ran out.
func (r *Reader) readFast(ctx context.Context, subjects []Subject, now time.Time) (f fastFigures, canceled bool, err error) {
	f.measures = make(map[string]Measures, len(subjects))
	for _, s := range subjects {
		f.measures[s.Host] = Measures{}
	}
	set := func(host string, fn func(m *Measures)) {
		if m, ok := f.measures[host]; ok {
			fn(&m)
			f.measures[host] = m
		}
	}
	sel, checkOf := hostCheckSelector(subjects)
	if sel != "" {
		// Availability, as internal/sla does: time up over time observed, time in maintenance out.
		avail, err := r.Query.Vector(ctx, `sum by (host, check, state) (sum_over_time(epiak_check_seconds`+
			sel+`,maintenance="false"}[24h]))`, now)
		if err != nil {
			return f, false, err
		}
		up, down := map[string]float64{}, map[string]float64{}
		for _, s := range avail {
			h := s.Labels["host"]
			if checkOf[h] != s.Labels["check"] {
				continue
			}
			if s.Labels["state"] == "up" {
				up[h] += s.Value
			} else {
				down[h] += s.Value
			}
		}
		for h := range checkOf {
			if t := up[h] + down[h]; t >= AvailMinObservedS {
				p := up[h] / t * 100
				set(h, func(m *Measures) { m.AvailabilityPct = &p })
			}
		}

		// Latency of the last hour: the median of the minutes with a successful run, and only if
		// there are enough of them to be "now".
		count, errC := r.Query.Vector(ctx, `count_over_time(`+okLatency(sel)+`[1h:1m])`, now)
		med, errM := r.Query.Vector(ctx, `quantile_over_time(0.5, `+okLatency(sel)+`[1h:1m])`, now)
		if err := errors.Join(errC, errM); err != nil {
			f.partial = append(f.partial, PartialLatency)
			canceled = canceled || isCancel(err)
			r.log().Warn("health score: the latency of the last hour could not be read", "err", err)
		} else {
			enough := map[string]bool{}
			for _, s := range count {
				if s.Value >= LatencyMinNow && checkOf[s.Labels["host"]] == s.Labels["check"] {
					enough[s.Labels["host"]] = true
				}
			}
			for _, s := range med {
				if h := s.Labels["host"]; enough[h] && checkOf[h] == s.Labels["check"] {
					v := s.Value
					set(h, func(m *Measures) { m.LatencyNowS = &v })
				}
			}
		}
	}

	// Temperature: the host's own sensors, as a 5 minute average (the expression of the Linux
	// package's thresholds, which look at 5 minutes too). A guest is not scored for the heat of the
	// machine under it: that heat is the machine's.
	temps, err := r.Query.Vector(ctx, `max by (host) (avg_over_time(node_hwmon_temp_celsius{host!=""}[5m]) > 0 < 150)`, now)
	if err != nil {
		f.partial = append(f.partial, PartialTemperature)
		canceled = canceled || isCancel(err)
		r.log().Warn("health score: the temperature could not be read", "err", err)
	} else {
		for _, s := range temps {
			t := s.Value
			set(s.Labels["host"], func(m *Measures) { m.TempC = &t })
		}
	}
	return f, canceled, nil
}

// readSlow reads the usual latency of each host: the median of its last 7 days, for the hosts with
// at least LatencyMinHistoryHours hours of successful runs in them.
func (r *Reader) readSlow(ctx context.Context, subjects []Subject, now time.Time) (map[string]float64, error) {
	sel, checkOf := hostCheckSelector(subjects)
	if sel == "" {
		return map[string]float64{}, nil
	}
	hours, err := r.Query.Vector(ctx, `count_over_time(`+okLatency(sel)+`[7d:1h])`, now)
	if err != nil {
		return nil, err
	}
	have := map[string]bool{}
	for _, s := range hours {
		if s.Value >= LatencyMinHistoryHours && checkOf[s.Labels["host"]] == s.Labels["check"] {
			have[s.Labels["host"]] = true
		}
	}
	out := map[string]float64{}
	if len(have) == 0 {
		return out, nil
	}
	med, err := r.Query.Vector(ctx, `quantile_over_time(0.5, `+okLatency(sel)+`[7d:10m])`, now)
	if err != nil {
		return nil, err
	}
	for _, s := range med {
		if h := s.Labels["host"]; have[h] && checkOf[h] == s.Labels["check"] {
			out[h] = s.Value
		}
	}
	return out, nil
}
