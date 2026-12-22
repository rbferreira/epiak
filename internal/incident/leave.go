// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package incident

import (
	"context"
	"database/sql"
	"sort"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
	"github.com/rbferreira/epiak/internal/events"
)

// Spec 116, part 3: a machine that says it is shutting down. Its agent's notice opens a restart
// window on the host: nothing opens for the host, for what belongs to it or for what depends on it
// until it is back, and one message says the restart.
const (
	LeaveMax      = 10 * time.Minute // the longest a window holds: reboot, kexec
	LeaveMaxOff   = 3 * time.Minute  // poweroff, halt, unknown: nothing says the machine comes back
	LeaveBudget   = 30 * time.Minute // the most window time one host gets in 24 hours
	LeaveSettled  = 10 * time.Second // an agent connecting sooner after the notice is not a return
	LeaveExplains = 30 * time.Second // a failure that began this long before the notice is held too
)

// EventHostRestarted is the notification of restarts that ended by a return (FR-018).
const EventHostRestarted = "host_restarted"

// RestartState is an open restart window, for the screens (FR-020).
type RestartState struct {
	Host  string    `json:"host"`
	Kind  string    `json:"kind"` // an agentproto Leave kind
	Since time.Time `json:"since"`
	Until time.Time `json:"until"` // the latest the window ends
}

// RestartedHost is one machine of a restart message.
type RestartedHost struct {
	Name  string
	Kind  string // an agentproto Leave kind
	Under string // the restarted host it depends on; "" for the one the message is about
	Left  time.Time
	Back  time.Time
}

// RestartReport is what one restart message says: the first host is the one the others are under.
type RestartReport struct {
	Hosts []RestartedHost
}

// RestartNotifier is a Notifier that also queues restart messages; one that is not sends none.
type RestartNotifier interface {
	EnqueueRestart(ctx context.Context, tx *sql.Tx, r RestartReport) error
}

// restartSaidAfter is how long after the last return the message waits for the machines that
// restart together to be back, so one message names them all (FR-018).
const restartSaidAfter = 30 * time.Second

// leave is an open restart window.
type leave struct {
	host   string
	kind   string
	start  time.Time
	until  time.Time
	most   time.Duration // the longest it holds by itself: what it costs of the host's budget at most
	failed bool          // the host's own check failed inside the window: its passing again is the return
}

// leaveUse is window time a host has used, for its budget.
type leaveUse struct {
	at time.Time
	d  time.Duration
}

// leaves is the engine's state of part 3.
type leaves struct {
	open     map[string]*leave     // by host
	returned map[string]time.Time  // hosts back from a window, for ReturnTime after it
	said     []RestartedHost       // returned, not said yet
	used     map[string][]leaveUse // by host, the last 24 hours
	backdate bool                  // a window's end is opening what it held: with the start it had
}

func (e *Engine) lv() *leaves {
	if e.leave == nil {
		e.leave = &leaves{open: map[string]*leave{}, returned: map[string]time.Time{}, used: map[string][]leaveUse{}}
	}
	return e.leave
}

// Leaving opens a restart window for host, whose agent said at at that the machine is shutting
// down in the way kind says. It reports whether a window opened: none for a host the engine does
// not know or that is disabled, for one that has a window already, or for one whose budget is spent.
func (e *Engine) Leaving(host, kind string, at time.Time) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	key := "host:" + host
	if _, ok := e.nodes[key]; !ok || e.disabled(key) {
		return false
	}
	v := e.lv()
	if v.open[host] != nil {
		return false
	}
	left := LeaveBudget - v.spent(host, at)
	if left <= 0 {
		return false
	}
	kind = agentproto.LeaveKind(kind)
	most := LeaveMaxOff
	if agentproto.LeaveReturns(kind) {
		most = LeaveMax
	}
	before := e.objectState(key, at).State
	v.open[host] = &leave{host: host, kind: kind, start: at, until: at.Add(min(most, left)), most: min(most, left)}
	// The host's own check already failing when the notice came counts as failing inside the window
	// only if the shutdown explains it: the passing of an older failure is not the host's return.
	if s := e.state[key]; s != nil && s.failing && explainedByLeave(s, v.open[host]) {
		v.open[host].failed = true
	}
	e.stateChanged(key, before, at)
	return true
}

