// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package inventory

import (
	"context"
	"fmt"
	"slices"
	"strings"
)

// Node is one monitored object as the incident engine sees it (research R2, R3). Other packages
// (collection targets, thresholds, Epiak itself) describe their objects with it too.
type Node struct {
	Key     string
	Name    string
	Parents []string // keys of the objects it depends on

	Severity string
	ConfirmS int64 // how long a failure lasts before it counts; 0 counts at once
	RecoverS int64 // how long a recovery must hold before the incident closes; 0 closes at once
	// ReleaseS is how long a failure that outlived its parent's incident must last again, counted
	// from the parent's recovery, when longer than ConfirmS. An agent confirms at once because a
	// minute of silence is its confirmation, but a minute counted during its host's outage says
	// nothing about it once the host is back: it gets the minute again (FR-013).
	ReleaseS     int64
	Flapping     bool
	MicroOutages bool
	Reminders    bool
	// Quiet nodes stay silent while a parent's incident is open, without being listed as impacted
	// (clarification of 2026-10-14: targets and thresholds measure the host, not a service).
	Quiet bool
	// Probe marks an object decided by a probe Epiak runs itself from the server: it reaches its
	// target over Epiak's own path to the network (spec 019).
	Probe bool
	// Vantage lists the keys of the objects that are Epiak's own path to the network and that this
	// object depends on only because it is probed from there (WithVantage). They are also in
	// Parents; the engine additionally makes this object's own incident wait for their verdict.
	Vantage []string
	// Host is the host the object belongs to (a host's own object, its checks, its agent, the
	// targets and threshold series of its metrics); empty for an object that belongs to none.
	// Disabled is set on a host's own object (spec 020): the engine treats every object that
	// belongs to a disabled host as not monitored.
	Host     string
	Disabled bool
	// OnDemand is set on the object of a host that is on demand (spec 020): it is off when it does
	// not answer, unless a reader has just seen it running.
	OnDemand bool
	// Occurrence marks an object that stands for something that happened rather than a state, a
	// package threshold kept open for a window (spec 099): its incident ends as "noted", never as
	// "recovered".
	Occurrence bool
}

// NoticeKey is the key of a TLS check's expiry-notice object.
func NoticeKey(checkKey string) string { return checkKey + "/notice" }

// Nodes returns every host and check as nodes. A host is reported by its host check, which has
// no node of its own; a host without one never fails but can still be a parent.
func (s *Store) Nodes(ctx context.Context) ([]Node, error) {
	hosts, err := s.ListHosts(ctx)
	if err != nil {
		return nil, err
	}
	checks, err := s.listChecks(ctx, "", false)
	if err != nil {
		return nil, err
	}
	hostChecks := map[string]Resolved{}
	for _, c := range checks {
		if c.IsHostCheck {
			hostChecks[c.Host] = c
		}
	}
	// deps turns the references of a depends_on into node keys (spec 051): a bare name is a host,
	// the reference of a check is the key its results are reported under (a host's own check is
	// its host), and a target's is its key.
	reported := make(map[string]string, len(checks))
	for _, c := range checks {
		reported[c.Key()] = c.ReportKey()
	}
	deps := func(refs []string) []string {
		out := make([]string, 0, len(refs))
		for _, r := range refs {
			switch {
			case strings.HasPrefix(r, CheckRefPrefix):
				if k, ok := reported[r]; ok {
					out = append(out, k)
				}
			case strings.HasPrefix(r, TargetRefPrefix):
				out = append(out, r)
			default:
				out = append(out, "host:"+r)
			}
		}
		return out
	}
	var out []Node
	for _, h := range hosts {
		n := Node{Key: h.Key(), Name: h.Name, Parents: deps(h.DependsOn), Severity: Critical, Host: h.Name, Disabled: h.Disabled,
			OnDemand: h.StoppedNormal}
		if c, ok := hostChecks[h.Name]; ok {
			n.Severity, n.ConfirmS, n.RecoverS = c.Severity, c.ConfirmS, c.RecoverS
			n.Flapping, n.MicroOutages, n.Reminders = c.Flapping, c.MicroOutages, c.Reminders
			n.Probe = c.Type != TypeLocal && c.FromServer() // spec 092: a run from an agent is not over Epiak's path
		} else if h.Proxmox != nil || h.Coolify != nil || h.Plugin != nil {
			// Its state comes from the cluster's or the instance's reader: a dead API is the
			// reader's incident, not one per guest (spec 005, data-model.md; spec 012).
			if h.Proxmox != nil {
				n.Parents = append(n.Parents, "proxmox:"+h.Proxmox.Cluster)
			}
			if h.Coolify != nil {
				n.Parents = append(n.Parents, "coolify:"+h.Coolify.Instance)
				n.ConfirmS = DefaultConfirmS // a deploy restarts a resource: not an incident at once
			}
			if h.Plugin != nil {
				n.Parents = append(n.Parents, "plugin:"+h.Plugin.Plugin)
			}
			n.Flapping, n.Reminders = true, true
		}
		out = append(out, n)
	}
	for _, c := range checks {
		if c.IsHostCheck || !c.Enabled {
			continue
		}
		parents := deps(c.DependsOn)
		if c.Host != "" {
			// A check of a host is impacted by its host, and by what it depends on besides.
			parents = append([]string{"host:" + c.Host}, slices.DeleteFunc(parents, func(k string) bool { return k == "host:"+c.Host })...)
		}
		n := Node{Key: c.Key(), Name: c.DisplayName(), Parents: parents, Severity: c.Severity, ConfirmS: c.ConfirmS, RecoverS: c.RecoverS,
			Flapping: c.Flapping, MicroOutages: c.MicroOutages, Reminders: c.Reminders, Probe: c.Type != TypeLocal && c.FromServer(), Host: c.Host}
		out = append(out, n)
		if c.Type == TypeTLS {
			out = append(out, Node{Key: NoticeKey(c.Key()), Name: c.DisplayName(), Parents: parents, Severity: Info, Probe: c.FromServer(), Host: c.Host})
		}
	}
	return out, nil
}

