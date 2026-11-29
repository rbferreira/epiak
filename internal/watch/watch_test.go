// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package watch

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/events"
	"github.com/rbferreira/epiak/internal/i18n"
	"github.com/rbferreira/epiak/internal/incident"
	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/query"
	"github.com/rbferreira/epiak/internal/thresholds"
	"github.com/rbferreira/epiak/locales"
)

var (
	ctx    = context.Background()
	t0     = time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	labels = map[string]string{"host": "nas1", "mount": "/"}
	disk   = thresholds.Key(12, labels)
)

// fakeQuery answers the threshold's series from value(t), every step, while data(t) says the
// series was written; and the check's results from up(t), every 30 seconds.
type fakeQuery struct {
	mu    sync.Mutex
	value func(t time.Time) float64
	data  func(t time.Time) bool
	up    func(t time.Time) (float64, bool)
	raw   []string
}

func (f *fakeQuery) Matrix(_ context.Context, qs string, start, end time.Time, step time.Duration) ([]query.Series, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := query.Series{Labels: labels}
	other := query.Series{Labels: map[string]string{"host": "web1", "mount": "/"}}
	for at := start; !at.After(end); at = at.Add(step) {
		// PromQL's lookback: a point exists while a sample is under five minutes old.
		fresh := false
		for back := time.Duration(0); back < StaleAfter; back += 30 * time.Second {
			if f.data == nil || f.data(at.Add(-back)) {
				fresh = true
				break
			}
		}
		if !fresh {
			continue
		}
		s.Times, s.Values = append(s.Times, at.UnixMilli()), append(s.Values, f.value(at))
		other.Times, other.Values = append(other.Times, at.UnixMilli()), append(other.Values, 99)
	}
	return []query.Series{other, s}, nil
}

func (f *fakeQuery) Raw(_ context.Context, qs string, ts time.Time) ([]query.Series, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.raw = append(f.raw, qs)
	if strings.HasPrefix(qs, "disk_used_percent{") {
		// The stored samples behind the threshold's series, one every 30 seconds while data(t).
		if !strings.Contains(qs, `host="nas1"`) || !strings.Contains(qs, `mount="/"`) {
			return nil, nil
		}
		s := query.Series{Labels: labels}
		for at := ts.Add(-time.Hour).Truncate(30 * time.Second); !at.After(ts); at = at.Add(30 * time.Second) {
			if f.data == nil || f.data(at) {
				s.Times, s.Values = append(s.Times, at.UnixMilli()), append(s.Values, f.value(at))
			}
		}
		return []query.Series{s}, nil
	}
	s := query.Series{Labels: map[string]string{"check": "web"}}
	for at := ts.Add(-time.Hour).Truncate(30 * time.Second); !at.After(ts); at = at.Add(30 * time.Second) {
		if f.up == nil {
			continue
		}
		if v, ok := f.up(at); ok {
			s.Times, s.Values = append(s.Times, at.UnixMilli()), append(s.Values, v)
		}
	}
	return []query.Series{s}, nil
}

type said struct {
	mu    sync.Mutex
	texts []map[string]string
	held  []int64
}

