// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentsrv

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/rbferreira/epiak/internal/agentproto"
)

// The host's package follows the hello and every change; the agent's answer and its services show
// in the agent's view (spec 005, agent-protocol.md).
func TestPackageFollowsTheHello(t *testing.T) {
	e := newEnv(t)
	linux := agentproto.Package{ID: "linux", Version: 1, Collectors: []string{"cpu"},
		Keep: []agentproto.KeepRule{{Name: "node_cpu_seconds_total"}}}
	e.svc.cfg.PackageFor = func(_ context.Context, host string) (agentproto.Package, error) {
		if host != "web1" {
			t.Errorf("package asked for %s", host)
		}
		return linux, nil
	}
	a, _, _ := e.enroll(e.token("web1"))
	_, sc, closeStream := openStream(t, e, a, "0.3.0")
	defer closeStream()
	next := func() agentproto.Request {
		t.Helper()
		var req agentproto.Request
		if !sc.Scan() || json.Unmarshal(sc.Bytes(), &req) != nil {
			t.Fatalf("no request: %v", sc.Err())
		}
		return req
	}
	if req := next(); req.Type != agentproto.TypePackage || req.Package == nil || req.Package.ID != "linux" {
		t.Fatalf("after the hello: %+v", req)
	}
	// A change of the host's package is sent at once.
	linux.Version = 2
	e.svc.SendPackage(ctx, "web1")
	if req := next(); req.Package == nil || req.Package.Version != 2 {
		t.Fatalf("after a change: %+v", req)
	}
	res, _ := json.Marshal(agentproto.Results{Package: &agentproto.PackageResult{ID: "linux", Version: 2, Applied: true}})
	if code, body := a.post(t, e.srv.URL, agentproto.PathResults, res); code != 204 {
		t.Fatalf("results: %d %s", code, body)
	}
	hb, _ := json.Marshal(agentproto.Heartbeat{Version: "0.3.0", Buffer: agentproto.BufferOK, Services: []string{"pveproxy"}})
	if code, body := a.post(t, e.srv.URL, agentproto.PathHeartbeat, hb); code != 204 {
		t.Fatalf("heartbeat: %d %s", code, body)
	}
	ag, err := e.svc.Get(ctx, "web1")
	if err != nil {
		t.Fatal(err)
	}
	if ag.Package == nil || !ag.Package.Applied || ag.Package.Version != 2 || !slices.Equal(ag.Services, []string{"pveproxy"}) {
		t.Errorf("agent: package %+v, services %v", ag.Package, ag.Services)
	}
	// A heartbeat without services keeps the last ones (they come once an hour).
	hb, _ = json.Marshal(agentproto.Heartbeat{Version: "0.3.0", Buffer: agentproto.BufferOK})
	a.post(t, e.srv.URL, agentproto.PathHeartbeat, hb)
	if ag, _ := e.svc.Get(ctx, "web1"); !slices.Equal(ag.Services, []string{"pveproxy"}) {
		t.Errorf("services after a plain heartbeat: %v", ag.Services)
	}
}

// A collector added to a package reaches only the agents that announce it (spec 081, FR-001): an
// agent already deployed, which refuses a package naming a collector it does not know, gets the
// package without it, at the hello and on every change.
func TestPackageCollectorsFollowTheAgent(t *testing.T) {
	e := newEnv(t)
	linux := agentproto.Package{ID: "linux", Version: 5, Collectors: []string{"cpu", "systemd_failed", "docker"},
		Keep: []agentproto.KeepRule{{Name: "epiak_.*"}}}
	e.svc.cfg.PackageFor = func(context.Context, string) (agentproto.Package, error) { return linux, nil }
	for _, tc := range []struct {
		name    string
		headers []string
		want    []string
	}{
		{"old agent, new server", nil, []string{"cpu", "systemd_failed"}},
		{"new agent, new server", []string{agentproto.HeaderCollectors, "cpu,systemd_failed,docker,hwmon"},
			[]string{"cpu", "systemd_failed", "docker"}},
	} {
		host := "web" + string(rune('1'+len(tc.headers)))
		if host != "web1" {
			e.addHost(host)
		}
		a, _, _ := e.enroll(e.token(host))
		_, sc, closeStream := openStream(t, e, a, "0.3.0", tc.headers...)
		next := func() agentproto.Request {
			t.Helper()
			var req agentproto.Request
			if !sc.Scan() || json.Unmarshal(sc.Bytes(), &req) != nil {
				t.Fatalf("%s: no request: %v", tc.name, sc.Err())
			}
			return req
		}
		if req := next(); req.Package == nil || !slices.Equal(req.Package.Collectors, tc.want) {
			t.Errorf("%s: after the hello: %+v", tc.name, req.Package)
		}
		e.svc.SendPackage(ctx, host)
		if req := next(); req.Package == nil || !slices.Equal(req.Package.Collectors, tc.want) || len(req.Package.Keep) != 1 {
			t.Errorf("%s: after a change: %+v", tc.name, req.Package)
		}
		closeStream()
	}
	if !slices.Equal(linux.Collectors, []string{"cpu", "systemd_failed", "docker"}) {
		t.Errorf("the package itself changed: %v", linux.Collectors)
	}
}

// A package cut for one stream is queued on that stream, not on whichever the host has by the time
// it is sent: an agent that reconnected meanwhile may know other collectors, and gets its own
// package at its hello.
func TestPackageGoesToTheStreamItWasCutFor(t *testing.T) {
	e := newEnv(t)
	oldStream := &stream{host: "web1", send: make(chan agentproto.Request, 4), done: make(chan struct{}), collectors: []string{"cpu", "docker"}}
	newStream := &stream{host: "web1", send: make(chan agentproto.Request, 4), done: make(chan struct{})}
	e.svc.mu.Lock()
	e.svc.streams["web1"] = oldStream
	e.svc.mu.Unlock()
	e.svc.cfg.PackageFor = func(context.Context, string) (agentproto.Package, error) {
		// The agent reconnects while the package is being cut.
		e.svc.mu.Lock()
		e.svc.streams["web1"] = newStream
		e.svc.mu.Unlock()
		return agentproto.Package{ID: "linux", Version: 1, Collectors: []string{"cpu", "docker"}}, nil
	}
	e.svc.SendPackage(ctx, "web1")
	if len(newStream.send) != 0 {
		t.Errorf("the package cut for the old stream reached the new one: %+v", <-newStream.send)
	}
	if len(oldStream.send) != 1 {
		t.Errorf("the old stream has %d requests", len(oldStream.send))
	}
}
