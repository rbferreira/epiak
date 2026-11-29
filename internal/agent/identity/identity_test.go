// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package identity

import (
	"net"
	"slices"
	"testing"
)

func TestMACsKeepsTheMachinesOwn(t *testing.T) {
	hw := func(s string) net.HardwareAddr {
		a, err := net.ParseMAC(s)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	ifs := []net.Interface{
		{Name: "lo", Flags: net.FlagLoopback},
		{Name: "eth0", HardwareAddr: hw("BC:24:11:00:00:02")},
		{Name: "eth1", HardwareAddr: hw("bc:24:11:00:00:01")},
		{Name: "eth2", HardwareAddr: hw("bc:24:11:00:00:01")}, // a bond's duplicate
		{Name: "docker0", HardwareAddr: hw("02:42:00:00:00:01")},
		{Name: "veth1234", HardwareAddr: hw("02:42:00:00:00:02")},
		{Name: "dummy0", HardwareAddr: hw("00:00:00:00:00:00")},
		{Name: "ppp0"}, // no hardware address
	}
	want := []string{"bc:24:11:00:00:01", "bc:24:11:00:00:02"}
	if got := MACs(ifs); !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestCollectNeverFails(t *testing.T) {
	if id := Collect(); id == nil {
		t.Fatal("no identity")
	}
}
