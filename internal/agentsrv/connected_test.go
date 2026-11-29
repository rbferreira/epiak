// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentsrv

import (
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/rbferreira/epiak/internal/clock"
)

func TestConnectedGaugeFollowsTheStreams(t *testing.T) {
	reg := prometheus.NewRegistry()
	s := New(Config{Clock: clock.NewFake(time.Now()), Registerer: reg})
	count := func() float64 {
		n, err := testutil.GatherAndCount(reg, "epiak_agents_connected")
		if err != nil || n != 1 {
			t.Fatalf("gauge present: %d, %v", n, err)
		}
		families, _ := reg.Gather()
		for _, f := range families {
			if f.GetName() == "epiak_agents_connected" {
				return f.GetMetric()[0].GetGauge().GetValue()
			}
		}
		return -1
	}
	if got := count(); got != 0 {
		t.Fatalf("no agents: %v", got)
	}
	s.mu.Lock()
	s.streams["web1"], s.streams["db1"] = &stream{host: "web1", done: make(chan struct{})}, &stream{host: "db1", done: make(chan struct{})}
	s.mu.Unlock()
	if got := count(); got != 2 {
		t.Errorf("two streams: %v", got)
	}
	s.closeStream("db1")
	if got := count(); got != 1 {
		t.Errorf("one stream: %v", got)
	}
}

// Spec 020: the silence of an agent belongs to its host, so disabling the host stops it alerting.
func TestAgentNodeBelongsToItsHost(t *testing.T) {
	n := Node("web1")
	if n.Host != "web1" || len(n.Parents) != 1 || n.Parents[0] != "host:web1" {
		t.Errorf("node: %+v", n)
	}
}
