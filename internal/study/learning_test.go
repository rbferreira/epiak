// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package study

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/agentapi"
	"github.com/rbferreira/epiak/internal/notebook"
	"github.com/rbferreira/epiak/internal/settings"
)

func TestLearningSettings(t *testing.T) {
	f := newFixture(t)
	s := &LearningStore{DB: f.db, Clock: f.clk}
	l, err := s.Get(ctx)
	if err != nil || l.Enabled || l.Hour != 3 || l.Weekday != 0 || l.MaxTokens != 200_000 || l.Version != 1 {
		t.Fatalf("a new installation: %+v %v", l, err)
	}
	for field, bad := range map[string]func(*Learning){
		"hour": func(l *Learning) { l.Hour = 24 }, "weekday": func(l *Learning) { l.Weekday = 7 },
		"max_tokens": func(l *Learning) { l.MaxTokens = 9999 }, "guidance": func(l *Learning) { l.Guidance = strings.Repeat("é", 2001) },
	} {
		in := l
		bad(&in)
		var re *settings.RangeError
		if _, err := s.Put(ctx, in, "ana"); !errors.As(err, &re) || re.Field != field {
			t.Errorf("%s: %v", field, err)
		}
	}
	l.Enabled, l.Guidance = true, "  Look at the backups.  "
	on, err := s.Put(ctx, l, "ana")
	if err != nil || !on.Enabled || on.Guidance != "Look at the backups." || on.Version != 2 || !on.since.Equal(f.clk.Now()) {
		t.Fatalf("on: %+v %v", on, err)
	}
	if _, err := s.Put(ctx, l, "bia"); !errors.Is(err, settings.ErrVersionConflict) {
		t.Errorf("an old version: %v", err)
	}
	// An edit while it is on does not move since; off and on again does.
	f.clk.Advance(time.Hour)
	on.Hour = 4
	edited, err := s.Put(ctx, on, "ana")
	if err != nil || !edited.since.Equal(on.since) {
		t.Errorf("edited: %+v %v", edited, err)
	}
	edited.Enabled = false
	off, _ := s.Put(ctx, edited, "ana")
	off.Enabled = true
	if again, _ := s.Put(ctx, off, "ana"); !again.since.Equal(f.clk.Now()) {
		t.Errorf("again: %+v", again)
	}
}

// One study at a time, the schedule's and a person's together; a change of the settings is seen at
// once, and a study asked for does not move the schedule.
func TestKeepStudiesOneAtATime(t *testing.T) {
	f := newFixture(t)
	threeHosts(t, f)
	store := &LearningStore{DB: f.db, Clock: f.clk}
	b := &brain{turn: asking(func(groupOut) agentapi.Out { return studied() })}
	entered, leave := make(chan struct{}), make(chan struct{})
	n := f.night(b, func(int) (string, int, error) { entered <- struct{}{}; <-leave; return "{}", 10, nil })
	changed := make(chan bool, 100)
	n.Learning, n.Clock, n.Loc, n.Wake = store.Get, f.clk, func() *time.Location { return f.loc }, make(chan struct{}, 1)
	n.Changed = func() { changed <- n.Studying() }
	run, stop := context.WithCancel(ctx)
	ended := make(chan struct{})
	go func() { n.Keep(run, slog.New(slog.NewTextHandler(io.Discard, nil))); close(ended) }()
	t.Cleanup(func() { stop(); <-ended })
	three := func() {
		t.Helper()
		for range 3 {
			<-entered
			leave <- struct{}{}
		}
	}

	if !n.StudyNow() || n.StudyNow() {
		t.Fatal("the first is taken and the second, while it runs, is not")
	}
	if at := <-changed; !at {
		t.Error("the start is not told")
	}
	<-entered
	if !n.Studying() || n.StudyNow() {
		t.Error("another is taken in the middle of one")
	}
	leave <- struct{}{}
	for range 2 {
		<-entered
		leave <- struct{}{}
	}
	if at := <-changed; at {
		t.Error("the end is told while it still studies")
	}
	if ns, _ := f.nb.Nights(ctx, 10); len(ns) != 1 || ns[0].Kind != KindNow || ns[0].State != notebook.Done || ns[0].DueAt != nil {
		t.Fatalf("nights: %+v", ns)
	}

	// The mode is off: no time of day makes it study. On, it does at its hour, whatever was asked by hand.
	if next, err := n.Next(ctx); err != nil || !next.IsZero() {
		t.Errorf("next, off: %v %v", next, err)
	}
	l, _ := store.Get(ctx)
	now := f.clk.Now().In(f.loc)
	l.Enabled, l.Hour = true, (now.Hour()+1)%24
	if _, err := store.Put(ctx, l, "ana"); err != nil {
		t.Fatal(err)
	}
	n.Look()
	due, err := n.Next(ctx)
	if err != nil || !due.After(now) || due.Sub(now) > time.Hour {
		t.Fatalf("next: %v %v", due, err)
	}
	advance := make(chan struct{})
	go func() { // the clock moves until it studies
		for {
			select {
			case <-advance:
				return
			case <-time.After(5 * time.Millisecond):
				f.clk.Advance(time.Minute)
			}
		}
	}()
	three()
	close(advance)
	<-changed
	<-changed
	ns, _ := f.nb.Nights(ctx, 10)
	if len(ns) != 2 || ns[0].Kind != KindGeneral || ns[0].DueAt == nil || !ns[0].DueAt.Equal(due) {
		t.Fatalf("nights: %+v", ns)
	}
}

// What cannot study says why, and a study that runs all the same is written down with it.
func TestCannot(t *testing.T) {
	f := newFixture(t)
	n := f.night(&brain{turn: asking(func(groupOut) agentapi.Out { return studied() })}, nil)
	if why := n.Cannot(ctx); why != "" {
		t.Errorf("able: %q", why)
	}
	n.FeatureOn = func(context.Context) bool { return false }
	if out := f.run(t, n); out.State != notebook.Failed || out.Why != WhyFeatureOff {
		t.Errorf("feature off: %+v", out)
	}
	n.Brains = oldBrains{}
	if out := f.run(t, n); out.Why != WhyCannotStudy {
		t.Errorf("an older plugin: %+v", out)
	}
}

type oldBrains struct{}

func (o oldBrains) Agent(context.Context) (agentapi.Brain, bool) { return oldBrain{}, true }

type oldBrain struct{ agentapi.Brain }

func (oldBrain) Studies() bool { return false }
