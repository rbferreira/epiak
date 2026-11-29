// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package configio

import (
	"strings"
	"testing"
)

// Spec 020: a host's two flags travel in the file.
func TestHostFlagsRoundTrip(t *testing.T) {
	s := newMonitoringService(t)
	file := []byte("apiVersion: epiak/v1\nkind: Configuration\nhosts:\n" +
		"  demand:\n    address: 192.0.2.50\n    stopped_normal: true\n" +
		"  retired:\n    address: 192.0.2.51\n    disabled: true\n" +
		"  plain:\n    address: 192.0.2.52\n")
	d, err := s.Preview(ctx, file, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Apply(ctx, file, false, d.Hash); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string][2]bool{"demand": {false, true}, "retired": {true, false}, "plain": {false, false}} {
		h, err := s.Inventory.GetHost(ctx, name)
		if err != nil || h.Disabled != want[0] || h.StoppedNormal != want[1] {
			t.Errorf("%s: %+v %v, want disabled=%v stopped_normal=%v", name, h, err, want[0], want[1])
		}
	}
	raw, err := s.Export(ctx)
	if err != nil {
		t.Fatal(err)
	}
	out := string(raw)
	if strings.Count(out, "disabled: true") != 1 || strings.Count(out, "stopped_normal: true") != 1 {
		t.Errorf("export:\n%s", out)
	}
	if d, err := s.Preview(ctx, raw, true); err != nil || !empty(d) {
		t.Fatalf("round trip: %+v %v", d, err)
	}

	// Changing a flag in the file is a change of the host, listed and applied.
	edited := []byte(strings.Replace(out, "disabled: true", "disabled: false", 1))
	d, err = s.Preview(ctx, edited, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Changed) != 1 || d.Changed[0].Name != "retired" || strings.Join(d.Changed[0].Fields, ",") != "disabled" {
		t.Fatalf("diff: %+v", d.Changed)
	}
	if _, err := s.Apply(ctx, edited, true, d.Hash); err != nil {
		t.Fatal(err)
	}
	if h, _ := s.Inventory.GetHost(ctx, "retired"); h.Disabled {
		t.Errorf("still disabled: %+v", h)
	}
	// A fresh installation gets them as they were.
	fresh := newMonitoringService(t)
	d, err = fresh.Preview(ctx, raw, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fresh.Apply(ctx, raw, false, d.Hash); err != nil {
		t.Fatal(err)
	}
	if h, _ := fresh.Inventory.GetHost(ctx, "retired"); !h.Disabled {
		t.Errorf("fresh: %+v", h)
	}
}
