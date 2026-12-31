// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package incident is the incident engine of ADR-0005 (spec 002, research R6): it turns raw
// results into incidents, following dependencies, flapping, micro-outages, reminders,
// acknowledgment and maintenance, and queues their notifications in the same transaction that
// records them. It does no I/O besides the database: checks, collection and thresholds call
// Report, and the notifier sends what was queued.
package incident

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/events"
	"github.com/rbferreira/epiak/internal/inventory"
)

// Settings are the engine's adjustable numbers (data-model.md, settings).
type Settings struct {
	FlapChanges    int
	FlapWindow     time.Duration
	FlapQuiet      time.Duration
	RemindCritical time.Duration
	RemindHigh     time.Duration
	BlipCount      int
	BlipWindow     time.Duration
	BlipSeverity   string

	// Spec 042: an object opening its EscalationCount-th incident inside EscalationWindow opens it
	// one severity level higher. EscalationCount 0 is off.
	EscalationCount  int
	EscalationWindow time.Duration
}

// DefaultSettings are the defaults of ADR-0005 and the clarifications of spec 002.
var DefaultSettings = Settings{FlapChanges: 4, FlapWindow: 30 * time.Minute, FlapQuiet: 30 * time.Minute,
	RemindCritical: 30 * time.Minute, RemindHigh: 2 * time.Hour, BlipCount: 15, BlipWindow: 30 * time.Minute,
	BlipSeverity: inventory.Medium, EscalationWindow: 24 * time.Hour}

// Event kinds sent to the notifier (contracts/templates.md).
const (
	EventOpened       = "opened"
	EventReminder     = "reminder"
	EventUnstable     = "unstable"
	EventStillDown    = "still_down"
	EventAcknowledged = "acknowledged"
	EventResolved     = "resolved"
	EventMerged       = "merged"
	// EventCause is not the engine's: the model's probable cause arrived after the opening, and the
	// opening message is edited to carry it (spec 010). It has no template of its own.
	EventCause = "cause"
	// EventWatch is not the engine's either: a watch of a fix started or ended (spec 090), said as
	// a reply to the opening.
	EventWatch = "watch"
)

// Resolutions.
const (
	Recovered = "recovered"
	Merged    = "merged"
	Removed   = "removed"
	NoData    = "no_data"
	// Disabled closes the incidents of a host that was disabled (spec 020); the closing line of
	// the timeline names who did it.
	Disabled = "disabled"
	// InMaintenance closes an incident that an older version opened in maintenance (spec 032): no
	// incident exists while its object is in maintenance; it opens again if the failure outlasts it.
	InMaintenance = "maintenance"
	// OnDemand closes an incident whose object belongs to a host that is On demand and off (spec
	// 099): being off is normal for it, so nothing about it is a problem. Not "recovered": it did
	// not come back.
	OnDemand = "on_demand"
	// Noted closes an occurrence's incident when its window is over (spec 099): something happened
	// and was noted; no state "returned to normal".
	Noted = "noted"
	// Accepted closes an incident whose fault a person accepted as known (spec 121: a kernel fault
	// of one kernel release); the closing line names who. Not "recovered": the fault is still there.
	Accepted = "accepted"
)

// Muter says that an object's failures do not count right now: a guest that is stopped on purpose
// (spec 020, "stopped is normal"). The engine reads a failing result of such an object, and of what
// depends on it, as a passing one. Running says that a reader has just seen the machine running:
// an on-demand host that does not answer is off, and so silent, unless a reader says otherwise.
type Muter interface {
	Muted(key string, at time.Time) bool
	Running(key string, at time.Time) bool
}

// Notifier queues the notifications of an event inside the engine's transaction, and is told
// when that transaction has committed, so the senders look at once.
type Notifier interface {
	Enqueue(ctx context.Context, tx *sql.Tx, kind string, inc Snapshot) error
	Committed()
}

// Maintenance tells whether an object has an active window of its own; the engine adds its
// ancestors.
type Maintenance interface {
	Active(key string, at time.Time) bool
}

// Impact is an object listed in an incident.
type Impact struct {
	Object      string     `json:"object"`
	Name        string     `json:"name"`
	Since       time.Time  `json:"since"`
	RecoveredAt *time.Time `json:"recovered_at"`
}

// Snapshot is an incident as notifications and the API see it.
type Snapshot struct {
	ID             int64      `json:"id"`
	Root           string     `json:"root"`
	RootName       string     `json:"root_name"`
	Severity       string     `json:"severity"`
	State          string     `json:"state"`
	Reason         string     `json:"reason" i18n:"coded"`
	Maintenance    bool       `json:"maintenance"`
	ImpactedCount  int        `json:"impacted_count"`
	AcknowledgedBy *string    `json:"acknowledged_by"`
	AcknowledgedAt *time.Time `json:"acknowledged_at"`
	OpenedAt       time.Time  `json:"opened_at"`
	ResolvedAt     *time.Time `json:"resolved_at"`
	Resolution     *string    `json:"resolution"`
	MergedInto     *int64     `json:"merged_into"`
	Changes        int        `json:"-"`
	Impacted       []Impact   `json:"-"` // still failing, oldest first
	// How it ended, for the closing sentence (spec 099): who closed it, the result that showed it
	// back (a coded reason with the value, "@threshold|12|percent|<|5|…"), and the seconds it
	// passed before closing.
	EndBy          string `json:"-"`
	EndBack        string `json:"-"`
	EndRecoveryS   int64  `json:"-"`
	EndRemovedHost string `json:"-"` // closed because this host was removed
	// EndWith is the other incidents the same event of their host closed with this one, oldest
	// first: one message says them all (issue 832).
	EndWith []Peer `json:"-"`
	// The sentences of MESSAGES.md, in the reader's language, filled by the API (spec 099): the
	// situation, a host row's short name of a limit, and how it ended in two sentences.
	Title       string `json:"title,omitempty" i18n:"translated"`
	Subject     string `json:"subject,omitempty" i18n:"translated"` // who it is about, by kind: "O host web1"
	Part        string `json:"part,omitempty" i18n:"translated"`
	Closing     string `json:"closing,omitempty" i18n:"translated"`
	ClosingTail string `json:"closing_tail,omitempty" i18n:"translated"`
	// Occurrence says its root stands for something that happened, not a state (spec 099): the
	// health score does not count it (spec 100). Known for an incident the engine holds open.
	Occurrence bool `json:"-"`
}

type incident struct {
	id           int64
	root         string
	rootName     string
	severity     string
	state        string // open or unstable
	reason       string
	maintenance  bool // opened in maintenance and not notified yet
	notified     bool
	recoveryS    int64  // the recovery time it closed after, for the "resolved" event; 0 if none
	back         string // the passing result it closed on, coded, for the closing sentence (spec 099)
	stoppedSince string // the gap in its data last said, its start (RFC 3339); "" when none (spec 099)
	removedHost  string // closed because this host was removed (spec 099)
	ackBy        string
	ackAt        time.Time
	openedAt     time.Time
	restoredAt   time.Time // when Load brought it back after a restart; zero for one opened in this run
	lastReminder time.Time
	changes      int
	impacts      map[string]*Impact
}

// objState is what the engine knows about one object.
type objState struct {
	failing   bool      // the last result failed
	down      bool      // the last result failed before muting: an on-demand host that is off
	since     time.Time // start of the current failure, or of its count since what it depends on came back
	began     time.Time // start of the current failure, whatever came back since
	confirmed bool      // the failure lasted the confirmation time
	reason    string
	waiting   bool      // confirmed, waiting for a pending ancestor
	waitFor   string    // while waiting: the pending object it depends on, "" when it waits for the network
	released  bool      // failing since what it depends on came back: its failure counts again from then
	returning bool      // with released: it may be starting, and has the return time; set wherever released is
	held      bool      // quiet and held by an ancestor's incident
	deferred  bool      // confirmed while in maintenance: no incident until the maintenance ends (spec 032)
	passWhy   string    // the last passing result's coded reason, what came back (spec 099)
	offHeld   bool      // deferred because its On-demand host is off: confirms again once it is on (spec 099)
	undecided bool      // passed first after a restart, incident open, its On-demand host not known yet (spec 099)
	heldAt    time.Time // when offHeld began, to bound the wait for a host whose state stays unknown
	waited    bool      // held once for a host whose state stayed unknown: not held for that again
	// settleHeld: confirmed while Epiak settles after an outage (spec 101); opens when the settling
	// ends if it still fails, forgotten if it passes before.
	settleHeld bool
	// leaveHeld: confirmed while a restart window covers it (spec 116); counts again from the host's
	// return, opens when the window's time is over, forgotten if it passes before.
	leaveHeld bool
	// folded: a restart that belongs to a recorded outage (spec 119): the outage says it, no incident
	// opens for it.
	folded bool
	seen   bool      // reported since the engine started
	lastAt time.Time // the last result of any kind
	badAt  time.Time // the last failing result, for the network's quiet time (spec 019)

	// recovering: a confirmed failure that has started passing and is waiting out the node's
	// RecoverS (spec 014). failing and confirmed stay set meanwhile, because the incident is open.
	recovering bool
	passSince  time.Time // the first passing result of the window
	recoveredS int64     // the window just served, for the "resolved" event

	changes    []time.Time // incident openings and closings, for flapping
	lastChange time.Time
	blips      []time.Time // short failures, for micro-outages
}

