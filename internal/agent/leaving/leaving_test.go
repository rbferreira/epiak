// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package leaving

import "testing"

func TestSystemdDecide(t *testing.T) {
	for _, tc := range []struct {
		name  string
		state string
		jobs  []string
		kind  string
		ok    bool
	}{
		{"running", "running", []string{"reboot.target"}, "", false},
		{"starting", "starting", nil, "", false},
		{"degraded", "degraded", nil, "", false},
		{"empty state", "", []string{"poweroff.target"}, "", false},
		{"reboot", "stopping", []string{"systemd-reboot.service", "reboot.target"}, "reboot", true},
		{"kexec", "stopping", []string{"kexec.target"}, "kexec", true},
		{"poweroff", "stopping", []string{"poweroff.target"}, "poweroff", true},
		{"halt", "stopping", []string{"halt.target"}, "halt", true},
		{"more than one: reboot first", "stopping", []string{"halt.target", "poweroff.target", "reboot.target"}, "reboot", true},
		{"more than one: kexec before poweroff", "stopping", []string{"poweroff.target", "kexec.target"}, "kexec", true},
		{"more than one: poweroff before halt", "stopping", []string{"halt.target", "poweroff.target"}, "poweroff", true},
		{"stopping, no job readable", "stopping", nil, "unknown", true},
		{"stopping, other jobs", "stopping", []string{"multi-user.target"}, "unknown", true},
	} {
		kind, ok := systemdDecide(tc.state, tc.jobs)
		if kind != tc.kind || ok != tc.ok {
			t.Errorf("%s: got %q %v, want %q %v", tc.name, kind, ok, tc.kind, tc.ok)
		}
	}
}

func TestOpenRCKind(t *testing.T) {
	for _, tc := range []struct {
		text string
		kind string
		ok   bool
	}{
		{"shutdown", "unknown", true},
		{"shutdown\n", "unknown", true},
		{"reboot\n", "reboot", true},
		{"default\n", "", false},
		{"boot", "", false},
		{"", "", false},
	} {
		kind, ok := openrcKind(tc.text)
		if kind != tc.kind || ok != tc.ok {
			t.Errorf("%q: got %q %v, want %q %v", tc.text, kind, ok, tc.kind, tc.ok)
		}
	}
}
