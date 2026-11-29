// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentsrv

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/rbferreira/epiak/internal/agentproto"
)

// The agent's container list is kept, one per host, the last one winning; a list of a later
// version is ignored, and one past the cap is cut (spec 081, FR-013).
func TestContainerListIsKept(t *testing.T) {
	e := newEnv(t)
	a, _, _ := e.enroll(e.token("web1"))
	post := func(r agentproto.ContainerReport) {
		t.Helper()
		b, _ := json.Marshal(agentproto.Results{Containers: &r})
		if code, body := a.post(t, e.srv.URL, agentproto.PathResults, b); code != 204 {
			t.Fatalf("results: %d %s", code, body)
		}
	}
	if r, _, err := e.svc.Containers(ctx, "web1"); err != nil || r != nil {
		t.Fatalf("before any list: %+v %v", r, err)
	}
	post(agentproto.ContainerReport{Version: 1, Engine: agentproto.EngineDocker,
		Containers: []agentproto.Container{{Name: "web", State: "running"}, {Name: "", State: "running"}}})
	r, at, err := e.svc.Containers(ctx, "web1")
	if err != nil || r == nil || len(r.Containers) != 1 || r.Containers[0].Name != "web" || at.IsZero() {
		t.Fatalf("first list: %+v %v %v", r, at, err)
	}
	post(agentproto.ContainerReport{Version: 2, Engine: "something else"})
	if r, _, _ := e.svc.Containers(ctx, "web1"); r == nil || r.Engine != agentproto.EngineDocker {
		t.Errorf("a later version replaced the list: %+v", r)
	}
	var many []agentproto.Container
	for i := range agentproto.MaxContainers + 5 {
		many = append(many, agentproto.Container{Name: fmt.Sprintf("c%d", i)})
	}
	post(agentproto.ContainerReport{Version: 1, Engine: agentproto.EngineDocker, Containers: many, Omitted: 3})
	if r, _, _ := e.svc.Containers(ctx, "web1"); r == nil || len(r.Containers) != agentproto.MaxContainers || r.Omitted != 8 {
		t.Errorf("past the cap: %d containers, %d omitted", len(r.Containers), r.Omitted)
	}
}
