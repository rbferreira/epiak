// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package keep decides which series a monitoring package keeps (spec 005, package-format.md). It
// has no dependency beyond the standard library, so the agent, the scraper and the server share
// one implementation of the rules.
package keep

import (
	"fmt"
	"regexp"
	"sort"
)

// Rule keeps the series whose metric name matches Name and whose labels match every Match and
// none of Drop. Every pattern is a regular expression over the whole value.
type Rule struct {
	Name  string            `json:"name" yaml:"name"`
	Match map[string]string `json:"match,omitempty" yaml:"match,omitempty"`
	Drop  map[string]string `json:"drop,omitempty" yaml:"drop,omitempty"`
}

// Set is a compiled list of rules: a series is kept when one rule keeps it.
type Set struct {
	rules []compiled
}

type labelRe struct {
	name string
	re   *regexp.Regexp
}

type compiled struct {
	name        *regexp.Regexp
	match, drop []labelRe
}

// Compile checks and compiles rules.
func Compile(rules []Rule) (*Set, error) {
	s := &Set{}
	for i, r := range rules {
		name, err := whole(r.Name)
		if err != nil {
			return nil, fmt.Errorf("keep: rule %d name: %w", i, err)
		}
		c := compiled{name: name}
		if c.match, err = labels(r.Match); err != nil {
			return nil, fmt.Errorf("keep: rule %d match: %w", i, err)
		}
		if c.drop, err = labels(r.Drop); err != nil {
			return nil, fmt.Errorf("keep: rule %d drop: %w", i, err)
		}
		s.rules = append(s.rules, c)
	}
	return s, nil
}

// Keep reports whether a series with this name and labels is kept; label returns "" for a label
// the series does not have.
func (s *Set) Keep(name string, label func(string) string) bool {
	for _, r := range s.rules {
		if !r.name.MatchString(name) {
			continue
		}
		if matchAll(r.match, label) && !matchAny(r.drop, label) {
			return true
		}
	}
	return false
}

// Empty reports whether the set keeps nothing.
func (s *Set) Empty() bool { return len(s.rules) == 0 }

func matchAll(ls []labelRe, label func(string) string) bool {
	for _, l := range ls {
		if !l.re.MatchString(label(l.name)) {
			return false
		}
	}
	return true
}

func matchAny(ls []labelRe, label func(string) string) bool {
	for _, l := range ls {
		if l.re.MatchString(label(l.name)) {
			return true
		}
	}
	return false
}

func labels(m map[string]string) ([]labelRe, error) {
	names := make([]string, 0, len(m))
	for k := range m {
		names = append(names, k)
	}
	sort.Strings(names) // a stable order, so errors name the same label each time
	out := make([]labelRe, 0, len(m))
	for _, k := range names {
		re, err := whole(m[k])
		if err != nil {
			return nil, fmt.Errorf("label %s: %w", k, err)
		}
		out = append(out, labelRe{name: k, re: re})
	}
	return out, nil
}

func whole(pattern string) (*regexp.Regexp, error) {
	if pattern == "" {
		return nil, fmt.Errorf("empty pattern")
	}
	return regexp.Compile("^(?:" + pattern + ")$")
}
