// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package ai

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/ai/aitest"
	"github.com/rbferreira/epiak/internal/audit"
	"github.com/rbferreira/epiak/internal/clock"
)

func TestCapState(t *testing.T) {
	for _, c := range []struct {
		cap, used int64
		state     string
		pct       int
	}{
		{0, 5000, CapNone, 0},
		{1000, 0, CapOK, 0},
		{1000, 799, CapOK, 79},
		{1000, 800, CapWarning, 80},
		{1000, 999, CapWarning, 99},
		{1000, 1000, CapReached, 100},
		{1000, 2500, CapReached, 250},
	} {
		if s, p := capState(c.cap, c.used); s != c.state || p != c.pct {
			t.Errorf("cap %d used %d: %s %d%%, want %s %d%%", c.cap, c.used, s, p, c.state, c.pct)
		}
	}
}

func TestMonthBounds(t *testing.T) {
	sp := time.FixedZone("UTC-3", -3*3600)
	// 02:00 UTC on 1 April is still 31 March at UTC-3.
	at := time.Date(2026, 4, 1, 2, 0, 0, 0, time.UTC)
	from, to := MonthBounds(at, sp)
	if !from.Equal(time.Date(2026, 3, 1, 3, 0, 0, 0, time.UTC)) || !to.Equal(time.Date(2026, 4, 1, 3, 0, 0, 0, time.UTC)) {
		t.Errorf("zone month: %v to %v", from, to)
	}
	from, to = MonthBounds(at, time.UTC)
	if !from.Equal(time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC)) || !to.Equal(time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("UTC month: %v to %v", from, to)
	}
}

// capEnv is a runner on a fake clock whose every call costs 120 tokens (100 in, 20 out).
type capEnv struct {
	r    *Runner
	s    *Store
	fake *aitest.Provider
	clk  *clock.Fake
}

func newCapEnv(t *testing.T, cap int64) *capEnv {
	t.Helper()
	fake := aitest.New()
	r, s, stop := newRunner(t, fake)
	t.Cleanup(stop)
	clk := clock.NewFake(time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC))
	s.Clock, r.Clock = clk, clk
	r.Audit = audit.New(s.DB, clk)
	runCtx, cancel := context.WithCancel(ctx)
	t.Cleanup(cancel)
	go r.Run(runCtx)
	e := &capEnv{r: r, s: s, fake: fake, clk: clk}
	if cap > 0 {
		e.setCap(t, cap)
	}
	return e
}

