// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/prometheus/common/model"
	"github.com/prometheus/prometheus/model/histogram"
	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/storage"
	"github.com/prometheus/prometheus/tsdb"
	"github.com/prometheus/prometheus/tsdb/chunkenc"
	"github.com/prometheus/prometheus/tsdb/chunks"
	"github.com/prometheus/prometheus/util/annotations"
)

// Resolution says which data answered part of a time range (ADR-0003: graphs show it).
type Resolution struct {
	Start      time.Time     `json:"start"`
	End        time.Time     `json:"end"`
	Resolution string        `json:"resolution"` // "raw", "1m", "5m", … "1d"
	Step       time.Duration `json:"-"`          // 0 for raw
}

// segment is the part of a time range that one rollup block answers.
type segment struct {
	block      *archBlock
	mint, maxt int64 // [mint, maxt)
}

// segments assigns [mint, maxt) to the finest rollup blocks available, for the part older than
// the raw data. Raw data answers everything from its oldest sample on.
func (s *Store) segments(mint, maxt int64) []segment {
	rawMin := s.rawMinTime()
	if rawMin < maxt {
		maxt = rawMin
	}
	if mint >= maxt {
		return nil
	}
	type span struct{ a, b int64 }
	uncovered := []span{{mint, maxt}}
	var out []segment
	for k := range Levels {
		for _, b := range s.arch.List(k) {
			var rest []span
			for _, u := range uncovered {
				a, z := max(u.a, b.start()), min(u.b, b.end())
				if a >= z {
					rest = append(rest, u)
					continue
				}
				out = append(out, segment{block: b, mint: a, maxt: z})
				if u.a < a {
					rest = append(rest, span{u.a, a})
				}
				if z < u.b {
					rest = append(rest, span{z, u.b})
				}
			}
			uncovered = rest
		}
	}
	slices.SortFunc(out, func(x, y segment) int { return int(x.mint - y.mint) })
	return out
}

// Resolutions describes which data answers [mint, maxt] (inclusive), oldest first.
func (s *Store) Resolutions(mint, maxt int64) []Resolution {
	var out []Resolution
	add := func(a, b int64, step time.Duration) {
		name := "raw"
		if step > 0 {
			name = model.Duration(step).String()
		}
		if n := len(out); n > 0 && out[n-1].Resolution == name && out[n-1].End.UnixMilli() == a {
			out[n-1].End = time.UnixMilli(b).UTC()
			return
		}
		out = append(out, Resolution{Start: time.UnixMilli(a).UTC(), End: time.UnixMilli(b).UTC(), Resolution: name, Step: step})
	}
	for _, seg := range s.segments(mint, maxt+1) {
		if !seg.block.meta.Empty {
			add(seg.mint, seg.maxt, Levels[seg.block.meta.Level].Resolution)
		}
	}
	if rawMin := s.rawMinTime(); rawMin <= maxt {
		add(max(mint, rawMin), maxt, 0)
	}
	return out
}

// Queryable reads raw data and rollups together: each part of a range comes from the finest data
// available, and rollups answer with the stat each function needs (ADR-0010).
func (s *Store) Queryable() storage.Queryable { return queryable{s} }

type queryable struct{ s *Store }

func (q queryable) Querier(mint, maxt int64) (storage.Querier, error) {
	raw, err := q.s.raw.Querier(mint, maxt)
	if err != nil {
		return nil, err
	}
	return &querier{s: q.s, raw: raw, mint: mint, maxt: maxt}, nil
}

type querier struct {
	s          *Store
	raw        storage.Querier
	mint, maxt int64
}

func (q *querier) Close() error { return q.raw.Close() }

// approximate lists functions that need individual raw samples; over rollups they are only
// approximate, and the response says so (ADR-0010).
var approximate = map[string]bool{
	"irate": true, "idelta": true, "resets": true, "changes": true, "quantile_over_time": true,
	"stddev_over_time": true, "stdvar_over_time": true, "deriv": true, "predict_linear": true,
}

// ReadLabel names, on a selector, the stat a rewritten query reads: ReadCount or ReadSum. The
// query planner adds it to keep count_over_time and avg_over_time exact over rollups; Select
// removes it before matching.
const ReadLabel = "__epiak_read__"

