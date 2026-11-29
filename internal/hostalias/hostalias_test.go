// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package hostalias

import (
	"slices"
	"testing"
	"time"
)

func TestMap(t *testing.T) {
	t0 := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	var m Map
	if !m.Empty() || m.Names("a") != nil || m.Current("a") != "a" || m.Canonical("a") != "a" {
		t.Fatal("the zero map must change nothing")
	}
	// a -> b -> c, then c back to a: the row of a stays, and the host is now called a.
	m.Replace([]Alias{
		{Name: "b", Host: "a", At: t0.Add(time.Hour)},
		{Name: "c", Host: "a", At: t0.Add(2 * time.Hour)},
		{Name: "a", Host: "a", At: t0.Add(30 * time.Minute)},
		{Name: "solo", Host: "solo", At: t0},
	})
	for _, name := range []string{"a", "b", "c"} {
		if got := m.Current(name); got != "a" {
			t.Errorf("Current(%s) = %s, want a", name, got)
		}
		if got := m.Canonical(name); got != "a" {
			t.Errorf("Canonical(%s) = %s, want a (the first name)", name, got)
		}
		names := slices.Clone(m.Names(name))
		slices.Sort(names)
		if !slices.Equal(names, []string{"a", "b", "c"}) {
			t.Errorf("Names(%s) = %v", name, names)
		}
	}
	if m.Names("a")[0] != "a" {
		t.Errorf("the current name must come first: %v", m.Names("a"))
	}
	if m.Names("solo") != nil || m.Current("solo") != "solo" {
		t.Error("a host whose only row is its own name was never renamed")
	}
	if m.Empty() {
		t.Error("Empty after Replace with a renamed host")
	}
	m.Replace(nil)
	if !m.Empty() || m.Names("b") != nil {
		t.Error("Replace(nil) must clear")
	}
}
