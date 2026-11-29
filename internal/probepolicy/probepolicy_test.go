// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package probepolicy

import (
	"net/netip"
	"reflect"
	"strings"
	"testing"

	"github.com/rbferreira/epiak/internal/agentproto"
)

func TestParseRefusesWhatItDoesNotUnderstand(t *testing.T) {
	for name, tc := range map[string]struct {
		file, code string
	}{
		"empty":            {"", "@vantage_no_targets"},
		"no targets":       {"kinds: [tcp]\n", "@vantage_no_targets"},
		"unknown key":      {"targets: [192.0.2.0/24]\nallow:\n  everything: true\n", "@syntax|"},
		"top unknown key":  {"targets: [192.0.2.0/24]\nscope: any\n", "@syntax|"},
		"bad range":        {"targets: [192.0.2.0/33]\n", "@vantage_bad_target|192.0.2.0/33"},
		"wildcard":         {"targets: ['*.example.test']\n", "@vantage_bad_target|*.example.test"},
		"url":              {"targets: ['https://example.test/']\n", "@vantage_bad_target|"},
		"zone":             {"targets: ['fe80::1%eth0']\n", "@vantage_bad_target|"},
		"speed":            {"targets: [192.0.2.0/24]\nkinds: [tcp, speed]\n", "@vantage_speed_kind"},
		"unknown kind":     {"targets: [192.0.2.0/24]\nkinds: [local]\n", "@vantage_bad_kind|local"},
		"empty kinds":      {"targets: [192.0.2.0/24]\nkinds: []\n", "@vantage_bad_kind|"},
		"port 0":           {"targets: [192.0.2.0/24]\nports: [0]\n", "@vantage_bad_port|0"},
		"port too high":    {"targets: [192.0.2.0/24]\nports: [65536]\n", "@vantage_bad_port|65536"},
		"rate 0":           {"targets: [192.0.2.0/24]\nruns_per_minute: 0\n", "@vantage_bad_rate|0"},
		"rate too high":    {"targets: [192.0.2.0/24]\nruns_per_minute: 601\n", "@vantage_bad_rate|601"},
		"two documents":    {"targets: [192.0.2.0/24]\n---\ntargets: [0.0.0.0/0]\n", "@syntax|"},
		"string for bool":  {"targets: [192.0.2.0/24]\nallow:\n  secrets: maybe\n", "@syntax|"},
		"too many targets": {"targets: [" + strings.Repeat("192.0.2.1,", 64) + "192.0.2.2]\n", "@vantage_too_many|64"},
	} {
		_, err := Parse([]byte(tc.file))
		if err == nil || !strings.HasPrefix(err.Error(), tc.code) {
			t.Errorf("%s: %v, want %s", name, err, tc.code)
		}
	}
}

func TestParseReadsAFile(t *testing.T) {
	p, err := Parse([]byte(`# lets the server check from here
targets:
  - 192.0.2.7/24
  - 2001:db8::/32
  - 198.51.100.4
  - DB.Example.Test.
ports: [443, 80, 443]
kinds: [TCP, http]
allow:
  secrets: true
runs_per_minute: 12
`))
	if err != nil {
		t.Fatal(err)
	}
	want := Policy{
		Ranges:        []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24"), netip.MustParsePrefix("2001:db8::/32"), netip.MustParsePrefix("198.51.100.4/32")},
		Names:         []string{"db.example.test"},
		Ports:         []int{80, 443},
		Kinds:         []string{"tcp", "http"},
		Allow:         agentproto.ProbeAllow{Secrets: true},
		RunsPerMinute: 12,
	}
	if !reflect.DeepEqual(p, want) {
		t.Errorf("got  %+v\nwant %+v", p, want)
	}
	// Defaults: every kind but speed, 30 runs a minute, every switch off.
	p, err = Parse([]byte("targets: [0.0.0.0/0]\n"))
	if err != nil || !reflect.DeepEqual(p.Kinds, Kinds) || p.RunsPerMinute != 30 || p.Allow != (agentproto.ProbeAllow{}) || p.Ports != nil {
		t.Errorf("defaults: %+v %v", p, err)
	}
}