// Engine is the incident engine. All methods are safe for concurrent use.
type Engine struct {
	db     *db.DB
	clock  clock.Clock
	log    *slog.Logger
	notify Notifier
	maint  Maintenance
	muter  Muter

	mu       sync.Mutex
	settings Settings
	nodes    map[string]inventory.Node
	extra    map[string]inventory.Node // added by Ensure (threshold series), kept across Reload
	state    map[string]*objState
	open     map[int64]*incident
	byRoot   map[string]*incident
	impactOf map[string]*incident
	vantage  map[string]bool // keys some object's own incident waits on (Node.Vantage)

	// Spec 020: the hosts that are disabled, from the last Reload; every object that belongs to one
	// is not monitored. disabledBy holds who disabled a host until the Reload that disables it
	// closes its incidents, for their closing line.
	disabledHosts map[string]bool
	disabledBy    map[string]string
	removedBy     map[string]removal // spec 099: who removed an object, by its key or its host's ("host:" key)

	// Spec 099: who marked a host On demand, and when, for the closing lines that follow; and
	// whether any object is On demand, so the engine looks for it only then.
	onDemandBy  map[string]onDemandMark
	anyOnDemand bool

	observe func(events.Event) // live changes for GET /events (spec 004); nil: none

	// Spec 101: the settling after an outage, nil when not settling; and the incidents a settling
	// opened or recorded, which the summary said (no probable-cause message for them).
	settle  *settling
	settled map[int64]bool

	outages Outages // spec 119; nil: none are kept

	// Spec 116: the restart windows of hosts whose agent said the machine is shutting down; nil
	// until the first.
	leave *leaves

	// Spec 046: when Run last finished a tick (Unix nanoseconds, 0 before the first). A tick that
	// hangs on the lock never stores, so Alive turns false.
	ticked atomic.Int64
}

// aliveWithin is how old the last tick may be for the engine to count as running (six ticks).
const aliveWithin = 30 * time.Second

// Alive reports whether Run has finished a tick within the last 30 s: the engine loop is running
// (spec 046, the heartbeat pings only then).
func (e *Engine) Alive(now time.Time) bool {
	last := e.ticked.Load()
	return last != 0 && now.Sub(time.Unix(0, last)) <= aliveWithin
}

// Observe sets fn to receive every change of an object's state and of an incident, after it is
// committed. fn runs with the engine locked: it must not block or call the engine.
func (e *Engine) Observe(fn func(events.Event)) {
	e.mu.Lock()
	e.observe = fn
	e.mu.Unlock()
}

// Graph returns a copy of the objects the engine knows and what each depends on, for knowledge
// retrieval (spec 009, research R4).
func (e *Engine) Graph() []inventory.Node {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]inventory.Node, 0, len(e.nodes))
	for _, n := range e.nodes {
		n.Parents = slices.Clone(n.Parents)
		out = append(out, n)
	}
	return out
}

// StateChange is the data of an events.State event.
type StateChange struct {
	Key   string     `json:"key"`
	State string     `json:"state"` // up, down, impacted, unknown, maintenance
	Since *time.Time `json:"since,omitempty"`
}

// IncidentChange is the data of an events.Incident event.
type IncidentChange struct {
	ID             int64   `json:"id"`
	Root           string  `json:"root"`
	RootName       string  `json:"root_name"`
	State          string  `json:"state"` // open, unstable, resolved
	Severity       string  `json:"severity"`
	ImpactedCount  int     `json:"impacted_count"`
	AcknowledgedBy *string `json:"acknowledged_by"`
}

// ObjectState is what the overview shows of one object (spec 004, research R5).
type ObjectState struct {
	State    string     `json:"state"` // up, down, impacted, unknown, maintenance, disabled
	Since    *time.Time `json:"since,omitempty"`
	Incident *int64     `json:"incident,omitempty"` // the open incident it is the root of, or impacted by
	// RestartKind is how the machine left (reboot, kexec, poweroff, halt or unknown) when State is
	// "restarting", so a screen says "Shut down by command" for one that is not coming back.
	RestartKind string `json:"restart_kind,omitempty"`
	// Host is the host an object that appears on its own measures (a threshold's series), so a
	// screen can show its incident on that host's row (spec 078).
	Host string `json:"-"`
}

// objectState is key's state with the engine locked. Impacted is a failure held by an ancestor's
// incident (Principle VII); State reports it as down, as before spec 004.
func (e *Engine) objectState(key string, at time.Time) ObjectState {
	var o ObjectState
	o.Host = e.nodes[key].Host
	if inc := e.byRoot[key]; inc != nil {
		id := inc.id
		o.Incident = &id
	} else if inc := e.impactOf[key]; inc != nil {
		id := inc.id
		o.Incident = &id
	}
	s := e.state[key]
	switch {
	case e.disabled(key):
		o.State = "disabled"
	case e.inMaintenance(key, at), s != nil && e.offOnDemand(key, s.down, at), e.offDemandHost(key, at) != "":
		o.State = "maintenance"
	case s == nil:
		o.State = "unknown"
	case s.failing:
		o.State = "down"
		if e.impactOf[key] != nil {
			o.State = "impacted"
		} else if l := e.leaveFor(key, s); e.byRoot[key] == nil && l != nil {
			o.State, o.RestartKind = "restarting", l.kind // its host, or what it depends on, said it is shutting down (spec 116)
		}
		since := s.since
		o.Since = &since
	default:
		o.State = "up"
	}
	return o
}

// Objects returns the state of every known object, for the overview.
func (e *Engine) Objects(at time.Time) map[string]ObjectState {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make(map[string]ObjectState, len(e.nodes))
	for key := range e.nodes {
		out[key] = e.objectState(key, at)
	}
	return out
}

// New returns an Engine; Load must run before it is used.
func New(database *db.DB, clk clock.Clock, log *slog.Logger, n Notifier, m Maintenance) *Engine {
	return &Engine{db: database, clock: clk, log: log, notify: n, maint: m, settings: DefaultSettings,
		nodes: map[string]inventory.Node{}, extra: map[string]inventory.Node{}, state: map[string]*objState{}, open: map[int64]*incident{},
		byRoot: map[string]*incident{}, impactOf: map[string]*incident{}, vantage: map[string]bool{}, disabledHosts: map[string]bool{}, disabledBy: map[string]string{}, removedBy: map[string]removal{},
		onDemandBy: map[string]onDemandMark{}, settled: map[int64]bool{}}
}

// HostOf is the host the object key belongs to, and whether the engine knows the object (spec 099):
// the words of a check's incident take its host from here, not from its name.
func (e *Engine) HostOf(key string) (string, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	n, ok := e.nodes[key]
	return n.Host, ok
}

// SetMuter sets who says that an object's failures do not count (spec 020). Call it before the
// engine is used.
func (e *Engine) SetMuter(m Muter) { e.muter = m }

// removal is who removed an object and when: the closings that follow within removalNamed name them.
type removal struct {
	by string
	at time.Time
}

// removalNamed is how long a removal names who did it: the incidents of a removed host's limits
// close at the evaluator's next pass, after the reload.
const removalNamed = 10 * time.Minute

// RemovedBy records who is removing the objects keys name (a host's "host:" key covers every
// object of that host; a check's key covers the check), for the closing sentence of the incidents
// that close because they are gone (spec 099). Call it before the removal is stored, so whichever
// reload closes them finds it; by "" forgets it, when the removal failed.
func (e *Engine) RemovedBy(keys []string, by string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, k := range keys {
		if by == "" {
			delete(e.removedBy, k)
			continue
		}
		e.removedBy[k] = removal{by: by, at: e.clock.Now()}
	}
}

// removedActor says who removed key, or the host it belonged to, recently enough to be why it
// closes now; host is "" when it was not the host's removal.
func (e *Engine) removedActor(key, host string, at time.Time) (by, removedHost string) {
	recent := func(r removal, ok bool) bool { return ok && !at.Before(r.at) && at.Sub(r.at) <= removalNamed }
	if host != "" && key != "host:"+host {
		if r, ok := e.removedBy["host:"+host]; recent(r, ok) {
			return r.by, host
		}
	}
	if r, ok := e.removedBy[key]; recent(r, ok) {
		if strings.HasPrefix(key, "host:") {
			return r.by, strings.TrimPrefix(key, "host:")
		}
		return r.by, ""
	}
	return "", ""
}

// DataStopped says on key's open incident that its data stopped arriving because its source went
// quiet (why: host_down, agent_silent), once until it reports again (spec 099). The incident
// stays open: the problem did not go away, Epiak stopped seeing it.
func (e *Engine) DataStopped(ctx context.Context, key, why string, since time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	inc := e.byRoot[key]
	gap := since.UTC().Format(time.RFC3339)
	if inc == nil || inc.stoppedSince == gap {
		return // this gap was said already; a new one starts at a new time
	}
	err := e.write(ctx, func(w *writer) error {
		return w.event(inc, e.clock.Now(), "data_stopped", "", map[string]any{"why": why, "host": e.nodes[key].Host, "since": gap})
	})
	if err != nil {
		e.log.Error("incident engine", "object", key, "err", err)
		return
	}
	inc.stoppedSince = gap
}

// DisabledBy records who disabled host, for the closing line of the incidents the next Reload
// closes because of it. Call it before the change is applied.
func (e *Engine) DisabledBy(host, by string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.disabledBy[host] = by
}

// onDemandMark is who marked a host On demand and when.
type onDemandMark struct {
	by string
	at time.Time
}

// onDemandNamed is how long after a host is marked On demand a closing it causes names who marked
// it: the reader's next read may come minutes later.
const onDemandNamed = 10 * time.Minute

