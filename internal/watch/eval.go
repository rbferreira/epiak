// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package watch

import (
	"context"
	"database/sql"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/audit"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/query"
	"github.com/rbferreira/epiak/internal/thresholds"
)

// point is one value of a watched series: good counts toward the run, back says the problem is
// back (the rule's own line crossed again, the check failing).
type point struct {
	at   time.Time
	v    float64
	good bool
	back bool
}

// progress is one evaluation of a watch.
type progress struct {
	fresh   bool
	heldS   int
	passes  int
	last    *point
	wasGood bool // some value since the watch started was good: it was holding, at least for a while
}

// Step evaluates every watch that runs and ends those that held, broke or expired (FR-016,
// FR-017). It changes nothing on any host and never closes an incident. At most maxWatched a round,
// taken in turn from where the last round stopped: with more, every one is still evaluated within
// a few rounds, and none expires without having been (review of spec 090, finding 4).
func (s *Service) Step(ctx context.Context) error {
	s.mu.Lock()
	after := s.after
	s.mu.Unlock()
	ws, err := s.list(ctx, `state = 'watching' AND id > ? ORDER BY id LIMIT ?`, after, maxWatched)
	if err != nil {
		return err
	}
	if len(ws) < maxWatched { // round the end: on from the first
		more, err := s.list(ctx, `state = 'watching' AND id <= ? ORDER BY id LIMIT ?`, after, maxWatched-len(ws))
		if err != nil {
			return err
		}
		ws = append(ws, more...)
	}
	if len(ws) > 0 {
		s.mu.Lock()
		s.after = ws[len(ws)-1].ID
		s.mu.Unlock()
	}
	for _, w := range ws {
		if err := s.step(ctx, w); err != nil && ctx.Err() == nil {
			s.Log.Warn("evaluating a watch failed", "incident", w.IncidentID, "watch", w.ID, "err", err)
		}
	}
	return nil
}

