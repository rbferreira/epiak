// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentsrv

import (
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
)

// TestSilenceCountsFromListening (#663): the silence of an agent not heard from since the server
// started counts from the moment agents can reach it, not from a start that took long before it.
func TestSilenceCountsFromListening(t *testing.T) {
	e := newEnv(t)
	var got []report
	e.svc.cfg.Report = func(key string, failing bool, _ string, at time.Time) { got = append(got, report{key, failing, at}) }
	e.enroll(e.token("web1"))
	e.clock.Advance(50 * time.Second) // the rest of the start: migrations, the storage's replay
	e.svc.Listening(e.clock.Now())
	e.clock.Advance(20 * time.Second)
	e.svc.checkLiveness(ctx)
	for _, r := range got {
		if r.failing {
			t.Fatalf("silent 20 s after the server listened: %+v", got)
		}
	}
	got = nil
	e.clock.Advance(agentproto.LivenessTimeout - 19*time.Second)
	e.svc.checkLiveness(ctx)
	if len(got) != 1 || !got[0].failing {
		t.Fatalf("61 s after the server listened: %+v", got)
	}
}
