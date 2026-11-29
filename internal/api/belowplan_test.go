// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "testing"

// Only a speed measured under the plan is "below plan"; a test that could not run is a failure
// like any other (#276).
func TestBelowPlan(t *testing.T) {
	for reason, want := range map[string]bool{
		"@speed_down_below|424.5|630.0|900": true,
		"@speed_up_below|30.0|35.0|50":      true,
		"@speed_http|503":                   false,
		"@refused":                          false,
		"@speed_too_little|download":        false,
		"":                                  false,
		"speed_down_below":                  false,
	} {
		if got := belowPlan(reason); got != want {
			t.Errorf("%q: %v, want %v", reason, got, want)
		}
	}
}