func (s *Service) step(ctx context.Context, w Watch) error {
	now := s.Clock.Now()
	i, err := s.incident(ctx, s.DB.Read(), w.IncidentID)
	if err != nil {
		return err
	}
	s.complete(ctx, &w, i, s.lang(ctx))
	if i.merged || now.Sub(w.StartedAt) > MaxLife {
		return s.end(ctx, w, Expired, nil, now)
	}
	if s.Query == nil {
		return nil
	}
	p, err := s.evaluate(ctx, w, now)
	if err != nil {
		return err
	}
	held := false
	switch w.Kind {
	case CheckPasses:
		held = p.fresh && w.Times != nil && p.passes >= *w.Times
	default:
		held = p.fresh && w.Minutes != nil && p.heldS >= *w.Minutes*60
	}
	// Broken: it was holding at the last round and the newest data says the problem is back.
	broken := p.fresh && p.last != nil && p.last.back && (w.HeldS > 0 || w.Passes > 0 || p.wasGood)
	if p.fresh {
		w.HeldS, w.Passes = p.heldS, p.passes
	}
	if p.last != nil {
		at, v := p.last.at, p.last.v
		w.LastDataAt, w.LastValue = &at, &v
	}
	switch {
	case held:
		return s.end(ctx, w, Held, p.last, now)
	case broken:
		return s.end(ctx, w, Broken, p.last, now)
	}
	err = s.DB.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE incident_watches SET held_s = ?, passes = ?, last_data_at = ?, last_value = ? WHERE id = ? AND state = 'watching'`,
			w.HeldS, w.Passes, timeOrNil(w.LastDataAt), w.LastValue, w.ID)
		return err
	})
	if err == nil && s.Changed != nil {
		s.Changed(w.IncidentID)
	}
	return err
}

func timeOrNil(t *time.Time) any {
	if t == nil {
		return nil
	}
	return db.FormatTime(*t)
}

// evaluate reads the watched series and finds the unbroken run of good values that ends at the
// newest one. Data older than the watch's staleness never counts, and a gap breaks the run.
func (s *Service) evaluate(ctx context.Context, w Watch, now time.Time) (progress, error) {
	var points []point
	var gap time.Duration
	switch w.Kind {
	case MetricBelow, MetricAbove:
		pts, iv, err := s.metricPoints(ctx, w, now)
		if err != nil {
			return progress{}, err
		}
		points, gap = pts, max(2*iv+30*time.Second, 2*metricStep)
	case CheckPasses:
		pts, iv, err := s.checkPoints(ctx, w, now)
		if err != nil {
			return progress{}, err
		}
		points, gap = pts, 2*iv+30*time.Second
	default:
		return progress{}, nil // a kind this version cannot evaluate waits
	}
	// Only what was measured since the watch started counts: the fix is what came before it.
	from := 0
	for from < len(points) && points[from].at.Before(w.StartedAt) {
		from++
	}
	points = points[from:]
	if len(points) == 0 {
		return progress{}, nil
	}
	last := points[len(points)-1]
	p := progress{last: &last, fresh: now.Sub(last.at) <= s.staleFor(w)}
	for _, pt := range points {
		if pt.good {
			p.wasGood = true
			break
		}
	}
	if !p.fresh || !last.good {
		return p, nil
	}
	start := len(points) - 1
	for start > 0 && points[start-1].good && points[start].at.Sub(points[start-1].at) <= gap {
		start--
	}
	p.passes = len(points) - start
	p.heldS = int(last.at.Sub(points[start].at).Seconds())
	return p, nil
}

// metricPoints are the values of the incident's own series of a threshold over the watch's length
// and ten minutes more, each at the time of the stored sample it rests on, with the usual time
// between two samples. The expression is evaluated every 30 seconds, but PromQL keeps a value for
// five minutes after its last sample: a value counts only once for each new sample under it, so a
// gap in the data stays a gap, and a series that stopped is stale from its last sample, not from
// the last evaluation (review of spec 090, finding 1).
func (s *Service) metricPoints(ctx context.Context, w Watch, now time.Time) ([]point, time.Duration, error) {
	t, err := s.Threshold(ctx, ThresholdID(w.Target))
	if err != nil {
		return nil, 0, err
	}
	minutes := DefaultMinutes
	if w.Minutes != nil {
		minutes = *w.Minutes
	}
	window := time.Duration(minutes)*time.Minute + 10*time.Minute
	series, err := s.Query.Matrix(ctx, t.Expr, now.Add(-window), now, metricStep)
	if err != nil {
		return nil, 0, err
	}
	var ser *query.Series
	for k := range series {
		labels := series[k].Labels
		if h := labels["host"]; h != "" && s.Canonical != nil {
			if first := s.Canonical(h); first != h { // a renamed host's series, as the evaluator keys it
				labels = maps.Clone(labels)
				labels["host"] = first
			}
		}
		if thresholds.Key(t.ID, labels) == w.Target {
			ser = &series[k]
			break
		}
	}
	if ser == nil || w.Value == nil {
		return nil, 0, nil
	}
	stored, err := s.sampleTimes(ctx, t.Expr, ser.Labels, window, now)
	if err != nil || len(stored) == 0 {
		return nil, 0, err
	}
	var out []point
	next := 0 // the first stored sample not yet behind a point
	for k, ms := range ser.Times {
		v := ser.Values[k]
		if math.IsNaN(v) || math.IsInf(v, 0) {
			continue
		}
		// The newest stored sample at or before this evaluation; none new since the last point,
		// and this value is PromQL's look-back, not data.
		at := int64(-1)
		for next < len(stored) && stored[next] <= ms {
			at = stored[next]
			next++
		}
		if at < 0 {
			continue
		}
		p := point{at: time.UnixMilli(at).UTC(), v: v}
		// The good side is past the watch's value; at the rule's own value (no margin, a state
		// flagged 1 or 0 against "> 0") it is the value itself, as the evaluator closes such an
		// incident when the value is 0 again, not when it goes below 0, which it never does.
		atRule := *w.Value == t.Value
		if w.Kind == MetricBelow {
			p.good, p.back = v < *w.Value || atRule && v <= *w.Value, v > t.Value
		} else {
			p.good, p.back = v > *w.Value || atRule && v >= *w.Value, v < t.Value
		}
		out = append(out, p)
	}
	return out, interval(stored), nil
}

// sampleTimes are the times of the stored samples the expression reads for one of its series, in
// order: each of its selectors, narrowed to the series' labels, over the window.
func (s *Service) sampleTimes(ctx context.Context, expr string, series map[string]string, window time.Duration, now time.Time) ([]int64, error) {
	sels, err := query.Selectors(expr)
	if err != nil {
		return nil, err
	}
	seen := map[int64]bool{}
	for _, sel := range sels {
		if sel.Name == "" {
			continue
		}
		pins := maps.Clone(sel.Equals)
		for k, v := range series {
			if k != "__name__" {
				pins[k] = v
			}
		}
		names := slices.Sorted(maps.Keys(pins))
		parts := make([]string, 0, len(names))
		for _, k := range names {
			parts = append(parts, k+"="+strconv.Quote(pins[k]))
		}
		got, err := s.Query.Raw(ctx, sel.Name+"{"+strings.Join(parts, ",")+"}["+promDuration(window)+"]", now)
		if err != nil {
			return nil, err
		}
		for _, g := range got {
			for _, ms := range g.Times {
				seen[ms] = true
			}
		}
	}
	return slices.Sorted(maps.Keys(seen)), nil
}

// interval is the usual time between two stored samples (the median), a minute when it cannot be
// told.
func interval(times []int64) time.Duration {
	if len(times) < 2 {
		return time.Minute
	}
	gaps := make([]int64, 0, len(times)-1)
	for i := 1; i < len(times); i++ {
		gaps = append(gaps, times[i]-times[i-1])
	}
	slices.Sort(gaps)
	return time.Duration(gaps[len(gaps)/2]) * time.Millisecond
}

// checkPoints are the stored results of the watched check, each one as it was written.
func (s *Service) checkPoints(ctx context.Context, w Watch, now time.Time) ([]point, time.Duration, error) {
	if s.Checks == nil {
		return nil, 0, nil
	}
	checks, err := s.Checks(ctx)
	if err != nil {
		return nil, 0, err
	}
	for _, r := range checks {
		if r.ReportKey() != w.Target {
			continue
		}
		iv := time.Duration(max(r.IntervalS, 1)) * time.Second
		times := MinTimes
		if w.Times != nil {
			times = *w.Times
		}
		window := time.Duration(times+2)*iv + StaleAfter
		sel := `epiak_check_up{check=` + strconv.Quote(r.Name) + `,host=` + strconv.Quote(r.Host) + `}[` + promDuration(window) + `]`
		series, err := s.Query.Raw(ctx, sel, now)
		if err != nil {
			return nil, iv, err
		}
		var out []point
		for _, ser := range series {
			for k, ms := range ser.Times {
				v := ser.Values[k]
				if math.IsNaN(v) {
					continue
				}
				out = append(out, point{at: time.UnixMilli(ms).UTC(), v: v, good: v >= 1, back: v < 1})
			}
		}
		return out, iv, nil
	}
	return nil, 0, nil
}

// promDuration writes d as PromQL does, in whole seconds.
func promDuration(d time.Duration) string { return strconv.FormatInt(int64(d.Seconds()), 10) + "s" }

// end ends a watch, says so on the timeline, in the audit log and in the conversation, and asks
// for the knowledge draft when the fix held (FR-017).
func (s *Service) end(ctx context.Context, w Watch, state string, last *point, now time.Time) error {
	kind := map[string]string{Held: "fix_held", Broken: "watch_broken", Expired: "watch_expired"}[state]
	detail := map[string]any{"kind": w.Kind, "target": w.Target, "name": w.TargetName, "value": w.Value, "unit": w.Unit,
		"minutes": w.Minutes, "times": w.Times, "held_s": w.HeldS, "passes": w.Passes}
	if w.Note != nil {
		detail["note"] = *w.Note
	}
	if last != nil && state == Broken {
		v := last.v
		detail["at_value"], detail["at"] = &v, last.at.Format(time.RFC3339)
	}
	ended := false
	err := s.DB.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE incident_watches SET state = ?, ended_at = ?, held_s = ?, passes = ?, last_data_at = ?, last_value = ?
			WHERE id = ? AND state = 'watching'`, state, db.FormatTime(now), w.HeldS, w.Passes, timeOrNil(w.LastDataAt), w.LastValue, w.ID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil // stopped meanwhile
		}
		ended = true
		return event(ctx, tx, w.IncidentID, now, kind, "", detail)
	})
	if err != nil || !ended {
		return err
	}
	w.State = state
	if s.Audit != nil {
		_ = s.Audit.Record(ctx, audit.Entry{ActorKind: audit.ActorSystem, ActorName: "epiak", Action: "incident." + map[string]string{Held: "watch_held",
			Broken: "watch_broken", Expired: "watch_expired"}[state], Object: "incident:" + strconv.FormatInt(w.IncidentID, 10),
			Detail: map[string]any{"kind": w.Kind, "target": w.Target, "held_s": w.HeldS, "passes": w.Passes}})
	}
	if state != Expired {
		s.tell(ctx, w, state)
	}
	if state == Held && s.HeldFix != nil {
		s.HeldFix(ctx, w.IncidentID)
	}
	if s.Changed != nil {
		s.Changed(w.IncidentID)
	}
	return nil
}