// Values of ReadLabel.
const (
	ReadCount = "count"
	ReadSum   = "sum"
)

// takeRead removes the ReadLabel matcher, returning its value.
func takeRead(matchers []*labels.Matcher) (string, []*labels.Matcher) {
	for i, m := range matchers {
		if m.Name == ReadLabel {
			return m.Value, slices.Delete(slices.Clone(matchers), i, i+1)
		}
	}
	return "", matchers
}

func (q *querier) Select(ctx context.Context, sortSeries bool, hints *storage.SelectHints, matchers ...*labels.Matcher) storage.SeriesSet {
	read, matchers := takeRead(matchers)
	segs := q.s.segments(q.mint, q.maxt+1)
	if len(segs) == 0 {
		return countRaw(read, q.raw.Select(ctx, sortSeries, hints, matchers...))
	}
	fn := ""
	if hints != nil {
		fn = hints.Func
	}
	collected := map[string]*rolled{}
	approx := false
	budget := &loadBudget{}
	if q.s.maxLoaded != nil {
		budget.max = q.s.maxLoaded()
	}
	for _, seg := range segs {
		a, err := q.readSegment(ctx, seg, fn, read, matchers, collected, budget)
		if errors.Is(err, tsdb.ErrClosing) {
			// A rollup run replaced or pruned the block since the read began: what is there now
			// answers for that window, read once more; a block closing again fails the read.
			for _, again := range q.s.segments(seg.mint, seg.maxt) {
				a2, err := q.readSegment(ctx, again, fn, read, matchers, collected, budget)
				if err != nil {
					return storage.ErrSeriesSet(err)
				}
				a = a || a2
			}
			err = nil
		}
		if err != nil {
			return storage.ErrSeriesSet(err)
		}
		approx = approx || a
	}
	series := make([]storage.Series, 0, len(collected))
	for _, r := range collected {
		r.settle()
		slices.SortFunc(r.samples, func(a, b chunks.Sample) int { return int(a.T() - b.T()) })
		series = append(series, storage.NewListSeries(r.labels, r.samples))
	}
	slices.SortFunc(series, func(a, b storage.Series) int { return labels.Compare(a.Labels(), b.Labels()) })
	warn := annotations.Annotations{}
	if approximate[fn] {
		warn.Add(fmt.Errorf("approximate over rolled-up data: %s", fn))
	}
	if approx {
		warn.Add(errors.New("approximate over rolled-up data: counts and averages of counters"))
	}
	archive := &listSet{series: series, warn: warn}
	rawSet := countRaw(read, q.raw.Select(ctx, true, hints, matchers...))
	return storage.NewMergeSeriesSet([]storage.SeriesSet{archive, rawSet}, 0, storage.ChainedSeriesMerge)
}

// countRaw turns raw samples into ones when the query reads counts, so summing them counts them.
func countRaw(read string, set storage.SeriesSet) storage.SeriesSet {
	if read != ReadCount {
		return set
	}
	var series []storage.Series
	var it chunkenc.Iterator
	for set.Next() {
		s := set.At()
		it = s.Iterator(it)
		samples, err := readSamples(it)
		if err != nil {
			return storage.ErrSeriesSet(err)
		}
		out := make([]chunks.Sample, len(samples))
		for i, x := range samples {
			out[i] = fsample{x.T, 1}
		}
		series = append(series, storage.NewListSeries(s.Labels(), out))
	}
	if err := set.Err(); err != nil {
		return storage.ErrSeriesSet(err)
	}
	return &listSet{series: series, warn: set.Warnings()}
}

type rolled struct {
	labels  labels.Labels
	samples []chunks.Sample
	// A counter rebuilt from its increases runs on from one block to the next, from samples[from]
	// on: run is its value so far, real the true value of its last bucket (#671).
	rebuilding bool
	from       int
	run, real  float64
}

// rebuild appends a block's increases to the running counter.
func (r *rolled) rebuild(inc, last []Sample) {
	if !r.rebuilding {
		r.rebuilding, r.from, r.run = true, len(r.samples), 0
	}
	for _, x := range inc {
		r.run += x.V
		r.samples = append(r.samples, fsample{x.T, r.run})
	}
	if len(last) > 0 {
		r.real = last[len(last)-1].V
	}
}