// spent is the window time host used in the 24 hours before at; older uses are dropped.
func (v *leaves) spent(host string, at time.Time) time.Duration {
	var sum time.Duration
	kept := v.used[host][:0]
	for _, u := range v.used[host] {
		if at.Sub(u.at) < 24*time.Hour {
			kept = append(kept, u)
			sum += u.d
		}
	}
	if len(kept) == 0 {
		delete(v.used, host)
	} else {
		v.used[host] = kept
	}
	return sum
}

// Returned ends host's window: its agent is connected again, or sent a heartbeat. A connection
// sooner than LeaveSettled after the notice is the old one being replaced, not a return; the
// agent's next heartbeat is.
func (e *Engine) Returned(host string, at time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.leave == nil {
		return
	}
	l := e.leave.open[host]
	if l == nil || at.Sub(l.start) < LeaveSettled {
		return
	}
	e.leaveBack(l, at)
}

// Restarting lists the open windows, oldest first.
func (e *Engine) Restarting() []RestartState {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.leave == nil {
		return nil
	}
	out := make([]RestartState, 0, len(e.leave.open))
	for _, l := range e.leave.open {
		out = append(out, RestartState{Host: l.host, Kind: l.kind, Since: l.start, Until: l.until})
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].Since.Equal(out[j].Since) {
			return out[i].Since.Before(out[j].Since)
		}
		return out[i].Host < out[j].Host
	})
	return out
}

// hostUnder says whether host depends, directly or through others, on something of other.
func (e *Engine) hostUnder(host, other string) bool {
	if host == other {
		return false
	}
	for _, a := range e.ancestors("host:" + host) {
		if e.nodes[a].Host == other {
			return true
		}
	}
	return false
}

// leaveAbove is an open window of something l's host depends on: a guest stopped by its node has
// a window of its own under the node's (#479).
func (e *Engine) leaveAbove(l *leave) *leave {
	for _, w := range e.leave.open {
		if w != l && e.hostUnder(l.host, w.host) {
			return w
		}
	}
	return nil
}

// leaveEnded takes l out and counts what it used of its host's budget: never more than it would
// have held by itself, whatever the time it stayed open under another's.
func (v *leaves) leaveEnded(l *leave, at time.Time) {
	delete(v.open, l.host)
	v.used[l.host] = append(v.used[l.host], leaveUse{at: l.start, d: min(at.Sub(l.start), l.most)})
}

// leaveOf is the open window that covers key: its host's, or that of something it depends on.
func (e *Engine) leaveOf(key string) *leave {
	if e.leave == nil || len(e.leave.open) == 0 {
		return nil
	}
	if l := e.leave.open[e.nodes[key].Host]; l != nil {
		return l
	}
	for _, a := range e.ancestors(key) {
		if l := e.leave.open[e.nodes[a].Host]; l != nil {
			return l
		}
	}
	return nil
}

// underHost says whether key belongs to host or depends on something of it.
func (e *Engine) underHost(key, host string) bool {
	if e.nodes[key].Host == host {
		return true
	}
	for _, a := range e.ancestors(key) {
		if e.nodes[a].Host == host {
			return true
		}
	}
	return false
}

// explainedByLeave says whether s's failure began late enough to be the shutdown's doing (FR-014).
func explainedByLeave(s *objState, l *leave) bool {
	return !s.began.IsZero() && !s.began.Before(l.start.Add(-LeaveExplains))
}

// leaveFor is an open window that covers key and explains s's failure: its host's, or that of
// something it depends on. A guest stopped by its node has a window of its own, opened after the
// node's: a failure the node's notice explains is held whatever the guest's says.
func (e *Engine) leaveFor(key string, s *objState) *leave {
	if e.leave == nil || len(e.leave.open) == 0 {
		return nil
	}
	if l := e.leave.open[e.nodes[key].Host]; l != nil && explainedByLeave(s, l) {
		return l
	}
	for _, a := range e.ancestors(key) {
		if l := e.leave.open[e.nodes[a].Host]; l != nil && explainedByLeave(s, l) {
			return l
		}
	}
	return nil
}