// tell queues the conversation's message about a watch, in every language (FR-022).
func (s *Service) tell(ctx context.Context, w Watch, what string) {
	if s.Changed != nil {
		s.Changed(w.IncidentID)
	}
	if s.Notify == nil || s.Catalog == nil {
		return
	}
	texts := map[string]string{}
	i, err := s.incident(ctx, s.DB.Read(), w.IncidentID)
	for _, lang := range s.Catalog.Languages() {
		ww := w
		if err == nil {
			s.complete(ctx, &ww, i, lang)
		}
		switch what {
		case "started":
			texts[lang] = s.Words(lang, ww)
		default:
			texts[lang] = s.ending(lang, ww)
		}
	}
	s.Notify(ctx, w.IncidentID, texts)
}

// what says the condition in lang, as a clause: "o uso de disco de / no host nas1 ficar abaixo de
// 83%" (phrase); a target no longer in the incident's context keeps the words of its kind.
func (s *Service) what(lang string, w Watch) string {
	if w.Clause != "" {
		return w.Clause
	}
	msg := func(code string, p map[string]any) string { return s.Catalog.Message(lang, code, p) }
	switch w.Kind {
	case CheckPasses:
		return msg("watch_cond_check", map[string]any{"measure": w.TargetName, "times": deref(w.Times)})
	case MetricAbove:
		return msg("watch_cond_above", map[string]any{"measure": w.TargetName, "value": FormatIn(lang, w.Value, w.Unit)})
	}
	return msg("watch_cond_below", map[string]any{"measure": w.TargetName, "value": FormatIn(lang, w.Value, w.Unit)})
}

