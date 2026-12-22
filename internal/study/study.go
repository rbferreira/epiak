// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package study

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"sync/atomic"
	"time"

	"github.com/rbferreira/epiak/internal/agentapi"
	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/notebook"
)

// Trigger is the name a night's calls to the model are recorded under. A username has no colon, so
// usage tells a night from a person's conversation and from the automatic features' "auto".
const Trigger = "auto:study"

// The bounds of one group's request: the model at most twice (the second is the retry of an answer
// the plugin could not read), and a few turns of the plugin to get there.
const (
	maxAsks  = 2
	maxTurns = 4
	nightOps = 12 // operations asked of one group: more was a list of incidents, not what is worth knowing (#460)
	// maxModelFailures is how many groups in a row may find the model unreachable before the night
	// stops: a provider that is down is down for every group, and each costs two minutes.
	maxModelFailures = 3
)

// ErrModelDown says a scheduled night found no way to the model and wrote nothing, not even its row,
// so that the clock offers the date again within Late. Keep waits an hour and tries.
var ErrModelDown = errors.New("study: the model could not be reached")

// Why a group was skipped or a night stopped short.
const (
	WhyCannotStudy = "agent_cannot_study" // the plugin answered the place with something else, or failed
	WhyNoAgent     = "no_agent"
	WhyUnreadable  = "plugin_unreadable" // its answer was not one study answer within the limits
	WhyModelUnread = "model_unreadable"  // it could not read the model, twice
	WhyModelFailed = "model_failed"
	WhyCeiling     = "token_ceiling"
	WhyCapReached  = "cap_reached"
	WhyOtherGroup  = "source_of_another_group"
	WhyFeatureOff  = "feature_off" // an administrator turned the agent's use of the model off
)

// Night does one night: the rules of age, the material, one request a group through the agent
// plugin and the administrator's provider, and every operation written at the end in one
// transaction. A night cancelled in the middle (a shutdown) writes nothing at all, not even its row:
// the clock finds the date unrecorded and runs it again, within Late, or writes it down as missed.
// Only Expire, its own transaction and safe to run twice, has written by then.
type Night struct {
	DB       *db.DB
	Notebook *notebook.Store
	Brains   agentapi.Brains
	// Ask calls the administrator's model as a conversation does: feature agent, recorded under
	// Trigger, counted for the monthly cap.
	Ask func(ctx context.Context, system, user string, schema json.RawMessage) (text string, tokensIn, tokensOut int, err error)
	// CapReached says the monthly cap is used up: the night stops there.
	CapReached func(ctx context.Context) bool
	Lang       func(ctx context.Context) string // the installation's
	// FeatureOn says the agent may use the model at all; nil: it may.
	FeatureOn func(ctx context.Context) bool
	// Learning reads the settings, each time they are needed: a change counts at once. Of a night they
	// give the guidance and the ceiling of tokens: it stops before the group that would pass it, by the
	// average of the groups so far. The first group always runs.
	Learning func(ctx context.Context) (Learning, error)

	// For Keep and what a person asks of it.
	Clock   clock.Clock
	Loc     func() *time.Location
	Changed func() // a study started or ended
	// After runs once a general study, of the schedule or asked for, ended well: what Epiak then prepares.
	After func(ctx context.Context, kind string, out notebook.Outcome)
	Wake  chan struct{} // of one place: Keep looks again

	studying atomic.Bool // a study runs, or a person asked for one and Keep is about to run it
}

// Cannot is why no night can run now, or "": no agent plugin is on, the one that is does not know
// the place, or the agent's use of the model is off.
func (n *Night) Cannot(ctx context.Context) string {
	brain, ok := n.Brains.Agent(ctx)
	if !ok {
		return WhyNoAgent
	}
	if s, ok := brain.(interface{ Studies() bool }); ok && !s.Studies() {
		return WhyCannotStudy
	}
	if n.FeatureOn != nil && !n.FeatureOn(ctx) {
		return WhyFeatureOff
	}
	return ""
}

// Studying says a study runs now.
func (n *Night) Studying() bool { return n.studying.Load() }

// StudyNow asks Keep for a general study now, and says whether it will: not when one runs already.
func (n *Night) StudyNow() bool {
	if !n.studying.CompareAndSwap(false, true) {
		return false
	}
	n.Look()
	return true
}

// Look makes Keep look at the settings again now, after they changed.
func (n *Night) Look() {
	select {
	case n.Wake <- struct{}{}:
	default:
	}
}

