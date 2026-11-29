// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package clock

import (
	"sync"
	"testing"
	"time"
)

func TestNowStartsAtStartAndMovesByAdvance(t *testing.T) {
	start := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	f := NewFake(start)
	if got := f.Now(); !got.Equal(start) {
		t.Fatalf("Now() = %v, want %v", got, start)
	}
	f.Advance(5 * time.Second)
	want := start.Add(5 * time.Second)
	if got := f.Now(); !got.Equal(want) {
		t.Fatalf("Now() = %v, want %v", got, want)
	}
}

func TestAfterFiresAtDueTime(t *testing.T) {
	start := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	f := NewFake(start)
	ch := f.After(10 * time.Second)

	f.Advance(9 * time.Second)
	select {
	case v := <-ch:
		t.Fatalf("After(10s) fired too early at %v", v)
	default:
	}

	f.Advance(1 * time.Second)
	select {
	case v := <-ch:
		want := start.Add(10 * time.Second)
		if !v.Equal(want) {
			t.Fatalf("After fired with %v, want %v", v, want)
		}
	case <-time.After(time.Second):
		t.Fatal("After(10s) did not fire after Advance(1s)")
	}
}

func TestAfterZeroFiresAtOnce(t *testing.T) {
	start := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	f := NewFake(start)
	ch := f.After(0)
	select {
	case v := <-ch:
		if !v.Equal(start) {
			t.Fatalf("After(0) = %v, want %v", v, start)
		}
	case <-time.After(time.Second):
		t.Fatal("After(0) did not fire")
	}
}

func TestSeveralTimersFireInOrder(t *testing.T) {
	start := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	f := NewFake(start)
	ch3 := f.After(3 * time.Second)
	ch1 := f.After(1 * time.Second)
	ch5 := f.After(5 * time.Second)

	f.Advance(6 * time.Second)

	var got []time.Duration
	for _, ch := range []<-chan time.Time{ch1, ch3, ch5} {
		select {
		case v := <-ch:
			got = append(got, v.Sub(start))
		default:
			t.Fatalf("timer did not fire")
		}
	}
	want := []time.Duration{time.Second, 3 * time.Second, 5 * time.Second}
	for i, g := range got {
		if g != want[i] {
			t.Fatalf("timer %d fired at %v, want %v", i, g, want[i])
		}
	}
}

func TestTickerTicksThreeTimes(t *testing.T) {
	start := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	f := NewFake(start)
	tk := f.NewTicker(time.Minute)
	ch := tk.C()

	for i := 1; i <= 3; i++ {
		f.Advance(time.Minute)
		select {
		case v := <-ch:
			want := start.Add(time.Duration(i) * time.Minute)
			if !v.Equal(want) {
				t.Fatalf("tick %d = %v, want %v", i, v, want)
			}
		case <-time.After(time.Second):
			t.Fatalf("tick %d did not fire", i)
		}
	}
}

func TestStoppedTickerSendsNothing(t *testing.T) {
	start := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	f := NewFake(start)
	tk := f.NewTicker(time.Minute)
	if f.Waiters() != 1 {
		t.Fatalf("Waiters() = %d, want 1", f.Waiters())
	}
	tk.Stop()
	if f.Waiters() != 0 {
		t.Fatalf("Waiters() = %d after Stop, want 0", f.Waiters())
	}
	f.Advance(5 * time.Minute)
	select {
	case v := <-tk.C():
		t.Fatalf("stopped ticker sent %v", v)
	default:
	}
}

func TestWaitersCountsPendingTimersAndTickers(t *testing.T) {
	start := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	f := NewFake(start)
	if f.Waiters() != 0 {
		t.Fatalf("Waiters() = %d, want 0", f.Waiters())
	}
	f.After(time.Second)
	f.After(2 * time.Second)
	f.NewTicker(time.Minute)
	if f.Waiters() != 3 {
		t.Fatalf("Waiters() = %d, want 3", f.Waiters())
	}
	// fire the 1s timer
	f.Advance(time.Second)
	if f.Waiters() != 2 {
		t.Fatalf("Waiters() = %d after firing one timer, want 2", f.Waiters())
	}
}

func TestConcurrentNowAndAdvance(t *testing.T) {
	f := NewFake(time.Now())
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 1000; j++ {
				_ = f.Now()
				f.Advance(time.Millisecond)
			}
		}()
	}
	wg.Wait()
}

func TestRealReturnsWithinASecond(t *testing.T) {
	c := Real()
	before := time.Now()
	got := c.Now()
	after := time.Now()
	if got.Before(before.Add(-time.Second)) || got.After(after.Add(time.Second)) {
		t.Fatalf("Real().Now() = %v, not within a second of %v..%v", got, before, after)
	}
}