// measure is what a watch watches, a noun phrase in lang.
func measure(w Watch) string {
	if w.Measure != "" {
		return w.Measure
	}
	return w.TargetName
}

func deref(n *int) int {
	if n == nil {
		return 0
	}
	return *n
}

// Words says a watch in lang, as the page and the first message say it.
func (s *Service) Words(lang string, w Watch) string {
	if s.Catalog == nil {
		return ""
	}
	msg := func(code string, p map[string]any) string { return s.Catalog.Message(lang, code, p) }
	switch w.State {
	case Held, Broken, Expired, Stopped:
		return s.ending(lang, w)
	case Proposed:
		what := s.what(lang, w)
		if w.Kind != CheckPasses {
			what = msg("watch_for_minutes", map[string]any{"what": what, "minutes": deref(w.Minutes)})
		}
		return msg("watch_proposed", map[string]any{"model": derefS(w.Model), "what": what})
	}
	var text string
	if w.Kind == CheckPasses {
		text = msg("watch_watching_check", map[string]any{"what": s.what(lang, w), "passes": w.Passes, "times": deref(w.Times)})
	} else {
		text = msg("watch_watching_metric", map[string]any{"what": s.what(lang, w), "minutes": deref(w.Minutes), "held": w.HeldS / 60})
	}
	if !w.Fresh && w.LastDataAt != nil {
		text += " " + msg("watch_stale", map[string]any{"at": w.LastDataAt.UTC().Format("15:04 UTC")})
	}
	return text
}

