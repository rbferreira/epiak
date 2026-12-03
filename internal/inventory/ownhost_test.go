// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package inventory

import "testing"

// TestOwnHost (spec 111): Epiak's own host is the host whose agent reports the server's machine-id;
// with no such agent, or two (a cloned machine), there is none.
func TestOwnHost(t *testing.T) {
	s := newStore(t)
	own := func(id string) string {
		t.Helper()
		h, err := s.OwnHost(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	mkHost(t, s, "web1", "192.0.2.10")
	mkHost(t, s, "nas2", "192.0.2.20")
	if h := own("0f1e2d3c4b5a69788796a5b4c3d2e1f0"); h != "" {
		t.Fatalf("no agent at all: %q", h)
	}
	agentIs(t, s, "web1", AgentIdentity{MachineID: "aaaa0000aaaa0000aaaa0000aaaa0000", Hostname: "web1"})
	if h := own("0f1e2d3c4b5a69788796a5b4c3d2e1f0"); h != "" {
		t.Fatalf("an agent on another machine: %q", h)
	}
	if h := own(""); h != "" {
		t.Fatalf("a server with no machine-id: %q", h)
	}
	agentIs(t, s, "nas2", AgentIdentity{MachineID: "0F1E2D3C4B5A69788796A5B4C3D2E1F0\n", Hostname: "nas2"})
	if h := own(" 0f1e2d3c4b5a69788796a5b4c3d2e1f0"); h != "nas2" {
		t.Fatalf("the agent on the server's machine: %q", h)
	}
	agentIs(t, s, "web1", AgentIdentity{MachineID: "0f1e2d3c4b5a69788796a5b4c3d2e1f0", Hostname: "web1"})
	if h := own("0f1e2d3c4b5a69788796a5b4c3d2e1f0"); h != "" {
		t.Fatalf("two hosts report the server's machine: %q", h)
	}
}
