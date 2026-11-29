// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package demo

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/version"
)

// agentSpec is a host whose agent the demo enrolls, and what that agent would report of its
// machine (spec 087, part 1). Nothing connects: the series are generated, and the server is told
// the agent was heard (Hold).
type agentSpec struct {
	host string
	// silent: the one agent of spec 086, left behind long ago, which the server reports silent.
	silent bool
	// policy is what the host's vantage file allows, as the agent reported it (spec 092).
	policy agentproto.ProbePolicy
	// What the updates cache says: pending, of them security, and since when security ones are
	// counted. A window of the rules is never crossed (seven days): the demo opens nothing by itself.
	updates, security int
	securityDays      float64
	// rebootDays is how long a reboot has been required; 0: not required.
	rebootDays float64
}

// demoAgents lists the agents of the demo.
func demoAgents() []agentSpec {
	off := agentproto.ProbePolicy{State: agentproto.PolicyOff}
	return []agentSpec{
		{host: "docker1", policy: off, updates: 14, security: 3, securityDays: 4, rebootDays: 3},
		{host: "web1", policy: off, updates: 6},
		{host: "git1", policy: off, updates: 22, security: 5, securityDays: 5},
		{host: "offsite1", updates: 9, security: 1, securityDays: 2, rebootDays: 0,
			policy: agentproto.ProbePolicy{State: agentproto.PolicyOn, Path: "/etc/epiak/vantage.yaml",
				Targets: []string{"www.example.com", "192.0.2.0/24"}, Ports: []int{80, 443}, Kinds: []string{"ping", "tcp", "http", "tls"},
				RunsPerMinute: 30}},
		{host: "nas1", silent: true},
	}
}

func (sc *Scenario) agent(host string) *agentSpec {
	for i := range sc.agents {
		if sc.agents[i].host == host {
			return &sc.agents[i]
		}
	}
	return nil
}

// seedAgents enrolls the agents. The silent one is spec 086's, as it was left long ago: an old
// version that has not been heard from for weeks. The others are the current version and heard
// just now; the running demo keeps them heard (RunAgents).
func (d *Demo) seedAgents(ctx context.Context, database *db.DB) error {
	sc := d.Scenario
	err := database.Write(ctx, func(tx *sql.Tx) error {
		for i, a := range sc.agents {
			v, seen, probe := version.Version, sc.Now, true
			if a.silent {
				v, seen, probe = "0.0.7", sc.Now.Add(-19*24*time.Hour), false
			}
			raw := ""
			if !a.silent {
				b, _ := json.Marshal(a.policy)
				raw = string(b)
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO agents (host_id, cert_serial, cert_not_after, version, arch, enrolled_at, last_seen_at,
				can_probe, probe_policy) VALUES ((SELECT id FROM hosts WHERE name = ?), ?, ?, ?, 'amd64', ?, ?, ?, ?)`,
				a.host, fmt.Sprintf("demo-%04d", i+1), db.FormatTime(sc.Now.AddDate(0, 6, 0)), v,
				db.FormatTime(sc.Start.Add(-30*24*time.Hour)), db.FormatTime(seen), probe, raw); err != nil {
				return fmt.Errorf("demo: agent of %s: %w", a.host, err)
			}
		}
		return nil
	})
	return err
}

// AgentHolder is what keeps an agent shown as connected: agentsrv.Service.
type AgentHolder interface{ Hold(host string) }

// RunAgents keeps the demo's agents heard, as their heartbeats would, until ctx ends.
func (d *Demo) RunAgents(ctx context.Context, h AgentHolder, clk clock.Clock) {
	hold := func() {
		for _, a := range d.Scenario.agents {
			if !a.silent {
				h.Hold(a.host)
			}
		}
	}
	hold()
	t := clk.NewTicker(LiveStep)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C():
			hold()
		}
	}
}