func derefS(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// ending says how a watch ended, in lang.
func (s *Service) ending(lang string, w Watch) string {
	msg := func(code string, p map[string]any) string { return s.Catalog.Message(lang, code, p) }
	switch w.State {
	case Held:
		text := msg("watch_held", map[string]any{"what": s.what(lang, w), "minutes": max(w.HeldS/60, deref(w.Minutes))})
		if w.Kind == CheckPasses {
			text = msg("watch_held_check", map[string]any{"what": s.what(lang, w)})
		}
		if w.Note != nil && *w.Note != "" {
			text += " " + msg("watch_done", map[string]any{"note": *w.Note})
		}
		return text
	case Broken:
		at := ""
		if w.LastDataAt != nil {
			at = w.LastDataAt.UTC().Format("15:04 UTC")
		}
		switch {
		case w.Kind == CheckPasses:
			return msg("watch_broken_check", map[string]any{"name": measure(w), "at": at})
		case w.Event:
			return msg("watch_broken_event", map[string]any{"at": at})
		}
		return msg("watch_broken_metric", map[string]any{"name": measure(w), "value": FormatIn(lang, w.LastValue, w.Unit), "at": at})
	case Expired:
		return msg("watch_expired", nil)
	case Stopped:
		return msg("watch_stopped", nil)
	}
	return ""
}

// FormatIn is Format as lang writes numbers: "1,5 GiB" in Portuguese.
func FormatIn(lang string, v *float64, unit string) string {
	out := Format(v, unit)
	if strings.HasPrefix(lang, "pt") {
		out = strings.ReplaceAll(out, ".", ",")
	}
	return out
}

// Format writes a value with its threshold's unit, briefly: "83%", "1.5 GiB", "250 ms".
func Format(v *float64, unit string) string {
	if v == nil {
		return ""
	}
	x := *v
	num := func(f float64) string { return strconv.FormatFloat(math.Round(f*100)/100, 'f', -1, 64) }
	switch unit {
	case thresholds.Percent:
		return num(x) + "%"
	case "ratio":
		return num(x*100) + "%"
	case "seconds":
		if math.Abs(x) < 1 {
			return num(x*1000) + " ms"
		}
		return num(x) + " s"
	case "bytes":
		units := []string{"B", "KiB", "MiB", "GiB", "TiB", "PiB"}
		k := 0
		for math.Abs(x) >= 1024 && k < len(units)-1 {
			x /= 1024
			k++
		}
		return num(x) + " " + units[k]
	case "", "count":
		return num(x)
	}
	return strings.TrimSpace(fmt.Sprintf("%s %s", num(x), unit))
}

// HeldLine says, in lang, that a watched fix of an incident held and for how long, and gives what
// the person said they did: what its knowledge draft says (FR-020). "" when no watch of it held.
func (s *Service) HeldLine(ctx context.Context, lang string, id int64) (line, note string) {
	ws, err := s.list(ctx, `incident_id = ? AND state = 'held' ORDER BY id DESC LIMIT 1`, id)
	if err != nil || len(ws) == 0 || s.Catalog == nil {
		return "", ""
	}
	w := ws[0]
	if i, err := s.incident(ctx, s.DB.Read(), id); err == nil {
		s.complete(ctx, &w, i, lang)
	}
	held := strconv.Itoa(max(1, w.HeldS/60)) + " min"
	line = s.Catalog.Message(lang, "knowledge_draft_held", map[string]any{"what": s.what(lang, w), "duration": held})
	if w.Note != nil {
		note = *w.Note
	}
	return line, note
}
