// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package oomwhere says where an out-of-memory kill happened and what was stopped, from the kills
// an agent read in the kernel log (issue #329). A kill is the machine running out of memory, or
// one memory cgroup (a container, a service, a Proxmox guest) reaching its own limit while the
// machine had plenty: two very different things that the counter of kills alone cannot tell apart.
package oomwhere

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"time"

	"github.com/rbferreira/epiak/internal/db"
)

// Scopes of a kill.
const (
	ScopeHost   = "host"   // the machine itself ran out
	ScopeCgroup = "cgroup" // a cgroup reached its own limit
)

// Kinds of place a cgroup can be, as the agent reads them from its path.
const (
	KindLXC       = "lxc"       // a Proxmox container: Ref is its numeric id
	KindContainer = "container" // a Docker, Podman or CRI container: Ref is the first 12 characters of its id
	KindService   = "service"   // a systemd service: Ref is its unit
	KindOther     = "other"     // anything else: Ref is the last part of the cgroup's path
)

// Kill is one kill the kernel log showed.
type Kill struct {
	At      time.Time
	Scope   string
	Process string // the program that was stopped; "" when the agent could not read it
	Kind    string // of the cgroup that hit its limit; "" for the machine, or when the kernel did not say
	Ref     string // as the agent sent it
	// Name is what a person calls the place: the monitored host that is the Proxmox guest, or the
	// container's name. "" when Epiak does not know it.
	Name string
}

// Finder reads kills from the host events.
type Finder struct {
	DB *db.DB
}

