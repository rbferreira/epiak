// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package incident

import (
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/inventory"
)

// Issue 832: an On-demand host that switches off closes every incident open on it, and says so in
// one message, the most severe incident's, which names the others. Five ports once sent five
// identical messages.
func TestOnDemandHostOffSaysItsClosingsOnce(t *testing.T) {
	port := func(n, severity string) inventory.Node {
		return inventory.Node{Key: "threshold:36/" + n, Name: "@linux_port_exposed|win11|tcp|" + n, Parents: []string{"host:win11"},
			Host: "win11", Severity: severity, Quiet: true, Flapping: true, Reminders: true}
	}
	e := newEnv(t, onDemand(host("win11")), port("1984", inventory.Medium), port("5000", inventory.High), port("8554", inventory.Medium))
	keys := []string{"threshold:36/1984", "threshold:36/5000", "threshold:36/8554"}
	e.report(false, "host:win11")
	e.advance(2*time.Minute, 10*time.Second, true, keys...)
	if open := openRoots(e); len(open) != 3 {
		t.Fatalf("open before the host switches off: %v", open)
	}
	before := len(e.sent.kinds())
	e.advance(2*time.Minute, 10*time.Second, true, "host:win11") // the machine switches off
	if open := openRoots(e); len(open) != 0 {
		t.Fatalf("open after: %v", open)
	}
	e.sent.mu.Lock()
	defer e.sent.mu.Unlock()
	closings := e.sent.sent[before:]
	if len(closings) != 1 || closings[0].kind != EventResolved {
		t.Fatalf("messages after the host switched off: %d, want one closing", len(closings))
	}
	s := closings[0].snap
	if s.Root != "threshold:36/5000" || len(s.EndWith) != 2 || s.EndWith[0].Root != "threshold:36/1984" || s.EndWith[1].Root != "threshold:36/8554" {
		t.Errorf("the closing is %s with %v, want the high one with the two others, oldest first", s.Root, s.EndWith)
	}
	for root, res := range e.resolutions() {
		if res != OnDemand {
			t.Errorf("%s closed as %q, want on_demand", root, res)
		}
	}
}