// settle shifts the rebuilt counter so it ends on the true value, where real samples go on.
func (r *rolled) settle() {
	if !r.rebuilding {
		return
	}
	d := r.real - r.run
	for i := r.from; i < len(r.samples); i++ {
		r.samples[i] = fsample{r.samples[i].T(), r.samples[i].F() + d}
	}
	r.rebuilding = false
}

// readSegment reads one block's part of the range and turns each series' stats into the values
// the function needs, or into the stat a rewritten query reads. It reports whether any value is
// approximate.
func (q *querier) readSegment(ctx context.Context, seg segment, fn, read string, matchers []*labels.Matcher, out map[string]*rolled, budget *loadBudget) (bool, error) {
	bq, err := seg.block.querier(seg.mint, seg.maxt-1)
	if err != nil || bq == nil {
		return false, err
	}
	defer func() { _ = bq.Close() }()
	set := bq.Select(ctx, false, nil, matchers...)
	stats := map[string]map[string][]Sample{} // base series → stat → samples
	bases := map[string]labels.Labels{}
	var it chunkenc.Iterator
	for set.Next() {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		series := set.At()
		it = series.Iterator(it)
		samples, err := readSamples(it)
		if err != nil {
			return false, err
		}
		if err := budget.take(len(samples)); err != nil {
			return false, err
		}
		stat := series.Labels().Get(StatLabel)
		base := labels.NewBuilder(series.Labels()).Del(StatLabel).Labels()
		key := base.String()
		if stats[key] == nil {
			stats[key] = map[string][]Sample{}
			bases[key] = base
		}
		stats[key][stat] = append(stats[key][stat], samples...)
	}
	if err := set.Err(); err != nil {
		return false, err
	}
	approx := false
	for key, st := range stats {
		values := valuesFor(fn, st)
		rebuilt := read == "" && rebuilds(fn, st) && len(st[StatIncrease]) > 0
		if read != "" {
			var a bool
			values, a = readValues(read, st)
			approx = approx || a
		}
		if len(values) == 0 && !rebuilt {
			continue
		}
		r := out[key]
		if r == nil {
			r = &rolled{labels: bases[key]}
			out[key] = r
		}
		if rebuilt {
			r.rebuild(st[StatIncrease], st[StatLast])
			continue
		}
		r.settle()
		for _, v := range values {
			r.samples = append(r.samples, fsample{v.T, v.V})
		}
	}
	return approx, nil
}

// ErrTooManyLoaded refuses a read of rolled-up data that would hold more samples in memory than the
// query limit (#377): the engine's own limit acts only after Select returns, and the rolled-up
// series are all built in memory first.
var ErrTooManyLoaded = errors.New("query processing would load too many samples into memory: narrow the range or the series")

// loadBudget counts the samples one Select holds, against max (0: no limit).
type loadBudget struct{ max, used int }

func (b *loadBudget) take(n int) error {
	b.used += n
	if b.max > 0 && b.used > b.max {
		return ErrTooManyLoaded
	}
	return nil
}

// readValues returns the stat a rewritten query reads. A counter keeps no count or sum, so each
// bucket's last value stands in for it, and the answer is approximate.
func readValues(read string, st map[string][]Sample) ([]Sample, bool) {
	if raw, ok := st[StatRaw]; ok {
		if read == ReadCount {
			return ones(raw), false
		}
		return raw, false
	}
	stat := StatSum
	if read == ReadCount {
		stat = StatCount
	}
	if v, ok := st[stat]; ok {
		return v, false
	}
	if read == ReadCount {
		return ones(st[StatLast]), true
	}
	return st[StatLast], true
}

func ones(s []Sample) []Sample {
	out := make([]Sample, len(s))
	for i, x := range s {
		out[i] = Sample{T: x.T, V: 1}
	}
	return out
}