// holdLeaving holds key's confirmed failure while a restart window covers and explains it, with its
// true start (FR-014). An occurrence is recorded as on any day.
func (e *Engine) holdLeaving(key string) bool {
	s := e.st(key)
	if e.nodes[key].Occurrence || e.leaveFor(key, s) == nil {
		return false
	}
	s.leaveHeld, s.waiting = true, false
	return true
}

// justBack is when a host that covers key came back from its window, if that was less than
// ReturnTime before at: what belongs to it, or depends on it, may still be starting (FR-015).
func (e *Engine) justBack(key string, at time.Time) (time.Time, bool) {
	if e.leave == nil || len(e.leave.returned) == 0 {
		return time.Time{}, false
	}
	var back time.Time
	look := func(host string) {
		if t, ok := e.leave.returned[host]; ok && at.Sub(t) < ReturnTime && t.After(back) {
			back = t
		}
	}
	look(e.nodes[key].Host)
	for _, a := range e.ancestors(key) {
		look(e.nodes[a].Host)
	}
	return back, !back.IsZero()
}

// leaveBack ends l because its host is back at at: everything it covered that is held, or failing
// and not confirmed, counts from now with the return time, and the restart waits to be said.
func (e *Engine) leaveBack(l *leave, at time.Time) {
	v := e.lv()
	key := "host:" + l.host
	before := e.objectState(key, at).State
	v.leaveEnded(l, at)
	v.returned[l.host] = at
	// What restarted with it has the return time to say it is back, and be named with it (#479): a
	// guest's own window, shorter than its node's, did not end while the node was away.
	for _, w := range v.open {
		if e.hostUnder(w.host, l.host) && e.leaveAbove(w) == nil && w.until.Before(at.Add(ReturnTime)) {
			w.until = at.Add(ReturnTime)
		}
	}
	for k, s := range e.state {
		if !s.failing || e.leaveOf(k) != nil {
			continue // not failing, or under another window that is open
		}
		// What a window held and no window covers any more is released, whose ever it was: a host
		// renamed inside its window must not leave a failure held for ever.
		if !s.leaveHeld && (s.confirmed || !e.underHost(k, l.host)) {
			continue // decided already, or not this window's
		}
		s.leaveHeld, s.waiting = false, false
		s.confirmed, s.since, s.released, s.returning = false, at, true, true
	}
	v.said = append(v.said, RestartedHost{Name: l.host, Kind: l.kind, Left: l.start, Back: at})
	e.stateChanged(key, before, at)
}

// leaveExpired ends l because its time is over: what it held is confirmed, parents first, and opens
// as on any day with the start it had (FR-016).
func (e *Engine) leaveExpired(w *writer, l *leave, at time.Time) error {
	v := e.lv()
	// What restarted under it ends with it: a node that never came back is one incident that lists
	// its guests, not theirs a few minutes later.
	ended := []*leave{l}
	for _, w := range v.open {
		if e.hostUnder(w.host, l.host) {
			ended = append(ended, w)
		}
	}
	for _, w := range ended {
		v.leaveEnded(w, at)
	}
	var due, freed []string
	for k, s := range e.state {
		if !s.leaveHeld || e.leaveOf(k) != nil {
			continue
		}
		s.leaveHeld = false
		freed = append(freed, k)
		if _, ok := e.nodes[k]; ok && s.failing && s.confirmed && e.byRoot[k] == nil && e.impactOf[k] == nil {
			due = append(due, k)
		}
	}
	// A write that fails leaves the window as it was: the next tick ends it again.
	w.undo = append(w.undo, func() {
		for _, x := range ended {
			v.open[x.host] = x
			v.used[x.host] = v.used[x.host][:len(v.used[x.host])-1]
		}
		v.backdate = false
		for _, k := range freed {
			if s := e.state[k]; s != nil {
				s.leaveHeld = true
			}
		}
	})
	sort.Slice(due, func(i, j int) bool {
		ai, aj := len(e.ancestors(due[i])), len(e.ancestors(due[j]))
		if ai != aj {
			return ai < aj
		}
		return due[i] < due[j]
	})
	v.backdate = true
	defer func() { v.backdate = false }()
	for _, k := range due {
		if e.byRoot[k] != nil || e.impactOf[k] != nil {
			continue
		}
		if err := e.confirm(w, k, at); err != nil {
			return err
		}
	}
	return nil
}