// Kills are the kills the host's agent reported with at in [from, to], oldest first. A zero to
// leaves the end open. Events that say nothing of scope (the counter's fallback) are left out.
func (f *Finder) Kills(ctx context.Context, host string, from, to time.Time) ([]Kill, error) {
	q := `SELECT e.at, e.detail FROM host_events e JOIN hosts h ON h.id = e.host_id
		WHERE h.name = ? AND e.kind = 'oom_kill' AND e.at >= ?`
	args := []any{host, db.FormatTime(from)}
	if !to.IsZero() {
		q += ` AND e.at <= ?`
		args = append(args, db.FormatTime(to))
	}
	// The newest in the window: in a storm the oldest ones are not what a sentence is about.
	rows, err := f.DB.Read().QueryContext(ctx, q+` ORDER BY e.at DESC, e.id DESC LIMIT 200`, args...)
	if err != nil {
		return nil, fmt.Errorf("oomwhere: kills: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []Kill
	for rows.Next() {
		var at, detail string
		if err := rows.Scan(&at, &detail); err != nil {
			return nil, err
		}
		var d map[string]string
		if json.Unmarshal([]byte(detail), &d) != nil || d["scope"] == "" {
			continue
		}
		t, err := db.ParseTime(at)
		if err != nil {
			return nil, err
		}
		k := Kill{At: t, Scope: d["scope"], Process: d["process"], Kind: d["place_kind"], Ref: d["place"]}
		if k.Scope != ScopeCgroup {
			k.Kind, k.Ref = "", ""
		}
		out = append(out, k)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	slices.Reverse(out) // oldest first, as callers read them
	names := map[[2]string]string{}
	for i := range out {
		k := &out[i]
		if k.Ref == "" || (k.Kind != KindLXC && k.Kind != KindContainer) {
			continue
		}
		key := [2]string{k.Kind, k.Ref}
		name, seen := names[key]
		if !seen {
			if name, err = f.name(ctx, host, k.Kind, k.Ref); err != nil {
				return nil, err
			}
			names[key] = name
		}
		k.Name = name
	}
	return out, nil
}

// name finds what a person calls a place: a Proxmox guest by the id the reader imported
// (preferring the cluster of the host that reported the kill, or the only one with that id), a
// container by the start of its engine id on that host.
func (f *Finder) name(ctx context.Context, host, kind, ref string) (string, error) {
	switch kind {
	case KindLXC:
		rows, err := f.DB.Read().QueryContext(ctx, `SELECT h.name, IFNULL(h.proxmox_cluster_id, 0),
			IFNULL((SELECT proxmox_cluster_id FROM hosts WHERE name = ?), 0)
			FROM hosts h WHERE h.proxmox_id = ?`, host, "lxc/"+ref)
		if err != nil {
			return "", fmt.Errorf("oomwhere: guest: %w", err)
		}
		defer func() { _ = rows.Close() }()
		var names []string
		for rows.Next() {
			var n string
			var cluster, mine int64
			if err := rows.Scan(&n, &cluster, &mine); err != nil {
				return "", err
			}
			if mine != 0 {
				if cluster == mine {
					return n, nil
				}
				continue // the reporting host's cluster is known: another cluster's guest is not here
			}
			names = append(names, n)
		}
		if err := rows.Err(); err != nil {
			return "", err
		}
		if len(names) == 1 { // a reporting host with no cluster: the only guest with that id
			return names[0], nil
		}
		return "", nil
	case KindContainer:
		rows, err := f.DB.Read().QueryContext(ctx, `SELECT c.name FROM containers c JOIN hosts h ON h.id = c.host_id
			WHERE h.name = ? AND c.container_id != '' AND substr(c.container_id, 1, 12) = ? LIMIT 2`, host, ref)
		if err != nil {
			return "", fmt.Errorf("oomwhere: container: %w", err)
		}
		defer func() { _ = rows.Close() }()
		var names []string
		for rows.Next() {
			var n string
			if err := rows.Scan(&n); err != nil {
				return "", err
			}
			names = append(names, n)
		}
		if err := rows.Err(); err != nil {
			return "", err
		}
		if len(names) == 1 { // two sharing the prefix: no name is better than the wrong one
			return names[0], nil
		}
		return "", nil
	}
	return "", nil
}

// Summary is what a run of kills comes down to, for one sentence.
type Summary struct {
	Scope string
	// Kind, Ref and Name are the place that was hit most often (cgroup scope).
	Kind, Ref, Name string
	// Process is the program that was stopped when it was always the same one; Programs says how
	// many different ones there were.
	Process  string
	Programs int
	Kills    int
}

// Summarize reduces kills to one place and one program. A kill of the whole machine outweighs a
// cgroup's: it is the worse thing, and the sentence about it is the one that must not be missed.
func Summarize(kills []Kill) (Summary, bool) {
	if len(kills) == 0 {
		return Summary{}, false
	}
	scope := ScopeCgroup
	for _, k := range kills {
		if k.Scope == ScopeHost {
			scope = ScopeHost
		}
	}
	var in []Kill
	for _, k := range kills {
		if k.Scope == scope {
			in = append(in, k)
		}
	}
	s := Summary{Scope: scope, Kills: len(in)}
	if scope == ScopeCgroup {
		count := map[[2]string]int{}
		last := map[[2]string]time.Time{}
		var keys [][2]string
		for _, k := range in {
			key := [2]string{k.Kind, k.Ref}
			if count[key] == 0 {
				keys = append(keys, key)
			}
			count[key]++
			if k.At.After(last[key]) {
				last[key] = k.At
			}
		}
		sort.SliceStable(keys, func(i, j int) bool {
			a, b := keys[i], keys[j]
			if count[a] != count[b] {
				return count[a] > count[b]
			}
			return last[a].After(last[b])
		})
		s.Kind, s.Ref = keys[0][0], keys[0][1]
		var onlyHere []Kill
		for _, k := range in {
			if k.Kind == s.Kind && k.Ref == s.Ref {
				onlyHere = append(onlyHere, k)
				if k.Name != "" {
					s.Name = k.Name
				}
			}
		}
		s.Kills, in = len(onlyHere), onlyHere
	}
	procs := map[string]bool{}
	for _, k := range in {
		if k.Process != "" {
			procs[k.Process] = true
			s.Process = k.Process
		}
	}
	s.Programs = len(procs)
	if s.Programs != 1 {
		s.Process = ""
	}
	return s, true
}
