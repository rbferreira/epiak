// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package configio

import (
	"strings"
	"testing"
)

// TestHeartbeatTravels: the heartbeat's settings are exported, the address as a placeholder (it is
// a secret, spec 082), and imported; a placeholder or a file without them leaves them as they are
// (spec 046, FR-001, FR-005).
func TestHeartbeatTravels(t *testing.T) {
	s := newService(t)
	on, url, every := true, "https://hc.example.test/ping/abc", int64(300)
	edited := edit(t, s, func(f *File) {
		f.Settings.HeartbeatEnabled, f.Settings.HeartbeatIntervalS = &on, &every
	})
	// A value is written by a person, never by an export, so it goes into the text itself.
	head, rest, _ := strings.Cut(string(edited), "settings:\n")
	indent := rest[:len(rest)-len(strings.TrimLeft(rest, " "))]
	edited = []byte(head + "settings:\n" + indent + "heartbeat_url: " + url + "\n" + rest)
	d, err := s.Preview(ctx, edited, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Changed) != 1 || len(d.Changed[0].Fields) != 3 {
		t.Fatalf("diff: %+v", d.Changed)
	}
	if _, err := s.Apply(ctx, edited, false, d.Hash); err != nil {
		t.Fatal(err)
	}
	raw, err := s.Export(ctx)
	if err != nil {
		t.Fatal(err)
	}
	f, err := parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if f.Settings.HeartbeatEnabled == nil || !*f.Settings.HeartbeatEnabled ||
		f.Settings.HeartbeatURL == nil || f.Settings.HeartbeatURL.Placeholder != heartbeatPlaceholder || f.Settings.HeartbeatURL.Value != "" ||
		f.Settings.HeartbeatIntervalS == nil || *f.Settings.HeartbeatIntervalS != 300 {
		t.Fatalf("exported heartbeat: %+v", f.Settings)
	}
	if strings.Contains(string(raw), "ping/abc") {
		t.Fatal("the export carries the heartbeat address")
	}
	if d, err := s.Preview(ctx, raw, false); err != nil || len(d.Changed) != 0 {
		t.Fatalf("the export, imported back, changed: %+v %v", d, err)
	}
	without := edit(t, s, func(f *File) {
		f.Settings.HeartbeatEnabled, f.Settings.HeartbeatURL, f.Settings.HeartbeatIntervalS = nil, nil, nil
	})
	if d, err := s.Preview(ctx, without, false); err != nil || len(d.Changed) != 0 {
		t.Fatalf("a file without the heartbeat changed: %+v %v", d, err)
	}
}
