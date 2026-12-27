// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package incident

import (
	"context"
	"database/sql"
	"slices"
	"sort"
	"time"

	"github.com/rbferreira/epiak/internal/inventory"
)

// Spec 101: after an outage Epiak says it once. When Epiak comes back from being away in a way that
// takes other things down with it (its stop was not clean, or it was away for SettleAway or more),
// it settles: no incident opens, a failure that would open is held with its true start, what passes
// meanwhile is forgotten. After SettlePartial it says what is still out; at SettleMax, or at
// SettlePartial when nothing is held, it ends: what is still held opens, silently, and one summary
// says it. The times are fixed, not settings.
const (
	SettleAway    = 2 * time.Minute
	SettlePartial = 5 * time.Minute
	SettleMax     = 10 * time.Minute
	// settleGrace bounds how long the end waits for a failure that has begun and is not confirmed
	// yet: a summary must not say everything came back half a minute before an alert.
	settleGrace = 2 * time.Minute
)

// The notification events of the settling (contracts/templates.md): the partial at SettlePartial
// and the summary at its end.
const (
	EventSettling = "settling"
	EventSettled  = "settled"
)

// Settles says whether a start settles: the previous stop was not clean, Epiak was away for
// SettleAway or more, or the machine it runs on restarted while it was away, however quickly (#471:
// a node that restarts in 85 s takes Epiak and its neighbours down together, cleanly). A restart for
// a release (clean, a few seconds, the same boot) does not.
func Settles(clean bool, away time.Duration, rebooted bool) bool {
	return !clean || away >= SettleAway || rebooted
}

// SettleReport is what a settling message says (spec 101, FR-011).
type SettleReport struct {
	Start     time.Time // when Epiak came back
	StoppedAt time.Time // when it stopped, or was last known alive; zero when unknown
	Unclean   bool      // Epiak's own stop was not clean
	// Out is, in the partial, what is still held, as the incidents it would open; in the summary,
	// the incidents that opened at the end. Most severe first, then oldest.
	Out []Snapshot
	// Occurred are the informative records seen while settling (a machine that restarted without
	// a clean shutdown), oldest first.
	Occurred []Snapshot
	// LeftOff names the guests left off because they do not start at boot (FR-015).
	LeftOff []string
	// Outage is the possible power cut Epiak came back from (spec 119); nil when there is none.
	Outage *OutageSummary
}

// SettleNotifier is a Notifier that also queues the settling's own messages; a Notifier that is not
// one sends none.
type SettleNotifier interface {
	EnqueueSettle(ctx context.Context, tx *sql.Tx, kind string, r SettleReport) error
}

// settling is the engine's state while it settles.
type settling struct {
	start, stoppedAt time.Time
	unclean          bool
	partial          bool // the partial was sent
	occurred         []Snapshot
	leftOff          []string
	opened           []*incident // opened by the end, collected by announce; nil outside the end
	ending           bool
}

// Settle starts the settling of a start (spec 101); call it once, after Load and before results
// arrive. stoppedAt is when Epiak stopped, unclean whether that stop was not clean.
func (e *Engine) Settle(stoppedAt time.Time, unclean bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.settle = &settling{start: e.clock.Now(), stoppedAt: stoppedAt, unclean: unclean}
}

// SettlingState is what a screen says while Epiak settles (FR-005).
type SettlingState struct {
	Since time.Time `json:"since"` // when Epiak came back
	Until time.Time `json:"until"` // the latest the settling ends
	Out   int       `json:"out"`   // how many things are still out
}

// Settling reports whether the engine is settling, and its state.
func (e *Engine) Settling() (SettlingState, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.settle == nil {
		return SettlingState{}, false
	}
	return SettlingState{Since: e.settle.start, Until: e.settle.start.Add(SettleMax), Out: len(e.stillOut())}, true
}

