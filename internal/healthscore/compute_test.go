// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package healthscore

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"math"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/query"
)

type fake func(expr string) ([]query.Sample, error)

func (q fake) Vector(_ context.Context, expr string, _ time.Time) ([]query.Sample, error) {
	return q(expr)
}

func sample(v float64, kv ...string) query.Sample {
	l := map[string]string{}
	for i := 0; i < len(kv); i += 2 {
		l[kv[i]] = kv[i+1]
	}
	return query.Sample{Labels: l, Value: v}
}

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

var t0 = time.Unix(1_800_000_000, 0)

// A querier that answers like a small fleet: web has history and a slow hour, nas has little
// history, bare has no host check.
func fleet(asked *[]string) fake {
	return func(expr string) ([]query.Sample, error) {
		if asked != nil {
			*asked = append(*asked, expr)
		}
		switch {
		case strings.HasPrefix(expr, "sum by (host, check, state)"):
			return []query.Sample{
				sample(8000, "host", "web", "check", "ping", "state", "up"),
				sample(400, "host", "web", "check", "ping", "state", "down"),
				// another check of the same host: not the host's
				sample(0, "host", "web", "check", "port", "state", "up"),
				sample(100, "host", "web", "check", "port", "state", "down"),
				sample(5000, "host", "nas", "check", "ping", "state", "up"),
			}, nil
		case strings.HasPrefix(expr, "count_over_time") && strings.HasSuffix(expr, "[1h:1m])"):
			return []query.Sample{sample(60, "host", "web", "check", "ping"), sample(5, "host", "nas", "check", "ping")}, nil
		case strings.HasPrefix(expr, "quantile_over_time(0.5, ") && strings.HasSuffix(expr, "[1h:1m])"):
			return []query.Sample{sample(0.030, "host", "web", "check", "ping"), sample(0.9, "host", "nas", "check", "ping")}, nil
		case strings.HasPrefix(expr, "count_over_time") && strings.HasSuffix(expr, "[7d:1h])"):
			return []query.Sample{sample(160, "host", "web", "check", "ping"), sample(20, "host", "nas", "check", "ping")}, nil
		case strings.HasPrefix(expr, "quantile_over_time(0.5, ") && strings.HasSuffix(expr, "[7d:10m])"):
			return []query.Sample{sample(0.010, "host", "web", "check", "ping"), sample(0.001, "host", "nas", "check", "ping")}, nil
		case strings.Contains(expr, "node_hwmon_temp_celsius"):
			return []query.Sample{sample(84, "host", "web"), sample(50, "host", "stranger"), sample(61, "host", "bare")}, nil
		}
		return nil, errors.New("unexpected query " + expr)
	}
}

var fleetSubjects = []Subject{{"web", "ping"}, {"nas", "ping"}, {"bare", ""}}

func TestRead(t *testing.T) {
	var asked []string
	r := &Reader{Query: fleet(&asked), Log: quiet()}
	got, partial, err := r.Read(context.Background(), fleetSubjects, t0)
	if err != nil || len(partial) != 0 {
		t.Fatalf("%v %v", err, partial)
	}
	web := got["web"]
	if want := 8000.0 / 8400 * 100; math.Abs(*web.AvailabilityPct-want) > 1e-9 {
		t.Errorf("web availability = %v, want %v", *web.AvailabilityPct, want)
	}
	if *web.LatencyNowS != 0.030 || *web.LatencyUsualS != 0.010 || *web.TempC != 84 {
		t.Errorf("web = %+v", web)
	}
	// nas: 5 minutes of successful runs in the hour is not "now", and 20 hours is not a history.
	if nas := got["nas"]; *nas.AvailabilityPct != 100 || nas.LatencyNowS != nil || nas.LatencyUsualS != nil {
		t.Errorf("nas has no history for latency: %+v", nas)
	}
	if bare := got["bare"]; bare.AvailabilityPct != nil || *bare.TempC != 61 {
		t.Errorf("bare = %+v", bare)
	}
	if _, ok := got["stranger"]; ok {
		t.Error("a host that is not asked about was measured")
	}
	// Availability, the hour (twice), the week (twice), the temperature.
	if len(asked) != 6 {
		t.Errorf("asked %d queries: %v", len(asked), asked)
	}
	// The temperature is an average of 5 minutes, not one reading.
	if !strings.Contains(strings.Join(asked, " "), "avg_over_time(node_hwmon_temp_celsius") {
		t.Errorf("no query for the 5 minute temperature: %v", asked)
	}
}

