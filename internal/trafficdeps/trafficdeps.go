// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package trafficdeps turns the outbound connections agents report into suggested dependencies
// between hosts (spec 064). It only suggests: adding a dependency is the maintainer's click, made
// through the same host change as an edit. The agent reports; the server decides (ADR-0008).
package trafficdeps

import (
	"context"
	"database/sql"
	"net/netip"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/inventory"
)

// Memory is how long a reported pair is remembered; maxPerHost bounds what one host can hold.
const (
	Memory     = 24 * time.Hour
	maxPerHost = 1000
)

// Suggestion is one host this host was seen talking to.
type Suggestion struct {
	Target      string `json:"target"`
	Ports       []int  `json:"ports"`       // busiest first
	Connections int    `json:"connections"` // most seen at once, summed over the ports
}

type pair struct {
	addr netip.Addr
	port int
}

type seen struct {
	max int
	at  time.Time
}

// Service holds the observations and the dismissals.
type Service struct {
	DB        *db.DB
	Inventory *inventory.Store
	Clock     clock.Clock
	// Own names Epiak's own host and the ports its agents reach it on; nil knows neither. A host
	// talking to those ports there is its agent reporting, not a dependency (#409), even where the
	// address the agent reached is not the one Epiak sees (a published container port).
	Own func(ctx context.Context) (host string, ports []int)

	mu  sync.Mutex
	obs map[string]map[pair]seen // host -> pair -> what was seen
}

// Observe takes a host's report. Entries that are not an address, or have no valid port or count,
// are dropped.
func (s *Service) Observe(host string, conns []agentproto.Connection) {
	now := s.Clock.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.obs == nil {
		s.obs = map[string]map[pair]seen{}
	}
	m := s.obs[host]
	if m == nil {
		m = map[pair]seen{}
		s.obs[host] = m
	}
	purged := false
	for i, c := range conns {
		if i >= 2*agentproto.MaxConnections {
			break
		}
		a, err := netip.ParseAddr(c.Remote)
		if err != nil || c.Port < 1 || c.Port > 65535 || c.Max < 1 {
			continue
		}
		p := pair{a.Unmap(), c.Port}
		if _, known := m[p]; !known && len(m) >= maxPerHost {
			if !purged { // a full host forgets what it has not seen for Memory, or it would never learn again
				purged = true
				for q, o := range m {
					if o.at.Before(now.Add(-Memory)) {
						delete(m, q)
					}
				}
			}
			if len(m) >= maxPerHost {
				continue
			}
		}
		m[p] = seen{max: c.Max, at: now}
	}
}

// Suggestions lists, for host, the hosts it talks to that it does not depend on, that do not
// depend on it, and that were not dismissed; the most connections first.
func (s *Service) Suggestions(ctx context.Context, host string) ([]Suggestion, error) {
	cutoff := s.Clock.Now().Add(-Memory)
	s.mu.Lock()
	var got map[pair]seen
	if m := s.obs[host]; m != nil {
		got = make(map[pair]seen, len(m))
		for p, o := range m {
			if o.at.Before(cutoff) {
				delete(m, p)
				continue
			}
			got[p] = o
		}
	}
	s.mu.Unlock()
	if len(got) == 0 {
		return []Suggestion{}, nil
	}
	hosts, err := s.Inventory.ListHosts(ctx)
	if err != nil {
		return nil, err
	}
	byAddr := map[netip.Addr]string{}
	ambiguous := map[netip.Addr]bool{}
	deps := map[string][]string{}
	var self inventory.Host
	for _, h := range hosts {
		deps[h.Name] = h.DependsOn
		if h.Name == host {
			self = h
		}
		a, err := netip.ParseAddr(h.Address)
		if err != nil {
			continue
		}
		a = a.Unmap()
		if _, dup := byAddr[a]; dup {
			ambiguous[a] = true
		}
		byAddr[a] = h.Name
	}
	dismissed, err := s.dismissed(ctx, host)
	if err != nil {
		return nil, err
	}
	ownHost, ownPorts := "", []int(nil)
	if s.Own != nil {
		ownHost, ownPorts = s.Own(ctx)
	}
	skip := map[string]bool{host: true}
	for _, d := range self.DependsOn {
		skip[d] = true
	}
	byTarget := map[string]map[int]int{}
	for p, o := range got {
		t, ok := byAddr[p.addr]
		if !ok || ambiguous[p.addr] || skip[t] || dismissed[t] || reaches(deps, t, host) {
			continue
		}
		if t == ownHost && slices.Contains(ownPorts, p.port) {
			continue
		}
		if byTarget[t] == nil {
			byTarget[t] = map[int]int{}
		}
		byTarget[t][p.port] += o.max
	}
	out := make([]Suggestion, 0, len(byTarget))
	for t, ports := range byTarget {
		sg := Suggestion{Target: t}
		for port, n := range ports {
			sg.Ports = append(sg.Ports, port)
			sg.Connections += n
		}
		sort.Slice(sg.Ports, func(i, j int) bool {
			if ports[sg.Ports[i]] != ports[sg.Ports[j]] {
				return ports[sg.Ports[i]] > ports[sg.Ports[j]]
			}
			return sg.Ports[i] < sg.Ports[j]
		})
		out = append(out, sg)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Connections != out[j].Connections {
			return out[i].Connections > out[j].Connections
		}
		return out[i].Target < out[j].Target
	})
	return out, nil
}

// reaches says whether from depends on to, directly or through others: adding the opposite edge
// would make a cycle.
func reaches(deps map[string][]string, from, to string) bool {
	seen := map[string]bool{}
	stack := []string{from}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if n == to {
			return true
		}
		if seen[n] {
			continue
		}
		seen[n] = true
		stack = append(stack, deps[n]...)
	}
	return false
}

// dismissed is the names of the targets host has dismissed.
func (s *Service) dismissed(ctx context.Context, host string) (map[string]bool, error) {
	rows, err := s.DB.Read().QueryContext(ctx, `SELECT t.name FROM traffic_dep_dismissals d
		JOIN hosts h ON h.id = d.host_id JOIN hosts t ON t.id = d.target_id WHERE h.name = ?`, host)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]bool{}
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		out[n] = true
	}
	return out, rows.Err()
}

// Dismiss hides the pair host -> target from now on. Unknown hosts store nothing; the caller
// checks them.
func (s *Service) Dismiss(ctx context.Context, host, target string) error {
	return s.DB.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO traffic_dep_dismissals (host_id, target_id, dismissed_at)
			SELECT h.id, t.id, ? FROM hosts h, hosts t WHERE h.name = ? AND t.name = ?
			ON CONFLICT (host_id, target_id) DO NOTHING`, db.FormatTime(s.Clock.Now()), host, target)
		return err
	})
}
