// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package netscan

import "time"

// Pace is how fast a scan probes (ADR-0018): probes per second for the whole scan, and how long
// one probe waits for an answer.
type Pace struct {
	Name string
	Rate int
	Wait time.Duration
}

// The three paces.
var (
	Quiet  = Pace{Name: "quiet", Rate: 20, Wait: 2 * time.Second}
	Normal = Pace{Name: "normal", Rate: 50, Wait: time.Second}
	Fast   = Pace{Name: "fast", Rate: 100, Wait: time.Second}
)

// PaceByName returns the pace called name.
func PaceByName(name string) (Pace, bool) {
	for _, p := range []Pace{Quiet, Normal, Fast} {
		if p.Name == name {
			return p, true
		}
	}
	return Pace{}, false
}
