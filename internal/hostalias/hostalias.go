// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package hostalias keeps the names a host had before it was renamed (spec 036). Samples already
// stored carry the host label they were written with and are never rewritten, so a host's history
// lives under every name it had; readers of the storage ask this map for all of them.
package hostalias

import (
	"slices"
	"sync"
	"time"
)

// Alias is one old name of a host: Host is the host's current name.
type Alias struct {
	Name string
	Host string
	At   time.Time // when the host stopped having this name
}

// Map answers, for any name a host has had, the names of the whole host. The zero value is an
// empty map. It is safe for concurrent use; Replace swaps the whole content at once.
type Map struct {
	mu    sync.RWMutex
	group map[string][]string // any name of a renamed host -> every name, current first
	cur   map[string]string   // any name -> current name
	first map[string]string   // any name -> the name the host first had
}

// Replace sets the aliases, from the database.
func (m *Map) Replace(aliases []Alias) {
	byHost := map[string][]Alias{}
	for _, a := range aliases {
		byHost[a.Host] = append(byHost[a.Host], a)
	}
	group, cur, first := map[string][]string{}, map[string]string{}, map[string]string{}
	for host, list := range byHost {
		slices.SortFunc(list, func(a, b Alias) int {
			if c := a.At.Compare(b.At); c != 0 {
				return c
			}
			return compareStrings(a.Name, b.Name)
		})
		names := []string{host}
		for _, a := range list {
			if a.Name != host && !slices.Contains(names, a.Name) {
				names = append(names, a.Name)
			}
		}
		if len(names) == 1 {
			continue
		}
		oldest := list[0].Name
		for _, n := range names {
			group[n], cur[n], first[n] = names, host, oldest
		}
	}
	m.mu.Lock()
	m.group, m.cur, m.first = group, cur, first
	m.mu.Unlock()
}

func compareStrings(a, b string) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// Empty reports whether no host has been renamed.
func (m *Map) Empty() bool {
	if m == nil {
		return true
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.group) == 0
}

// Names returns every name of the host that name belongs to, its current name first, or nil when
// the host was never renamed.
func (m *Map) Names(name string) []string {
	if m == nil {
		return nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.group[name]
}

// Current is the host's current name; name itself when the host was never renamed.
func (m *Map) Current(name string) string {
	if m == nil {
		return name
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if c, ok := m.cur[name]; ok {
		return c
	}
	return name
}

// Canonical is the first name the host had, which never changes in later renames; state keyed by
// the host's name (a threshold series' object key) hashes this one so it survives a rename. It is
// name itself when the host was never renamed.
func (m *Map) Canonical(name string) string {
	if m == nil {
		return name
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if f, ok := m.first[name]; ok {
		return f
	}
	return name
}

// Groups returns the names of every renamed host, each host once, its current name first.
func (m *Map) Groups() [][]string {
	if m == nil {
		return nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out [][]string
	for name, names := range m.group {
		if name == names[0] {
			out = append(out, names)
		}
	}
	return out
}