// valuesFor picks or derives, from a series' stats, the values that make PromQL's answer right
// (ADR-0010, table "Queries over rollups").
func valuesFor(fn string, st map[string][]Sample) []Sample {
	if raw, ok := st[StatRaw]; ok {
		return raw
	}
	if _, ok := st[StatIncrease]; ok {
		if rebuilds(fn, st) {
			return nil // readSegment rebuilds the counter across blocks
		}
		return st[StatLast]
	}
	switch fn {
	case "max_over_time":
		return st[StatMax]
	case "min_over_time":
		return st[StatMin]
	case "sum_over_time":
		return st[StatSum]
	case "count_over_time":
		return st[StatCount]
	}
	return average(st[StatSum], st[StatCount])
}

// rebuilds reports whether fn reads a rolled-up counter rebuilt from its increases, so rate() and
// increase() see the true growth and no resets.
func rebuilds(fn string, st map[string][]Sample) bool {
	if _, raw := st[StatRaw]; raw {
		return false
	}
	if _, ok := st[StatIncrease]; !ok {
		return false
	}
	switch fn {
	case "rate", "increase", "irate", "delta", "idelta", "resets":
		return true
	}
	return false
}

// average divides sums by counts at matching timestamps.
func average(sum, count []Sample) []Sample {
	counts := make(map[int64]float64, len(count))
	for _, c := range count {
		counts[c.T] = c.V
	}
	out := make([]Sample, 0, len(sum))
	for _, s := range sum {
		if c := counts[s.T]; c > 0 {
			out = append(out, Sample{s.T, s.V / c})
		}
	}
	return out
}

func (q *querier) LabelValues(ctx context.Context, name string, hints *storage.LabelHints, matchers ...*labels.Matcher) ([]string, annotations.Annotations, error) {
	vals, warn, err := q.raw.LabelValues(ctx, name, hints, matchers...)
	if err != nil || name == StatLabel {
		return vals, warn, err
	}
	err = q.eachArchive(func(bq storage.Querier) error {
		more, _, err := bq.LabelValues(ctx, name, hints, matchers...)
		vals = append(vals, more...)
		return err
	})
	return dedupe(vals), warn, err
}

func (q *querier) LabelNames(ctx context.Context, hints *storage.LabelHints, matchers ...*labels.Matcher) ([]string, annotations.Annotations, error) {
	names, warn, err := q.raw.LabelNames(ctx, hints, matchers...)
	if err != nil {
		return nil, warn, err
	}
	err = q.eachArchive(func(bq storage.Querier) error {
		more, _, err := bq.LabelNames(ctx, hints, matchers...)
		names = append(names, more...)
		return err
	})
	out := dedupe(names)
	out = slices.DeleteFunc(out, func(n string) bool { return n == StatLabel })
	return out, warn, err
}

// eachArchive runs fn on every rollup block overlapping the range.
func (q *querier) eachArchive(fn func(storage.Querier) error) error {
	var errs []error
	for _, seg := range q.s.segments(q.mint, q.maxt+1) {
		bq, err := seg.block.querier(seg.mint, seg.maxt-1)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if bq == nil {
			continue
		}
		errs = append(errs, fn(bq), bq.Close())
	}
	return errors.Join(errs...)
}

func dedupe(s []string) []string {
	slices.Sort(s)
	return slices.Compact(s)
}

// fsample is a float sample for storage.NewListSeries.
type fsample struct {
	t int64
	f float64
}

func (s fsample) T() int64                      { return s.t }
func (s fsample) ST() int64                     { return 0 }
func (s fsample) F() float64                    { return s.f }
func (s fsample) H() *histogram.Histogram       { return nil }
func (s fsample) FH() *histogram.FloatHistogram { return nil }
func (s fsample) Type() chunkenc.ValueType      { return chunkenc.ValFloat }
func (s fsample) Copy() chunks.Sample           { return s }

// listSet is a sorted, in-memory series set.
type listSet struct {
	series []storage.Series
	i      int
	warn   annotations.Annotations
}

func (l *listSet) Next() bool {
	if l.i >= len(l.series) {
		return false
	}
	l.i++
	return true
}
func (l *listSet) At() storage.Series                { return l.series[l.i-1] }
func (l *listSet) Err() error                        { return nil }
func (l *listSet) Warnings() annotations.Annotations { return l.warn }
