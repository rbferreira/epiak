// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/prometheus/common/model"
	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/model/value"
	"github.com/prometheus/prometheus/storage"
	"github.com/prometheus/prometheus/tsdb/chunkenc"
)

// rawPrevLookback is how far before a window the raw data is searched for a counter's previous
// value, when the previous window's rollup does not exist yet.
const rawPrevLookback = time.Hour

// statOrder lists every stat a source block may hold.
var statOrder = []string{StatRaw, StatMin, StatMax, StatSum, StatCount, StatIncrease, StatLast}

// pendingWindows returns the windows of level k that are old enough to build and not built yet,
// oldest first.
func (s *Store) pendingWindows(k int, now time.Time, bounds []time.Duration, total time.Duration) []time.Time {
	lvl := Levels[k]
	cutoff := now.Add(-bounds[k])
	floor := now.Add(-total)
	var from time.Time
	if k == 0 {
		minT := s.rawMinTime()
		if minT == math.MaxInt64 {
			return nil
		}
		from = time.UnixMilli(minT).UTC()
	} else {
		src := s.arch.List(k - 1)
		if len(src) == 0 {
			return nil
		}
		from = src[0].meta.WindowStart
	}
	var out []time.Time
	for ws := windowStart(from, lvl.Window); !ws.Add(lvl.Window).After(cutoff); ws = ws.Add(lvl.Window) {
		if !ws.Add(lvl.Window).After(floor) || s.arch.Has(k, ws) {
			continue
		}
		out = append(out, ws)
	}
	return out
}

// rawMinTime is the oldest raw sample time, or math.MaxInt64 when there is no raw data.
func (s *Store) rawMinTime() int64 {
	minT := s.raw.Head().MinTime()
	for _, b := range s.raw.Blocks() {
		minT = min(minT, b.MinTime())
	}
	return minT
}

// buildWindow writes the level-k rollup block for the window starting at ws.
func (s *Store) buildWindow(ctx context.Context, k int, ws time.Time) error {
	if s.failBuild != nil {
		if err := s.failBuild(k, ws); err != nil {
			return err
		}
	}
	lvl := Levels[k]
	we := ws.Add(lvl.Window)
	res := lvl.Resolution.Milliseconds()
	prev, err := s.previousLast(ctx, k, ws)
	if err != nil {
		return err
	}
	source := "raw"
	if k > 0 {
		source = fmt.Sprintf("level-%d", k-1)
	}
	m := sidecar{Level: k, ResolutionS: int64(lvl.Resolution.Seconds()), WindowStart: ws, WindowEnd: we, Source: source}
	return s.arch.write(ctx, m, func(app storage.Appender) (int, error) {
		w := &rollupWriter{app: app, res: res, ws: ws.UnixMilli(), we: we.UnixMilli(), prev: prev, kind: s.kind}
		if k == 0 {
			err = s.fromRaw(ctx, ws, we, w)
		} else {
			err = s.fromLevel(ctx, k-1, ws, we, w)
		}
		return w.appended, err
	})
}

// rollupWriter turns one series at a time into rollup samples.
type rollupWriter struct {
	app      storage.Appender
	res      int64
	ws, we   int64
	prev     map[string]float64 // counter's last value before the window, by series
	kind     func(string) Kind
	appended int
	// out is the rollup series of the base series being written, by stat: its labels are built
	// once, not once a sample (spec 097).
	out map[string]*statSeries
}

// statSeries is one rollup series: a base series' labels with the stat, and its reference.
type statSeries struct {
	l   labels.Labels
	ref storage.SeriesRef
}

func (w *rollupWriter) put(base labels.Labels, stat string, t int64, v float64) error {
	o := w.out[stat]
	if o == nil {
		b := labels.NewBuilder(base)
		b.Set(StatLabel, stat)
		o = &statSeries{l: b.Labels()}
		w.out[stat] = o
	}
	ref, err := w.app.Append(o.ref, o.l, t, v)
	if err != nil {
		return fmt.Errorf("store: rollup append: %w", err)
	}
	o.ref = ref
	w.appended++
	return nil
}

