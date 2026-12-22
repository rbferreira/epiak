// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package incident

import (
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
)

// #644: a host that does not answer inside its restart window, or in its maintenance, is shown as
// restarting or in maintenance, and is still failing for whoever asks why its data stopped: the
// limits of a host that is away must not close as if it still answered (spec 099, FR-025).
func TestFailingInsideAWindowOrInMaintenance(t *testing.T) {
	e := restartEnv(t)
	e.eng.Leaving("guest2", agentproto.LeaveReboot, e.clk.Now())
	e.maint.set("host:guest1", true)
	e.step(30*time.Second, "host:guest2", "host:guest1")
	now := e.clk.Now()
	for key, state := range map[string]string{"host:guest2": "restarting", "host:guest1": "maintenance"} {
		if got := e.eng.State(key, now); got != state || !e.eng.Failing(key) {
			t.Errorf("%s: state %q, failing %v; want %q and failing", key, got, e.eng.Failing(key), state)
		}
	}
	for _, key := range []string{"host:pve1", "agent:guest1", "nobody"} {
		if e.eng.Failing(key) {
			t.Errorf("%s: failing", key)
		}
	}
}