// OnDemandBy records who marked host On demand, for the closing line of the incidents that closes
// (spec 099). Call it before the change is applied.
func (e *Engine) OnDemandBy(host, by string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if by == "" {
		delete(e.onDemandBy, host) // un-marked: a later closing is not theirs
		return
	}
	e.onDemandBy[host] = onDemandMark{by: by, at: e.clock.Now()}
}

// onDemandActor is who marked host On demand, if that was recent enough to be why it closes.
func (e *Engine) onDemandActor(host string, at time.Time) string {
	if m, ok := e.onDemandBy[host]; ok && !at.Before(m.at) && at.Sub(m.at) <= onDemandNamed {
		return m.by
	}
	return ""
}

// offDemandHost names the On-demand host that is off and that key belongs to: key itself, the host
// of its Node.Host, or any object it depends on. "" when there is none (spec 099: a host that is off
// on purpose is silent through every one of its objects, #322).
func (e *Engine) offDemandHost(key string, at time.Time) string {
	if !e.anyOnDemand {
		return ""
	}
	for _, c := range e.ownersOf(key) {
		if !e.nodes[c].OnDemand {
			continue
		}
		s := e.state[c]
		if e.mutedOne(c, s != nil && s.down, at) {
			return strings.TrimPrefix(c, "host:")
		}
	}
	return ""
}

// ownersOf lists key itself, the host its Node.Host names and every object it depends on: what
// may be an On-demand host it belongs to. A notice or micro-outages object follows its check.
func (e *Engine) ownersOf(key string) []string {
	base := key
	for _, s := range []string{"/blips", "/notice"} {
		if b, ok := strings.CutSuffix(key, s); ok {
			base = b
			break
		}
	}
	cands := []string{base}
	if h := e.nodes[base].Host; h != "" {
		cands = append(cands, "host:"+h)
	}
	return append(cands, e.ancestors(base)...)
}

// onDemandUnknown says whether key belongs to an On-demand host whose state is not known yet: no
// result since the engine started, and no read of its reader.
func (e *Engine) onDemandUnknown(key string, at time.Time) bool {
	if !e.anyOnDemand {
		return false
	}
	for _, c := range e.ownersOf(key) {
		if !e.nodes[c].OnDemand {
			continue
		}
		if s := e.state[c]; s != nil && s.seen {
			continue
		}
		if e.muter != nil && (e.muter.Muted(c, at) || e.muter.Running(c, at)) {
			continue
		}
		return true
	}
	return false
}

// undecidedFor bounds the wait of an undecided passing result for its host's state.
const undecidedFor = 5 * time.Minute

// decide settles the passing results left undecided after a restart once their host's state is
// known: closed as on_demand while it is off, as back to normal otherwise.
func (e *Engine) decide(w *writer, now time.Time) error {
	for _, key := range e.sortedKeys() {
		s := e.state[key]
		if !s.undecided {
			continue
		}
		if s.failing || (e.byRoot[key] == nil && e.impactOf[key] == nil) {
			s.undecided = false
			continue
		}
		if e.onDemandUnknown(key, now) && now.Sub(s.passSince) < undecidedFor {
			continue
		}
		s.undecided = false
		var err error
		if e.offDemandHost(key, now) != "" {
			err = e.closeOnDemand(w, key, now)
		} else {
			err = e.recover(w, key, now)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// HostRenamed brings the engine in line with a host's new name (spec 036). The incidents' rows
// were moved in the database already, in the transaction of the rename: the engine rekeys what it
// knows of the host's objects (the host, its agent and their micro-outages) and reads the open
// incidents again. The next Reload brings the objects themselves.
func (e *Engine) HostRenamed(ctx context.Context, from, to string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if m, ok := e.onDemandBy[from]; ok {
		e.onDemandBy[to] = m
		delete(e.onDemandBy, from)
	}
	if v := e.leave; v != nil { // its restart window, and what it used of its budget, follow it
		if l := v.open[from]; l != nil {
			l.host = to
			v.open[to] = l
			delete(v.open, from)
		}
		if t, ok := v.returned[from]; ok {
			v.returned[to] = t
			delete(v.returned, from)
		}
		if u, ok := v.used[from]; ok {
			v.used[to] = u
			delete(v.used, from)
		}
		for i := range v.said { // its restart, not said yet, is said by its new name (#651)
			if v.said[i].Name == from {
				v.said[i].Name = to
			}
		}
	}
	for _, kind := range []string{"host:", "agent:", "docker:", "container:"} {
		old, next := kind+from, kind+to
		var keys []string
		for key := range e.state {
			if key == old || strings.HasPrefix(key, old+"/") {
				keys = append(keys, key)
			}
		}
		for _, key := range keys {
			e.state[next+strings.TrimPrefix(key, old)] = e.state[key]
			delete(e.state, key)
		}
	}
	e.restore(ctx)
}

// nodeDisabled says whether n is not monitored: it is a disabled host's own object, or belongs to
// one (spec 020).
func (e *Engine) nodeDisabled(n inventory.Node) bool {
	return n.Disabled || (n.Host != "" && e.disabledHosts[n.Host])
}

// disabled says whether key is a known object that is not monitored.
func (e *Engine) disabled(key string) bool {
	n, ok := e.nodes[key]
	return ok && e.nodeDisabled(n)
}

// muted says whether key or one of its ancestors is muted at the given time: stopped on purpose,
// or an on-demand host that is off (spec 020: stopped is normal for it, whether or not a reader can
// tell). failing is key's own result.
func (e *Engine) muted(key string, failing bool, at time.Time) bool {
	base := key
	for _, s := range []string{"/blips", "/notice"} {
		if b, ok := strings.CutSuffix(key, s); ok {
			base = b
			break
		}
	}
	if e.mutedOne(base, failing, at) {
		return true
	}
	for _, a := range e.ancestors(base) {
		s := e.state[a]
		if e.mutedOne(a, s != nil && s.down, at) {
			return true
		}
	}
	return false
}

func (e *Engine) mutedOne(key string, down bool, at time.Time) bool {
	if e.muter != nil && e.muter.Muted(key, at) {
		return true
	}
	return e.offOnDemand(key, down, at)
}

// offOnDemand says whether key is an on-demand host that is off: its last result failed and no
// reader has just seen it running. A host that is on is monitored; one that is off raises nothing,
// even while the reader that would say "stopped" cannot read (#259).
func (e *Engine) offOnDemand(key string, down bool, at time.Time) bool {
	if !down || !e.nodes[key].OnDemand {
		return false
	}
	return e.muter == nil || !e.muter.Running(key, at)
}

// BlipKey is the key of an object's micro-outages object.
func BlipKey(key string) string { return key + "/blips" }

// Reload replaces the known objects and settings. Open incidents whose root no longer exists
// close as "object removed".
func (e *Engine) Reload(ctx context.Context, nodes []inventory.Node, s Settings) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.settings = s
	prev := e.nodes // what a removed object belonged to, for its closing (spec 099)
	e.nodes = map[string]inventory.Node{}
	e.disabledHosts = map[string]bool{}
	e.anyOnDemand = false
	for _, n := range nodes {
		if n.Disabled && n.Host != "" {
			e.disabledHosts[n.Host] = true
		}
		if n.OnDemand {
			e.anyOnDemand = true
		}
	}
	for _, n := range e.extra {
		e.nodes[n.Key] = n
	}
	for _, n := range nodes {
		e.nodes[n.Key] = n
		if n.MicroOutages {
			e.nodes[BlipKey(n.Key)] = inventory.Node{Key: BlipKey(n.Key), Name: n.Name, Parents: n.Parents, Vantage: n.Vantage, Severity: s.BlipSeverity, Host: n.Host}
		}
	}
	e.vantage = map[string]bool{}
	for _, n := range e.nodes {
		for _, v := range n.Vantage {
			e.vantage[v] = true
		}
	}
	now := e.clock.Now()
	defer func() { // only the hosts this reload disables: another may come first (#651)
		for h := range e.disabledHosts {
			delete(e.disabledBy, h)
		}
	}()
	for k, r := range e.removedBy {
		if now.Sub(r.at) > removalNamed {
			delete(e.removedBy, k)
		}
	}
	return e.write(ctx, func(w *writer) error {
		for _, inc := range e.openByAge() {
			n, ok := e.nodes[inc.root]
			switch {
			case !ok:
				by, host := e.removedActor(inc.root, prev[inc.root].Host, now)
				inc.removedHost = host
				if err := e.resolveBy(w, inc, now, Removed, by); err != nil {
					return err
				}
			case e.nodeDisabled(n):
				if err := e.resolveBy(w, inc, now, Disabled, e.disabledBy[n.Host]); err != nil {
					return err
				}
			}
		}
		for key := range e.state {
			if n, ok := e.nodes[key]; !ok || e.nodeDisabled(n) {
				delete(e.state, key)
				if inc := e.impactOf[key]; inc != nil {
					if err := e.impactRecovered(w, inc, key, now); err != nil {
						return err
					}
				}
			}
		}
		return e.closeOffDemand(w, now)
	})
}

// closeOffDemand closes every open incident whose object belongs to an On-demand host that is off
// (spec 099, #322): at the marking, or at the first tick after the machine switches off. The
// failure the incident stood for is held again from now: if the machine comes back and it is still
// there, it confirms once more and opens an ordinary incident.
func (e *Engine) closeOffDemand(w *writer, at time.Time) error {
	if !e.anyOnDemand {
		return nil
	}
	for _, inc := range e.openByAge() {
		if e.open[inc.id] == nil {
			continue // closed earlier in this pass, merged or released
		}
		h := e.offDemandHost(inc.root, at)
		if h == "" {
			continue
		}
		if s := e.state[inc.root]; s != nil && s.failing {
			s.confirmed, s.recovering, s.waiting, s.held, s.since, s.released, s.returning = false, false, false, false, at, true, true
		}
		if err := e.resolveBy(w, inc, at, OnDemand, e.onDemandActor(h, at)); err != nil {
			return err
		}
	}
	return nil
}

// SelfAppearing starts the key of every object that appears on its own, a threshold's series.
const SelfAppearing = "threshold:"

// OpenRoots lists the roots of open incidents that start with prefix, for an evaluator to resume
// after a restart.
func (e *Engine) OpenRoots(prefix string) []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	var out []string
	for root := range e.byRoot {
		if strings.HasPrefix(root, prefix) {
			out = append(out, root)
		}
	}
	sort.Strings(out)
	return out
}

// OpenRootNames is OpenRoots with the name each incident has for its root: after a restart, a
// threshold's series is known by its key and this name only (its labels are not stored).
func (e *Engine) OpenRootNames(prefix string) map[string]string {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := map[string]string{}
	for root, inc := range e.byRoot {
		if strings.HasPrefix(root, prefix) {
			out[root] = inc.rootName
		}
	}
	return out
}

// Ensure adds or updates an object that appears on its own, such as a threshold series. It stays
// known across Reload until Forget.
func (e *Engine) Ensure(n inventory.Node) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.extra[n.Key] = n
	e.nodes[n.Key] = n
}

