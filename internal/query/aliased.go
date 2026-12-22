// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package query

import (
	"context"
	"regexp"
	"slices"
	"strings"

	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/storage"
	"github.com/prometheus/prometheus/util/annotations"

	"github.com/rbferreira/epiak/internal/hostalias"
	"github.com/rbferreira/epiak/internal/store"
)

// hostLabel is the label every host's samples carry.
const hostLabel = "host"

// WithAliases wraps a storage so that a host renamed (spec 036) reads as one continuous history.
// A selector with a host matcher is widened to every name the host had, and the series it returns
// are reported under the host's current name, the ones of two names merged into one. Samples are
// never rewritten; a selector without a host matcher is not touched.
func WithAliases(inner storage.Queryable, m *hostalias.Map) storage.Queryable {
	return aliased{inner: inner, m: m}
}

type aliased struct {
	inner storage.Queryable
	m     *hostalias.Map
}

func (q aliased) Querier(mint, maxt int64) (storage.Querier, error) {
	in, err := q.inner.Querier(mint, maxt)
	if err != nil {
		return nil, err
	}
	return &aliasQuerier{Querier: in, m: q.m}, nil
}

// Resolutions passes the storage's answer through: which data answers which part of a range.
func (q aliased) Resolutions(mint, maxt int64) []store.Resolution {
	if r, ok := q.inner.(resolver); ok {
		return r.Resolutions(mint, maxt)
	}
	return nil
}

type aliasQuerier struct {
	storage.Querier
	m *hostalias.Map
}

// widen replaces each host matcher that speaks of a renamed host by one that reads all its names,
// and says whether the selector has a host matcher at all.
func (q *aliasQuerier) widen(ms []*labels.Matcher) ([]*labels.Matcher, bool) {
	has, cloned := false, false
	out := ms
	for i, m := range ms {
		if m.Name != hostLabel {
			continue
		}
		has = true
		w := q.widenMatcher(m)
		if w == nil {
			continue
		}
		if !cloned {
			out, cloned = slices.Clone(ms), true
		}
		out[i] = w
	}
	return out, has
}

// widenMatcher is a host matcher that reads every name of the renamed hosts it speaks of, as an
// equality does: a regular expression that matches one name of a host reads all its names, and a
// negative matcher that leaves one name out leaves them all out. nil when it needs no change.
func (q *aliasQuerier) widenMatcher(m *labels.Matcher) *labels.Matcher {
	if m.Type == labels.MatchEqual {
		names := q.m.Names(m.Value)
		if names == nil {
			return nil
		}
		return labels.MustNewMatcher(labels.MatchRegexp, hostLabel, quoteAll(names))
	}
	negative := m.Type == labels.MatchNotEqual || m.Type == labels.MatchNotRegexp
	var extra []string
	for _, g := range q.m.Groups() {
		// m.Matches(n) is whether n is read; a negative matcher is about the names it leaves out.
		if slices.ContainsFunc(g, func(n string) bool { return m.Matches(n) != negative }) {
			extra = append(extra, g...)
		}
	}
	if extra == nil {
		return nil
	}
	re := "(?:" + m.Value + ")"
	if m.Type == labels.MatchNotEqual {
		re = regexp.QuoteMeta(m.Value)
	}
	re += "|" + quoteAll(extra)
	if negative {
		return labels.MustNewMatcher(labels.MatchNotRegexp, hostLabel, re)
	}
	return labels.MustNewMatcher(labels.MatchRegexp, hostLabel, re)
}

func quoteAll(names []string) string {
	quoted := make([]string, len(names))
	for i, n := range names {
		quoted[i] = regexp.QuoteMeta(n)
	}
	return strings.Join(quoted, "|")
}

func (q *aliasQuerier) Select(ctx context.Context, sortSeries bool, hints *storage.SelectHints, ms ...*labels.Matcher) storage.SeriesSet {
	if q.m.Empty() {
		return q.Querier.Select(ctx, sortSeries, hints, ms...)
	}
	widened, has := q.widen(ms)
	if !has {
		return q.Querier.Select(ctx, sortSeries, hints, ms...)
	}
	set := q.Querier.Select(ctx, false, hints, widened...)
	groups := map[string][]storage.Series{}
	var order []string
	for set.Next() {
		s := set.At()
		l := s.Labels()
		if cur := q.m.Current(l.Get(hostLabel)); cur != l.Get(hostLabel) {
			l = labels.NewBuilder(l).Set(hostLabel, cur).Labels()
			s = relabeled{Series: s, lbls: l}
		}
		key := l.String()
		if groups[key] == nil {
			order = append(order, key)
		}
		groups[key] = append(groups[key], s)
	}
	if err := set.Err(); err != nil {
		return storage.ErrSeriesSet(err)
	}
	series := make([]storage.Series, 0, len(order))
	for _, key := range order {
		g := groups[key]
		if len(g) == 1 {
			series = append(series, g[0])
		} else {
			series = append(series, storage.ChainedSeriesMerge(g...))
		}
	}
	slices.SortFunc(series, func(a, b storage.Series) int { return labels.Compare(a.Labels(), b.Labels()) })
	return &seriesList{series: series, warn: set.Warnings()}
}

func (q *aliasQuerier) LabelNames(ctx context.Context, hints *storage.LabelHints, ms ...*labels.Matcher) ([]string, annotations.Annotations, error) {
	if !q.m.Empty() {
		ms, _ = q.widen(ms)
	}
	return q.Querier.LabelNames(ctx, hints, ms...)
}

// LabelValues lists the values of a label; the host label lists each renamed host once, under its
// current name.
func (q *aliasQuerier) LabelValues(ctx context.Context, name string, hints *storage.LabelHints, ms ...*labels.Matcher) ([]string, annotations.Annotations, error) {
	if q.m.Empty() {
		return q.Querier.LabelValues(ctx, name, hints, ms...)
	}
	ms, _ = q.widen(ms)
	vals, warn, err := q.Querier.LabelValues(ctx, name, hints, ms...)
	if err != nil || name != hostLabel {
		return vals, warn, err
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(vals))
	for _, v := range vals {
		if c := q.m.Current(v); !seen[c] {
			seen[c] = true
			out = append(out, c)
		}
	}
	slices.Sort(out)
	return out, warn, nil
}

// relabeled is a series under a label set other than the one it was stored with.
type relabeled struct {
	storage.Series
	lbls labels.Labels
}

func (r relabeled) Labels() labels.Labels { return r.lbls }

// seriesList is a SeriesSet over series already in memory, in order.
type seriesList struct {
	series []storage.Series
	i      int
	warn   annotations.Annotations
}

func (s *seriesList) Next() bool {
	s.i++
	return s.i <= len(s.series)
}
func (s *seriesList) At() storage.Series                { return s.series[s.i-1] }
func (s *seriesList) Err() error                        { return nil }
func (s *seriesList) Warnings() annotations.Annotations { return s.warn }
