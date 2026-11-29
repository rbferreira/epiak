// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package healthscore

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/query"
	"github.com/rbferreira/epiak/internal/store"
)

// The real expressions, run by the real query engine over real series: the label matching of
// `and on (host, check)`, the subqueries, and seconds as the unit. The fake querier of the other
// tests would pass whatever the expressions said.

var dataNow = time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)

const minute = 60_000 // ms

type phase struct{ from, to time.Duration } // before now, from > to

func (p phase) has(ts int64) bool {
	ago := dataNow.UnixMilli() - ts
	return ago <= p.from.Milliseconds() && ago > p.to.Milliseconds()
}

var (
	outage      = phase{3 * time.Hour, 150 * time.Minute} // web is down for 30 minutes
	maintenance = phase{10 * time.Hour, 9 * time.Hour}    // and was in maintenance for an hour
	slowHour    = phase{time.Hour, 0}                     // and has been slow for the last hour
	hot         = phase{20 * time.Minute, 0}              // and hot for 20 minutes
	oneDay      = phase{24*time.Hour + time.Minute, 0}    // old has one day of data only
)

func writeFleet(t *testing.T, s *store.Store) {
	t.Helper()
	from := dataNow.Add(-8 * 24 * time.Hour)
	app := s.Appender(context.Background())
	add := func(l store.LabelSet, ts int64, v float64) {
		if _, err := app.Append(0, l, ts, v); err != nil {
			t.Fatal(err)
		}
	}
	series := func(name, host, check string, kv ...string) store.LabelSet {
		return store.Labels(append([]string{"__name__", name, "host", host, "check", check, "type", "ping"}, kv...)...)
	}
	for ts := from.UnixMilli(); ts < dataNow.UnixMilli(); ts += minute {
		for _, host := range []string{"web", "old"} {
			if host == "old" && !oneDay.has(ts) {
				continue
			}
			down := host == "web" && outage.has(ts)
			inMaint := host == "web" && maintenance.has(ts)
			up, lat := 1.0, 0.010
			state := "up"
			if down || inMaint {
				up, lat, state = 0, 2.0, "down" // a failed run's latency is its timeout
			}
			if host == "web" && slowHour.has(ts) {
				lat = 0.040
			}
			add(series("epiak_check_up", host, "ping"), ts, up)
			add(series("epiak_check_latency_seconds", host, "ping"), ts, lat)
			add(series("epiak_check_seconds", host, "ping", "maintenance", map[bool]string{true: "true", false: "false"}[inMaint], "state", state), ts, 60)
		}
		// A host whose check runs every 10 minutes: an instant sees only 5 minutes back, so it needs
		// the look-back of the expressions to have a latency at all.
		if ts%(10*minute) == 0 {
			add(series("epiak_check_up", "poll", "ping"), ts, 1)
			add(series("epiak_check_latency_seconds", "poll", "ping"), ts, 0.020)
		}
		// A service of web, down all the time: not the host's.
		add(series("epiak_check_seconds", "web", "port", "maintenance", "false", "state", "down"), ts, 60)
		add(series("epiak_check_latency_seconds", "web", "port"), ts, 9)
		add(series("epiak_check_up", "web", "port"), ts, 0)
		// Temperature of web: warm, then hot for the last 20 minutes (a 5 minute average sees it).
		temp := 60.0
		if hot.has(ts) {
			temp = 92
		}
		add(store.Labels("__name__", "node_hwmon_temp_celsius", "host", "web", "chip", "c0", "sensor", "temp1"), ts, temp)
	}
	if err := app.Commit(); err != nil {
		t.Fatal(err)
	}
}

func TestMeasuresFromRealSeries(t *testing.T) {
	dir := t.TempDir()
	raw := filepath.Join(dir, "raw")
	if err := os.MkdirAll(raw, 0o700); err != nil {
		t.Fatal(err)
	}
	s, err := store.Open(store.Config{RawDir: raw, ArchiveDir: filepath.Join(dir, "rollups"), Log: quiet(), Clock: clock.NewFake(dataNow)})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	writeFleet(t, s)
	e := query.New(s.Queryable(), func(context.Context) (query.Limits, error) {
		return query.Limits{Timeout: 60 * time.Second, MaxSamples: 50_000_000, Concurrency: 2}, nil
	}, quiet())

	r := &Reader{Query: e, Log: quiet()}
	got, partial, err := r.Read(context.Background(), []Subject{{"web", "ping"}, {"old", "ping"}, {"ghost", "ping"}, {"poll", "ping"}}, dataNow)
	if err != nil || len(partial) != 0 {
		t.Fatalf("read: %v %v", err, partial)
	}
	web := got["web"]

	// Availability: the down half hour counts, the hour of maintenance does not, the service's
	// seconds are not the host's.
	var up, down float64
	for ts := dataNow.Add(-24*time.Hour).UnixMilli() + minute; ts < dataNow.UnixMilli(); ts += minute {
		if maintenance.has(ts) {
			continue
		}
		if outage.has(ts) {
			down += 60
		} else {
			up += 60
		}
	}
	if web.AvailabilityPct == nil || math.Abs(*web.AvailabilityPct-up/(up+down)*100) > 1e-9 {
		t.Errorf("availability = %v, want %v", web.AvailabilityPct, up/(up+down)*100)
	}
	// Latency: the hour is 40 ms, and the usual is 10 ms: the failed runs (2 s) are not in either.
	if web.LatencyNowS == nil || math.Abs(*web.LatencyNowS-0.040) > 1e-9 {
		t.Errorf("latency now = %v, want 0.040 s", web.LatencyNowS)
	}
	if web.LatencyUsualS == nil || math.Abs(*web.LatencyUsualS-0.010) > 1e-9 {
		t.Errorf("latency usual = %v, want 0.010 s", web.LatencyUsualS)
	}
	if web.TempC == nil || *web.TempC < 60 || *web.TempC > 92 {
		t.Errorf("temperature = %v", web.TempC)
	}
	// The temperature is the 5 minute average: the last 20 minutes were 92.
	if web.TempC == nil || math.Abs(*web.TempC-92) > 1e-9 {
		t.Errorf("temperature = %v, want 92", web.TempC)
	}

	// A host with one day of data has an availability and no latency figure: not enough history.
	old := got["old"]
	if old.AvailabilityPct == nil || *old.AvailabilityPct != 100 || old.LatencyNowS != nil || old.LatencyUsualS != nil {
		t.Errorf("old = %+v", old)
	}
	if p := got["poll"]; p.LatencyNowS == nil || p.LatencyUsualS == nil || math.Abs(*p.LatencyNowS-0.020) > 1e-9 || math.Abs(*p.LatencyUsualS-0.020) > 1e-9 {
		t.Errorf("a check that runs every 10 minutes has no latency figure: %+v", p)
	}
	if g := got["ghost"]; g.AvailabilityPct != nil || g.LatencyNowS != nil || g.TempC != nil {
		t.Errorf("a host with no series has figures: %+v", g)
	}

	// The three figures cost what the formula says.
	sc := Of(Input{State: "up", AvailabilityPct: web.AvailabilityPct, LatencyNowS: web.LatencyNowS,
		LatencyUsualS: web.LatencyUsualS, TempC: web.TempC})
	if sc.Score == nil || len(sc.Losses) != 3 || sc.Losses[1].Points != 20 || sc.Losses[2].Points != 14 {
		t.Errorf("score = %+v", sc)
	}
}
