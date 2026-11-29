// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package checks

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/probe"
)

func speedCheck(id int64) inventory.Resolved {
	c := check(id, "", false)
	c.Type = inventory.TypeSpeed
	c.IntervalS, c.TimeoutS = 21600, 40
	return c
}

// speedEnv runs speed checks with a prober that records when it runs and answers as the test says.
type speedEnv struct {
	*env
	mu    sync.Mutex
	times []time.Time
	up    atomic.Bool
	down  atomic.Int64 // bits per second the prober reports
}

func newSpeedEnv(t *testing.T, cs ...inventory.Resolved) *speedEnv {
	t.Helper()
	se := &speedEnv{env: newEnv(t)}
	se.down.Store(480e6)
	se.sched.SetProber(func(inventory.Check, string, func() time.Time) (probe.Prober, error) {
		return proberFunc(func() probe.Result {
			se.mu.Lock()
			se.times = append(se.times, se.clk.Now())
			se.mu.Unlock()
			if se.up.Load() {
				return probe.Result{Up: true, DownloadBps: float64(se.down.Load()), UploadBps: 90e6}
			}
			return probe.Result{Reason: "@speed_http|429", DownloadBps: float64(se.down.Load())}
		}), nil
	})
	se.sched.source = &fakeSource{list: cs}
	if err := se.sched.Reload(context.Background()); err != nil {
		t.Fatal(err)
	}
	return se
}

func (se *speedEnv) runs() []time.Time {
	se.mu.Lock()
	defer se.mu.Unlock()
	return append([]time.Time(nil), se.times...)
}

// step moves the clock by d in steps of 30 s, which is as fine as the schedules here need.
func (se *speedEnv) step(t *testing.T, d time.Duration) {
	t.Helper()
	for left := d; left > 0; left -= 30 * time.Second {
		se.clk.Advance(min(left, 30*time.Second))
		se.settle(t)
	}
}

// untilRun moves the clock until the check has run once more, at most max, and returns when.
func (se *speedEnv) untilRun(t *testing.T, max time.Duration) time.Time {
	t.Helper()
	n := len(se.runs())
	for waited := time.Duration(0); waited < max; waited += 30 * time.Second {
		se.step(t, 30*time.Second)
		if r := se.runs(); len(r) > n {
			return r[len(r)-1]
		}
	}
	t.Fatalf("no run within %v", max)
	return time.Time{}
}

// Spec 075, story 2: a speed check writes what it measured, shows it in its status, and ends the
// series when it stops.
func TestSpeedCheckWritesItsMeasures(t *testing.T) {
	c := check(4, "", false)
	c.Type = inventory.TypeSpeed
	c.IntervalS, c.TimeoutS = 600, 40
	e := newEnv(t)
	e.sched.SetProber(func(inventory.Check, string, func() time.Time) (probe.Prober, error) {
		return proberFunc(func() probe.Result {
			return probe.Result{Up: true, Latency: 40 * time.Millisecond, DownloadBps: 480e6, UploadBps: 90e6}
		}), nil
	})
	e.sched.source = &fakeSource{list: []inventory.Resolved{c}}
	if err := e.sched.Reload(context.Background()); err != nil {
		t.Fatal(err)
	}
	e.advance(t, 600*time.Second)
	down, up := e.sink.find(MetricDownload), e.sink.find(MetricUpload)
	if len(down) == 0 || down[0].v != 480e6 || len(up) == 0 || up[0].v != 90e6 {
		t.Fatalf("series: down %+v up %+v", down, up)
	}
	if down[0].l.Get("type") != "speed" || down[0].l.Get("check") != "c" {
		t.Errorf("labels: %v", down[0].l)
	}
	st := e.sched.Status(4)
	if st.State != "up" || st.DownloadMbps == nil || *st.DownloadMbps != 480 || st.UploadMbps == nil || *st.UploadMbps != 90 {
		t.Errorf("status: %+v", st)
	}
	e.sched.Stop()
	if d := e.sink.find(MetricDownload); !isStale(d[len(d)-1].v) {
		t.Error("the download series is not ended on stop")
	}
	if u := e.sink.find(MetricUpload); !isStale(u[len(u)-1].v) {
		t.Error("the upload series is not ended on stop")
	}
}

// A check that failed before measuring writes no speed: a zero would read as a link that is down.
func TestSpeedCheckThatFailedWritesNoSpeed(t *testing.T) {
	c := check(5, "", false)
	c.Type = inventory.TypeSpeed
	c.IntervalS, c.TimeoutS = 600, 40
	e := newEnv(t)
	e.sched.SetProber(func(inventory.Check, string, func() time.Time) (probe.Prober, error) {
		return proberFunc(func() probe.Result { return probe.Result{Reason: "@timeout"} }), nil
	})
	e.sched.source = &fakeSource{list: []inventory.Resolved{c}}
	if err := e.sched.Reload(context.Background()); err != nil {
		t.Fatal(err)
	}
	e.advance(t, 600*time.Second)
	if n := len(e.sink.find(MetricDownload)) + len(e.sink.find(MetricUpload)); n != 0 {
		t.Errorf("%d speed samples for a run that measured nothing", n)
	}
	if st := e.sched.Status(5); st.State != "down" || st.DownloadMbps != nil {
		t.Errorf("status: %+v", st)
	}
}