// series handles one base series, given as raw samples (inside and before the window) and/or as
// buckets of the finer level.
func (w *rollupWriter) series(base labels.Labels, samples []Sample, buckets []Bucket, kind Kind) error {
	if w.out == nil {
		w.out = map[string]*statSeries{}
	}
	clear(w.out) // a new base series
	key := base.String()
	var prev *float64
	if v, ok := w.prev[key]; ok {
		prev = &v
	}
	// Samples before the window only provide the counter's previous value.
	inside := samples[:0:0]
	for _, x := range samples {
		if x.T < w.ws {
			v := x.V
			prev = &v
			continue
		}
		if x.T < w.we {
			inside = append(inside, x)
		}
	}
	if len(buckets) == 0 && keepsRaw(inside, w.res) {
		for _, x := range inside {
			if err := w.put(base, StatRaw, x.T, x.V); err != nil {
				return err
			}
		}
		return nil
	}
	out := fromSamplesAmong(kind, inside, buckets, w.res, prev)
	if len(buckets) > 0 {
		in := append(Merge(kind, buckets, w.res), out...)
		sortBuckets(in)
		out = Merge(kind, in, w.res)
	}
	for _, b := range out {
		var err error
		switch kind {
		case Gauge:
			err = errors.Join(w.put(base, StatMin, b.T, b.Min), w.put(base, StatMax, b.T, b.Max),
				w.put(base, StatSum, b.T, b.Sum), w.put(base, StatCount, b.T, b.Count))
		case Counter:
			err = errors.Join(w.put(base, StatIncrease, b.T, b.Increase), w.put(base, StatLast, b.T, b.Last))
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// fromSamplesAmong rolls raw samples that come with buckets of a finer level: a counter kept raw in
// some finer blocks and bucketed in others (its interval changed). Each run of raw samples has its
// increase measured from the last bucket before it, so the buckets' growth is not counted twice (#680).
func fromSamplesAmong(kind Kind, samples []Sample, buckets []Bucket, res int64, prev *float64) []Bucket {
	if kind != Counter || len(buckets) == 0 {
		return FromSamples(kind, samples, res, prev)
	}
	var out []Bucket
	from, bi := 0, 0
	for i := 0; i <= len(samples); i++ {
		next := bi
		for i < len(samples) && next < len(buckets) && buckets[next].T < samples[i].T {
			next++
		}
		if i < len(samples) && next == bi {
			continue
		}
		out = append(out, FromSamples(kind, samples[from:i], res, prev)...)
		if next > bi {
			v := buckets[next-1].Last
			prev = &v
		}
		from, bi = i, next
	}
	return out
}

func sortBuckets(b []Bucket) {
	slices.SortStableFunc(b, func(x, y Bucket) int { return cmp.Compare(x.T, y.T) })
}

// readSamples drains a series iterator, dropping stale markers.
func readSamples(it chunkenc.Iterator) ([]Sample, error) {
	var out []Sample
	for it.Next() == chunkenc.ValFloat {
		t, v := it.At()
		if value.IsStaleNaN(v) {
			continue
		}
		out = append(out, Sample{t, v})
	}
	return out, it.Err()
}

// fromRaw rolls the raw samples of [ws, we) into level 0, one series at a time.
func (s *Store) fromRaw(ctx context.Context, ws, we time.Time, w *rollupWriter) error {
	q, err := s.raw.Querier(ws.Add(-rawPrevLookback).UnixMilli(), we.UnixMilli()-1)
	if err != nil {
		return fmt.Errorf("store: rollup read: %w", err)
	}
	defer func() { _ = q.Close() }()
	set := q.Select(ctx, true, nil, labels.MustNewMatcher(labels.MatchRegexp, model.MetricNameLabel, ".+"))
	var it chunkenc.Iterator
	for set.Next() {
		series := set.At()
		it = series.Iterator(it)
		samples, err := readSamples(it)
		if err != nil {
			return fmt.Errorf("store: rollup read: %w", err)
		}
		l := series.Labels()
		if err := w.series(l, samples, nil, w.kind(l.Get(model.MetricNameLabel))); err != nil {
			return err
		}
	}
	return set.Err()
}

// fromLevel rolls the level-src blocks inside [ws, we) into the next level. Each stat is read as
// its own sorted set, and the sets are merged by their labels without the stat, so only one
// series is in memory at a time.
func (s *Store) fromLevel(ctx context.Context, src int, ws, we time.Time, w *rollupWriter) error {
	var queriers []storage.Querier
	for _, b := range s.arch.List(src) {
		if b.end() <= ws.UnixMilli() || b.start() >= we.UnixMilli() {
			continue
		}
		q, err := b.querier(ws.UnixMilli(), we.UnixMilli()-1)
		if err != nil {
			return fmt.Errorf("store: rollup read: %w", err)
		}
		if q != nil {
			queriers = append(queriers, q)
		}
	}
	if len(queriers) == 0 {
		return nil
	}
	q := storage.NewMergeQuerier(queriers, nil, storage.ChainedSeriesMerge)
	defer func() { _ = q.Close() }()

	cursors := make([]*statCursor, len(statOrder))
	for i, stat := range statOrder {
		cursors[i] = &statCursor{stat: stat, set: q.Select(ctx, true, nil, labels.MustNewMatcher(labels.MatchEqual, StatLabel, stat))}
		if err := cursors[i].advance(); err != nil {
			return err
		}
	}
	for {
		var base labels.Labels
		for _, c := range cursors {
			if c.cur != nil && (base.IsEmpty() || labels.Compare(c.base, base) < 0) {
				base = c.base
			}
		}
		if base.IsEmpty() {
			return nil
		}
		stats := map[string][]Sample{}
		for _, c := range cursors {
			if c.cur == nil || labels.Compare(c.base, base) != 0 {
				continue
			}
			samples, err := readSamples(c.cur.Iterator(nil))
			if err != nil {
				return fmt.Errorf("store: rollup read: %w", err)
			}
			stats[c.stat] = samples
			if err := c.advance(); err != nil {
				return err
			}
		}
		kind, buckets := bucketsFromStats(stats)
		if _, ok := stats[StatRaw]; ok && len(buckets) == 0 {
			kind = w.kind(base.Get(model.MetricNameLabel))
		}
		if err := w.series(base, stats[StatRaw], buckets, kind); err != nil {
			return err
		}
	}
}

// statCursor walks one stat's sorted series set.
type statCursor struct {
	stat string
	set  storage.SeriesSet
	cur  storage.Series
	base labels.Labels
}

func (c *statCursor) advance() error {
	if c.set.Next() {
		c.cur = c.set.At()
		c.base = labels.NewBuilder(c.cur.Labels()).Del(StatLabel).Labels()
		return nil
	}
	c.cur = nil
	if err := c.set.Err(); err != nil {
		return fmt.Errorf("store: rollup read: %w", err)
	}
	return nil
}

// bucketsFromStats rebuilds the finer level's buckets from its stat series, matched by timestamp.
func bucketsFromStats(stats map[string][]Sample) (Kind, []Bucket) {
	kind, keys := Gauge, []string{StatMin, StatMax, StatSum, StatCount}
	if _, ok := stats[StatIncrease]; ok {
		kind, keys = Counter, []string{StatIncrease, StatLast}
	}
	byT := map[int64]*Bucket{}
	var order []int64
	for _, key := range keys {
		for _, x := range stats[key] {
			b, ok := byT[x.T]
			if !ok {
				b = &Bucket{T: x.T}
				byT[x.T] = b
				order = append(order, x.T)
			}
			switch key {
			case StatMin:
				b.Min = x.V
			case StatMax:
				b.Max = x.V
			case StatSum:
				b.Sum = x.V
			case StatCount:
				b.Count = x.V
			case StatIncrease:
				b.Increase = x.V
			case StatLast:
				b.Last = x.V
			}
		}
	}
	out := make([]Bucket, 0, len(order))
	for _, t := range order {
		out = append(out, *byT[t])
	}
	sortBuckets(out)
	return kind, out
}

// previousLast returns, by series, the last value of the level-k window before ws: the counter
// value increases are measured from, carried across windows (ADR-0003, exact increases).
func (s *Store) previousLast(ctx context.Context, k int, ws time.Time) (map[string]float64, error) {
	out := map[string]float64{}
	b := s.arch.get(k, ws.Add(-Levels[k].Window))
	if b == nil {
		return out, nil
	}
	q, err := b.querier(b.start(), b.end()-1)
	if err != nil || q == nil {
		return out, err
	}
	defer func() { _ = q.Close() }()
	for _, stat := range []string{StatRaw, StatLast} {
		set := q.Select(ctx, false, nil, labels.MustNewMatcher(labels.MatchEqual, StatLabel, stat))
		var it chunkenc.Iterator
		for set.Next() {
			series := set.At()
			it = series.Iterator(it)
			samples, err := readSamples(it)
			if err != nil {
				return nil, err
			}
			if len(samples) > 0 {
				base := labels.NewBuilder(series.Labels()).Del(StatLabel).Labels()
				out[base.String()] = samples[len(samples)-1].V
			}
		}
		if err := set.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}