// LeftOff records a guest left off after its node restarted because it does not start at boot
// (FR-013), for the summary's last line. Outside the settling it is not said anywhere.
func (e *Engine) LeftOff(host string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.settle == nil || slices.Contains(e.settle.leftOff, host) {
		return
	}
	e.settle.leftOff = append(e.settle.leftOff, host)
}

// FromSettling says whether incident id opened at the end of a settling, or as an informative
// record during one: the summary said it, so no probable-cause message follows (FR-018).
func (e *Engine) FromSettling(id int64) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.settled[id]
}

// holdSettling holds key's confirmed failure while settling, with its true start (FR-001). An
// occurrence is not held: it is recorded, without a message (FR-004), except a restart without a
// clean shutdown, which may turn out to belong to an outage (spec 119, FR-006).
func (e *Engine) holdSettling(key string) bool {
	if e.settle == nil || e.settle.ending || e.nodes[key].Occurrence && !e.uncleanRestart(key) {
		return false
	}
	s := e.st(key)
	s.settleHeld, s.waiting = true, false
	return true
}

// forgetSettled ends a held failure that passed before the settling ended: no incident, no
// message, no timeline line (FR-003).
func (s *objState) forgetSettled() {
	s.settleHeld, s.leaveHeld = false, false
	s.failing, s.confirmed, s.waiting, s.released, s.recovering, s.waited = false, false, false, false, false, false
	s.recoveredS = 0
}

// announceSettling takes an opening while settling: an occurrence is recorded for the summary
// without a message, and what the end opens is said by the summary. It reports whether it took it.
func (e *Engine) announceSettling(w *writer, inc *incident, kind string) (bool, error) {
	st := e.settle
	if st == nil || (kind != EventOpened && kind != EventUnstable) {
		return false, nil
	}
	switch {
	case e.nodes[inc.root].Occurrence:
		st.occurred = append(st.occurred, e.snapshot(inc))
	case st.ending:
		if inc.severity == inventory.Info || inc.maintenance {
			return true, nil // panel only, as on any day
		}
		inc.notified = true // said by the summary: its reminders and closing follow as any incident's
		if err := w.update(inc); err != nil {
			return true, err
		}
		st.opened = append(st.opened, inc)
	default:
		return false, nil
	}
	e.settled[inc.id] = true
	return true, nil
}

// stillOut lists what is held now, as the incidents it would open: a failure held under a held
// ancestor is folded into it, and Info is panel only.
func (e *Engine) stillOut() []Snapshot {
	var out []Snapshot
	for _, key := range e.sortedKeys() {
		s := e.state[key]
		n, ok := e.nodes[key]
		if !ok || !s.settleHeld || !s.failing || n.Severity == inventory.Info || n.Occurrence {
			continue
		}
		folded := false
		for _, a := range e.ancestors(key) {
			if as := e.state[a]; as != nil && as.settleHeld && as.failing {
				folded = true
				break
			}
		}
		if !folded {
			out = append(out, Snapshot{Root: key, RootName: n.Name, Severity: n.Severity, State: "open", Reason: s.reason, OpenedAt: s.since})
		}
	}
	sortBySeverity(out)
	return out
}

var severityRank = map[string]int{inventory.Critical: 0, inventory.High: 1, inventory.Medium: 2, inventory.Info: 3}

// sortBySeverity orders the lines of the settling's messages: most severe first, then oldest
// (FR-008).
func sortBySeverity(out []Snapshot) {
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if severityRank[a.Severity] != severityRank[b.Severity] {
			return severityRank[a.Severity] < severityRank[b.Severity]
		}
		if !a.OpenedAt.Equal(b.OpenedAt) {
			return a.OpenedAt.Before(b.OpenedAt)
		}
		return a.Root < b.Root
	})
}