// Next is when the next night is due; zero when the mode is off.
func (n *Night) Next(ctx context.Context) (time.Time, error) {
	l, err := n.Learning(ctx)
	if err != nil || !l.Enabled {
		return time.Time{}, err
	}
	past, err := n.Notebook.Recent(ctx, lookBack+2)
	if err != nil {
		return time.Time{}, err
	}
	d := Decide(l.Schedule(), n.Loc(), n.Clock.Now(), past)
	if d.Do == Run {
		return d.Due, nil
	}
	return d.Next, nil
}

// Preview is what a general study would send to the model now: its first group, as it is, and how
// many groups there are.
func (n *Night) Preview(ctx context.Context) (json.RawMessage, int, error) {
	groups, _, err := Build(ctx, n.DB, n.Notebook, Request{Kind: KindGeneral, Now: n.Clock.Now(), Loc: n.Loc()})
	if err != nil || len(groups) == 0 {
		return nil, 0, err
	}
	return groups[0].JSON, len(groups), nil
}

// Run does the night of req, due at due (zero for a study run now).
func (n *Night) Run(ctx context.Context, req Request, due time.Time) (notebook.Outcome, error) {
	night := notebook.Night{Kind: req.Kind, DueAt: due, StartedAt: req.Now}
	if req.Kind == KindNow {
		req.Kind = KindGeneral
	}
	settings, err := n.Learning(ctx)
	if err != nil {
		return notebook.Outcome{}, err
	}
	brain, ok := n.Brains.Agent(ctx)
	if why := n.Cannot(ctx); why != "" || !ok {
		if night.Why = why; why == "" { // turned off between the two
			night.Why = WhyNoAgent
		}
		return n.Notebook.Fail(ctx, night)
	}
	if _, err := n.Notebook.Expire(ctx, req.Now); err != nil {
		return notebook.Outcome{}, err
	}
	groups, _, err := Build(ctx, n.DB, n.Notebook, req)
	if err != nil {
		return notebook.Outcome{}, err
	}
	lang := agentapi.LangEN
	if n.Lang != nil {
		lang = n.Lang(ctx)
	}
	var all notebook.Material
	given := map[notebook.Source]bool{}
	for _, g := range groups {
		all.Sources = append(all.Sources, g.Material.Sources...)
		all.Subjects = append(all.Subjects, g.Material.Subjects...)
		for _, s := range g.Material.Sources {
			given[s] = true
		}
	}
	var ops []notebook.Op
	refuse := map[int]string{}
	used, last, failures := 0, "", 0
	for i, g := range groups {
		switch {
		case n.CapReached != nil && n.CapReached(ctx):
			night.Why = WhyCapReached
		case i > 0 && night.Tokens+night.Tokens/int64(i) > settings.MaxTokens:
			night.Why = WhyCeiling
		}
		if night.Why != "" {
			break
		}
		got, tokens, why := n.group(ctx, brain, g, req.Kind, lang, settings.Guidance)
		night.Tokens += tokens
		if err := ctx.Err(); err != nil {
			return notebook.Outcome{}, err
		}
		if why == WhyCannotStudy && used == 0 { // one that answered the place before only misread this one
			night.Why = why
			return n.Notebook.Fail(ctx, night)
		}
		if why != "" {
			night.Skipped++
			last = why
			if failures++; why != WhyModelFailed {
				failures = 0
			}
			if failures == maxModelFailures {
				night.Why = WhyModelFailed
				break
			}
			continue
		}
		failures = 0
		used++
		for _, op := range got {
			// A source no group gave is the notebook's to judge (a note's own source may be cited
			// again); one another group gave is refused here.
			for _, s := range op.Sources {
				if given[s] && !slices.Contains(g.Material.Sources, s) {
					refuse[len(ops)] = WhyOtherGroup
				}
			}
			ops = append(ops, op)
		}
	}
	if used == 0 && len(groups) > 0 {
		if night.Why == "" {
			night.Why = last
		}
		if night.Why == WhyModelFailed && !due.IsZero() {
			return notebook.Outcome{}, ErrModelDown
		}
		return n.Notebook.Fail(ctx, night)
	}
	night.Refuse = refuse
	return n.Notebook.Night(ctx, night, ops, all)
}

