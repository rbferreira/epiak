// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentproto

import (
	"strings"
	"testing"
)

func TestValidDiagnostic(t *testing.T) {
	long := strings.Repeat("a", 121)
	for _, tc := range []struct {
		name, param string
		ok          bool
	}{
		{DiagDisk, "", true},
		{DiagDisk, "x", false},
		{DiagProcesses, "", true},
		{DiagService, "nginx.service", true},
		{DiagService, "getty@tty1.service", true},
		{DiagService, "systemd-journald", true},
		{DiagService, "", false},
		{DiagService, "-f", false},
		{DiagService, "--vacuum-size=1M", false},
		{DiagService, "a b", false},
		{DiagService, "a;rm -rf /", false},
		{DiagService, "a\nb", false},
		{DiagService, "$(id)", false},
		{DiagService, long, false},
		{"reboot", "", false},
		{"", "", false},
	} {
		if got := ValidDiagnostic(tc.name, tc.param); got != tc.ok {
			t.Errorf("ValidDiagnostic(%q, %q) = %v, want %v", tc.name, tc.param, got, tc.ok)
		}
	}
}

func TestDiagnosticNames(t *testing.T) {
	if got := strings.Join(DiagnosticNames(), ","); got != "disk,service,processes" {
		t.Errorf("names = %s", got)
	}
}