// Forget removes an object added by Ensure. An incident still open on it closes with resolution.
func (e *Engine) Forget(ctx context.Context, key, resolution string) {
	e.ForgetBy(ctx, key, resolution, "")
}

// ForgetBy is Forget with the name of the person whose action closes the incident.
func (e *Engine) ForgetBy(ctx context.Context, key, resolution, by string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.clock.Now()
	err := e.write(ctx, func(w *writer) error {
		if inc := e.byRoot[key]; inc != nil {
			if resolution == Removed { // a limit of a host just removed closes naming who (spec 099)
				by, inc.removedHost = e.removedActor(key, e.nodes[key].Host, now)
			}
			if err := e.resolveBy(w, inc, now, resolution, by); err != nil {
				return err
			}
		}
		if inc := e.impactOf[key]; inc != nil {
			return e.impactRecovered(w, inc, key, now)
		}
		return nil
	})
	if err != nil {
		e.log.Error("incident engine", "object", key, "err", err)
	}
	delete(e.extra, key)
	delete(e.nodes, key)
	delete(e.state, key)
}

func (e *Engine) st(key string) *objState {
	s := e.state[key]
	if s == nil {
		s = &objState{}
		e.state[key] = s
	}
	return s
}

// ancestors returns every object key reachable through Parents, nearest first.
func (e *Engine) ancestors(key string) []string {
	var out []string
	seen := map[string]bool{key: true}
	queue := slices.Clone(e.nodes[key].Parents)
	for len(queue) > 0 {
		k := queue[0]
		queue = queue[1:]
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, k)
		queue = append(queue, e.nodes[k].Parents...)
	}
	return out
}

func (e *Engine) inMaintenance(key string, at time.Time) bool {
	if e.maint == nil {
		return false
	}
	base := key // a notice or micro-outages object follows its check; a threshold keeps its hash
	for _, s := range []string{"/blips", "/notice"} {
		if b, ok := strings.CutSuffix(key, s); ok {
			base = b
			break
		}
	}
	if e.maint.Active(base, at) {
		return true
	}
	for _, a := range e.ancestors(base) {
		if e.maint.Active(a, at) {
			return true
		}
	}
	return false
}

// State is an object's state for the API: up, down, unknown or maintenance.
func (e *Engine) State(key string, at time.Time) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	if st := e.objectState(key, at).State; st != "impacted" {
		return st
	}
	return "down"
}

// Failing reports whether key's last result failed, whatever its state says of why: a host that
// does not answer inside its restart window or its maintenance is still not answering (#644).
func (e *Engine) Failing(key string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	s := e.state[key]
	return s != nil && s.failing
}

// Report records one result of key. Results of unknown objects are ignored.
func (e *Engine) Report(key string, failing bool, reason string, at time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	n, ok := e.nodes[key]
	if !ok || e.nodeDisabled(n) {
		return
	}
	down := failing
	// A part of an On-demand host that is off (its agent, a check, a series) keeps its failure, and
	// confirm holds it: an agent's silence is reported once, so a failure read as a pass would be
	// lost, and the machine that comes back with its agent still silent would never be told (#322).
	// The host's own result, and a machine muted by its reader, read as a pass instead.
	offHost := ""
	if failing {
		offHost = e.offDemandHost(key, at)
	}
	hold := offHost != "" && !n.OnDemand
	silenced := failing && !hold && (offHost != "" || e.muted(key, failing, at))
	if silenced {
		failing, reason = false, "" // stopped on purpose, or on demand and off (spec 020)
	}
	before := e.objectState(key, at).State
	defer func() {
		if e.observe == nil {
			return
		}
		if now := e.objectState(key, at); now.State != before {
			e.observe(events.Event{Type: events.State, Data: StateChange{Key: key, State: now.State, Since: now.Since}})
		}
	}()
	err := e.write(context.Background(), func(w *writer) error {
		s := e.st(key)
		firstReport := !s.seen
		s.seen = true
		s.lastAt = at
		s.down = down
		if failing {
			s.badAt = at
			if !s.failing {
				s.failing, s.since, s.began = true, at, at
			}
			if e.leave != nil && key == "host:"+n.Host {
				if l := e.leave.open[n.Host]; l != nil && explainedByLeave(s, l) {
					l.failed = true // its passing again will be the return (FR-015)
				}
			}
			s.recovering = false // a failure inside the recovery window starts it over
			s.reason = reason
			// After a restart, a failure of an object whose incident is open is that same outage,
			// confirmed already: waiting for it would leave a quick pass unseen as a recovery (#427).
			sameOutage := firstReport && (e.byRoot[key] != nil || e.impactOf[key] != nil) && !e.onDemandUnknown(key, at)
			if s.confirmed || at.Sub(s.since) < confirmAfter(n, s) && !sameOutage {
				return nil // nothing decided: objects waiting on this one keep waiting
			}
			s.confirmed = true
			if err := e.confirm(w, key, at); err != nil {
				return err
			}
			return e.settleWaiting(w, at)
		}
		if s.settleHeld {
			s.forgetSettled() // passed before the settling ended: as if it never failed (spec 101)
			return e.settleWaiting(w, at)
		}
		if l := e.leaveFor(key, s); l != nil && s.failing && (s.leaveHeld || !s.confirmed) && e.byRoot[key] == nil && e.impactOf[key] == nil {
			// Back inside a restart window that explains the failure: as if it never failed, and no
			// micro-outage (spec 116). The host's own check answering again after it failed inside its
			// window for longer than LeaveSettled is the host's return: one answer lost while the
			// machine stops its services, and answered at the retry, is not (#647). A failure older
			// than the notice goes the way of any day.
			own := e.leave.open[n.Host]
			back := own != nil && key == "host:"+n.Host && own.failed && at.Sub(s.began) > LeaveSettled
			s.forgetSettled()
			if back {
				e.leaveBack(own, at)
			}
			return e.settleWaiting(w, at)
		}
		wasFailing, wasConfirmed := s.failing, s.confirmed
		if strings.HasPrefix(reason, "@threshold|") {
			s.passWhy = reason // what came back, with its value, for the closing sentence (spec 099)
		}
		// Only a window actually served is said in the closing sentence: an ordinary pass, or a
		// silenced end, says no "after N s of passing" (#386).
		s.recoveredS = 0
		if n.RecoverS > 0 && !silenced {
			// Silenced, it ends at once: stopped is normal, there is no recovery to wait out.
			// The failure ends only after the object has passed for the whole recovery time. After a
			// restart nothing was stored, so an object with an open incident starts a full window.
			switch {
			case s.recovering:
				if at.Sub(s.passSince) < recoverAfter(n) {
					return nil
				}
				s.recoveredS = n.RecoverS
			case wasConfirmed:
				s.recovering, s.passSince = true, at
				return nil
			case firstReport && !wasFailing && (e.byRoot[key] != nil || e.impactOf[key] != nil):
				s.failing, s.confirmed, s.recovering, s.passSince = true, true, true, at
				return nil
			}
		}
		s.failing, s.confirmed, s.waiting, s.released, s.recovering, s.waited = false, false, false, false, false, false
		if wasFailing && !wasConfirmed && n.MicroOutages {
			if err := e.blip(w, key, at); err != nil {
				return err
			}
		}
		// A recovery is a change from a confirmed failure, or the first result after a restart of
		// an object that has an incident.
		if firstReport && !wasFailing && (e.byRoot[key] != nil || e.impactOf[key] != nil) && e.onDemandUnknown(key, at) {
			// After a restart an agent reads as not silent until its minute has passed, which says
			// nothing of the machine: whether it closes as back or as off waits for its host.
			s.undecided, s.passSince = true, at
			return nil
		}
		// Off on purpose (#321), or a part of a machine that is off on purpose passing (an agent read
		// as not silent yet when the server starts): not back to normal, so it closes as what it is.
		if e.offDemandHost(key, at) != "" && (wasConfirmed || e.byRoot[key] != nil || e.impactOf[key] != nil) {
			return e.closeOnDemand(w, key, at)
		}
		if wasConfirmed || firstReport && (e.byRoot[key] != nil || e.impactOf[key] != nil) {
			if err := e.recover(w, key, at); err != nil {
				return err
			}
		}
		if !wasFailing {
			if e.vantage[key] {
				return e.settleWaiting(w, at) // a passing result is the evidence objects wait for (spec 019)
			}
			return nil // still up: nothing to settle
		}
		e.releaseStarting(key, at)
		return e.settleWaiting(w, at)
	})
	if err != nil {
		e.log.Error("incident engine", "object", key, "err", err)
	}
}

