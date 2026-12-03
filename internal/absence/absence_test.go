// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package absence

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"

	"github.com/rbferreira/epiak/internal/checks"
	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/lifecycle"
	"github.com/rbferreira/epiak/internal/query"
	"github.com/rbferreira/epiak/internal/store"
)

var ctx = context.Background()

func openDB(t *testing.T) *db.DB {
	t.Helper()
	d, err := db.Open(ctx, filepath.Join(t.TempDir(), "epiak.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return d
}

// TestStartsRecordAbsences: a clean stop, then a crash, through lifecycle as the start reads it.
// The first start ever records nothing.
func TestStartsRecordAbsences(t *testing.T) {
	d := openDB(t)
	dir := t.TempDir()
	t0 := time.Date(2026, 11, 30, 8, 0, 0, 0, time.UTC)
	start := func(at time.Time) {
		t.Helper()
		prev, err := lifecycle.Start(dir, at)
		if err != nil {
			t.Fatal(err)
		}
		if a, ok := FromStart(prev, at); ok {
			if err := Record(ctx, d, a); err != nil {
				t.Fatal(err)
			}
		}
	}
	start(t0) // the first start ever
	if got, _ := List(ctx, d, t0.Add(-time.Hour), t0.Add(24*time.Hour), 100); len(got) != 0 {
		t.Fatalf("the first start recorded %v", got)
	}
	if err := lifecycle.Stop(dir, t0.Add(time.Hour)); err != nil { // an upgrade
		t.Fatal(err)
	}
	start(t0.Add(time.Hour + 20*time.Second))
	if err := lifecycle.Alive(dir, t0.Add(3*time.Hour)); err != nil {
		t.Fatal(err)
	}
	start(t0.Add(5 * time.Hour)) // a power cut after 3 h
	start(t0.Add(5 * time.Hour)) // the same start read twice keeps one row
	got, err := List(ctx, d, t0, t0.Add(24*time.Hour), 100)
	if err != nil {
		t.Fatal(err)
	}
	want := []Absence{
		{Start: t0.Add(3 * time.Hour), End: t0.Add(5 * time.Hour), How: Unclean},
		{Start: t0.Add(time.Hour), End: t0.Add(time.Hour + 20*time.Second), How: Clean}, // short, still recorded
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("absences: %+v\nwant %+v", got, want)
	}
	if got, _ := List(ctx, d, t0.Add(4*time.Hour), t0.Add(4*time.Hour+time.Minute), 100); len(got) != 1 || got[0].How != Unclean {
		t.Errorf("a period inside an absence: %+v", got)
	}
	if got, _ := List(ctx, d, t0.Add(5*time.Hour), t0.Add(6*time.Hour), 100); len(got) != 0 {
		t.Errorf("a period after the absences: %+v", got)
	}
	if _, ok := FromStart(lifecycle.Previous{Clean: false}, t0); ok {
		t.Error("an unclean stop with no known time recorded an absence")
	}
}

func TestGaps(t *testing.T) {
	m := time.Minute.Milliseconds()
	cases := []struct {
		name  string
		times []int64
		want  []Span
	}{
		{"none", nil, nil},
		{"one sample", []int64{5 * m}, nil},
		{"steady", []int64{0, m, 2 * m, 3 * m}, nil},
		{"exactly the minimum is no gap", []int64{0, 2 * m}, nil},
		{"a gap", []int64{0, m, 10 * m, 11 * m}, []Span{{m, 10 * m}}},
		{"repeats", []int64{0, 0, m, m, 30 * m, 30 * m, 31 * m, 90 * m}, []Span{{m, 30 * m}, {31 * m, 90 * m}}},
	}
	for _, c := range cases {
		if got := Gaps(c.times, MinStretch); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

// addCheck adds an enabled check of interval s to the inventory, as the look back reads it.
func addCheck(t *testing.T, d *db.DB, name, typ string, s int) {
	t.Helper()
	err := d.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO checks (name, type, severity, interval_s, timeout_s, created_at, updated_at) VALUES (?, ?, 'high', ?, 5, 'x', 'x')`, name, typ, s)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestLookBackFindsTheGapsOnce prepares three days of check series with stretches missing and
// looks back over them.
func TestLookBackFindsTheGapsOnce(t *testing.T) {
	d := openDB(t)
	addCheck(t, d, "web", "http", 60)
	addCheck(t, d, "dns", "dns", 60)
	addCheck(t, d, "queue", "local", 30)
	t0 := time.Date(2026, 11, 28, 0, 0, 0, 0, time.UTC)
	now := t0.Add(72 * time.Hour)
	dir := t.TempDir()
	s, err := store.Open(store.Config{RawDir: filepath.Join(dir, "tsdb"), ArchiveDir: filepath.Join(dir, "rollups"), Clock: clock.NewFake(now)})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	// Missing: 90 s (under 2 minutes), 40 min, 5 h across two 2-hour windows (during which an
	// agent's local check still has samples: it is not Epiak's), and 30 min that the start already
	// recorded as an unclean absence.
	short := [2]time.Time{t0.Add(10 * time.Hour), t0.Add(10*time.Hour + 90*time.Second)}
	cut := [2]time.Time{t0.Add(20 * time.Hour), t0.Add(20*time.Hour + 40*time.Minute)}
	long := [2]time.Time{t0.Add(31 * time.Hour), t0.Add(36 * time.Hour)}
	known := [2]time.Time{t0.Add(50 * time.Hour), t0.Add(50*time.Hour + 30*time.Minute)}
	missing := func(at time.Time) bool {
		for _, g := range [][2]time.Time{short, cut, long, known} {
			if at.After(g[0]) && at.Before(g[1]) {
				return true
			}
		}
		return false
	}
	app := s.Appender(ctx)
	for at := t0; !at.After(now); at = at.Add(30 * time.Second) {
		if !missing(at) && at.Sub(t0)%time.Minute == 0 {
			for _, c := range []string{"web", "dns"} {
				_, _ = app.Append(0, labels.FromStrings("__name__", checks.MetricSeconds, "check", c, "type", "http", "host", "web1",
					"maintenance", "false", "state", "up"), at.UnixMilli(), 60)
			}
		}
		_, _ = app.Append(0, labels.FromStrings("__name__", checks.MetricSeconds, "check", "queue", "type", "local", "host", "web1",
			"maintenance", "false", "state", "up"), at.UnixMilli(), 30)
	}
	if err := app.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := Record(ctx, d, Absence{Start: known[0], End: known[1], How: Unclean}); err != nil {
		t.Fatal(err)
	}
	e := query.New(s.Queryable(), func(context.Context) (query.Limits, error) {
		return query.Limits{Timeout: time.Minute, MaxSamples: 1_000_000, Concurrency: 2}, nil
	}, slog.New(slog.DiscardHandler))
	lb := &LookBack{DB: d, Samples: e, Oldest: func() (time.Time, bool) { return t0, true }}
	out, err := lb.Run(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	if !out.Ran || !out.Complete || out.Found != 2 || out.Queries != 37 {
		t.Fatalf("outcome %+v", out)
	}
	got, _ := List(ctx, d, t0, now, 100)
	want := []Absence{
		{Start: known[0], End: known[1], How: Unclean},
		{Start: long[0], End: long[1], How: Found},
		{Start: cut[0], End: cut[1], How: Found},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("absences: %+v\nwant %+v", got, want)
	}
	if again, err := lb.Run(ctx, now.Add(time.Hour)); err != nil || again.Ran {
		t.Errorf("a second look back: %+v %v", again, err)
	}
}

type fakeSampler struct {
	calls int
	fn    func(ctx context.Context, n int, ts time.Time) ([]query.Series, error)
}

func (f *fakeSampler) Samples(ctx context.Context, _ string, ts time.Time) ([]query.Series, error) {
	f.calls++
	return f.fn(ctx, f.calls, ts)
}

func lookbackDone(t *testing.T, d *db.DB) bool {
	t.Helper()
	var n int
	if err := d.Read().QueryRow(`SELECT COUNT(*) FROM absence_lookback`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n == 1
}

// TestLookBackBounds: no check, a failure and running out of time all mark the look back done; a
// failure records nothing, running out of time records what was found.
func TestLookBackBounds(t *testing.T) {
	t0 := time.Date(2026, 11, 28, 0, 0, 0, 0, time.UTC)
	now := t0.Add(24 * time.Hour)
	oldest := func() (time.Time, bool) { return t0, true }
	m := time.Minute.Milliseconds()
	first := []query.Series{{Times: []int64{t0.UnixMilli(), t0.UnixMilli() + m, t0.UnixMilli() + 20*m}}}

	d := openDB(t)
	never := &fakeSampler{fn: func(context.Context, int, time.Time) ([]query.Series, error) { return nil, errors.New("not asked") }}
	if out, err := (&LookBack{DB: d, Samples: never, Oldest: oldest}).Run(ctx, now); err != nil || never.calls != 0 || !lookbackDone(t, d) || out.Found != 0 {
		t.Errorf("no check: %+v %v, %d queries", out, err, never.calls)
	}

	d = openDB(t)
	addCheck(t, d, "web", "http", 60)
	failing := &fakeSampler{fn: func(_ context.Context, n int, _ time.Time) ([]query.Series, error) {
		if n == 1 {
			return first, nil
		}
		return nil, errors.New("disk read error")
	}}
	// A failure marks nothing: the next start looks again.
	if _, err := (&LookBack{DB: d, Samples: failing, Oldest: oldest}).Run(ctx, now); err == nil || lookbackDone(t, d) {
		t.Errorf("a failure: %v, done %v", err, lookbackDone(t, d))
	}
	if got, _ := List(ctx, d, t0, now, 100); len(got) != 0 {
		t.Errorf("a failed look back recorded %v", got)
	}

	d = openDB(t)
	addCheck(t, d, "web", "http", 60)
	slow := &fakeSampler{fn: func(ctx context.Context, n int, _ time.Time) ([]query.Series, error) {
		if n == 1 {
			return first, nil
		}
		<-ctx.Done()
		return nil, ctx.Err()
	}}
	out, err := (&LookBack{DB: d, Samples: slow, Oldest: oldest, Limit: 50 * time.Millisecond}).Run(ctx, now)
	if err != nil || out.Complete || out.Found != 1 || !lookbackDone(t, d) {
		t.Errorf("out of time: %+v %v", out, err)
	}
}

// BenchmarkLookBackMonth measures the look back over a month of raw data of 50 checks run every
// minute, with a power cut every few days: go test -run '^$' -bench LookBackMonth ./internal/absence/
func BenchmarkLookBackMonth(b *testing.B) {
	t0 := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	now := t0.Add(30 * 24 * time.Hour)
	dir := b.TempDir()
	s, err := store.Open(store.Config{RawDir: filepath.Join(dir, "tsdb"), ArchiveDir: filepath.Join(dir, "rollups"), Clock: clock.NewFake(now)})
	if err != nil {
		b.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	cut := func(at time.Time) bool { return at.Sub(t0)%(72*time.Hour) > 70*time.Hour } // 2 h off every 3 days
	for day := t0; day.Before(now); day = day.Add(24 * time.Hour) {
		app := s.Appender(ctx)
		for at := day; at.Before(day.Add(24 * time.Hour)); at = at.Add(time.Minute) {
			if cut(at) {
				continue
			}
			for c := range 50 {
				_, _ = app.Append(0, labels.FromStrings("__name__", checks.MetricSeconds, "check", "c"+string(rune('a'+c%26))+string(rune('a'+c/26)),
					"type", "http", "host", "web1", "maintenance", "false", "state", "up"), at.Add(time.Duration(c)*time.Second).UnixMilli(), 60)
			}
		}
		if err := app.Commit(); err != nil {
			b.Fatal(err)
		}
	}
	e := query.New(s.Queryable(), func(context.Context) (query.Limits, error) {
		return query.Limits{Timeout: time.Minute, MaxSamples: 10_000_000, Concurrency: 4}, nil
	}, slog.New(slog.DiscardHandler))
	b.ResetTimer()
	for range b.N {
		b.StopTimer()
		d, err := db.Open(ctx, filepath.Join(b.TempDir(), "epiak.db"))
		if err != nil {
			b.Fatal(err)
		}
		_ = d.Write(ctx, func(tx *sql.Tx) error {
			_, err := tx.Exec(`INSERT INTO checks (name, type, severity, interval_s, timeout_s, created_at, updated_at) VALUES ('web', 'http', 'high', 60, 5, 'x', 'x')`)
			return err
		})
		b.StartTimer()
		out, err := (&LookBack{DB: d, Samples: e, Oldest: func() (time.Time, bool) { return t0, true }}).Run(ctx, now)
		if err != nil || !out.Complete || out.Found != 9 {
			b.Fatalf("outcome %+v %v", out, err)
		}
		b.ReportMetric(float64(out.Queries), "queries")
		b.ReportMetric(out.Took.Seconds(), "s/lookback")
		_ = d.Close()
	}
}

// The ordinary spacing of a sparse series is not an absence, whatever the shortest stretch asked
// for; a gap far wider than the spacing around it is. And an absence recorded again with a later
// end (a run that died before its first sign of life) is extended, not dropped.
func TestGapsFollowTheSpacingAroundThem(t *testing.T) {
	hour := time.Hour.Milliseconds()
	hourly := []int64{0, hour, 2 * hour, 3 * hour, 4 * hour}
	if got := Gaps(hourly, MinStretch); len(got) != 0 {
		t.Errorf("an hourly check alone: %v", got)
	}
	cut := []int64{0, hour, 2 * hour, 9 * hour, 10 * hour}
	if got := Gaps(cut, MinStretch); len(got) != 1 || got[0] != (Span{2 * hour, 9 * hour}) {
		t.Errorf("a seven-hour stretch in an hourly series: %v", got)
	}
	d := openDB(t)
	ctx := context.Background()
	t0 := time.Date(2026, 11, 3, 10, 0, 0, 0, time.UTC)
	for _, end := range []time.Time{t0.Add(5 * time.Minute), t0.Add(40 * time.Minute), t0.Add(20 * time.Minute)} {
		if err := Record(ctx, d, Absence{Start: t0, End: end, How: Unclean}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := List(ctx, d, t0.Add(-time.Hour), t0.Add(2*time.Hour), 10)
	if err != nil || len(got) != 1 || !got[0].End.Equal(t0.Add(40*time.Minute)) {
		t.Errorf("the same start recorded three times: %+v %v", got, err)
	}
}
