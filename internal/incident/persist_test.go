// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package incident

import (
	"slices"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/inventory"
)

// #648: reading the incidents back, after a write that failed or a host's rename, keeps what the
// evaluator said of a limit with an open incident: its host, what it depends on, that it stands for
// something that happened. Before, it became a bare node until the evaluator's next pass.
func TestRestoreKeepsAnEnsuredLimit(t *testing.T) {
	limit := inventory.Node{Key: "threshold:1/oom", Name: "web1 · oom", Parents: []string{"host:web1"}, Host: "web1", Quiet: true,
		Occurrence: true, Severity: inventory.High, Flapping: true, Reminders: true}
	e := newEnv(t, ownedBy(host("web1"), "web1"))
	e.eng.Ensure(limit)
	e.report(false, "host:web1")
	e.advance(10*time.Second, 10*time.Second, true, limit.Key)
	e.expect("opened:web1 · oom")
	e.eng.mu.Lock()
	e.eng.restore(ctx)
	n := e.eng.nodes[limit.Key]
	e.eng.mu.Unlock()
	if n.Host != "web1" || !n.Occurrence || !n.Quiet || !slices.Equal(n.Parents, limit.Parents) {
		t.Errorf("after restore: %+v", n)
	}
	if got := e.eng.OpenOfHost("web1"); len(got) != 1 {
		t.Errorf("the host's incidents: %+v", got)
	}
}