func TestCheckAddr(t *testing.T) {
	p, _ := Parse([]byte("targets: [192.0.2.0/24, 0.0.0.0/0, '::/0']\n"))
	narrow, _ := Parse([]byte("targets: [192.0.2.0/24]\n"))
	open, _ := Parse([]byte("targets: [0.0.0.0/0, '::/0']\nallow: {loopback: true, link_local: true, metadata: true}\n"))
	linkOnly, _ := Parse([]byte("targets: [0.0.0.0/0]\nallow: {link_local: true}\n"))
	for _, tc := range []struct {
		p      Policy
		addr   string
		byName bool
		want   string
	}{
		{narrow, "192.0.2.10", false, ""},
		{narrow, "198.51.100.1", false, CodeOutside},
		{narrow, "198.51.100.1", true, ""}, // a listed name, wherever it points
		{narrow, "::ffff:192.0.2.10", false, ""},
		{p, "127.0.0.1", false, CodeAddress},
		{p, "127.0.0.1", true, CodeAddress}, // a listed name pointing at loopback is still refused
		{p, "::1", false, CodeAddress},
		{p, "169.254.10.1", false, CodeAddress},
		{p, "fe80::1", false, CodeAddress},
		{p, "169.254.169.254", false, CodeAddress},
		{p, "fd00:ec2::254", false, CodeAddress},
		{p, "100.100.100.200", false, CodeAddress},
		{p, "169.254.170.2", false, CodeAddress},
		{p, "fd00:ec2::23", false, CodeAddress},
		{p, "192.0.0.192", false, CodeAddress},
		{linkOnly, "169.254.170.2", false, CodeAddress},
		{open, "169.254.170.2", false, ""},
		{p, "0.0.0.0", false, CodeAddress},
		{p, "::", false, CodeAddress},
		{p, "224.0.0.1", false, CodeAddress},
		{p, "255.255.255.255", false, CodeAddress},
		{open, "127.0.0.1", false, ""},
		{open, "169.254.169.254", false, ""},
		{open, "0.0.0.0", false, CodeAddress}, // never, whatever the file says
		{open, "ff02::1", false, CodeAddress},
		{linkOnly, "169.254.169.254", false, CodeAddress}, // link-local allowed is not metadata allowed
		{linkOnly, "169.254.1.1", false, ""},
	} {
		if got := tc.p.CheckAddr(netip.MustParseAddr(tc.addr), tc.byName); got != tc.want {
			t.Errorf("%s (by name %v) under %v: %q, want %q", tc.addr, tc.byName, tc.p.Ranges, got, tc.want)
		}
	}
}

func TestCovers(t *testing.T) {
	p, _ := Parse([]byte("targets: [192.0.2.0/24, db.example.test]\nports: [5432]\n"))
	names, _ := Parse([]byte("targets: [db.example.test]\n"))
	for _, tc := range []struct {
		p    Policy
		host string
		port int
		want Coverage
	}{
		{p, "192.0.2.4", 5432, Covered},
		{p, "192.0.2.4", 22, PortNotAllowed},
		{p, "198.51.100.4", 5432, NotCovered},
		{p, "DB.example.test", 5432, Covered},
		{p, "web.example.test", 5432, DependsOnName},
		{p, "127.0.0.1", 5432, NotCovered},
		{names, "web.example.test", 0, NotCovered}, // no range a name could resolve into
		{p, "192.0.2.4", 0, Covered},               // a ping has no port
	} {
		if got := tc.p.Covers(tc.host, tc.port); got != tc.want {
			t.Errorf("%s:%d: %v, want %v", tc.host, tc.port, got, tc.want)
		}
	}
}

func TestReportRoundTrip(t *testing.T) {
	p, err := Parse([]byte("targets: [192.0.2.0/24, db.example.test]\nports: [443]\nkinds: [http, tls]\nallow: {content: true}\nruns_per_minute: 5\n"))
	if err != nil {
		t.Fatal(err)
	}
	back, ok := FromReport(p.Report())
	if !ok || !reflect.DeepEqual(back, p) {
		t.Errorf("round trip: %+v %v\nwant %+v", back, ok, p)
	}
	for name, r := range map[string]agentproto.ProbePolicy{
		"off":       {State: agentproto.PolicyOff},
		"ignored":   {State: agentproto.PolicyIgnored, Reason: "@group_writable|/etc/epiak/vantage.yaml"},
		"no target": {State: agentproto.PolicyOn, Kinds: []string{"tcp"}},
		"bad range": {State: agentproto.PolicyOn, Targets: []string{"192.0.2.0/99"}, Kinds: []string{"tcp"}},
		"no kind":   {State: agentproto.PolicyOn, Targets: []string{"192.0.2.0/24"}, Kinds: []string{"speed"}},
		"bad port":  {State: agentproto.PolicyOn, Targets: []string{"192.0.2.0/24"}, Kinds: []string{"tcp"}, Ports: []int{70000}},
	} {
		if _, ok := FromReport(r); ok {
			t.Errorf("%s: read back as on", name)
		}
	}
}