// group asks the plugin about one group until it answers the place: its operations, the tokens
// spent, and why not when it did not.
func (n *Night) group(ctx context.Context, brain agentapi.Brain, g Group, kind, lang, guidance string) ([]notebook.Op, int64, string) {
	in := agentapi.In{V: agentapi.Version, Place: agentapi.PlaceStudy, Lang: lang,
		// Nobody asks: Epiak does, and nothing runs anywhere.
		Person:  agentapi.Person{Name: "Epiak", Role: agentapi.RoleObserver},
		Allowed: agentapi.Allowed{Tools: []agentapi.Tool{}, Hosts: []agentapi.Host{}},
		Study: &agentapi.Study{Kind: kind, Material: string(g.JSON), Guidance: guidance, MaxOps: nightOps,
			MaxPerSubject: notebook.MaxPerSubject, MaxText: notebook.MaxText}}
	var tokens int64
	asks := 0
	for range maxTurns {
		out, err := brain.Turn(ctx, in)
		if err == nil {
			out, err = reparse(out)
		}
		switch {
		case ctx.Err() != nil:
			return nil, tokens, WhyUnreadable
		case agentapi.Refused(err):
			return nil, tokens, WhyUnreadable
		case err != nil:
			return nil, tokens, WhyCannotStudy
		case out.Study != nil:
			ops := make([]notebook.Op, 0, len(out.Study.Ops))
			for _, o := range out.Study.Ops {
				op := notebook.Op{Do: o.Do, Note: o.Note, Notes: o.Notes, Subject: o.Subject, Kind: o.Kind, Text: o.Text, EveryS: o.EveryS}
				for _, s := range o.Sources {
					op.Sources = append(op.Sources, notebook.Source{Kind: s.Kind, Ref: s.Ref, Day: s.Day})
				}
				ops = append(ops, op)
			}
			return ops, tokens, ""
		case out.AskModel != nil:
			if asks == maxAsks {
				return nil, tokens, WhyUnreadable
			}
			asks++
			text, tin, tout, err := n.Ask(ctx, out.AskModel.System, out.AskModel.User, out.AskModel.Schema)
			tokens += int64(tin + tout)
			if err != nil {
				return nil, tokens, WhyModelFailed
			}
			in.Model = &agentapi.ModelReply{Text: text, Attempt: asks}
		case out.End != nil && asks > 0: // it asked the model and could not read it
			return nil, tokens, WhyModelUnread
		default: // an older plugin, which took the place for a conversation
			return nil, tokens, WhyCannotStudy
		}
	}
	return nil, tokens, WhyUnreadable
}

// Keep runs the nights the clock asks for, and the studies a person asks for, one at a time until ctx
// ends. It looks again when told to and at least every hour, so a change of the zone is seen without
// a restart; a night that could not be done or written down is tried again in an hour.
func (n *Night) Keep(ctx context.Context, log *slog.Logger) {
	for {
		wait, err := n.turn(ctx)
		if err != nil && ctx.Err() == nil {
			log.Error("a night of Epibot's study failed", "err", err)
			wait = time.Hour
		}
		select {
		case <-ctx.Done():
			return
		case <-n.Wake:
		case <-n.Clock.After(wait):
		}
	}
}

// turn does the one thing there is to do now and says when to look again.
func (n *Night) turn(ctx context.Context) (time.Duration, error) {
	now, loc := n.Clock.Now(), n.Loc()
	if n.studying.Load() { // a person asked: nothing else sets it but this goroutine
		return 0, n.study(ctx, Request{Kind: KindNow, Now: now, Loc: loc}, time.Time{})
	}
	l, err := n.Learning(ctx)
	if err != nil {
		return 0, err
	}
	past, err := n.Notebook.Recent(ctx, lookBack+2)
	if err != nil {
		return 0, err
	}
	switch d := Decide(l.Schedule(), loc, now, past); d.Do {
	case Run:
		if !n.studying.CompareAndSwap(false, true) { // asked for this very moment: that one first
			return 0, nil
		}
		return 0, n.study(ctx, Request{Kind: d.Kind, Since: Since(past), Now: now, Loc: loc}, d.Due)
	case Miss:
		_, err = n.Notebook.Miss(ctx, d.Kind, d.Due, d.Why)
		return 0, err
	default:
		return min(max(d.Next.Sub(now), time.Minute), time.Hour), nil
	}
}

// study runs one night, saying when it starts and when it ends.
func (n *Night) study(ctx context.Context, req Request, due time.Time) error {
	if n.Changed != nil {
		n.Changed()
		defer n.Changed()
	}
	defer n.studying.Store(false)
	out, err := n.Run(ctx, req, due)
	if err == nil && n.After != nil && req.Kind != KindNight && (out.State == notebook.Done || out.State == notebook.Partial) {
		n.After(ctx, req.Kind, out)
	}
	return err
}

// reparse reads what the plugin answered again by the contract's parser, as the other places do.
func reparse(out agentapi.Out) (agentapi.Out, error) {
	raw, err := json.Marshal(out)
	if err != nil {
		return agentapi.Out{}, err
	}
	return agentapi.ParseOut(raw)
}
