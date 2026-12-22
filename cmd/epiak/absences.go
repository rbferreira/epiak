// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package main

import "sync"

// leaveAfter is how many reads in a row must lack a member before its host, and the checks and
// history it carries, is let go: a guest restored over, or an API that answers half empty for one
// read, does not delete a host.
const leaveAfter = 3

// absences counts, in memory, the reads in a row that lacked each member a reader follows. A
// restart of Epiak starts the count again, which only delays a removal.
type absences struct {
	mu sync.Mutex
	n  map[string]map[string]int // by cluster or instance, then member id
}

// hold returns the known members, by id, that the read lacks and that stay for now. A read that
// cannot be trusted to be whole (frozen) holds every missing member and counts nothing.
func (a *absences) hold(cluster string, known map[string]string, present []string, frozen bool) map[string]bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.n == nil {
		a.n = map[string]map[string]int{}
	}
	in := make(map[string]bool, len(present))
	for _, id := range present {
		in[id] = true
	}
	held, next := map[string]bool{}, map[string]int{}
	for id := range known {
		if in[id] {
			continue
		}
		next[id] = a.n[cluster][id]
		if !frozen {
			next[id]++
		}
		held[id] = frozen || next[id] < leaveAfter
	}
	a.n[cluster] = next
	return held
}