// confirm handles an object whose failure is now confirmed (research R6, rules 1–3).
func (e *Engine) confirm(w *writer, key string, at time.Time) error {
	s := e.st(key)
	// An object of an On-demand host that is off opens nothing, however its failure got here: a
	// failure reported once and confirmed by the tick, or released by a closing parent (#322). It is
	// held, and starts again when the machine is on (openDeferred).
	if e.offDemandHost(key, at) != "" || (e.onDemandUnknown(key, at) && !s.waited) {
		if !s.offHeld {
			s.heldAt = at
		}
		s.deferred, s.offHeld, s.waiting = true, true, false
		return nil
	}
	if inc := e.byRoot[key]; inc != nil { // its own incident is open (unstable, or loaded after a restart)
		return e.rootFailed(w, inc, at)
	}
	if inc := e.impactOf[key]; inc != nil {
		return e.impacted(w, inc, key, at)
	}
	for _, a := range e.ancestors(key) {
		if inc := e.byRoot[a]; inc != nil && e.failingNow(a) {
			if e.nodes[key].Quiet {
				s.held = true
				return nil
			}
			return e.impacted(w, inc, key, at)
		}
		if inc := e.impactOf[a]; inc != nil && !e.nodes[key].Quiet {
			return e.impacted(w, inc, key, at)
		}
	}
	// Nothing opens while the object, or what it depends on, is in maintenance (spec 032): the failure
	// is kept, and Tick opens the incident when the maintenance ends if it is still there. An
	// incident that was open before the maintenance began was attached to above and stays as it is.
	if e.inMaintenance(key, at) {
		s.deferred = true
		s.waiting = false
		return nil
	}
	if e.fold(key, at) {
		return nil // the outage it belongs to says it (spec 119)
	}
	// Nothing opens while Epiak settles after an outage (spec 101): the failure is held with its
	// true start, and opens when the settling ends if it is still there.
	if e.holdSettling(key) {
		return nil
	}
	// Nor while a restart window covers it (spec 116): its host, or something it depends on, said it
	// is shutting down.
	if e.holdLeaving(key) {
		return nil
	}
	// A host just back from its window: what is of it or under it may still be starting, whether it
	// was failing at the return or began after it (FR-015). It counts from the return.
	if back, ok := e.justBack(key, at); ok && at.Sub(s.began) < ReturnMax {
		s.confirmed, s.waiting, s.since, s.released, s.returning = false, false, back, true, true
		return nil
	}
	if a := e.pendingAncestor(key); a != "" {
		s.waiting, s.waitFor = true, a
		return nil
	}
	if e.awaitNetwork(key, at) {
		s.waiting, s.waitFor = true, ""
		return nil
	}
	return e.openOwn(w, key, at)
}

// pendingAncestor is the nearest object key depends on that is failing and not decided yet: not
// confirmed, or confirmed and itself waiting; "" when there is none. A dependent that opened while
// its parent still waited was announced, and merged into the parent a moment later (#470). A
// waiting ancestor that depends on key in turn is not waited for: dependencies that make a circle
// are refused when they are declared, and if one ever exists two objects must not wait for each
// other for ever.
func (e *Engine) pendingAncestor(key string) string {
	for _, a := range e.ancestors(key) {
		if as := e.state[a]; as != nil && as.failing && (!as.confirmed || as.waiting && !e.descendsFrom(a, key)) {
			return a
		}
	}
	return ""
}

// ancestorOut says whether something key depends on is failing, in any way, or has an incident
// open and was not heard from since a restart.
func (e *Engine) ancestorOut(key string) bool {
	for _, a := range e.ancestors(key) {
		if as := e.state[a]; as != nil && as.failing || as == nil && e.byRoot[a] != nil {
			return true
		}
	}
	return false
}

// The two waits of a server-side probe's failure before it opens an incident of its own (spec 019,
// research R2). VantageWait bounds the wait for each vantage object to report after the failure
// began; counted from the failure's start, so a probe that confirms after that long never waits.
// VantageQuiet is how long after a vantage object last failed a probe's failure is still taken as
// the network's: services need a moment to answer again once the path is back.
const (
	VantageWait  = 30 * time.Second
	VantageQuiet = time.Minute
)

// awaitNetwork says whether key, about to open an incident of its own, must wait for the objects
// of Epiak's path to the network (Node.Vantage): until each has reported since key began to fail,
// so that a failure caused by the network is not announced before the network's own failure
// is seen, and until each has been quiet for VantageQuiet, so that a probe that fails just after the
// network returns is not announced for what the network did.
func (e *Engine) awaitNetwork(key string, at time.Time) bool {
	s := e.st(key)
	for _, v := range e.nodes[key].Vantage {
		if _, ok := e.nodes[v]; !ok {
			continue
		}
		vs := e.state[v]
		fresh := vs != nil && vs.seen && vs.lastAt.After(s.since)
		if !fresh && at.Sub(s.since) < VantageWait {
			return true
		}
		if vs != nil && !vs.badAt.IsZero() && at.Sub(vs.badAt) < VantageQuiet {
			return true
		}
	}
	return false
}

// failingNow says whether key is failing; an object not heard from since a restart counts as
// failing while its incident is open.
func (e *Engine) failingNow(key string) bool {
	s := e.state[key]
	return s == nil || s.failing
}

// settleWaiting re-evaluates objects waiting for an ancestor's outcome. What others depend on goes
// first, so a dependent sees what its parent became instead of announcing itself ahead of it.
func (e *Engine) settleWaiting(w *writer, at time.Time) error {
	// Usually nothing waits, and sorting every key each time cost most of the engine's CPU with
	// thousands of objects (benchmark of ADR-0011).
	var waiting []string
	for key, s := range e.state {
		if s.waiting {
			waiting = append(waiting, key)
		}
	}
	if len(waiting) == 0 {
		return nil
	}
	depth := make(map[string]int, len(waiting))
	for _, key := range waiting {
		depth[key] = len(e.ancestors(key))
	}
	sort.Slice(waiting, func(i, j int) bool {
		if depth[waiting[i]] != depth[waiting[j]] {
			return depth[waiting[i]] < depth[waiting[j]]
		}
		return waiting[i] < waiting[j]
	})
	for _, key := range waiting {
		s := e.state[key]
		if !s.waiting {
			continue // joined an incident that opened earlier in this pass
		}
		s.waiting = false
		if s.waitFor != "" && !slices.Contains(e.nodes[key].Vantage, s.waitFor) && !e.ancestorOut(key) && at.Sub(s.began) < ReturnMax {
			// What it waited for came back without ever opening an incident: a guest whose node
			// answered again is still starting. It gets its return time, counted from now, as one
			// released by a parent's incident (FR-013, #470). The network's return has its own
			// quiet time, in confirm (spec 019).
			s.confirmed, s.since, s.released, s.returning = false, at, true, true
			continue
		}
		if err := e.confirm(w, key, at); err != nil {
			return err
		}
	}
	return nil
}