func (e *capEnv) setCap(t *testing.T, n int64) {
	t.Helper()
	st, err := e.s.Cap(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.SetCap(ctx, n, st.Version, "alex"); err != nil {
		t.Fatal(err)
	}
}

// auto runs an automatic call and returns its error (nil when the model answered).
func (e *capEnv) auto(t *testing.T) error {
	t.Helper()
	res := make(chan error, 1)
	e.r.Submit(Call{Feature: ProbableCause, Done: func(context.Context, Answer) { res <- nil }, Failed: func(_ context.Context, err error) { res <- err }})
	select {
	case err := <-res:
		return err
	case <-time.After(30 * time.Second): // a busy machine, not a lost call
		t.Fatal("the automatic call never ended")
		return nil
	}
}

func (e *capEnv) manual() error {
	return e.r.Do(ctx, Call{Feature: DraftRewrite, Trigger: "alex"}).Err
}

func (e *capEnv) notices(t *testing.T, action string) int {
	t.Helper()
	var n int
	if err := e.s.DB.Read().QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action = ?`, action).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func (e *capEnv) status(t *testing.T) CapStatus {
	t.Helper()
	st, err := e.s.Cap(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func isCapped(err error) bool {
	var ce *CallError
	return errors.As(err, &ce) && ce.Reason == ReasonCapReached
}

func TestCapUnderThenWarningThenReached(t *testing.T) {
	e := newCapEnv(t, 1000)
	for i := range 6 { // 720 tokens, 72%
		if err := e.auto(t); err != nil {
			t.Fatalf("call %d under the cap: %v", i, err)
		}
	}
	if st := e.status(t); st.State != CapOK || st.Used != 720 || st.Percent != 72 || e.notices(t, "ai.cap.warning") != 0 {
		t.Fatalf("under: %+v", st)
	}
	if err := e.auto(t); err != nil { // 840: crosses 80%
		t.Fatal(err)
	}
	if st := e.status(t); st.State != CapWarning || e.notices(t, "ai.cap.warning") != 1 {
		t.Fatalf("at 84%%: %+v, %d warnings", st, e.notices(t, "ai.cap.warning"))
	}
	if err := e.auto(t); err != nil { // 960: still a warning, not announced again
		t.Fatal(err)
	}
	if e.notices(t, "ai.cap.warning") != 1 || e.notices(t, "ai.cap.reached") != 0 {
		t.Errorf("warnings %d, reached %d", e.notices(t, "ai.cap.warning"), e.notices(t, "ai.cap.reached"))
	}
	if err := e.auto(t); err != nil { // 1080: crosses the cap in the middle of the month
		t.Fatal(err)
	}
	if st := e.status(t); st.State != CapReached || e.notices(t, "ai.cap.reached") != 1 {
		t.Fatalf("reached: %+v", st)
	}
	sent := e.fake.Count()
	if err := e.auto(t); !isCapped(err) {
		t.Fatalf("an automatic call past the cap: %v", err)
	}
	if e.fake.Count() != sent {
		t.Error("an automatic call past the cap reached the model")
	}
	if got := calls(t, e.s.DB); got["skipped:cap_reached"] != 1 {
		t.Errorf("records: %v", got)
	}
	// What a person asks for goes on, and is announced no more.
	if err := e.manual(); err != nil || e.fake.Count() != sent+1 {
		t.Fatalf("a manual call past the cap: %v", err)
	}
	if e.notices(t, "ai.cap.warning") != 1 || e.notices(t, "ai.cap.reached") != 1 {
		t.Errorf("repeated notices: %d, %d", e.notices(t, "ai.cap.warning"), e.notices(t, "ai.cap.reached"))
	}
}

// A call an agent's plan makes goes by the cap, card or no card; a person's own goes on (spec 015
// FR-003, spec 109).
func TestAnAgentsCallStopsAtTheCap(t *testing.T) {
	e := newCapEnv(t, 100)
	if err := e.manual(); err != nil { // 120 tokens: over the cap
		t.Fatal(err)
	}
	sent := e.fake.Count()
	res := e.r.Do(ForAgent(ctx), Call{Feature: DraftRewrite, Trigger: "alex"})
	if !isCapped(res.Err) || e.fake.Count() != sent {
		t.Fatalf("an agent's call past the cap: %v, %d requests more", res.Err, e.fake.Count()-sent)
	}
	if err := e.manual(); err != nil {
		t.Fatalf("a person's own call past the cap: %v", err)
	}
}

// A history retention shorter than the month does not take the month's calls out of the cap.
func TestPruneKeepsTheCapsMonth(t *testing.T) {
	e := newCapEnv(t, 1000)
	_ = e.auto(t) // 10 March, 120 tokens
	// 20 March
	e.clk.Advance(10 * 24 * time.Hour)
	if err := e.s.Prune(ctx, e.clk.Now().Add(-7*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if st := e.status(t); st.Used != 120 {
		t.Fatalf("the month's use after pruning with a 7-day retention: %d, want 120", st.Used)
	}
	e.clk.Advance(20 * 24 * time.Hour) // 9 April: March is no longer counted, and goes
	if err := e.s.Prune(ctx, e.clk.Now().Add(-7*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := e.s.DB.Read().QueryRow(`SELECT COUNT(*) FROM ai_calls`).Scan(&n); err != nil || n != 0 {
		t.Errorf("%d call records left from the month before: %v", n, err)
	}
}

func TestCapMonthRollsOver(t *testing.T) {
	e := newCapEnv(t, 200)
	for range 2 { // 240 tokens: reached
		_ = e.auto(t)
	}
	if err := e.auto(t); !isCapped(err) {
		t.Fatalf("past the cap in March: %v", err)
	}
	if st := e.status(t); !st.ResetsAt.Equal(time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC)) || st.Month != "2026-03" {
		t.Errorf("month: %+v", st)
	}
	e.clk.Advance(22 * 24 * time.Hour) // 1 April
	if st := e.status(t); st.Used != 0 || st.State != CapOK || st.Month != "2026-04" {
		t.Fatalf("a new month: %+v", st)
	}
	if err := e.auto(t); err != nil { // 120: 60%
		t.Fatalf("the first call of April: %v", err)
	}
	if err := e.auto(t); err != nil { // 240: reached again, announced again
		t.Fatal(err)
	}
	if e.notices(t, "ai.cap.reached") != 2 {
		t.Errorf("reached notices over two months: %d", e.notices(t, "ai.cap.reached"))
	}
}

func TestCapChangedOrRemovedWhileOver(t *testing.T) {
	e := newCapEnv(t, 200)
	_ = e.auto(t)
	_ = e.auto(t)
	if err := e.auto(t); !isCapped(err) {
		t.Fatalf("over: %v", err)
	}
	e.setCap(t, 1000) // raised above the use: the features run again
	if st := e.status(t); st.State != CapOK {
		t.Fatalf("raised: %+v", st)
	}
	if err := e.auto(t); err != nil {
		t.Fatalf("after raising the cap: %v", err)
	}
	e.setCap(t, 100) // lowered under the use: stops at once
	if err := e.auto(t); !isCapped(err) {
		t.Fatalf("lowered: %v", err)
	}
	e.setCap(t, 0) // removed: today's behaviour
	if st := e.status(t); st.State != CapNone {
		t.Fatalf("removed: %+v", st)
	}
	if err := e.auto(t); err != nil {
		t.Fatalf("with no cap: %v", err)
	}
}

func TestCapValidationAndVersion(t *testing.T) {
	s := newStore(t)
	st, _ := s.Cap(ctx)
	var fe *FieldError
	if _, err := s.SetCap(ctx, -1, st.Version, "alex"); !errors.As(err, &fe) || fe.Field != "monthly_tokens" {
		t.Errorf("negative: %v", err)
	}
	if _, err := s.SetCap(ctx, MaxCap+1, st.Version, "alex"); !errors.As(err, &fe) {
		t.Errorf("too large: %v", err)
	}
	if _, err := s.SetCap(ctx, 10, st.Version, "alex"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetCap(ctx, 20, st.Version, "alex"); !errors.Is(err, ErrVersionConflict) {
		t.Errorf("stale version: %v", err)
	}
}

// The second request of a call stays within the cap: an automatic call that the first request took
// over it sends no second try for an unreadable answer (review of spec 090, finding 3).
func TestNoRetryPastTheCap(t *testing.T) {
	e := newCapEnv(t, 100) // one call is 120 tokens
	res := make(chan struct{}, 1)
	e.r.Submit(Call{Feature: ProbableCause, Check: CheckCited,
		Done: func(context.Context, Answer) { res <- struct{}{} }, Failed: func(context.Context, error) { res <- struct{}{} }})
	select {
	case <-res:
	case <-time.After(30 * time.Second): // a busy machine, not a lost call
		t.Fatal("the automatic call never ended")
	}
	if n := e.fake.Count(); n != 1 {
		t.Errorf("%d requests: the second try went past the cap", n)
	}
}
