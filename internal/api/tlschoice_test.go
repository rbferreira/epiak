// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"testing"

	"github.com/rbferreira/epiak/internal/coolify"
	"github.com/rbferreira/epiak/internal/proxmox"
)

// The client trusts a stored authority before a pin, so the one just chosen replaces the other:
// otherwise "confirm this fingerprint" would change nothing (#540).
func TestTheNewerTLSChoiceWins(t *testing.T) {
	const fp = "AA:BB:CC:DD:EE:FF:00:11:22:33:44:55:66:77:88:99:AA:BB:CC:DD:EE:FF:00:11:22:33:44:55:66:77:88:99"
	str := func(s string) *string { return &s }
	for _, tc := range []struct {
		name      string
		stored    [2]string // fingerprint, authority
		in        [2]*string
		ca, print string
	}{
		{"a pin replaces the authority", [2]string{"", "CA"}, [2]*string{str(fp), nil}, "", fp},
		{"an authority replaces the pin", [2]string{fp, ""}, [2]*string{nil, str("CA")}, "CA", ""},
		{"the pin sent back again leaves the authority", [2]string{fp, "CA"}, [2]*string{str(fp), nil}, "CA", fp},
		{"both given at once are both kept", [2]string{"", ""}, [2]*string{str(fp), str("CA")}, "CA", fp},
		{"an emptied pin does not touch the authority", [2]string{fp, "CA"}, [2]*string{str(""), nil}, "CA", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := coolify.InstanceConfig{TLSFingerprint: tc.stored[0], TLSCAPEM: tc.stored[1]}
			coolifyInput{TLSFingerprint: tc.in[0], TLSCAPEM: tc.in[1]}.apply(&c)
			if c.TLSCAPEM != tc.ca || c.TLSFingerprint != tc.print {
				t.Errorf("coolify: authority %q pin %q", c.TLSCAPEM, c.TLSFingerprint)
			}
			p := proxmox.ClusterConfig{TLSFingerprint: tc.stored[0], TLSCAPEM: tc.stored[1]}
			clusterInput{TLSFingerprint: tc.in[0], TLSCAPEM: tc.in[1]}.apply(&p)
			if p.TLSCAPEM != tc.ca || p.TLSFingerprint != tc.print {
				t.Errorf("proxmox: authority %q pin %q", p.TLSCAPEM, p.TLSFingerprint)
			}
		})
	}
}
