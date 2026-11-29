// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentsrv

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/rbferreira/epiak/internal/agentproto"
)

// What an agent reports is bounded and filtered again on the server: a rogue or buggy enrolled
// agent cannot store oversized fields, thousands of ports, labels outside the allow-list or an id
// that is not one (spec 081, FR-013).
func TestContainerListIsBounded(t *testing.T) {
	e := newEnv(t)
	a, _, _ := e.enroll(e.token("web1"))
	var ports []agentproto.ContainerPort
	for i := range 1500 {
		ports = append(ports, agentproto.ContainerPort{IP: strings.Repeat("9", 100), Private: i, Proto: strings.Repeat("t", 100)})
	}
	big := strings.Repeat("é", 20000)
	rep := agentproto.ContainerReport{Version: 1, Engine: agentproto.EngineDocker, EngineVersion: big, Containers: []agentproto.Container{
		{Name: "evil", ID: strings.Repeat("a", 64), Image: "busybox", ImageID: big, State: big, Health: big, RestartPolicy: big, NetworkMode: big,
			Ports: ports, Labels: map[string]string{
				"com.docker.compose.project":                    big,
				"traefik.http.middlewares.auth.basicauth.users": "admin:$apr1$secret",
			}},
		{Name: "bad-id", ID: "../../etc/passwd", Image: "busybox"},
		{Name: "long-id", ID: strings.Repeat("a", 65), Image: "busybox"},
		{Name: "long-engine-name", EngineName: strings.Repeat("n", 256), Image: "busybox"},
		{Name: "fine", ID: strings.Repeat("b", 64), Image: "busybox", Labels: map[string]string{"coolify.managed": "true"}},
	}}
	b, _ := json.Marshal(agentproto.Results{Containers: &rep})
	if len(b) >= maxResults {
		t.Fatalf("the fixture (%d bytes) does not fit a results body", len(b))
	}
	if code, body := a.post(t, e.srv.URL, agentproto.PathResults, b); code != 204 {
		t.Fatalf("results: %d %s", code, body)
	}
	r, _, err := e.svc.Containers(ctx, "web1")
	if err != nil || r == nil {
		t.Fatalf("list: %+v %v", r, err)
	}
	if len(r.Containers) != 2 || r.Containers[0].Name != "evil" || r.Containers[1].Name != "fine" {
		t.Fatalf("kept %+v", r.Containers)
	}
	c := r.Containers[0]
	if len(c.Ports) != maxPorts || len(c.Ports[0].IP) > 45 || len(c.Ports[0].Proto) > maxContainerText {
		t.Errorf("ports: %d, %+v", len(c.Ports), c.Ports[0])
	}
	for name, v := range map[string]string{"image id": c.ImageID, "state": c.State, "health": c.Health, "restart policy": c.RestartPolicy,
		"network mode": c.NetworkMode, "engine version": r.EngineVersion} {
		if len(v) > maxContainerName {
			t.Errorf("%s: %d bytes stored", name, len(v))
		}
	}
	if len(c.Labels) != 1 || len(c.Labels["com.docker.compose.project"]) > maxLabelValue {
		t.Errorf("labels: %v", c.Labels)
	}
	if got, _ := json.Marshal(r); len(got) > 16<<10 {
		t.Errorf("a hostile container stored as %d bytes", len(got))
	}
}