// A day of availability and a week of latency are not read at every request: the minute's figures
// are reused for a minute, and the week's for an hour.
func TestReadKeepsFiguresForTheirTime(t *testing.T) {
	var n atomic.Int64
	q := fleet(nil)
	var week atomic.Int64
	r := &Reader{Query: fake(func(expr string) ([]query.Sample, error) {
		n.Add(1)
		if strings.HasSuffix(expr, "[7d:1h])") || strings.HasSuffix(expr, "[7d:10m])") {
			week.Add(1)
		}
		return q(expr)
	}), Log: quiet()}
	read := func(at time.Time) {
		if _, _, err := r.Read(context.Background(), fleetSubjects, at); err != nil {
			t.Fatal(err)
		}
	}
	read(t0)
	first := n.Load()
	read(t0.Add(30 * time.Second))
	if n.Load() != first {
		t.Error("the figures of the minute were read again within the minute")
	}
	read(t0.Add(90 * time.Second))
	if n.Load() == first || week.Load() != 2 {
		t.Errorf("after a minute: %d queries, the week read %d times (want 2: the count and the median, once)", n.Load(), week.Load())
	}
	read(t0.Add(time.Hour + time.Minute))
	if week.Load() != 4 {
		t.Errorf("after an hour the week was read %d times", week.Load())
	}
}

// Only the availability is required. A failed read of the rest leaves those figures out, is logged,
// and the answer says it was not counted: a score never goes up in silence.
func TestReadSaysWhatItCouldNotRead(t *testing.T) {
	ok := fleet(nil)
	r := &Reader{Query: fake(func(expr string) ([]query.Sample, error) {
		if strings.HasPrefix(expr, "sum by") {
			return ok(expr)
		}
		return nil, errors.New("too heavy")
	}), Log: quiet()}
	got, partial, err := r.Read(context.Background(), fleetSubjects, t0)
	if err != nil || *got["web"].AvailabilityPct == 0 || got["web"].TempC != nil || got["web"].LatencyNowS != nil {
		t.Fatalf("got %+v, %v", got["web"], err)
	}
	if len(partial) != 2 || partial[0] != PartialLatency || partial[1] != PartialTemperature {
		t.Errorf("partial = %v", partial)
	}
	r = &Reader{Query: fake(func(string) ([]query.Sample, error) { return nil, errors.New("down") }), Log: quiet()}
	if _, _, err := r.Read(context.Background(), fleetSubjects, t0); err == nil {
		t.Error("a failed availability query was swallowed")
	}
}

// A request that goes away does not spoil the figures: the read is not tied to it, and a read that
// ran out of time is not kept.
func TestReadIsNotTiedToTheRequest(t *testing.T) {
	var sawCancel atomic.Bool
	q := fleet(nil)
	r := &Reader{Query: queryCtx(func(ctx context.Context, expr string) ([]query.Sample, error) {
		if ctx.Err() != nil {
			sawCancel.Store(true)
		}
		return q(expr)
	}), Log: quiet()}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	got, partial, err := r.Read(ctx, fleetSubjects, t0)
	if err != nil || sawCancel.Load() || len(partial) != 0 || got["web"].LatencyUsualS == nil {
		t.Errorf("a cancelled request spoiled the read: %v %v %v", err, partial, sawCancel.Load())
	}

}

// The real query engine does not return context.DeadlineExceeded: it returns a *query.Error of kind
// timeout (or unavailable) that wraps it. A read of the hour that ran out of time is not kept, so
// the next request tries again; the week that ran out of time is not tried at every request.
func TestReadDoesNotKeepWhatRanOutOfTime(t *testing.T) {
	q := fleet(nil)
	timeoutErr := &query.Error{Kind: query.KindTimeout, Err: errors.New("query timed out")}
	if !isCancel(timeoutErr) || !isCancel(&query.Error{Kind: query.KindUnavailable, Err: errors.New("busy")}) ||
		isCancel(&query.Error{Kind: query.KindBadData, Err: errors.New("bad")}) {
		t.Fatal("isCancel does not read the query layer's errors")
	}

	var hourFails atomic.Bool
	hourFails.Store(true)
	r := &Reader{Query: fake(func(expr string) ([]query.Sample, error) {
		if hourFails.Load() && strings.HasSuffix(expr, "[1h:1m])") {
			return nil, timeoutErr
		}
		return q(expr)
	}), Log: quiet()}
	_, partial, _ := r.Read(context.Background(), fleetSubjects, t0)
	if len(partial) != 1 || partial[0] != PartialLatency {
		t.Fatalf("a timeout was not reported: %v", partial)
	}
	hourFails.Store(false)
	got, partial, _ := r.Read(context.Background(), fleetSubjects, t0.Add(time.Second))
	if len(partial) != 0 || got["web"].LatencyNowS == nil {
		t.Errorf("a result that ran out of time was kept: %v %+v", partial, got["web"])
	}

	// The week: out of time once, left alone for two minutes, then tried again.
	var week atomic.Int64
	weekFails := true
	r = &Reader{Query: fake(func(expr string) ([]query.Sample, error) {
		if strings.HasSuffix(expr, "[7d:1h])") {
			week.Add(1)
			if weekFails {
				return nil, timeoutErr
			}
		}
		return q(expr)
	}), Log: quiet()}
	_, partial, _ = r.Read(context.Background(), fleetSubjects, t0)
	if week.Load() != 1 || len(partial) != 1 || partial[0] != PartialLatency {
		t.Fatalf("week reads %d, partial %v", week.Load(), partial)
	}
	_, _, _ = r.Read(context.Background(), fleetSubjects, t0.Add(FastTTL+time.Second))
	if week.Load() != 1 {
		t.Errorf("the week was tried again at the next request: %d", week.Load())
	}
	weekFails = false
	got, partial, _ = r.Read(context.Background(), fleetSubjects, t0.Add(timeoutBackoff+2*time.Second))
	if week.Load() != 2 || len(partial) != 0 || got["web"].LatencyUsualS == nil {
		t.Errorf("after the back-off: week reads %d, partial %v", week.Load(), partial)
	}
}

