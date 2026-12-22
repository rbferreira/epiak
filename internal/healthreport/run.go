// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package healthreport

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/rbferreira/epiak/internal/ai"
	"github.com/rbferreira/epiak/internal/clock"
)

// Notifier queues a message already written for one channel: notify.Service.
type Notifier interface {
	EnqueueText(ctx context.Context, channelID int64, event string, texts map[string]string) (bool, error)
}

// languages are the ones every message is written in; the channel picks its own.
var languages = []string{"en", "pt-BR"}

// summaryWait is how long a report waits for the model before it goes out without the summary: a
// call can be skipped (queue full, provider removed) without telling anyone.
const summaryWait = 6 * time.Minute

// pruneEvery is how often the loop removes pages past the history retention.
const pruneEvery = 6 * time.Hour

// Service runs the schedule and builds pages on demand.
type Service struct {
	Store   *Store
	Builder *Builder
	Writer  *Writer
	Notify  Notifier
	AI      *ai.Store  // nil: no model
	Runner  *ai.Runner // nil: no model
	Clock   clock.Clock
	Log     *slog.Logger
	// Retention is how long pages are kept (the history retention); nil keeps them for ever.
	Retention func(ctx context.Context) time.Duration

	mu        sync.Mutex
	lastPrune time.Time
}

