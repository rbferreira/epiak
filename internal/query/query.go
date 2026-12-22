// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package query runs PromQL over the storage (ADR-0010) and returns results already shaped like
// the Prometheus HTTP API, so the HTTP layer never touches the library's types. It is one of the
// packages allowed to import the Prometheus library.
package query

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/promql"
	"github.com/prometheus/prometheus/promql/parser"
	"github.com/prometheus/prometheus/storage"

	"github.com/rbferreira/epiak/internal/store"
)

// Limits bound every query (ADR-0010). They come from the settings at each query.
type Limits struct {
	Timeout     time.Duration
	MaxSamples  int
	Concurrency int
}

// Error kinds, matching the Prometheus API's errorType values (contracts/prometheus-api.md).
const (
	KindBadData     = "bad_data"
	KindTimeout     = "timeout"
	KindExecution   = "execution"
	KindUnavailable = "unavailable"
	KindInternal    = "internal"
)

// Error is a failed query with its kind.
type Error struct {
	Kind string
	Err  error
}

func (e *Error) Error() string { return e.Err.Error() }
func (e *Error) Unwrap() error { return e.Err }

// lookback is how far back an instant selector looks for the latest sample, as in Prometheus.
const lookback = 5 * time.Minute

// Engine runs queries with the current limits.
type Engine struct {
	store  storage.Queryable
	limits func(context.Context) (Limits, error)
	log    *slog.Logger
	parser parser.Parser

	// Observe, when set before the first query, is told how long each query took, from asking
	// for a slot to its result (the page "Epiak itself", spec 018).
	Observe func(time.Duration)

	mu     sync.Mutex
	cur    Limits
	engine *promql.Engine
	slots  chan struct{}
}

// New returns an Engine over store.
func New(store storage.Queryable, limits func(context.Context) (Limits, error), log *slog.Logger) *Engine {
	return &Engine{store: store, limits: limits, log: log, parser: parser.NewParser(parser.Options{})}
}

