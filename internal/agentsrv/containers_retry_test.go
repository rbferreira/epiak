// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentsrv

import (
	"database/sql"
	"encoding/json"
	"testing"

	"github.com/rbferreira/epiak/internal/agentproto"
)

// A list that could not be stored is answered as a failure, so the agent, which marks a report as
// sent only on success, sends it again.
func TestContainerListSaveFailureIsNotSuccess(t *testing.T) {
	e := newEnv(t)
	a, _, _ := e.enroll(e.token("web1"))
	b, _ := json.Marshal(agentproto.Results{Containers: &agentproto.ContainerReport{Version: 1, Engine: agentproto.EngineDocker,
		Containers: []agentproto.Container{{Name: "web"}}}})
	if code, _ := a.post(t, e.srv.URL, agentproto.PathResults, b); code != 204 {
		t.Fatalf("a healthy save answered %d", code)
	}
	if err := e.db.Write(ctx, func(tx *sql.Tx) error { _, err := tx.Exec(`DROP TABLE agent_containers`); return err }); err != nil {
		t.Fatal(err)
	}
	if code, _ := a.post(t, e.srv.URL, agentproto.PathResults, b); code != 500 {
		t.Errorf("a failed save answered %d, want 500", code)
	}
}

// Events that could not be stored are answered as a failure too: the agent deletes the ones the
// server took, so a 204 for events that were not stored would lose them.
func TestEventSaveFailureIsNotSuccess(t *testing.T) {
	e := newEnv(t)
	a, _, _ := e.enroll(e.token("web1"))
	b, _ := json.Marshal(agentproto.Results{Events: []agentproto.HostEvent{{Key: "reboot:abcd", Kind: agentproto.EventReboot}}})
	if code, body := a.post(t, e.srv.URL, agentproto.PathResults, b); code != 204 {
		t.Fatalf("a healthy save answered %d %s", code, body)
	}
	if err := e.db.Write(ctx, func(tx *sql.Tx) error { _, err := tx.Exec(`DROP TABLE host_events`); return err }); err != nil {
		t.Fatal(err)
	}
	b, _ = json.Marshal(agentproto.Results{Events: []agentproto.HostEvent{{Key: "reboot:efgh", Kind: agentproto.EventReboot}}})
	if code, _ := a.post(t, e.srv.URL, agentproto.PathResults, b); code != 500 {
		t.Errorf("a failed save answered %d, want 500", code)
	}
}
