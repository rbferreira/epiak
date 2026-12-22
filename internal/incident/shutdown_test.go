// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package incident

import (
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
)

// #647: a machine stopping its services loses one ping, and the retry 10 s later answers. That is not
// the machine back from its restart: its window stays until it is away and back for real.
func TestOneLostPingInsideAWindowIsNotTheReturn(t *testing.T) {
	e := restartEnv(t)
	e.eng.Leaving("guest2", agentproto.LeaveReboot, e.clk.Now())
	// One ping lost while it stops its services; the retry answers.
	e.step(10*time.Second, "host:guest2", "check:2")
	e.step(10*time.Second, "check:2")
	if len(e.eng.Restarting()) != 1 {
		t.Fatalf("a single lost ping ended the window: %+v", e.eng.Restarting())
	}
	// The machine goes away now, and is back.
	e.step(3*time.Minute, "host:guest2", "check:2")
	e.step(time.Minute)
	e.expect("host_restarted:guest2")
	e.noIncident()
}
