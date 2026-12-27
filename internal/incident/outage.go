// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package incident

import (
	"strings"
	"time"
)

// Outages answers for the possible power cuts Epiak keeps (spec 119). Both methods are called with
// the engine locked: they must not block or call the engine.
type Outages interface {
	// Covers says whether host's last restart belongs to a recorded outage.
	Covers(host string, at time.Time) bool
	// Current is the outage that the settling going on closes; nil when there is none.
	Current() *OutageSummary
}

// OutageSummary is what the settling's summary says of an outage (spec 119, FR-014).
type OutageSummary struct {
	StartedAt time.Time `json:"started_at"`
	HostsBack int       `json:"hosts_back"`
	Machines  []string  `json:"machines"` // the ones apart from each other that came back
}

// SetOutages sets who keeps the outages. Call it before the engine is used.
func (e *Engine) SetOutages(o Outages) { e.outages = o }

// uncleanRestart says whether key stands for a machine that restarted without a clean shutdown, by
// its limit's coded name ("@linux_reboot_unclean|web1").
func (e *Engine) uncleanRestart(key string) bool {
	n := e.nodes[key]
	if !n.Occurrence || !strings.HasPrefix(n.Name, "@") {
		return false
	}
	code, _, _ := strings.Cut(n.Name, "|")
	return strings.HasSuffix(code, "_reboot_unclean")
}

// fold leaves key's restart to the outage it belongs to, when there is one.
func (e *Engine) fold(key string, at time.Time) bool {
	if e.outages == nil || !e.uncleanRestart(key) || !e.outages.Covers(e.nodes[key].Host, at) {
		return false
	}
	s := e.st(key)
	s.folded, s.settleHeld, s.waiting = true, false, false
	return true
}

// unfold opens what an outage no longer covers: the machine restarted again after it (FR-008).
func (e *Engine) unfold(w *writer, key string, at time.Time) error {
	s := e.st(key)
	if !s.failing {
		s.folded = false
		return nil
	}
	if e.outages.Covers(e.nodes[key].Host, at) {
		return nil
	}
	s.folded, s.since = false, at
	return e.confirm(w, key, at)
}

// restarts lists the restarts without a clean shutdown that opened nothing, held by the settling or
// left to an outage, as the incidents they would be: the settling's messages count them.
func (e *Engine) restarts() []Snapshot {
	var out []Snapshot
	for _, key := range e.sortedKeys() {
		if s := e.state[key]; s.failing && (s.folded || s.settleHeld) && e.uncleanRestart(key) {
			n := e.nodes[key]
			out = append(out, Snapshot{Root: key, RootName: n.Name, Severity: n.Severity, State: "open", Reason: s.reason, OpenedAt: s.since})
		}
	}
	return out
}