// current returns the engine and the concurrency slots for the current limits, rebuilding them
// when the settings changed. Queries already running keep the old ones.
func (e *Engine) current(ctx context.Context) (*promql.Engine, chan struct{}, Limits, error) {
	lim, err := e.limits(ctx)
	if err != nil {
		return nil, nil, Limits{}, &Error{Kind: KindInternal, Err: err}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.engine == nil || lim != e.cur {
		e.engine = promql.NewEngine(promql.EngineOpts{
			Logger:                   e.log.With("component", "promql"),
			MaxSamples:               lim.MaxSamples,
			Timeout:                  lim.Timeout,
			LookbackDelta:            lookback,
			EnableAtModifier:         true,
			EnableNegativeOffset:     true,
			NoStepSubqueryIntervalFn: func(int64) int64 { return time.Minute.Milliseconds() },
			Parser:                   e.parser,
		})
		e.slots = make(chan struct{}, lim.Concurrency)
		e.cur = lim
	}
	return e.engine, e.slots, lim, nil
}

// acquire waits for a free slot for at most the query timeout (ADR-0010: more queries wait in a
// queue, and fail clearly rather than slow everyone down).
func acquire(ctx context.Context, slots chan struct{}, timeout time.Duration) error {
	select {
	case slots <- struct{}{}: // a free slot: no timer needed
		return nil
	default:
	}
	t := time.NewTimer(timeout)
	defer t.Stop()
	select {
	case slots <- struct{}{}:
		return nil
	case <-t.C:
		return &Error{Kind: KindUnavailable, Err: errors.New("too many queries running; try again")}
	case <-ctx.Done():
		return &Error{Kind: KindUnavailable, Err: ctx.Err()}
	}
}

// Result is a query result in the shape of the Prometheus API's "data" field.
type Result struct {
	ResultType  string             `json:"resultType"`
	Result      any                `json:"result"`
	Warnings    []string           `json:"-"`
	Infos       []string           `json:"-"`
	Resolutions []store.Resolution `json:"-"` // which data answered which part of the range
}

// resolver is implemented by the storage: which resolution answers which part of a range.
type resolver interface {
	Resolutions(mint, maxt int64) []store.Resolution
}

// Parse checks that qs is PromQL, without an engine: the monitoring packages check their
// expressions with it at start and in their tests.
func Parse(qs string) error {
	if _, err := parser.NewParser(parser.Options{}).ParseExpr(qs); err != nil {
		return &Error{Kind: KindBadData, Err: err}
	}
	return nil
}

// Validate parses a PromQL expression without running it, for expressions stored to run later
// (pinned charts, spec 004).
func (e *Engine) Validate(qs string) error {
	if _, err := e.parser.ParseExpr(qs); err != nil {
		return &Error{Kind: KindBadData, Err: err}
	}
	return nil
}

// Instant evaluates qs at ts.
func (e *Engine) Instant(ctx context.Context, qs string, ts time.Time) (Result, error) {
	opts, res, qs := e.plan(qs, ts, ts)
	out, err := e.run(ctx, qs, func(eng *promql.Engine) (promql.Query, error) {
		return eng.NewInstantQuery(ctx, e.store, opts, qs, ts)
	})
	out.Resolutions = res
	return out, err
}

// plan finds the resolutions the query will read and sets the lookback to the coarsest of them:
// an instant selector over hourly rollups must look back an hour, not five minutes, to find a
// point (the approach of Thanos for downsampled data). When rollups are read, it also returns
// the query rewritten so that counts and averages stay exact over them (see exact).
func (e *Engine) plan(qs string, start, end time.Time) (promql.QueryOpts, []store.Resolution, string) {
	r, ok := e.store.(resolver)
	if !ok {
		return nil, nil, qs
	}
	reach := lookback
	expr, err := e.parser.ParseExpr(qs)
	if err == nil {
		parser.Inspect(expr, func(node parser.Node, _ []parser.Node) error {
			switch n := node.(type) {
			case *parser.MatrixSelector:
				reach = max(reach, n.Range+lookback)
			case *parser.VectorSelector:
				reach = max(reach, n.OriginalOffset+lookback)
			case *parser.SubqueryExpr:
				reach = max(reach, n.Range+n.OriginalOffset+lookback)
			}
			return nil
		})
	}
	back := lookback
	for _, res := range r.Resolutions(start.Add(-reach).UnixMilli(), end.UnixMilli()) {
		back = max(back, res.Step)
	}
	if back > lookback && err == nil {
		qs = exact(expr).String()
	}
	return promql.NewPrometheusQueryOpts(false, back, nil), r.Resolutions(start.UnixMilli(), end.UnixMilli()), qs
}

// exact rewrites count_over_time and avg_over_time over a plain range selector so that, over
// rollups, they add up the buckets' counts and sums instead of counting buckets or averaging
// averages (ADR-0010, "Queries over rollups"). The storage reads the stat named by
// store.ReadLabel and removes that matcher before matching series; over raw data the rewritten
// query gives the same answer as the original.
func exact(e parser.Expr) parser.Expr {
	switch n := e.(type) {
	case *parser.Call:
		for i, a := range n.Args {
			n.Args[i] = exact(a)
		}
		if len(n.Args) != 1 {
			return n
		}
		ms, ok := n.Args[0].(*parser.MatrixSelector)
		if !ok {
			return n
		}
		switch n.Func.Name {
		case "count_over_time":
			return sumOver(ms, store.ReadCount)
		case "avg_over_time":
			return &parser.ParenExpr{Expr: &parser.BinaryExpr{
				Op: parser.DIV, LHS: sumOver(ms, store.ReadSum), RHS: sumOver(ms, store.ReadCount),
				VectorMatching: &parser.VectorMatching{Card: parser.CardOneToOne},
			}}
		}
	case *parser.AggregateExpr:
		n.Expr = exact(n.Expr)
		if n.Param != nil {
			n.Param = exact(n.Param)
		}
	case *parser.BinaryExpr:
		n.LHS, n.RHS = exact(n.LHS), exact(n.RHS)
	case *parser.ParenExpr:
		n.Expr = exact(n.Expr)
	case *parser.UnaryExpr:
		n.Expr = exact(n.Expr)
	case *parser.SubqueryExpr:
		n.Expr = exact(n.Expr)
	}
	return e
}

// sumOver is sum_over_time over a copy of ms that reads the given stat.
func sumOver(ms *parser.MatrixSelector, stat string) *parser.Call {
	vs := *ms.VectorSelector.(*parser.VectorSelector)
	vs.LabelMatchers = append(slices.Clone(vs.LabelMatchers), labels.MustNewMatcher(labels.MatchEqual, store.ReadLabel, stat))
	cp := *ms
	cp.VectorSelector = &vs
	return &parser.Call{Func: parser.Functions["sum_over_time"], Args: parser.Expressions{&cp}}
}

// Range evaluates qs from start to end every step.
func (e *Engine) Range(ctx context.Context, qs string, start, end time.Time, step time.Duration) (Result, error) {
	if step <= 0 {
		return Result{}, &Error{Kind: KindBadData, Err: errors.New("step must be positive")}
	}
	if end.Before(start) {
		return Result{}, &Error{Kind: KindBadData, Err: errors.New("end is before start")}
	}
	// Prometheus' own guard against responses too large to draw.
	if end.Sub(start)/step > 11000 {
		return Result{}, &Error{Kind: KindBadData, Err: errors.New("exceeded maximum resolution of 11,000 points per series; use a larger step")}
	}
	opts, res, qs := e.plan(qs, start, end)
	out, err := e.run(ctx, qs, func(eng *promql.Engine) (promql.Query, error) {
		return eng.NewRangeQuery(ctx, e.store, opts, qs, start, end, step)
	})
	out.Resolutions = res
	return out, err
}

func (e *Engine) run(ctx context.Context, qs string, build func(*promql.Engine) (promql.Query, error)) (Result, error) {
	var out Result
	err := e.exec(ctx, build, func(res *promql.Result) {
		out = format(res.Value)
		out.Warnings, out.Infos = res.Warnings.AsStrings(qs, 10, 10)
	})
	return out, err
}

// exec runs one query within the limits and hands its result to use before the query is closed.
func (e *Engine) exec(ctx context.Context, build func(*promql.Engine) (promql.Query, error), use func(*promql.Result)) error {
	if e.Observe != nil {
		start := time.Now()
		defer func() { e.Observe(time.Since(start)) }()
	}
	eng, slots, lim, err := e.current(ctx)
	if err != nil {
		return err
	}
	if err := acquire(ctx, slots, lim.Timeout); err != nil {
		return err
	}
	defer func() { <-slots }()
	q, err := build(eng)
	if err != nil {
		return classify(err)
	}
	defer q.Close()
	res := q.Exec(ctx)
	if res.Err != nil {
		return classify(res.Err)
	}
	use(res)
	return nil
}

// Sample is one series of an instant result, for Epiak's own evaluations (thresholds,
// availability), which must not see the library's types.
type Sample struct {
	Labels map[string]string
	Value  float64
}

// Vector evaluates qs at ts and returns one Sample per series; a scalar answer is one Sample
// without labels.
func (e *Engine) Vector(ctx context.Context, qs string, ts time.Time) ([]Sample, error) {
	opts, _, qs := e.plan(qs, ts, ts)
	var out []Sample
	err := e.exec(ctx, func(eng *promql.Engine) (promql.Query, error) {
		return eng.NewInstantQuery(ctx, e.store, opts, qs, ts)
	}, func(res *promql.Result) {
		switch v := res.Value.(type) {
		case promql.Vector:
			for _, s := range v {
				out = append(out, Sample{Labels: s.Metric.Map(), Value: s.F})
			}
		case promql.Scalar:
			out = append(out, Sample{Labels: map[string]string{}, Value: v.V})
		}
	})
	return out, err
}

// Series is one series of a range result, for Epiak's own evaluations (the probable cause of spec
// 010), with times in Unix milliseconds.
type Series struct {
	Labels map[string]string
	Times  []int64
	Values []float64
}

// Matrix evaluates qs from start to end every step and returns its series.
func (e *Engine) Matrix(ctx context.Context, qs string, start, end time.Time, step time.Duration) ([]Series, error) {
	opts, _, qs := e.plan(qs, start, end)
	var out []Series
	err := e.exec(ctx, func(eng *promql.Engine) (promql.Query, error) {
		return eng.NewRangeQuery(ctx, e.store, opts, qs, start, end, step)
	}, func(res *promql.Result) {
		m, ok := res.Value.(promql.Matrix)
		if !ok {
			return
		}
		for _, s := range m {
			ser := Series{Labels: s.Metric.Map(), Times: make([]int64, 0, len(s.Floats)), Values: make([]float64, 0, len(s.Floats))}
			for _, p := range s.Floats {
				ser.Times = append(ser.Times, p.T)
				ser.Values = append(ser.Values, p.F)
			}
			out = append(out, ser)
		}
	})
	return out, err
}

// Raw evaluates a range selector (such as `up{job="x"}[30m]`) at ts and returns the samples it
// selects as they are stored, with their own times: what a watch counts passes on (spec 090). An
// expression that is not a range selector returns nothing.
func (e *Engine) Raw(ctx context.Context, qs string, ts time.Time) ([]Series, error) {
	opts, _, qs := e.plan(qs, ts, ts)
	var out []Series
	err := e.exec(ctx, func(eng *promql.Engine) (promql.Query, error) {
		return eng.NewInstantQuery(ctx, e.store, opts, qs, ts)
	}, func(res *promql.Result) {
		m, ok := res.Value.(promql.Matrix)
		if !ok {
			return
		}
		for _, s := range m {
			ser := Series{Labels: s.Metric.Map(), Times: make([]int64, 0, len(s.Floats)), Values: make([]float64, 0, len(s.Floats))}
			for _, p := range s.Floats {
				ser.Times = append(ser.Times, p.T)
				ser.Values = append(ser.Values, p.F)
			}
			out = append(out, ser)
		}
	})
	return out, err
}

func classify(err error) error {
	var pe parser.ParseErrors
	var pe1 *parser.ParseErr
	var timeout promql.ErrQueryTimeout
	var tooMany promql.ErrTooManySamples
	var canceled promql.ErrQueryCanceled
	switch {
	case errors.As(err, &pe), errors.As(err, &pe1):
		return &Error{Kind: KindBadData, Err: err}
	case errors.As(err, &timeout), errors.Is(err, context.DeadlineExceeded):
		return &Error{Kind: KindTimeout, Err: err}
	case errors.As(err, &tooMany):
		return &Error{Kind: KindExecution, Err: err}
	case errors.As(err, &canceled), errors.Is(err, context.Canceled):
		return &Error{Kind: KindUnavailable, Err: err}
	}
	return &Error{Kind: KindExecution, Err: err}
}

// Point formats as [seconds, "value"], as the Prometheus API does.
type point [2]any

func newPoint(ms int64, v float64) point { return point{float64(ms) / 1000, formatFloat(v)} }

func formatFloat(v float64) string {
	switch {
	case math.IsNaN(v):
		return "NaN"
	case math.IsInf(v, 1):
		return "+Inf"
	case math.IsInf(v, -1):
		return "-Inf"
	}
	return strconv.FormatFloat(v, 'f', -1, 64)
}

type vectorSample struct {
	Metric map[string]string `json:"metric"`
	Value  point             `json:"value"`
}

type matrixSeries struct {
	Metric map[string]string `json:"metric"`
	Values []point           `json:"values"`
}

// format converts a PromQL value. Native histograms are not stored in v1, so their parts are
// never present.
func format(v parser.Value) Result {
	switch val := v.(type) {
	case promql.Vector:
		out := make([]vectorSample, 0, len(val))
		for _, s := range val {
			out = append(out, vectorSample{Metric: s.Metric.Map(), Value: newPoint(s.T, s.F)})
		}
		return Result{ResultType: "vector", Result: out}
	case promql.Matrix:
		out := make([]matrixSeries, 0, len(val))
		for _, s := range val {
			pts := make([]point, 0, len(s.Floats))
			for _, p := range s.Floats {
				pts = append(pts, newPoint(p.T, p.F))
			}
			out = append(out, matrixSeries{Metric: s.Metric.Map(), Values: pts})
		}
		return Result{ResultType: "matrix", Result: out}
	case promql.Scalar:
		return Result{ResultType: "scalar", Result: newPoint(val.T, val.V)}
	case promql.String:
		return Result{ResultType: "string", Result: point{float64(val.T) / 1000, val.V}}
	}
	return Result{ResultType: "vector", Result: []vectorSample{}}
}

// matchers parses each match[] selector.
func (e *Engine) matchers(sel []string) ([][]*labels.Matcher, error) {
	out := make([][]*labels.Matcher, 0, len(sel))
	for _, s := range sel {
		m, err := e.parser.ParseMetricSelector(s)
		if err != nil {
			return nil, &Error{Kind: KindBadData, Err: fmt.Errorf("match[] %q: %w", s, err)}
		}
		out = append(out, m)
	}
	return out, nil
}

// Series returns the label sets of the series matching any selector between start and end.
func (e *Engine) Series(ctx context.Context, sel []string, start, end time.Time, limit int) ([]map[string]string, error) {
	if len(sel) == 0 {
		return nil, &Error{Kind: KindBadData, Err: errors.New("no match[] parameter provided")}
	}
	ms, err := e.matchers(sel)
	if err != nil {
		return nil, err
	}
	q, err := e.store.Querier(start.UnixMilli(), end.UnixMilli())
	if err != nil {
		return nil, &Error{Kind: KindInternal, Err: err}
	}
	defer func() { _ = q.Close() }()
	seen := map[string]bool{}
	out := []map[string]string{}
	for _, m := range ms {
		set := q.Select(ctx, true, &storage.SelectHints{Start: start.UnixMilli(), End: end.UnixMilli(), Func: "series"}, m...)
		for set.Next() {
			l := set.At().Labels()
			if key := l.String(); !seen[key] {
				seen[key] = true
				out = append(out, l.Map())
				if limit > 0 && len(out) >= limit {
					return out, nil
				}
			}
		}
		if err := set.Err(); err != nil {
			return nil, classify(err)
		}
	}
	return out, nil
}

// LabelNames returns the label names of the series matching the selectors (all series if none).
func (e *Engine) LabelNames(ctx context.Context, sel []string, start, end time.Time, limit int) ([]string, error) {
	return e.labelQuery(ctx, sel, start, end, limit, func(q storage.Querier, m []*labels.Matcher) ([]string, error) {
		names, _, err := q.LabelNames(ctx, nil, m...)
		return names, err
	})
}

// LabelValues returns the values of a label among the series matching the selectors.
func (e *Engine) LabelValues(ctx context.Context, name string, sel []string, start, end time.Time, limit int) ([]string, error) {
	return e.labelQuery(ctx, sel, start, end, limit, func(q storage.Querier, m []*labels.Matcher) ([]string, error) {
		vals, _, err := q.LabelValues(ctx, name, nil, m...)
		return vals, err
	})
}

func (e *Engine) labelQuery(ctx context.Context, sel []string, start, end time.Time, limit int,
	get func(storage.Querier, []*labels.Matcher) ([]string, error)) ([]string, error) {
	ms, err := e.matchers(sel)
	if err != nil {
		return nil, err
	}
	if len(ms) == 0 {
		ms = [][]*labels.Matcher{nil}
	}
	q, err := e.store.Querier(start.UnixMilli(), end.UnixMilli())
	if err != nil {
		return nil, &Error{Kind: KindInternal, Err: err}
	}
	defer func() { _ = q.Close() }()
	set := map[string]bool{}
	for _, m := range ms {
		vals, err := get(q, m)
		if err != nil {
			return nil, classify(err)
		}
		for _, v := range vals {
			set[v] = true
		}
	}
	out := make([]string, 0, len(set))
	for v := range set {
		out = append(out, v)
	}
	slices.Sort(out)
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// Samples returns the raw samples of the series a range selector names (`name{…}[1h]`), as they
// were written and not evaluated at a step: the last results of a check, each at its own moment.
// It reads the raw storage only, so the window should be a few hours at most.
func (e *Engine) Samples(ctx context.Context, selector string, ts time.Time) ([]Series, error) {
	var out []Series
	err := e.exec(ctx, func(eng *promql.Engine) (promql.Query, error) {
		return eng.NewInstantQuery(ctx, e.store, nil, selector, ts)
	}, func(res *promql.Result) {
		m, ok := res.Value.(promql.Matrix)
		if !ok {
			return
		}
		for _, s := range m {
			ser := Series{Labels: s.Metric.Map(), Times: make([]int64, 0, len(s.Floats)), Values: make([]float64, 0, len(s.Floats))}
			for _, p := range s.Floats {
				ser.Times = append(ser.Times, p.T)
				ser.Values = append(ser.Values, p.F)
			}
			out = append(out, ser)
		}
	})
	return out, err
}

// Quote makes a label value a PromQL string.
func Quote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(s) + `"`
}
