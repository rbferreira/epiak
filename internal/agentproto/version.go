// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentproto

import (
	"strconv"
	"strings"
)

// Compatible reports whether a server of version server accepts an agent of version agent: the
// same minor version or the previous one (FR-020). Patch versions and build suffixes do not
// matter. A version that is not a release number ("dev", a bare revision) is a development
// build, which is accepted, since it has no number to compare.
func Compatible(server, agent string) bool {
	sMaj, sMin, sOK := minor(server)
	aMaj, aMin, aOK := minor(agent)
	if !sOK || !aOK {
		return true
	}
	return sMaj == aMaj && (aMin == sMin || aMin == sMin-1)
}

// Older reports whether agent is an older release than server, by major, minor and patch. A
// development build is never older: it has no number to compare.
func Older(agent, server string) bool {
	a, okA := release(agent)
	s, okS := release(server)
	if !okA || !okS {
		return false
	}
	for i := range a {
		if a[i] != s[i] {
			return a[i] < s[i]
		}
	}
	return false
}

// Release reports whether v is a release number rather than a development build.
func Release(v string) bool {
	_, _, ok := minor(v)
	return ok
}

// minor reads the major and minor numbers of "v0.3.1", "0.3.0" or "v0.3.0-12-gabcdef".
func minor(v string) (major, minor int, ok bool) {
	n, ok := release(v)
	return n[0], n[1], ok
}

// release reads major, minor and patch.
func release(v string) ([3]int, bool) {
	var n [3]int
	parts := strings.SplitN(strings.TrimPrefix(v, "v"), ".", 3)
	if len(parts) < 3 {
		return n, false
	}
	parts[2], _, _ = strings.Cut(parts[2], "-")
	for i, p := range parts {
		x, err := strconv.Atoi(p)
		if err != nil || x < 0 {
			return [3]int{}, false
		}
		n[i] = x
	}
	return n, true
}
