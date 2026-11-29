// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package report

import (
	"context"
	"errors"
	"testing"
)

func TestPendingUntilTaken(t *testing.T) {
	var l Latest[int]
	if l.Pending() != nil {
		t.Fatal("pending before anything was set")
	}
	a := 1
	l.Set(&a, "a")
	var got []int
	send := func(_ context.Context, v *int) error { got = append(got, *v); return nil }
	l.Report(context.Background(), send)
	l.Report(context.Background(), send) // nothing new
	if len(got) != 1 {
		t.Fatalf("sent %v, want once", got)
	}
	same := 2
	l.Set(&same, "a") // the same fingerprint: not a change
	l.Report(context.Background(), send)
	if len(got) != 1 {
		t.Errorf("an unchanged list was sent again: %v", got)
	}
	l.Reconnected(context.Background(), send)
	if len(got) != 2 || got[1] != 1 {
		t.Errorf("after a connection: %v, want the list again", got)
	}
}

func TestFailedSendStaysPendingAndNewerWins(t *testing.T) {
	var l Latest[int]
	a, b := 1, 2
	l.Set(&a, "a")
	l.Report(context.Background(), func(context.Context, *int) error { return errors.New("down") })
	if l.Pending() == nil {
		t.Fatal("a list that was not taken is no longer pending")
	}
	l.Set(&b, "b")
	var got []int
	l.Report(context.Background(), func(_ context.Context, v *int) error { got = append(got, *v); return nil })
	if len(got) != 1 || got[0] != 2 {
		t.Errorf("sent %v, want the newer list only", got)
	}
	// A value that stopped being current while in flight is not marked sent.
	c := 3
	l.Set(&c, "c")
	l.Report(context.Background(), func(_ context.Context, v *int) error {
		d := 4
		l.Set(&d, "d")
		return nil
	})
	if p := l.Pending(); p == nil || *p != 4 {
		t.Errorf("pending %v, want the list set while sending", p)
	}
}

func TestOverlappingSendersDoNotPileUp(t *testing.T) {
	var l Latest[int]
	a := 1
	l.Set(&a, "a")
	n := 0
	l.Report(context.Background(), func(ctx context.Context, _ *int) error {
		l.Report(ctx, func(context.Context, *int) error { n++; return nil }) // returns at once
		return nil
	})
	if n != 0 {
		t.Errorf("a second sender ran while the first was in flight")
	}
}
