// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentsrv

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/rbferreira/epiak/internal/agentproto"
)

// TestHeartbeatIdentity: the identity an agent sends (spec 069) reaches the callback under the host
// of its certificate; a heartbeat without one, from an older agent, calls nothing.
func TestHeartbeatIdentity(t *testing.T) {
	e := newEnv(t)
	a, _, _ := e.enroll(e.token("web1"))
	got := map[string]agentproto.Identity{}
	e.svc.cfg.Identity = func(_ context.Context, host string, id agentproto.Identity) { got[host] = id }

	old, _ := json.Marshal(agentproto.Heartbeat{Version: "0.3.0", Buffer: agentproto.BufferOK})
	if code, body := a.post(t, e.srv.URL, agentproto.PathHeartbeat, old); code != 204 {
		t.Fatalf("heartbeat: %d %s", code, body)
	}
	if len(got) != 0 {
		t.Fatalf("an agent that sent none called the callback: %v", got)
	}
	hb, _ := json.Marshal(agentproto.Heartbeat{Version: "0.3.0", Buffer: agentproto.BufferOK, Services: []string{"sshd"},
		Identity: &agentproto.Identity{MachineID: "abc", Hostname: "web1", MACs: []string{"bc:24:11:00:00:01"}}})
	if code, body := a.post(t, e.srv.URL, agentproto.PathHeartbeat, hb); code != 204 {
		t.Fatalf("heartbeat: %d %s", code, body)
	}
	if id := got["web1"]; id.MachineID != "abc" || id.Hostname != "web1" || len(id.MACs) != 1 {
		t.Fatalf("got %+v", got)
	}
}
