// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentsrv

import (
	"context"
	"fmt"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
	"github.com/rbferreira/epiak/internal/inventory"
)

// Key is the incident engine's key of a host's agent (research R11).
func Key(host string) string { return "agent:" + host }

// Nodes describes each enrolled agent for the incident engine: a child of its host, so a host
// that is down covers its silent agent instead of adding a second incident (FR-011). The silence
// itself is the confirmation, so the node confirms at once; once its host's incident ends, it gets
// the same silence again before it counts, so an agent still reconnecting is not an incident.
func (s *Service) Nodes(ctx context.Context) ([]inventory.Node, error) {
	hosts, err := s.enrolled(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]inventory.Node, 0, len(hosts))
	for _, h := range hosts {
		out = append(out, Node(h))
	}
	return out, nil
}

// Node is the engine object of host's agent.
func Node(host string) inventory.Node {
	return inventory.Node{Key: Key(host), Name: host, Parents: []string{"host:" + host},
		Host: host, Severity: inventory.High, Flapping: true, Reminders: true, ReleaseS: int64(agentproto.LivenessTimeout / time.Second)}
}

func (s *Service) enrolled(ctx context.Context) ([]string, error) {
	rows, err := s.cfg.DB.Read().QueryContext(ctx, `SELECT h.name FROM agents a JOIN hosts h ON h.id = a.host_id ORDER BY h.name`)
	if err != nil {
		return nil, fmt.Errorf("agentsrv: agents: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var h string
		if err := rows.Scan(&h); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// livenessEvery is how often silence is looked for: an agent that stops is reported between 60 and
// 65 seconds later, within the 90 s of SC-004 with the notification.
const livenessEvery = 5 * time.Second

// reportIfCurrent reports host's state to the engine unless a contact has changed it since it was
// decided: reports are made one at a time, and each only while reported still says what it says, so
// the engine's last word is always the service's.
func (s *Service) reportIfCurrent(host string, failing bool, reason string, at time.Time) {
	s.repMu.Lock()
	defer s.repMu.Unlock()
	s.mu.Lock()
	v, known := s.reported[host]
	current := known && v == failing // a host renamed or gone meanwhile is reported by no one
	s.mu.Unlock()
	if current {
		s.cfg.Report(Key(host), failing, reason, at)
	}
}

// checkLiveness reports to the engine each agent whose state changed: failing after
// LivenessTimeout without a heartbeat or a write, recovered at the next contact. An agent the
// server has not heard from since it started counts from the start, and is not reported before
// its minute has passed: nothing is known of it, and a pass would close its open incident (#641).
func (s *Service) checkLiveness(ctx context.Context) {
	if s.cfg.Report == nil {
		return
	}
	hosts, err := s.enrolled(ctx)
	if err != nil {
		s.cfg.Log.ErrorContext(ctx, "checking agent liveness failed", "err", err)
		return
	}
	now := s.cfg.Clock.Now()
	type change struct {
		host    string
		failing bool
		since   time.Time
	}
	var changes []change
	s.mu.Lock()
	for _, h := range hosts {
		last := s.started
		l := s.contact[h]
		if l != nil && l.lastSeen.After(last) {
			last = l.lastSeen
		}
		failing := now.Sub(last) >= agentproto.LivenessTimeout
		prev, ok := s.reported[h]
		if !ok && !failing && l == nil {
			continue
		}
		if !ok || prev != failing {
			s.reported[h] = failing
			changes = append(changes, change{h, failing, last})
		}
	}
	s.mu.Unlock()
	for _, c := range changes {
		reason := ""
		at := now
		if c.failing {
			reason = "@agent_silent"
			at = c.since.Add(agentproto.LivenessTimeout)
		}
		s.reportIfCurrent(c.host, c.failing, reason, at)
	}
}