func (e *Engine) sortedKeys() []string {
	keys := make([]string, 0, len(e.state))
	for k := range e.state {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// openOwn opens an incident on key, unless flapping turns it into an unstable one, and merges the
// open incidents of its descendants into it.
func (e *Engine) openOwn(w *writer, key string, at time.Time) error {
	n := e.nodes[key]
	s := e.st(key)
	raised, count, err := e.escalate(w, key, n.Severity, at)
	if err != nil {
		return err
	}
	severity := n.Severity
	if raised != "" {
		severity = raised
	}
	opened := at
	if e.settle != nil && e.settle.ending && s.since.Before(at) {
		opened = s.since // held while settling: it opens with the start it really had (spec 101)
	}
	if e.leave != nil && e.leave.backdate && s.since.Before(at) {
		opened = s.since // held by a restart window that ended with its host still away (spec 116)
	}
	inc := &incident{root: key, rootName: n.Name, severity: severity, state: "open", reason: s.reason,
		openedAt: opened, impacts: map[string]*Impact{}}
	unstable := e.change(key, at)
	if unstable {
		inc.state = "unstable"
		inc.changes = len(s.changes)
	}
	if err := w.insert(inc); err != nil {
		return err
	}
	e.open[inc.id] = inc
	e.byRoot[key] = inc
	if err := w.event(inc, opened, "opened", "", map[string]any{"reason": s.reason}); err != nil {
		return err
	}
	if raised != "" {
		if err := w.event(inc, at, "escalated", "", map[string]any{"from": n.Severity, "to": raised,
			"count": count, "window_s": int64(e.settings.EscalationWindow / time.Second)}); err != nil {
			return err
		}
	}
	// Descendants already failing join before the opening is announced, so the first message
	// lists them: open incidents merge, and those waiting for this outcome join or are held. An
	// incident that opened before this root started failing is not explained by it and stays its
	// own (#255): merged, it lost its acknowledgement and opened again, notified, at the recovery.
	for _, other := range e.openByAge() {
		if other == inc || !slices.Contains(e.ancestors(other.root), key) || e.nodes[other.root].Quiet {
			continue
		}
		if other.openedAt.Before(s.since.Add(-explainedWithin)) {
			continue
		}
		if err := e.merge(w, other, inc, at); err != nil {
			return err
		}
	}
	// Descendants failing but not confirmed yet are explained by this outage too: listing them now
	// keeps the first message complete, whatever order the results arrive in.
	for _, k := range e.sortedKeys() {
		ds := e.state[k]
		if !ds.failing || e.byRoot[k] != nil || e.impactOf[k] != nil || !e.descendsFrom(k, key) || e.offDemandHost(k, at) != "" {
			continue // a part of an On-demand machine that is off is off on purpose, as in confirm (#646)
		}
		ds.waiting = false
		if e.nodes[k].Quiet {
			ds.held = true
			continue
		}
		if err := e.impacted(w, inc, k, at); err != nil {
			return err
		}
	}
	kind := EventOpened
	if unstable {
		kind = EventUnstable
	}
	return e.announce(w, inc, kind, at)
}

// explainedWithin is how long before a root's failure began a descendant's incident may have
// opened and still be explained by it: probes run on their own schedules, so a descendant can
// see the outage first. An incident older than that is a problem of its own.
const explainedWithin = 5 * time.Minute

// escalate decides whether the incident about to open on key is raised one level (spec 042): it
// is when escalation is on and this is the EscalationCount-th real incident of key inside the
// window, counting this one. It returns the raised severity ("" if not raised) and the count. The
// earlier ones are read from the history, which survives restarts; merged incidents, those closed
// because the object went away or was disabled or in maintenance, and those opened in maintenance
// are not counted.
func (e *Engine) escalate(w *writer, key, severity string, at time.Time) (string, int, error) {
	if e.settings.EscalationCount < 2 || e.settings.EscalationWindow <= 0 {
		return "", 0, nil
	}
	up, ok := map[string]string{inventory.Medium: inventory.High, inventory.High: inventory.Critical}[severity] // info stays panel only (ADR-0005)
	if !ok {
		return "", 0, nil
	}
	tx, err := w.tx()
	if err != nil {
		return "", 0, err
	}
	var prior int
	err = tx.QueryRowContext(w.ctx, `SELECT COUNT(*) FROM incidents WHERE root = ? AND opened_at >= ? AND opened_at <= ?
		AND maintenance = 0 AND merged_into IS NULL
		AND IFNULL(resolution, '') NOT IN ('merged', 'removed', 'disabled', 'maintenance', 'on_demand', 'accepted')`,
		key, db.FormatTime(at.Add(-e.settings.EscalationWindow)), db.FormatTime(at)).Scan(&prior)
	if err != nil {
		return "", 0, fmt.Errorf("incident: escalation count: %w", err)
	}
	if prior+1 < e.settings.EscalationCount {
		return "", prior + 1, nil
	}
	return up, prior + 1, nil
}

// announce notifies an event of inc. Nothing is sent for an incident opened in maintenance (until
// the window ends) or of severity Info (panel only, ADR-0005), and nothing but an opening for an
// incident whose opening was never sent.
func (e *Engine) announce(w *writer, inc *incident, kind string, at time.Time) error {
	if took, err := e.announceSettling(w, inc, kind); took || err != nil {
		return err // said by the settling's summary, or recorded without a message (spec 101)
	}
	if inc.maintenance || inc.severity == inventory.Info {
		return nil
	}
	switch kind {
	case EventOpened, EventUnstable:
		if !inc.notified {
			inc.notified = true
			if err := w.update(inc); err != nil {
				return err
			}
		}
	default:
		if !inc.notified {
			return nil
		}
	}
	if err := w.event(inc, at, "notified", "", map[string]any{"event": kind}); err != nil {
		return err
	}
	return w.enqueue(kind, e.snapshot(inc))
}

// change records an incident opening or closing of key for flapping, and reports whether key is
// now unstable. Changes in maintenance are not counted: restarts on purpose must not leave the
// object unstable when the window ends (clarified).
func (e *Engine) change(key string, at time.Time) bool {
	n := e.nodes[key]
	s := e.st(key)
	if !n.Flapping || e.inMaintenance(key, at) {
		return false
	}
	s.lastChange = at
	s.changes = append(s.changes, at)
	cut := at.Add(-e.settings.FlapWindow)
	s.changes = slices.DeleteFunc(s.changes, func(t time.Time) bool { return !t.After(cut) })
	return len(s.changes) >= e.settings.FlapChanges
}

// rootFailed handles a new failure of the root of an open incident: a change while unstable.
func (e *Engine) rootFailed(w *writer, inc *incident, at time.Time) error {
	if inc.state != "unstable" {
		return nil // still the same outage (for example after a restart)
	}
	s := e.st(inc.root)
	s.lastChange = at
	inc.changes++
	if err := w.update(inc); err != nil {
		return err
	}
	return w.event(inc, at, "change", "", map[string]any{"failing": true})
}

// recover handles key returning to normal.
func (e *Engine) recover(w *writer, key string, at time.Time) error {
	s := e.st(key)
	s.held = false
	if inc := e.impactOf[key]; inc != nil {
		if err := e.impactRecovered(w, inc, key, at); err != nil {
			return err
		}
	}
	inc := e.byRoot[key]
	if inc == nil {
		return nil
	}
	if inc.state == "unstable" {
		s.lastChange = at
		inc.changes++
		if err := w.update(inc); err != nil {
			return err
		}
		return w.event(inc, at, "change", "", map[string]any{"failing": false})
	}
	if e.change(key, at) {
		// The change that reaches the threshold is notified as "unstable" instead (clarified).
		inc.state = "unstable"
		inc.changes = len(s.changes)
		if err := w.update(inc); err != nil {
			return err
		}
		if err := w.event(inc, at, "unstable", "", nil); err != nil {
			return err
		}
		if err := e.announce(w, inc, EventUnstable, at); err != nil {
			return err
		}
		return e.releaseImpacts(w, inc, at)
	}
	inc.recoveryS, s.recoveredS = s.recoveredS, 0
	inc.back, s.passWhy = s.passWhy, ""
	return e.resolve(w, inc, at, Recovered)
}

// closeOnDemand ends key's failure because its On-demand host is off: its own incident closes as
// on_demand, naming who marked the host if that is why, and it leaves any incident it was listed in.
func (e *Engine) closeOnDemand(w *writer, key string, at time.Time) error {
	s := e.st(key)
	s.held, s.recoveredS = false, 0
	if inc := e.impactOf[key]; inc != nil {
		if err := e.impactLeft(w, inc, key, at, OnDemand); err != nil {
			return err
		}
	}
	inc := e.byRoot[key]
	if inc == nil {
		return e.settleWaiting(w, at)
	}
	if err := e.resolveBy(w, inc, at, OnDemand, e.onDemandActor(e.offDemandHost(key, at), at)); err != nil {
		return err
	}
	return e.settleWaiting(w, at)
}

// resolve closes inc and re-evaluates every object it was holding.
func (e *Engine) resolve(w *writer, inc *incident, at time.Time, resolution string) error {
	return e.resolveBy(w, inc, at, resolution, "")
}

// resolveBy is resolve with the name of the person whose action closes inc, for its closing line.
func (e *Engine) resolveBy(w *writer, inc *incident, at time.Time, resolution, by string) error {
	if resolution == Recovered && e.nodes[inc.root].Occurrence {
		resolution = Noted // something that happened does not come back to normal (spec 099)
	}
	if at.Before(inc.openedAt) {
		at = inc.openedAt // a reading that began before the tick opened it, and ended after
	}
	delete(e.open, inc.id)
	if e.byRoot[inc.root] == inc {
		delete(e.byRoot, inc.root)
	}
	if err := w.resolve(inc, at, resolution, 0); err != nil {
		return err
	}
	detail := map[string]any{"resolution": resolution}
	if inc.recoveryS > 0 {
		detail["recovery_s"] = inc.recoveryS // closed after this many seconds of passing (spec 014)
	}
	if by != "" {
		detail["by"] = by
	}
	if inc.back != "" && resolution == Recovered {
		detail["back"] = inc.back // what came back, with its value (spec 099)
	}
	if inc.removedHost != "" && resolution == Removed {
		detail["removed_host"] = inc.removedHost // closed because its host was removed (spec 099)
	}
	if err := w.event(inc, at, "resolved", by, detail); err != nil {
		return err
	}
	snap := e.snapshot(inc)
	snap.EndBy, snap.EndRecoveryS = by, inc.recoveryS
	if resolution == Removed {
		snap.EndRemovedHost = inc.removedHost
	}
	if resolution == Recovered {
		snap.EndBack = inc.back
	}
	snap.ResolvedAt, snap.Resolution = &at, &resolution
	inc.state = "resolved"
	// An informative record's closing is said nowhere but on its page (spec 101, FR-016): what
	// happened was said once, when it happened.
	if inc.notified && !inc.maintenance && inc.severity != inventory.Info && resolution != Noted {
		if err := w.event(inc, at, "notified", "", map[string]any{"event": EventResolved}); err != nil {
			return err
		}
		if host := e.closedWithHost(inc, resolution); host != "" {
			w.closeTogether(resolution+"|"+host+"|"+by, snap)
		} else if err := w.enqueue(EventResolved, snap); err != nil {
			return err
		}
	}
	return e.releaseImpacts(w, inc, at)
}

// Peer names an incident in another's message.
type Peer struct {
	Root     string `json:"root"`
	RootName string `json:"root_name"`
}

// closedWithHost is the host whose event closes inc along with everything else open on it: it
// switched off while On demand, was disabled or was removed. "" for any other closing.
func (e *Engine) closedWithHost(inc *incident, resolution string) string {
	switch resolution {
	case Removed:
		return inc.removedHost
	case OnDemand, Disabled:
		if h, ok := strings.CutPrefix(inc.root, "host:"); ok {
			return h
		}
		return e.nodes[inc.root].Host
	}
	return ""
}

// releaseImpacts lets every object held by inc open or join another incident if it is still
// failing (FR-013). Their last results are from the outage, so each must fail for its
// confirmation time again before it counts: a guest still booting when its node is back is not
// yet a problem of its own.
func (e *Engine) releaseImpacts(w *writer, inc *incident, at time.Time) error {
	listed := make(map[string]bool, len(inc.impacts))
	for key, imp := range inc.impacts {
		listed[key] = true
		if e.impactOf[key] == inc {
			delete(e.impactOf, key)
		}
		if imp.RecoveredAt == nil {
			if err := w.impactRecovered(inc, key, at); err != nil {
				return err
			}
		}
		delete(inc.impacts, key)
	}
	for _, key := range e.sortedKeys() {
		s := e.state[key]
		if !s.failing || !s.confirmed || s.recovering || e.byRoot[key] != nil || e.impactOf[key] != nil {
			continue
		}
		switch {
		case e.descendsFrom(key, inc.root):
			// Released by the network's return, nothing has to start: the time of before (spec 019).
			s.held, s.waiting, s.confirmed, s.since, s.released = false, false, false, at, true
			s.returning = !slices.Contains(e.nodes[key].Vantage, inc.root)
		case listed[key] || s.held && !slices.ContainsFunc(e.ancestors(key), func(a string) bool { return e.byRoot[a] != nil && e.failingNow(a) }):
			// Listed or held by inc, but it no longer depends on its root (removed, or the dependency
			// taken away): its failure is its own, decided again at its next result (#640).
			s.held, s.waiting, s.confirmed = false, false, false
		}
	}
	e.releaseStarting(inc.root, at)
	return nil
}

// releaseStarting gives every object that depends on key and is failing, not confirmed yet and
// without an incident, the return time from at: key passes again, and they may be starting (spec
// 116, FR-001, #642). A probe whose path to the network came back has nothing to start and counts
// as before (FR-004); a failure older than ReturnMax is not given time again.
func (e *Engine) releaseStarting(key string, at time.Time) {
	for k, s := range e.state {
		if !s.failing || s.confirmed || e.byRoot[k] != nil || e.impactOf[k] != nil || at.Sub(s.began) >= ReturnMax ||
			slices.Contains(e.nodes[k].Vantage, key) || !e.descendsFrom(k, key) {
			continue
		}
		s.since, s.released, s.returning = at, true, true
	}
}

// ReturnTime is how long an object has to come back after what it depends on came back, before its
// failure counts (FR-013, #470): a guest starts after its node answers, and its services after it.
// On 21 December 2026 the guests of a restarted node answered 10 to 40 s after it and their
// services 35 to 70 s after; three minutes is that with room for a slow one.
// shortcut: one time for every kind of object, make it a setting when someone needs another.
const ReturnTime = 3 * time.Minute

// ReturnMax is how old a failure may be and still be given time because something it depends on came
// back: a parent that keeps failing for a moment and returning must not postpone for ever the
// incident of a dependent that never comes back.
const ReturnMax = 15 * time.Minute

// confirmAfter is how long s must fail before it counts: its node's confirmation time; when the
// failure outlived what it depends on, the node's release time if longer, and the return time when
// it may be starting.
func confirmAfter(n inventory.Node, s *objState) time.Duration {
	d := time.Duration(n.ConfirmS) * time.Second
	if s.released {
		d = max(d, time.Duration(n.ReleaseS)*time.Second)
		if s.returning {
			d = max(d, ReturnTime)
		}
	}
	return d
}

// recoverAfter is how long s must pass before its failure ends: its node's recovery time.
func recoverAfter(n inventory.Node) time.Duration { return time.Duration(n.RecoverS) * time.Second }

func (e *Engine) descendsFrom(key, root string) bool { return slices.Contains(e.ancestors(key), root) }

// merge folds other into into: its root and impacts become impacted (research R6, rule 3).
func (e *Engine) merge(w *writer, other, into *incident, at time.Time) error {
	delete(e.open, other.id)
	delete(e.byRoot, other.root)
	if err := w.resolve(other, at, Merged, into.id); err != nil {
		return err
	}
	if err := w.event(other, at, "merged", "", map[string]any{"into": into.id}); err != nil {
		return err
	}
	if other.notified && !other.maintenance {
		snap := e.snapshot(other)
		m := Merged
		snap.ResolvedAt, snap.Resolution, snap.MergedInto = &at, &m, &into.id
		if err := w.enqueue(EventMerged, snap); err != nil {
			return err
		}
	}
	if err := e.addImpact(w, into, other.root, other.rootName, other.openedAt); err != nil {
		return err
	}
	for key, imp := range other.impacts {
		delete(e.impactOf, key)
		if imp.RecoveredAt == nil {
			if err := e.addImpact(w, into, key, imp.Name, imp.Since); err != nil {
				return err
			}
		}
	}
	return nil
}

// impacted adds key to inc as impacted.
func (e *Engine) impacted(w *writer, inc *incident, key string, at time.Time) error {
	return e.addImpact(w, inc, key, e.nodes[key].Name, at)
}

func (e *Engine) addImpact(w *writer, inc *incident, key, name string, since time.Time) error {
	if imp := inc.impacts[key]; imp != nil {
		if imp.RecoveredAt == nil {
			return nil
		}
		imp.RecoveredAt = nil
	} else {
		inc.impacts[key] = &Impact{Object: key, Name: name, Since: since}
	}
	e.impactOf[key] = inc
	if err := w.impact(inc, inc.impacts[key]); err != nil {
		return err
	}
	return w.event(inc, since, "impacted", "", map[string]any{"object": key})
}

func (e *Engine) impactRecovered(w *writer, inc *incident, key string, at time.Time) error {
	return e.impactLeft(w, inc, key, at, "")
}

// impactLeft records key leaving inc; reason says why when it did not come back ("on_demand": its
// machine is off on purpose, spec 099), for its line on the incident's timeline.
func (e *Engine) impactLeft(w *writer, inc *incident, key string, at time.Time, reason string) error {
	imp := inc.impacts[key]
	if imp == nil || imp.RecoveredAt != nil {
		return nil
	}
	imp.RecoveredAt = &at
	if err := w.impactRecovered(inc, key, at); err != nil {
		return err
	}
	detail := map[string]any{"object": key}
	if reason != "" {
		detail["reason"] = reason
	}
	return w.event(inc, at, "impact_recovered", "", detail)
}

// blip counts a short failure of key and fails its micro-outages object at the threshold.
func (e *Engine) blip(w *writer, key string, at time.Time) error {
	s := e.st(key)
	cut := at.Add(-e.settings.BlipWindow)
	s.blips = append(slices.DeleteFunc(s.blips, func(t time.Time) bool { return !t.After(cut) }), at)
	if len(s.blips) < e.settings.BlipCount {
		return nil
	}
	bk := BlipKey(key)
	bs := e.st(bk)
	bs.reason = fmt.Sprintf("@blips|%d|%d", len(s.blips), int(e.settings.BlipWindow.Seconds()))
	if bs.failing {
		if inc := e.byRoot[bk]; inc != nil && inc.reason != bs.reason {
			inc.reason = bs.reason
			return w.update(inc)
		}
		return nil
	}
	bs.failing, bs.since, bs.confirmed = true, at, true
	return e.confirm(w, bk, at)
}

// Acknowledge records that by took incident id ("I'm on it"). It stops reminders; the
// resolution is still notified. Acknowledging twice changes nothing.
func (e *Engine) Acknowledge(ctx context.Context, id int64, by string) (Snapshot, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	inc := e.open[id]
	if inc == nil {
		return Snapshot{}, ErrNotOpen
	}
	if inc.ackBy != "" {
		return e.snapshot(inc), nil
	}
	now := e.clock.Now()
	err := e.write(ctx, func(w *writer) error {
		inc.ackBy, inc.ackAt = by, now
		if err := w.update(inc); err != nil {
			return err
		}
		if err := w.event(inc, now, "acknowledged", by, nil); err != nil {
			return err
		}
		return e.announce(w, inc, EventAcknowledged, now)
	})
	if err != nil {
		return Snapshot{}, err // inc is stale: the engine read the incidents back from the database
	}
	return e.snapshot(inc), nil
}

// readingGrace is how long past its confirmation time a failure waits for a reading before the tick
// confirms it alone. What is read every minute and confirms in a minute has its next reading on its
// way at that very moment: the tick opened incidents that the reading, 15 to 95 ms later, closed (#468).
// shortcut: a reading slower than this still loses, when that is seen use each object's own interval.
const readingGrace = 5 * time.Second

// Tick runs everything driven by time: confirmations of objects that stopped reporting,
// reminders, the end of maintenance, the end of instability and of micro-outages.
func (e *Engine) Tick(ctx context.Context) {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.clock.Now()
	err := e.write(ctx, func(w *writer) error {
		for _, key := range e.sortedKeys() {
			s := e.state[key]
			n, ok := e.nodes[key]
			if ok && s.failing && !s.confirmed && now.Sub(s.since) >= confirmAfter(n, s)+readingGrace {
				s.confirmed = true
				if err := e.confirm(w, key, now); err != nil {
					return err
				}
			}
			// A recovery window that ran out with no failing result ends the failure.
			if ok && s.recovering && now.Sub(s.passSince) >= recoverAfter(n) {
				s.failing, s.confirmed, s.waiting, s.released, s.recovering = false, false, false, false, false
				s.recoveredS = n.RecoverS
				if err := e.recover(w, key, now); err != nil {
					return err
				}
			}
			if s.folded {
				if err := e.unfold(w, key, now); err != nil {
					return err
				}
			}
			// Micro-outages end after a quiet window.
			if base, isBlip := strings.CutSuffix(key, "/blips"); isBlip && s.failing {
				bs := e.st(base)
				if len(bs.blips) == 0 || now.Sub(bs.blips[len(bs.blips)-1]) >= e.settings.BlipWindow {
					s.failing, s.confirmed = false, false
					if err := e.recover(w, key, now); err != nil {
						return err
					}
				}
			}
		}
		if err := e.openDeferred(w, now); err != nil {
			return err
		}
		if err := e.decide(w, now); err != nil {
			return err
		}
		if err := e.closeOffDemand(w, now); err != nil {
			return err
		}
		for _, inc := range e.openByAge() {
			if err := e.tickIncident(w, inc, now); err != nil {
				return err
			}
		}
		if err := e.tickSettling(w, now); err != nil {
			return err
		}
		if err := e.tickLeaving(w, now); err != nil {
			return err
		}
		return e.settleWaiting(w, now)
	})
	if err != nil {
		e.log.Error("incident engine tick", "err", err)
	}
}

// openDeferred opens the incidents of failures confirmed in maintenance whose maintenance is over
// and that are still failing, as ordinary incidents opened now (spec 032). What depends on
// another goes after it, so the failing dependent joins its parent's incident instead of
// announcing one of its own first.
func (e *Engine) openDeferred(w *writer, now time.Time) error {
	var due []string
	for key, s := range e.state {
		if !s.deferred {
			continue
		}
		if _, ok := e.nodes[key]; !ok || !s.failing || !s.confirmed || e.byRoot[key] != nil || e.impactOf[key] != nil {
			s.deferred, s.offHeld = false, false
			continue
		}
		if s.offHeld {
			if e.offDemandHost(key, now) != "" || (e.onDemandUnknown(key, now) && now.Sub(s.heldAt) < undecidedFor) {
				continue
			}
			// The machine is on (or its state stayed unknown for too long): the held failure counts
			// again from now, as one released by a closing parent, so an agent reconnecting while the
			// machine boots opens nothing.
			s.waited = e.onDemandUnknown(key, now)
			s.deferred, s.offHeld, s.confirmed, s.since, s.released, s.returning = false, false, false, now, true, true
			continue
		}
		if s.recovering || e.inMaintenance(key, now) {
			continue
		}
		due = append(due, key)
	}
	sort.Slice(due, func(i, j int) bool {
		ai, aj := len(e.ancestors(due[i])), len(e.ancestors(due[j]))
		if ai != aj {
			return ai < aj
		}
		return due[i] < due[j]
	})
	for _, key := range due {
		s := e.state[key]
		if !s.deferred || e.byRoot[key] != nil || e.impactOf[key] != nil {
			s.deferred = false
			continue
		}
		s.deferred = false
		if err := e.confirm(w, key, now); err != nil {
			return err
		}
	}
	return nil
}

func (e *Engine) tickIncident(w *writer, inc *incident, now time.Time) error {
	if e.open[inc.id] == nil {
		return nil // resolved earlier in this tick
	}
	inMaint := e.inMaintenance(inc.root, now)
	if inc.maintenance && inMaint {
		// Opened in maintenance by an older version: there is no such incident now. Close it; the
		// failure, if it outlasts the maintenance, opens an ordinary one then.
		if s := e.state[inc.root]; s != nil && s.failing && s.confirmed {
			s.deferred = true
		}
		return e.resolve(w, inc, now, InMaintenance)
	}
	if inc.maintenance && !inMaint {
		inc.maintenance = false
		if err := w.update(inc); err != nil {
			return err
		}
		if err := w.event(inc, now, "maintenance_ended", "", nil); err != nil {
			return err
		}
		kind := EventOpened
		if inc.state == "unstable" {
			kind = EventUnstable
		}
		inc.notified = false
		if err := e.announce(w, inc, kind, now); err != nil {
			return err
		}
	}
	if inc.state == "unstable" {
		// After a restart nothing is known of the root: decide only once it has reported, and count
		// the quiet time from the restart. Creating its state here would also make failingNow false
		// and release what the incident holds.
		s := e.state[inc.root]
		if s == nil || !s.seen {
			return nil
		}
		quietSince := s.lastChange
		if inc.restoredAt.After(quietSince) {
			quietSince = inc.restoredAt
		}
		if now.Sub(quietSince) >= e.settings.FlapQuiet && !s.recovering {
			s.changes = nil
			if s.failing {
				inc.state = "open"
				inc.lastReminder = now
				if err := w.update(inc); err != nil {
					return err
				}
				if err := w.event(inc, now, "still_down", "", nil); err != nil {
					return err
				}
				return e.announce(w, inc, EventStillDown, now)
			}
			return e.resolve(w, inc, now, Recovered)
		}
		return nil
	}
	interval := time.Duration(0)
	switch inc.severity {
	case inventory.Critical:
		interval = e.settings.RemindCritical
	case inventory.High:
		interval = e.settings.RemindHigh
	}
	if interval == 0 || !inc.notified || inc.ackBy != "" || inMaint || !e.nodes[inc.root].Reminders {
		return nil
	}
	last := inc.lastReminder
	if last.IsZero() {
		last = inc.openedAt
	}
	if now.Sub(last) < interval {
		return nil
	}
	inc.lastReminder = now
	if err := w.update(inc); err != nil {
		return err
	}
	if err := w.event(inc, now, "reminder", "", nil); err != nil {
		return err
	}
	return e.announce(w, inc, EventReminder, now)
}

// Run ticks every 5 s until ctx ends.
func (e *Engine) Run(ctx context.Context) {
	t := e.clock.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C():
			e.Tick(ctx)
			e.ticked.Store(e.clock.Now().UnixNano())
		}
	}
}