// tickSettling sends the partial at SettlePartial and ends the settling when it is due. Neither
// message is sent while a failure has begun and is not confirmed yet (it may pass, or be held a
// moment later): the partial waits for it, and the end waits up to settleGrace.
func (e *Engine) tickSettling(w *writer, now time.Time) error {
	st := e.settle
	if st == nil {
		return nil
	}
	elapsed := now.Sub(st.start)
	pending := e.settlePending(now)
	if !st.partial && elapsed >= SettlePartial && elapsed < SettleMax {
		out := e.stillOut()
		switch {
		case len(out) > 0:
			st.partial = true
			return w.enqueueSettle(EventSettling, e.report(out))
		case !pending:
			return e.endSettling(w, now) // nothing held: the second message is the last (FR-010)
		}
		return nil
	}
	if elapsed >= SettleMax && (!pending || elapsed >= SettleMax+settleGrace) {
		return e.endSettling(w, now)
	}
	return nil
}

// settlePending says whether something began to fail and is not confirmed yet.
func (e *Engine) settlePending(now time.Time) bool {
	for key, s := range e.state {
		n, ok := e.nodes[key]
		if !ok || !s.failing || s.confirmed || n.Occurrence || n.Severity == inventory.Info {
			continue
		}
		if e.inMaintenance(key, now) || e.offDemandHost(key, now) != "" {
			continue
		}
		return true
	}
	return false
}

func (e *Engine) report(out []Snapshot) SettleReport {
	st := e.settle
	r := SettleReport{Start: st.start, StoppedAt: st.stoppedAt, Unclean: st.unclean, Out: out,
		Occurred: append(slices.Clone(st.occurred), e.restarts()...), LeftOff: slices.Clone(st.leftOff)}
	if e.outages != nil {
		r.Outage = e.outages.Current()
	}
	return r
}

// endSettling opens every failure still held as an ordinary incident with the start it really
// had, none with a message of its own, and queues the summary (FR-006).
func (e *Engine) endSettling(w *writer, now time.Time) error {
	st := e.settle
	// A write that fails leaves the settling as it was, so the next tick ends it again with its one
	// summary, instead of an incident and a message for each failure it held (#386).
	var released []string
	opened, occurred := len(st.opened), len(st.occurred)
	w.undo = append(w.undo, func() {
		e.settle, st.ending, st.opened, st.occurred = st, false, st.opened[:opened], st.occurred[:occurred]
		for _, key := range released {
			if s := e.state[key]; s != nil {
				s.settleHeld = true
			}
		}
	})
	var due []string
	for key, s := range e.state {
		if !s.settleHeld {
			continue
		}
		s.settleHeld = false
		released = append(released, key)
		if _, ok := e.nodes[key]; ok && s.failing && s.confirmed && e.byRoot[key] == nil && e.impactOf[key] == nil {
			due = append(due, key)
		}
	}
	sort.Slice(due, func(i, j int) bool { // what depends on another joins its incident
		ai, aj := len(e.ancestors(due[i])), len(e.ancestors(due[j]))
		if ai != aj {
			return ai < aj
		}
		return due[i] < due[j]
	})
	st.ending = true
	for _, key := range due {
		if e.byRoot[key] != nil || e.impactOf[key] != nil {
			continue
		}
		if err := e.confirm(w, key, now); err != nil {
			return err
		}
	}
	var out []Snapshot
	for _, inc := range st.opened {
		if e.open[inc.id] != nil {
			out = append(out, e.snapshot(inc))
		}
	}
	sortBySeverity(out)
	r := e.report(out)
	e.settle = nil
	return w.enqueueSettle(EventSettled, r)
}

// enqueueSettle queues a settling message inside the writer's transaction.
func (w *writer) enqueueSettle(kind string, r SettleReport) error {
	sn, ok := w.notify.(SettleNotifier)
	if !ok {
		return nil
	}
	tx, err := w.tx()
	if err != nil {
		return err
	}
	w.queued = true
	return sn.EnqueueSettle(w.ctx, tx, kind, r)
}
