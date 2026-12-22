// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package checks

import (
	"context"

	"github.com/rbferreira/epiak/internal/inventory"
)

// landingRuns is how many connected runs in a row must reach the same address before it is the
// check's landing, and before another address replaces it (spec 116, FR-030).
const landingRuns = 3

// landing keeps the address of the last connected runs of a check and the one they settled on.
type landing struct {
	recent []string // the last landingRuns addresses, oldest first
	addr   string   // the settled address; "" until three runs in a row agree
}

// observe takes the address of one connected run. It returns whether the landing changed: it was
// set, or three runs in a row now agree on another address than the one kept.
func (t *landing) observe(remote string) bool {
	t.recent = append(t.recent, remote)
	if len(t.recent) > landingRuns {
		t.recent = t.recent[len(t.recent)-landingRuns:]
	}
	if len(t.recent) < landingRuns {
		return false
	}
	for _, a := range t.recent {
		if a != remote {
			return false
		}
	}
	if t.addr == remote {
		return false
	}
	t.addr = remote
	return true
}

// landsAnywhere is whether a check of this kind, run by the server, reports where it connected.
func landsAnywhere(c inventory.Resolved) bool {
	if c.IsHostCheck {
		return false // a host's own check is the host: it has no other to land on
	}
	switch c.Type {
	case inventory.TypeTCP, inventory.TypeHTTP, inventory.TypeTLS:
		return true
	}
	return false
}

// LandingStore keeps where each check lands across a restart of the server (#649): the inventory.
type LandingStore interface {
	Landings(ctx context.Context) (map[int64]string, error)
	SetLanding(ctx context.Context, id int64, addr string) error // "": forgotten
}

// SetLandingStore sets where landings are kept across a restart; without one they live in memory
// only. Call it before Start.
func (s *Scheduler) SetLandingStore(st LandingStore) { s.landingStore = st }

// SetLandingChanged sets what is called when some check's landing is set, changes or is dropped.
// It is called with no lock held but may run inside a reload, so it must not block or reload.
// Call it before Start.
func (s *Scheduler) SetLandingChanged(f func()) { s.landingChanged = f }

// Landings returns, by check id, the address each check lands on: the one its last connected runs
// from the server agreed on (spec 116, FR-030). It is a copy.
func (s *Scheduler) Landings() map[int64]string {
	s.mu.Lock()
	loops := make(map[int64]*loop, len(s.loops))
	for id, l := range s.loops {
		loops[id] = l
	}
	s.mu.Unlock()
	out := map[int64]string{}
	for id, l := range loops {
		l.mu.Lock()
		if l.land.addr != "" {
			out[id] = l.land.addr
		}
		l.mu.Unlock()
	}
	return out
}

// noteLanding takes the address a run of this check connected to; a new landing is kept in the
// landing store, so a restart of the server does not forget it (#649).
func (l *loop) noteLanding(ctx context.Context, remote string) {
	if remote == "" || !landsAnywhere(l.c) {
		return
	}
	l.mu.Lock()
	changed := l.land.observe(remote)
	addr := l.land.addr
	l.mu.Unlock()
	if !changed {
		return
	}
	if st := l.s.landingStore; st != nil {
		if err := st.SetLanding(context.WithoutCancel(ctx), l.c.ID, addr); err != nil {
			l.s.log.Error("keeping where a check lands failed", "check", l.c.DisplayName(), "err", err)
		}
	}
	if l.s.landingChanged != nil {
		l.s.landingChanged()
	}
}