func (e *Engine) openByAge() []*incident {
	out := make([]*incident, 0, len(e.open))
	for _, inc := range e.open {
		out = append(out, inc)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].id < out[j].id })
	return out
}

func (e *Engine) snapshot(inc *incident) Snapshot {
	s := Snapshot{ID: inc.id, Root: inc.root, RootName: inc.rootName, Severity: inc.severity, State: inc.state,
		Reason: inc.reason, Maintenance: inc.maintenance, OpenedAt: inc.openedAt, Changes: inc.changes,
		Occurrence: e.nodes[inc.root].Occurrence}
	if inc.ackBy != "" {
		by, at := inc.ackBy, inc.ackAt
		s.AcknowledgedBy, s.AcknowledgedAt = &by, &at
	}
	for _, imp := range inc.impacts {
		if imp.RecoveredAt == nil {
			s.Impacted = append(s.Impacted, *imp)
		}
	}
	sort.Slice(s.Impacted, func(i, j int) bool {
		if !s.Impacted[i].Since.Equal(s.Impacted[j].Since) {
			return s.Impacted[i].Since.Before(s.Impacted[j].Since)
		}
		return s.Impacted[i].Name < s.Impacted[j].Name
	})
	s.ImpactedCount = len(s.Impacted)
	return s
}