// With a run every six hours, a restart must not leave the check unmeasured for hours.
func TestSpeedCheckRunsSoonAfterStart(t *testing.T) {
	for id := int64(1); id <= 8; id++ {
		if d := startOffset(speedCheck(id).Check, 6*time.Hour); d > 5*time.Minute {
			t.Errorf("check %d first runs after %v", id, d)
		}
	}
}

// A failing speed check keeps testing but ever less often: 5, 10, 20, 40 minutes. A pass puts it
// back on its schedule, and the next failure starts the waits over.
func TestFailingSpeedCheckBacksOffAndAPassResets(t *testing.T) {
	c := speedCheck(6)
	c.IntervalS = 7200
	start := time.Date(2026, 10, 14, 12, 0, 0, 0, time.UTC)
	se := newSpeedEnv(t, c)
	se.step(t, 100*time.Minute)
	r := se.runs()
	if len(r) < 5 || len(r) > 6 {
		t.Fatalf("%d runs in 100 minutes of failing: want about one at 5, 10, 20 and 40 minutes apart", len(r))
	}
	var prev time.Duration
	for i := 1; i < 4; i++ {
		gap := r[i].Sub(r[i-1])
		if gap < 4*time.Minute || (prev > 0 && float64(gap) < 1.5*float64(prev)) {
			t.Errorf("gap %d is %v after %v: the wait did not double", i, gap, prev)
		}
		prev = gap
	}
	// It passes: the next run is a scheduled one, not another retry.
	se.up.Store(true)
	se.untilRun(t, 3*time.Hour)
	if st := se.sched.Status(6); st.State != "up" {
		t.Fatalf("after a pass: %+v", st)
	}
	se.up.Store(false)
	first := start.Add(startOffset(c.Check, 2*time.Hour))
	sched := se.untilRun(t, 3*time.Hour)
	// (A loop that wakes late under load is recorded at a later step of the clock.)
	if off := sched.Sub(first) % (2 * time.Hour); off > 90*time.Second && off < 2*time.Hour-90*time.Second {
		t.Errorf("the run after a pass came %v after a scheduled time", off)
	}
	// And that failure waits the first wait again, not the last one.
	if gap := se.untilRun(t, time.Hour).Sub(sched); gap > 7*time.Minute {
		t.Errorf("the first retry after a pass came after %v", gap)
	}
}

// Every run of a speed check is written, so a passing retry replaces the bad figure on the chart;
// only a scheduled run adds to the seconds that availability is made from.
func TestSpeedRetriesAreWrittenToo(t *testing.T) {
	c := speedCheck(9)
	se := newSpeedEnv(t, c)
	se.down.Store(100e6)
	se.untilRun(t, 10*time.Minute) // the first, scheduled run fails with 100
	se.up.Store(true)
	se.down.Store(480e6)
	se.untilRun(t, 20*time.Minute) // the retry passes with 480
	down := se.sink.find(MetricDownload)
	if len(down) != 2 || down[0].v != 100e6 || down[1].v != 480e6 {
		t.Fatalf("download samples: %+v", down)
	}
	if n := len(se.sink.find(MetricSeconds)); n != 1 {
		t.Errorf("%d seconds samples for one scheduled run and one retry", n)
	}
}

// Two speed checks never test at once: each would measure the other.
func TestSpeedRunsAreOneAtATime(t *testing.T) {
	var mu sync.Mutex
	var cur, most int
	var ran atomic.Int64
	e := newEnv(t)
	e.sched.SetProber(func(inventory.Check, string, func() time.Time) (probe.Prober, error) {
		return proberFunc(func() probe.Result {
			mu.Lock()
			cur++
			most = max(most, cur)
			mu.Unlock()
			time.Sleep(150 * time.Millisecond)
			mu.Lock()
			cur--
			mu.Unlock()
			ran.Add(1)
			return probe.Result{Up: true, DownloadBps: 1e8}
		}), nil
	})
	e.sched.source = &fakeSource{list: []inventory.Resolved{speedCheck(7), speedCheck(8)}}
	if err := e.sched.Reload(context.Background()); err != nil {
		t.Fatal(err)
	}
	e.settle(t)                    // both loops are waiting on the clock
	e.clk.Advance(6 * time.Minute) // both are due at once
	for range 40 {
		if ran.Load() >= 2 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if ran.Load() < 2 || most != 1 {
		t.Errorf("%d runs, at most %d at once", ran.Load(), most)
	}
}