func newService(t *testing.T, q *fakeQuery) (*Service, *clock.Fake, *said) {
	t.Helper()
	d, err := db.Open(ctx, filepath.Join(t.TempDir(), "epiak.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	cat, err := i18n.Load(locales.FS)
	if err != nil {
		t.Fatal(err)
	}
	clk := clock.NewFake(t0)
	out := &said{}
	s := &Service{DB: d, Clock: clk, Log: slog.New(slog.DiscardHandler), Query: q, Catalog: cat,
		Threshold: func(_ context.Context, id int64) (thresholds.Threshold, error) {
			if id != 12 {
				return thresholds.Threshold{}, thresholds.ErrNotFound
			}
			return thresholds.Threshold{ID: 12, Expr: "disk_used_percent", Op: ">", Unit: thresholds.Percent, Value: 85, Enabled: true}, nil
		},
		Checks: func(context.Context) ([]inventory.Resolved, error) {
			return []inventory.Resolved{{Check: inventory.Check{ID: 7, Host: "", Name: "web", IntervalS: 30, RecoverS: 600}}}, nil
		},
		Notify: func(_ context.Context, _ int64, texts map[string]string) {
			out.mu.Lock()
			out.texts = append(out.texts, texts)
			out.mu.Unlock()
		},
		HeldFix: func(_ context.Context, id int64) { out.mu.Lock(); out.held = append(out.held, id); out.mu.Unlock() },
	}
	return s, clk, out
}

func addIncident(t *testing.T, s *Service, id int64, root, name, ackBy string) {
	t.Helper()
	var ack any
	if ackBy != "" {
		ack = ackBy
	}
	if err := s.DB.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO incidents (id, root, root_name, severity, state, reason, opened_at, acknowledged_by)
			VALUES (?, ?, ?, 'high', 'open', 'disk full', ?, ?)`, id, root, name, db.FormatTime(t0), ack)
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func events_(t *testing.T, s *Service, id int64) []string {
	t.Helper()
	rows, err := s.DB.Read().Query(`SELECT kind FROM incident_events WHERE incident_id = ? ORDER BY id`, id)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var k string
		_ = rows.Scan(&k)
		out = append(out, k)
	}
	return out
}

// run advances the clock a minute at a time and steps, n times.
func run(t *testing.T, s *Service, clk *clock.Fake, n int) {
	t.Helper()
	for range n {
		clk.Advance(time.Minute)
		if err := s.Step(ctx); err != nil {
			t.Fatal(err)
		}
	}
}

func current(t *testing.T, s *Service, id int64) Watch {
	t.Helper()
	v, err := s.Of(ctx, id, "en")
	if err != nil || v.Current == nil {
		t.Fatalf("view %+v %v", v, err)
	}
	return *v.Current
}

// TestTakenThresholdHolds (US3.1, SC-004): taking the incident starts the rule's watch, which
// holds once the value stays on the recovery side for 15 minutes; the timeline, the conversation
// and the draft are told; the incident is not touched.
func TestTakenThresholdHolds(t *testing.T) {
	q := &fakeQuery{value: func(at time.Time) float64 {
		if at.Before(t0.Add(5 * time.Minute)) {
			return 92
		}
		return 70
	}}
	s, clk, out := newService(t, q)
	addIncident(t, s, 1, disk, "@linux_filesystem_used|nas1|/", "ana")
	s.Observe(events.Event{Type: events.Incident, Data: incident.IncidentChange{ID: 1, State: "open", AcknowledgedBy: ptr("ana")}})
	if err := s.Taken(ctx, <-s.queue); err != nil {
		t.Fatal(err)
	}
	w := current(t, s, 1)
	if w.Kind != MetricBelow || *w.Value != 83 || *w.Minutes != 15 || w.Source != FromRule || *w.StartedBy != "ana" {
		t.Fatalf("default watch %+v", w)
	}
	if !strings.Contains(w.Text, "stays under 83% for 15 min. Held for 0 of 15 min.") {
		t.Errorf("words: %q", w.Text)
	}
	run(t, s, clk, 10)
	if w := current(t, s, 1); w.State != Watching || w.HeldS == 0 || !strings.Contains(w.Text, "Held for 5 of 15 min") {
		t.Fatalf("after 10 min: %+v", w)
	}
	run(t, s, clk, 10)
	w = current(t, s, 1)
	if w.State != Held || !strings.HasPrefix(w.Text, "The fix held:") {
		t.Fatalf("after 20 min: %+v", w)
	}
	if got := strings.Join(events_(t, s, 1), ","); got != "watch_started,fix_held" {
		t.Errorf("timeline %s", got)
	}
	if len(out.texts) != 2 || !strings.Contains(out.texts[1]["pt-BR"], "A correção se sustentou") || len(out.held) != 1 {
		t.Errorf("told %+v, held %v", out.texts, out.held)
	}
	var state string
	_ = s.DB.Read().QueryRow(`SELECT state FROM incidents WHERE id = 1`).Scan(&state)
	if state != "open" {
		t.Errorf("the watch touched the incident: %s", state)
	}
	if line, _ := s.HeldLine(ctx, "en", 1); !strings.Contains(line, "the fix held") {
		t.Errorf("draft line %q", line)
	}
	// A second take of the same incident starts nothing.
	if err := s.Taken(ctx, 1); err != nil || len(events_(t, s, 1)) != 2 {
		t.Errorf("taken again: %v %v", err, events_(t, s, 1))
	}
}

// TestBrokenAndStale (US3.2, US3.3): back over the limit after holding ends the watch as broken;
// data older than five minutes never counts.
func TestBrokenAndStale(t *testing.T) {
	q := &fakeQuery{value: func(at time.Time) float64 {
		if at.Before(t0.Add(9 * time.Minute)) {
			return 70
		}
		return 91
	}}
	s, clk, out := newService(t, q)
	addIncident(t, s, 1, disk, "nas1 /", "")
	if _, err := s.Start(ctx, 1, Input{Target: disk, Note: "cleared old snapshots"}, "alex"); err != nil {
		t.Fatal(err)
	}
	run(t, s, clk, 12)
	w := current(t, s, 1)
	if w.State != Broken || !strings.Contains(w.Text, "was back at 91%") || w.Source != FromPerson {
		t.Fatalf("broken: %+v", w)
	}
	if len(out.texts) != 2 || !strings.Contains(out.texts[1]["en"], "The watch ended") {
		t.Errorf("told %+v", out.texts)
	}

	q2 := &fakeQuery{value: func(time.Time) float64 { return 70 }, data: func(at time.Time) bool { return at.Before(t0.Add(3 * time.Minute)) }}
	s2, clk2, _ := newService(t, q2)
	addIncident(t, s2, 1, disk, "nas1 /", "")
	if _, err := s2.Start(ctx, 1, Input{Target: disk}, "alex"); err != nil {
		t.Fatal(err)
	}
	run(t, s2, clk2, 30)
	w = current(t, s2, 1)
	if w.State != Watching || w.Fresh || !strings.Contains(w.Text, "No recent data since") {
		t.Fatalf("stale: %+v", w)
	}
}

// TestCheckPasses: a check's watch counts its stored results, and needs at least its recover_s.
func TestCheckPasses(t *testing.T) {
	q := &fakeQuery{up: func(at time.Time) (float64, bool) {
		if at.Before(t0.Add(2 * time.Minute)) {
			return 0, true
		}
		return 1, true
	}}
	s, clk, _ := newService(t, q)
	addIncident(t, s, 1, "check:7", "web", "ana")
	if err := s.Taken(ctx, 1); err != nil {
		t.Fatal(err)
	}
	w := current(t, s, 1)
	if w.Kind != CheckPasses || *w.Times != 30 || *w.IntervalS != 30 {
		t.Fatalf("check watch %+v", w)
	}
	run(t, s, clk, 10)
	if w := current(t, s, 1); w.State != Watching || w.Passes < 10 || w.Passes > 18 {
		t.Fatalf("after 10 min: %+v", w)
	}
	run(t, s, clk, 8)
	if w := current(t, s, 1); w.State != Held {
		t.Fatalf("after 18 min: %+v", w)
	}
	if len(q.raw) == 0 || !strings.Contains(q.raw[0], `epiak_check_up{check="web",host=""}[`) {
		t.Errorf("query %v", q.raw)
	}
}

// TestChecksOfAPerson (FR-018): a target outside the incident's context, a value past the
// threshold, a length under five minutes, a merged incident: all refused.
func TestChecksOfAPerson(t *testing.T) {
	s, _, _ := newService(t, &fakeQuery{value: func(time.Time) float64 { return 0 }})
	addIncident(t, s, 1, disk, "nas1 /", "")
	for name, c := range map[string]struct {
		in   Input
		want string
	}{
		"other target": {Input{Target: "check:99"}, "unknown"},
		"past limit":   {Input{Target: disk, Value: ptr(90.0)}, "value"},
		"too short":    {Input{Target: disk, Minutes: ptr(3)}, "minutes"},
		"long note":    {Input{Target: disk, Note: strings.Repeat("x", 501)}, "note"},
	} {
		_, err := s.Start(ctx, 1, c.in, "alex")
		var fe *FieldError
		switch {
		case c.want == "unknown" && !errors.Is(err, ErrUnknownTarget):
			t.Errorf("%s: %v", name, err)
		case c.want != "unknown" && (!errors.As(err, &fe) || fe.Field != c.want):
			t.Errorf("%s: %v", name, err)
		}
	}
	w, err := s.Start(ctx, 1, Input{Target: disk, Value: ptr(80.0), Minutes: ptr(30)}, "alex")
	if err != nil || *w.Value != 80 || *w.Minutes != 30 {
		t.Fatalf("a person's condition: %+v %v", w, err)
	}
	if err := s.Stop(ctx, 1, "alex"); err != nil || current(t, s, 1).State != Stopped {
		t.Errorf("stop: %v", err)
	}
	if err := s.Stop(ctx, 1, "alex"); !errors.Is(err, ErrNone) {
		t.Errorf("stop twice: %v", err)
	}
	if err := s.DB.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO incidents (id, root, root_name, severity, state, reason, opened_at) VALUES (2, 'host:x', 'x', 'high', 'open', '', ?)`, db.FormatTime(t0))
		if err != nil {
			return err
		}
		_, err = tx.Exec(`UPDATE incidents SET merged_into = 2 WHERE id = 1`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Start(ctx, 1, Input{Target: disk}, "alex"); !errors.Is(err, ErrNotAllowed) {
		t.Errorf("merged: %v", err)
	}
}

// TestProposal (US4, FR-019): the model's condition is checked and kept as a proposal, never
// watched until a person accepts it.
func TestProposal(t *testing.T) {
	s, clk, _ := newService(t, &fakeQuery{value: func(time.Time) float64 { return 70 }})
	addIncident(t, s, 1, disk, "nas1 /", "")
	if err := s.Propose(ctx, 1, "above", "object:"+disk, ptr(80.0), ptr(10), nil, "fake-1"); err == nil {
		t.Error("a direction against the rule was kept")
	}
	if err := s.Propose(ctx, 1, "below", "object:host:elsewhere", ptr(80.0), ptr(10), nil, "fake-1"); !errors.Is(err, ErrUnknownTarget) {
		t.Errorf("a target outside the context: %v", err)
	}
	if err := s.Propose(ctx, 1, "below", "object:"+disk, ptr(80.0), ptr(2), nil, "fake-1"); err == nil {
		t.Error("two minutes were kept")
	}
	if err := s.Propose(ctx, 1, "below", "object:"+disk, ptr(80.0), ptr(10), nil, "fake-1"); err != nil {
		t.Fatal(err)
	}
	v, _ := s.Of(ctx, 1, "en")
	if v.Proposal == nil || v.Current != nil || !strings.HasPrefix(v.Proposal.Text, "Proposed by fake-1:") {
		t.Fatalf("view %+v", v)
	}
	run(t, s, clk, 20)
	if v, _ := s.Of(ctx, 1, "en"); v.Current != nil {
		t.Fatalf("a proposal was watched by itself: %+v", v.Current)
	}
	w, err := s.Accept(ctx, 1, "restarted the sync", "alex")
	if err != nil || w.Source != FromModel || *w.Model != "fake-1" || *w.Value != 80 || *w.Note != "restarted the sync" {
		t.Fatalf("accepted %+v %v", w, err)
	}
	if v, _ := s.Of(ctx, 1, "en"); v.Proposal != nil {
		t.Errorf("the proposal stayed: %+v", v.Proposal)
	}
}

func TestFormat(t *testing.T) {
	for _, c := range []struct {
		v    float64
		unit string
		want string
	}{{83, thresholds.Percent, "83%"}, {0.25, "ratio", "25%"}, {0.25, "seconds", "250 ms"}, {1.5 * 1024 * 1024 * 1024, "bytes", "1.5 GiB"}, {3, "", "3"}} {
		if got := Format(&c.v, c.unit); got != c.want {
			t.Errorf("%v %s: %q", c.v, c.unit, got)
		}
	}
}

func ptr[T any](v T) *T { return &v }

// One good sample and then silence never holds a watch: PromQL's five-minute look-back repeats the
// value on every evaluation, but only stored samples count, and the watch is stale five minutes
// after the last one (review of spec 090, finding 1).
func TestMetricWatchCountsStoredSamplesOnly(t *testing.T) {
	q := &fakeQuery{value: func(time.Time) float64 { return 70 },
		data: func(at time.Time) bool { return !at.Before(t0.Add(time.Minute)) && at.Before(t0.Add(90*time.Second)) }}
	s, clk, _ := newService(t, q)
	addIncident(t, s, 1, disk, "nas1 /", "")
	five := 5
	if _, err := s.Start(ctx, 1, Input{Target: disk, Minutes: &five}, "alex"); err != nil {
		t.Fatal(err)
	}
	run(t, s, clk, 7)
	w := current(t, s, 1)
	if w.State != Watching || w.HeldS != 0 {
		t.Fatalf("one sample held a 5-minute watch: %+v", w)
	}
	run(t, s, clk, 3)
	if w = current(t, s, 1); w.State != Watching || w.Fresh {
		t.Errorf("nine minutes after the only sample: %+v", w)
	}
	// A gap of four minutes in the data breaks the run, though the look-back would bridge it.
	q2 := &fakeQuery{value: func(time.Time) float64 { return 70 },
		data: func(at time.Time) bool { return at.Before(t0.Add(3*time.Minute)) || !at.Before(t0.Add(7*time.Minute)) }}
	s2, clk2, _ := newService(t, q2)
	addIncident(t, s2, 1, disk, "nas1 /", "")
	if _, err := s2.Start(ctx, 1, Input{Target: disk, Minutes: &five}, "alex"); err != nil {
		t.Fatal(err)
	}
	run(t, s2, clk2, 9)
	if w = current(t, s2, 1); w.State != Watching || w.HeldS > 2*60 {
		t.Errorf("a four-minute gap did not break the run: %+v", w)
	}
}

// More watches than one round evaluates: the next round goes on where the last stopped, so the
// newest is evaluated too, long before it could expire (review of spec 090, finding 4).
func TestEveryWatchIsEvaluatedInTurn(t *testing.T) {
	s, clk, _ := newService(t, &fakeQuery{value: func(time.Time) float64 { return 70 }})
	n := maxWatched + 5
	if err := s.DB.Write(ctx, func(tx *sql.Tx) error {
		for id := 1; id <= n; id++ {
			if _, err := tx.Exec(`INSERT INTO incidents (id, root, root_name, severity, state, reason, opened_at)
				VALUES (?, ?, 'nas1 /', 'high', 'open', 'disk full', ?)`, id, disk, db.FormatTime(t0)); err != nil {
				return err
			}
			if _, err := tx.Exec(`INSERT INTO incident_watches (incident_id, kind, target, value, minutes, source, state, started_at)
				VALUES (?, 'metric_below', ?, 83, 600, 'person', 'watching', ?)`, id, disk, db.FormatTime(t0)); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	run(t, s, clk, 2)
	var waiting int
	if err := s.DB.Read().QueryRow(`SELECT COUNT(*) FROM incident_watches WHERE last_data_at IS NULL`).Scan(&waiting); err != nil {
		t.Fatal(err)
	}
	if waiting != 0 {
		t.Errorf("%d of %d watches never evaluated after two rounds", waiting, n)
	}
}

// A person's watch started after Taken looked, but before the rule's watch was written, is never
// replaced: the rule's watch is decided inside the write (review of spec 090, finding 5).
func TestRuleWatchNeverReplacesAPersons(t *testing.T) {
	s, _, _ := newService(t, &fakeQuery{value: func(time.Time) float64 { return 70 }})
	addIncident(t, s, 1, disk, "@linux_filesystem_used|nas1|/", "ana")
	note := "cleared old snapshots"
	if _, err := s.Start(ctx, 1, Input{Target: disk, Note: note}, "alex"); err != nil {
		t.Fatal(err)
	}
	// What Taken does once its own look found nothing: the write must find the person's watch.
	if _, err := s.start(ctx, 1, Input{Target: disk}, FromRule, "ana", ""); !errors.Is(err, errWatched) {
		t.Fatalf("the rule's watch over a person's: %v", err)
	}
	if w := current(t, s, 1); w.Source != FromPerson || w.Note == nil || *w.Note != note {
		t.Errorf("the person's watch was replaced: %+v", w)
	}
}

// A taken incident dropped from a full queue is asked again at its next change, and a resolved
// one is forgotten (review of spec 090, finding 7).
func TestObserveRetriesAfterAFullQueue(t *testing.T) {
	s, _, _ := newService(t, &fakeQuery{value: func(time.Time) float64 { return 70 }})
	s.init()
	for len(s.queue) < cap(s.queue) {
		s.queue <- 0
	}
	taken := events.Event{Type: events.Incident, Data: incident.IncidentChange{ID: 5, State: "open", AcknowledgedBy: ptr("ana")}}
	s.Observe(taken)
	<-s.queue // room again
	s.Observe(taken)
	found := false
	for len(s.queue) > 0 {
		found = found || <-s.queue == 5
	}
	if !found {
		t.Fatal("the incident dropped from a full queue was never asked again")
	}
	s.Observe(events.Event{Type: events.Incident, Data: incident.IncidentChange{ID: 5, State: "resolved", AcknowledgedBy: ptr("ana")}})
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.asked[5] {
		t.Error("a resolved incident is still remembered")
	}
}