// OpenOfHost returns the open incidents rooted at an object that belongs to host: what disabling
// the host would close (spec 020).
func (e *Engine) OpenOfHost(host string) []Snapshot {
	e.mu.Lock()
	defer e.mu.Unlock()
	var out []Snapshot
	for _, inc := range e.openByAge() {
		if e.nodes[inc.root].Host == host {
			out = append(out, e.snapshot(inc))
		}
	}
	return out
}

// Open returns the open incidents, for status and tests.
func (e *Engine) Open() []Snapshot {
	e.mu.Lock()
	defer e.mu.Unlock()
	var out []Snapshot
	for _, inc := range e.openByAge() {
		out = append(out, e.snapshot(inc))
	}
	return out
}

// Excused reports whether what key, or a machine it depends on, does at is expected and so not
// counted against it: a maintenance window, or an on-demand host that is off (#259). The check
// loop writes it as the maintenance label of the time it observed, so availability leaves that
// time out, as it leaves out a window.
//
// For an on-demand host, and what depends on it, a failure the engine has not confirmed yet is
// excused too. A reader that vouches for the machine for a few minutes after its last read (a
// normal shutdown) makes the host look "on" while the checks already fail, and a service check can
// run before its host's check has run again: those first failing runs are the machine going off,
// not an outage. A failure that lasts past the confirmation is not excused here, and is monitored.
func (e *Engine) Excused(key string, at time.Time) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.inMaintenance(key, at) {
		return true
	}
	onDemand := false
	for _, k := range append([]string{key}, e.ancestors(key)...) {
		if !e.nodes[k].OnDemand {
			continue
		}
		onDemand = true
		if s := e.state[k]; s != nil && e.offOnDemand(k, s.down, at) {
			return true
		}
	}
	if s := e.state[key]; onDemand && s != nil && s.failing && !s.confirmed {
		return true
	}
	return false
}
