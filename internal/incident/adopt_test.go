// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package incident

import (
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/inventory"
)

// #646: a node goes down while its On-demand guest is off. What of the guest is failing (its silent
// agent) is off on purpose, and is not listed in the node's incident.
func TestNodeIncidentDoesNotListAnOffOnDemandGuest(t *testing.T) {
	lab := ownedBy(host("lab1", "pve1"), "lab1")
	lab.OnDemand = true
	agent := inventory.Node{Key: "agent:lab1", Name: "lab1", Parents: []string{"host:lab1"}, Host: "lab1",
		Severity: inventory.High, Flapping: true, Reminders: true, ReleaseS: 60}
	e := newEnv(t, ownedBy(host("pve1"), "pve1"), lab, agent, ownedBy(host("web1", "pve1"), "web1"))
	e.report(false, "host:pve1", "host:web1", "agent:lab1")
	// lab1 is switched off, and its agent falls silent, once.
	e.advance(30*time.Second, 10*time.Second, true, "host:lab1")
	e.report(true, "agent:lab1")
	e.advance(90*time.Second, 10*time.Second, true, "host:lab1", "host:pve1", "host:web1")
	e.expect("opened:pve1")
	open := e.eng.Open()
	if len(open) != 1 || open[0].ImpactedCount != 1 || open[0].Impacted[0].Object != "host:web1" {
		t.Errorf("open: %+v", open)
	}
}
