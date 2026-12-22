// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package incident

import (
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
)

// #651: a host renamed between its return and its restart message is named by its new name.
func TestRestartMessageNamesARenamedHostByItsNewName(t *testing.T) {
	e := newEnv(t, owned(host("web1"))...)
	e.report(false, "host:web1")
	e.eng.Leaving("web1", agentproto.LeaveReboot, e.clk.Now())
	e.clk.Advance(time.Minute)
	e.eng.Returned("web1", e.clk.Now())
	e.eng.HostRenamed(ctx, "web1", "web9")
	e.clk.Advance(restartSaidAfter)
	e.eng.Tick(ctx)
	e.expect("host_restarted:web9")
}