// Run ticks every minute until ctx ends and builds what is due.
func (s *Service) Run(ctx context.Context) {
	s.Resume(ctx)
	t := s.Clock.NewTicker(time.Minute)
	defer t.Stop()
	for {
		if err := s.Step(ctx); err != nil && ctx.Err() == nil {
			s.Log.Error("health report: the schedule failed", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C():
		}
	}
}

// Step builds the report and the check-up that are due: the latest slot of each, when it is later
// than the last one handled. The slot is marked before the build, so a failure never repeats it.
func (s *Service) Step(ctx context.Context) error {
	r, err := s.Store.read(ctx, s.Store.DB.Read())
	if err != nil {
		return err
	}
	now := s.Clock.Now()
	loc := s.Store.location(ctx, s.Store.DB.Read())
	var errs []error
	if r.Report.Enabled {
		if slot := LatestReport(now, r.Report, loc); slot.After(r.reportSlot) {
			if err := s.Store.markSlot(ctx, KindReport, slot); err != nil {
				errs = append(errs, err)
			} else if _, err := s.generate(ctx, KindReport, r, PreviousReport(slot, r.Report, loc), slot, now, loc, false, true); err != nil {
				errs = append(errs, err)
			}
		}
	}
	if r.Checkup.Enabled {
		if slot := LatestCheckup(now, r.Checkup.Time, loc); slot.After(r.checkupSlot) {
			if err := s.Store.markSlot(ctx, KindCheckup, slot); err != nil {
				errs = append(errs, err)
			} else if _, err := s.generate(ctx, KindCheckup, r, slot.AddDate(0, 0, -7), slot, now, loc, false, true); err != nil {
				errs = append(errs, err)
			}
		}
	}
	s.prune(ctx, now)
	return errors.Join(errs...)
}

func (s *Service) prune(ctx context.Context, now time.Time) {
	if s.Retention == nil {
		return
	}
	s.mu.Lock()
	due := now.Sub(s.lastPrune) >= pruneEvery
	if due {
		s.lastPrune = now
	}
	s.mu.Unlock()
	if !due {
		return
	}
	if keep := s.Retention(ctx); keep > 0 {
		if n, err := s.Store.Prune(ctx, now.Add(-keep)); err != nil {
			s.Log.Error("health report: pruning failed", "err", err)
		} else if n > 0 {
			s.Log.Info("health report: old pages removed", "count", n)
		}
	}
}

// Generate builds a page now, for the last full period, and keeps it. With send, the message goes
// to the kind's channel as well (when it has one).
func (s *Service) Generate(ctx context.Context, kind string, send bool) (Page, error) {
	r, err := s.Store.read(ctx, s.Store.DB.Read())
	if err != nil {
		return Page{}, err
	}
	now := s.Clock.Now()
	loc := s.Store.location(ctx, s.Store.DB.Read())
	var from, to time.Time
	if kind == KindCheckup {
		to = LatestCheckup(now, r.Checkup.Time, loc)
		from = to.AddDate(0, 0, -7)
	} else {
		to = LatestReport(now, r.Report, loc)
		from = PreviousReport(to, r.Report, loc)
	}
	id, err := s.generate(ctx, kind, r, from, to, now, loc, true, send)
	if err != nil {
		return Page{}, err
	}
	return s.Store.Page(ctx, id)
}

func (s *Service) generate(ctx context.Context, kind string, r row, from, to, now time.Time, loc *time.Location, manual, send bool) (int64, error) {
	c, err := s.Builder.Build(ctx, kind, r.Settings, from, to, now, loc)
	if err != nil {
		if manual {
			return 0, err
		}
		// The slot is marked already, so nothing builds this period again: keep a page that says so
		// and let the channel know, instead of a period that goes by in silence.
		s.Log.Error("health report: the figures could not be gathered", "kind", kind, "err", err)
		c = Content{Kind: kind, From: from, To: to, TZ: c.TZ, Failed: true}
	}
	id, err := s.Store.Save(ctx, c, manual)
	if err != nil {
		return 0, err
	}
	channel := r.reportChannel
	if kind == KindCheckup {
		channel = r.checkupChannel
	}
	if !send || channel == 0 {
		return id, nil
	}
	deliver := func(ctx context.Context, summary string) { s.send(ctx, channel, kind, id, c, summary, loc) }
	if kind != KindReport || c.Failed || !s.modelOn(ctx) {
		deliver(ctx, "")
		return id, nil
	}
	// The model writes the summary on top; whatever happens to the call, the report goes out.
	var once sync.Once
	finish := func(ctx context.Context, text, model string) {
		once.Do(func() {
			if text != "" {
				if err := s.Store.SetSummary(ctx, id, text, model); err != nil {
					s.Log.Error("health report: keeping the summary failed", "report", id, "err", err)
					text = ""
				}
			}
			deliver(ctx, text)
		})
	}
	s.Runner.Submit(ai.Call{Feature: ai.HealthSummary,
		User:   func(context.Context, ai.Feature) (string, error) { return Markdown(c, loc), nil },
		Done:   func(ctx context.Context, a ai.Answer) { finish(ctx, trimSummary(a.Text), a.Model) },
		Failed: func(ctx context.Context, _ error) { finish(ctx, "", "") }})
	bg := context.WithoutCancel(ctx)
	go func() {
		<-s.Clock.After(summaryWait)
		finish(bg, "", "")
	}()
	return id, nil
}

// send queues page id's message, in every language, to channel, and notes the channel on the page.
func (s *Service) send(ctx context.Context, channel int64, kind string, id int64, c Content, summary string, loc *time.Location) {
	texts := map[string]string{}
	for _, l := range languages {
		texts[l] = s.Writer.Text(c, l, id, summary, loc)
	}
	queued, err := s.Notify.EnqueueText(ctx, channel, kind, texts)
	if err != nil {
		s.Log.Error("health report: the message could not be queued", "report", id, "err", err)
		return
	}
	if queued {
		if err := s.Store.SetSentTo(ctx, id, channelName(ctx, s.Store.DB.Read(), channel)); err != nil {
			s.Log.Error("health report: noting the channel failed", "report", id, "err", err)
		}
	}
}

// Resume sends the scheduled pages that were built but whose message never left: Epiak stopped
// while a report waited for the model's summary, which lives only in memory (#387). The slot is
// marked before the build, so the schedule alone would never build it again. It sends the page of
// the latest slot of each kind, with the summary when the model wrote it before the stop, and only
// while that kind is on and its slot is still the latest: a page whose time has passed stays unsent.
func (s *Service) Resume(ctx context.Context) {
	r, err := s.Store.read(ctx, s.Store.DB.Read())
	if err != nil {
		s.Log.Error("health report: resuming", "err", err)
		return
	}
	loc := s.Store.location(ctx, s.Store.DB.Read())
	now := s.Clock.Now()
	for _, k := range []struct {
		kind    string
		on      bool
		latest  time.Time
		slot    time.Time
		channel int64
	}{
		{KindReport, r.Report.Enabled, LatestReport(now, r.Report, loc), r.reportSlot, r.reportChannel},
		{KindCheckup, r.Checkup.Enabled, LatestCheckup(now, r.Checkup.Time, loc), r.checkupSlot, r.checkupChannel},
	} {
		if !k.on || k.slot.IsZero() || !k.slot.Equal(k.latest) || k.channel == 0 {
			continue
		}
		p, ok, err := s.Store.unsent(ctx, k.kind, k.slot)
		if err != nil {
			s.Log.Error("health report: resuming", "kind", k.kind, "err", err)
			continue
		}
		if ok {
			s.Log.Info("health report: sending a page built before a restart", "report", p.ID, "kind", k.kind)
			s.send(ctx, k.channel, k.kind, p.ID, p.Content, p.Summary, loc)
		}
	}
}

// modelOn says whether the summary will be asked of a model: a provider is set and the feature is on.
func (s *Service) modelOn(ctx context.Context) bool {
	if s.AI == nil || s.Runner == nil {
		return false
	}
	if _, err := s.AI.Get(ctx); err != nil {
		return false
	}
	f, err := s.AI.Feature(ctx, ai.HealthSummary)
	return err == nil && f.Enabled
}

func trimSummary(s string) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > 1200 {
		return string(r[:1199]) + "…"
	}
	return s
}

// LatestMarkdown is the figures of the latest report as the model reads them, for the feature's
// preview; "" when no report has been kept.
func (s *Service) LatestMarkdown(ctx context.Context) (string, error) {
	p, ok, err := s.Store.Latest(ctx, KindReport)
	if err != nil || !ok {
		return "", err
	}
	return Markdown(p.Content, s.Store.location(ctx, s.Store.DB.Read())), nil
}