// tickLeaving ends the windows whose time is over, forgets returns older than ReturnTime, and says
// the restarts that are due.
func (e *Engine) tickLeaving(w *writer, now time.Time) error {
	v := e.leave
	if v == nil {
		return nil
	}
	// The restarts that are due are said before a window ends by time: "pve1 restarted" comes before
	// "its guest did not come back", which is the order they happened in.
	if err := e.sayRestarts(w, now); err != nil {
		return err
	}
	var over []*leave
	for _, l := range v.open {
		// A window under another that is open waits for that one: its time is counted from the
		// return of what it depends on (#479).
		if !now.Before(l.until) && e.leaveAbove(l) == nil {
			over = append(over, l)
		}
	}
	sort.Slice(over, func(i, j int) bool { return over[i].host < over[j].host })
	for _, l := range over {
		if v.open[l.host] != l {
			continue // ended with the window above it, earlier in this pass
		}
		if err := e.leaveExpired(w, l, now); err != nil {
			return err
		}
	}
	for host, t := range v.returned {
		if now.Sub(t) >= ReturnTime {
			delete(v.returned, host)
		}
	}
	return e.sayRestarts(w, now)
}

// sayRestarts queues the restart messages that are due (FR-018): 30 seconds after the last return,
// and not while a window is still open, unless the first return is older than the return time. Each
// machine is under the restarted one it depends on; machines that depend on none are each the
// subject of a message. While Epiak settles nothing is said: the summary of spec 101 says it.
func (e *Engine) sayRestarts(w *writer, now time.Time) error {
	v := e.leave
	if len(v.said) == 0 {
		return nil
	}
	if e.settle != nil {
		v.said = nil
		return nil
	}
	first, last := v.said[0].Back, v.said[0].Back
	for _, h := range v.said {
		if h.Back.Before(first) {
			first = h.Back
		}
		if h.Back.After(last) {
			last = h.Back
		}
	}
	if now.Sub(last) < restartSaidAfter || len(v.open) > 0 && now.Sub(first) < ReturnTime {
		return nil
	}
	in := map[string]bool{}
	for _, h := range v.said {
		in[h.Name] = true
	}
	// under is the nearest restarted host a host depends on, "" for a root.
	under := func(name string) string {
		for _, a := range e.ancestors("host:" + name) {
			if h := e.nodes[a].Host; h != name && in[h] {
				return h
			}
		}
		return ""
	}
	root := func(name string) string {
		for i := 0; i < len(v.said); i++ { // a chain is never longer than the batch
			u := under(name)
			if u == "" {
				break
			}
			name = u
		}
		return name
	}
	groups := map[string][]RestartedHost{}
	var roots []string
	for _, h := range v.said {
		h.Under = under(h.Name)
		r := root(h.Name)
		if _, ok := groups[r]; !ok {
			roots = append(roots, r)
		}
		groups[r] = append(groups[r], h)
	}
	sort.Strings(roots)
	said := v.said
	v.said = nil
	w.undo = append(w.undo, func() { v.said = said })
	for _, r := range roots {
		hosts := groups[r]
		sort.SliceStable(hosts, func(i, j int) bool {
			if (hosts[i].Name == r) != (hosts[j].Name == r) {
				return hosts[i].Name == r
			}
			return hosts[i].Name < hosts[j].Name
		})
		if err := w.enqueueRestart(RestartReport{Hosts: hosts}); err != nil {
			return err
		}
	}
	return nil
}

// enqueueRestart queues a restart message inside the writer's transaction.
func (w *writer) enqueueRestart(r RestartReport) error {
	rn, ok := w.notify.(RestartNotifier)
	if !ok {
		return nil
	}
	tx, err := w.tx()
	if err != nil {
		return err
	}
	w.queued = true
	return rn.EnqueueRestart(w.ctx, tx, r)
}

// stateChanged tells the screens that key's state is not what it was before.
func (e *Engine) stateChanged(key, before string, at time.Time) {
	if e.observe == nil {
		return
	}
	if now := e.objectState(key, at); now.State != before {
		e.observe(events.Event{Type: events.State, Data: StateChange{Key: key, State: now.State, Since: now.Since}})
	}
}