// WithVantage makes every object decided by a server-side probe depend on the hosts that are
// Epiak's own path to the network (spec 019): while one of them fails, what the probes report is
// held under its incident instead of opening incidents of its own. Names that are no host are
// ignored. An object is left alone when it is itself one of those hosts, when it already depends
// on one (a check of the gateway is the gateway's), and when one depends on it (that makes it
// nearer to Epiak than the path, and would be a cycle).
func WithVantage(nodes []Node, hosts []string) []Node {
	known := make(map[string]bool, len(nodes))
	for _, n := range nodes {
		known[n.Key] = true
	}
	var vantage []string
	for _, h := range hosts {
		if k := "host:" + h; known[k] && !slices.Contains(vantage, k) {
			vantage = append(vantage, k)
		}
	}
	if len(vantage) == 0 {
		return nodes
	}
	reach := reacher(nodes)
	reachOf := map[string]map[string]bool{}
	for _, v := range vantage {
		reachOf[v] = reach(v)
	}
	for i := range nodes {
		n := &nodes[i]
		if !n.Probe || slices.Contains(vantage, n.Key) {
			continue
		}
		own := reach(n.Key)
		if slices.ContainsFunc(vantage, func(v string) bool { return own[v] || reachOf[v][n.Key] }) {
			continue // below a vantage host already, or what one depends on: nearer to Epiak
		}
		for _, v := range vantage {
			n.Parents = append(slices.Clone(n.Parents), v)
			n.Vantage = append(n.Vantage, v)
		}
	}
	return nodes
}

// reacher returns a function that gives every key a key depends on, directly or not.
func reacher(nodes []Node) func(key string) map[string]bool {
	parents := make(map[string][]string, len(nodes))
	for _, n := range nodes {
		parents[n.Key] = n.Parents
	}
	return reachFrom(parents)
}

// reachFrom is reacher over a parents map the caller keeps: a change to the map is seen by the
// next call, so adding an edge costs one entry, not a copy of every node's parents.
func reachFrom(parents map[string][]string) func(key string) map[string]bool {
	return func(key string) map[string]bool {
		seen := map[string]bool{}
		queue := slices.Clone(parents[key])
		for len(queue) > 0 {
			k := queue[0]
			queue = queue[1:]
			if !seen[k] {
				seen[k] = true
				queue = append(queue, parents[k]...)
			}
		}
		return seen
	}
}

// ReportKey is the key a check's results are reported under: its host's key for a host check,
// its own otherwise.
func (r Resolved) ReportKey() string {
	if r.IsHostCheck {
		return "host:" + r.Host
	}
	return r.Key()
}

// String names a node for logs.
func (n Node) String() string { return fmt.Sprintf("%s (%s)", n.Key, n.Name) }