// A required read that failed is remembered for a few seconds, not retried by every request; and a
// request waiting its turn gives up when its own context ends.
func TestReadFailureIsRememberedAndWaitersGiveUp(t *testing.T) {
	var calls atomic.Int64
	r := &Reader{Query: fake(func(string) ([]query.Sample, error) {
		calls.Add(1)
		return nil, errors.New("store down")
	}), Log: quiet()}
	for i := 0; i < 3; i++ {
		if _, _, err := r.Read(context.Background(), fleetSubjects, t0.Add(time.Duration(i)*time.Second)); err == nil {
			t.Fatal("a failed availability read was swallowed")
		}
	}
	if calls.Load() != 1 {
		t.Errorf("a failed read was repeated: %d queries", calls.Load())
	}
	if _, _, err := r.Read(context.Background(), fleetSubjects, t0.Add(failTTL+time.Second)); err == nil || calls.Load() != 2 {
		t.Errorf("after %v the read was not tried again: %d", failTTL, calls.Load())
	}

	// Someone is refreshing: a second request waits, and leaves when its context is done.
	release := make(chan struct{})
	started := make(chan struct{}, 1)
	r = &Reader{Query: fake(func(expr string) ([]query.Sample, error) {
		select {
		case started <- struct{}{}:
		default:
		}
		<-release
		return fleet(nil)(expr)
	}), Log: quiet()}
	done := make(chan struct{})
	go func() {
		_, _, _ = r.Read(context.Background(), fleetSubjects, t0)
		close(done)
	}()
	<-started
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, _, err := r.Read(ctx, fleetSubjects, t0); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("a waiter stayed past its context: %v", err)
	}
	close(release)
	<-done
}

// A clock that stands still, or steps back, finds the figures fresh.
func TestReadWithAClockThatDoesNotAdvance(t *testing.T) {
	var n atomic.Int64
	q := fleet(nil)
	r := &Reader{Query: fake(func(expr string) ([]query.Sample, error) { n.Add(1); return q(expr) }), Log: quiet()}
	_, _, _ = r.Read(context.Background(), fleetSubjects, t0)
	first := n.Load()
	_, _, _ = r.Read(context.Background(), fleetSubjects, t0)
	_, _, _ = r.Read(context.Background(), fleetSubjects, t0.Add(-time.Second))
	if n.Load() != first {
		t.Errorf("figures read again with the clock standing still or back: %d vs %d", n.Load(), first)
	}
}

type queryCtx func(ctx context.Context, expr string) ([]query.Sample, error)

func (q queryCtx) Vector(ctx context.Context, expr string, _ time.Time) ([]query.Sample, error) {
	return q(ctx, expr)
}

func TestReadQuotesCheckNames(t *testing.T) {
	var expr string
	q := fake(func(e string) ([]query.Sample, error) {
		if expr == "" {
			expr = e
		}
		return nil, nil
	})
	r := &Reader{Query: q, Log: quiet()}
	_, _, _ = r.Read(context.Background(), []Subject{{"a", `ping "x" (1)`}}, t0)
	if !strings.Contains(expr, `check=~"ping \"x\" \\(1\\)"`) {
		t.Errorf("expr = %s", expr)
	}
}

// A host observed for less than an hour has no availability: the first runs of a new host are not a
// loss of 50 points (#511).
func TestAvailabilityNeedsAnHourObserved(t *testing.T) {
	short := fake(func(expr string) ([]query.Sample, error) {
		if strings.HasPrefix(expr, "sum by") {
			return []query.Sample{
				sample(3000, "host", "web", "check", "ping", "state", "up"),
				sample(500, "host", "web", "check", "ping", "state", "down"),
				sample(3600, "host", "nas", "check", "ping", "state", "up"),
			}, nil
		}
		return nil, nil
	})
	r := &Reader{Query: short, Log: quiet()}
	got, _, err := r.Read(context.Background(), []Subject{{Host: "web", Check: "ping"}, {Host: "nas", Check: "ping"}}, t0)
	if err != nil || got["web"].AvailabilityPct != nil || got["nas"].AvailabilityPct == nil || *got["nas"].AvailabilityPct != 100 {
		t.Errorf("got %+v %+v, %v", got["web"], got["nas"], err)
	}
}
