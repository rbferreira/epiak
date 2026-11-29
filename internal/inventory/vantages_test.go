// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package inventory

import (
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/rbferreira/epiak/internal/agentproto"
)

// withAgent enrols an agent on host with the given announcement and policy report.
func withAgent(t *testing.T, s *Store, host string, canProbe bool, pol *agentproto.ProbePolicy) {
	t.Helper()
	raw := ""
	if pol != nil {
		b, _ := json.Marshal(pol)
		raw = string(b)
	}
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO agents (host_id, cert_serial, cert_not_after, arch, enrolled_at, can_probe, probe_policy)
			SELECT id, ?, '2027-01-01T00:00:00Z', 'amd64', '2026-10-14T12:00:00Z', ?, ? FROM hosts WHERE name = ?`, "serial-"+host, canProbe, raw, host)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func onPolicy(kinds ...string) *agentproto.ProbePolicy {
	return &agentproto.ProbePolicy{State: agentproto.PolicyOn, Targets: []string{"192.0.2.0/24"}, Kinds: kinds, RunsPerMinute: 30}
}

func fieldCode(err error) string {
	var fe *FieldError
	if errors.As(err, &fe) {
		return fe.Code
	}
	if err != nil {
		return err.Error()
	}
	return ""
}

func TestExistingChecksRunFromTheServerAlone(t *testing.T) {
	s := newStore(t)
	mustHost(t, s, "web1")
	cs, _ := s.ListChecks(ctx, "web1")
	if !slices.Equal(cs[0].Vantages, []string{VantageServer}) || cs[0].VantageRule != RuleAll || !cs[0].ServerOnly() {
		t.Errorf("default: %v %s", cs[0].Vantages, cs[0].VantageRule)
	}
	c, err := s.CreateCheck(ctx, Check{Host: "web1", Name: "web", Type: TypeTCP, Params: Params{Port: 443}, Enabled: true}, "")
	if err != nil || !slices.Equal(c.Vantages, []string{VantageServer}) {
		t.Errorf("created: %v %v", c.Vantages, err)
	}
}

func TestVantagesAreStoredAndChecked(t *testing.T) {
	s := newStore(t)
	mustHost(t, s, "web1")
	mustHost(t, s, "edge")
	mustHost(t, s, "old")
	mustHost(t, s, "off")
	mustHost(t, s, "pingonly")
	mustHost(t, s, "noagent")
	withAgent(t, s, "edge", true, onPolicy("tcp", "http"))
	withAgent(t, s, "old", false, nil)
	withAgent(t, s, "off", true, &agentproto.ProbePolicy{State: agentproto.PolicyOff})
	withAgent(t, s, "pingonly", true, onPolicy("ping"))

	base := Check{Host: "web1", Name: "web", Type: TypeTCP, Params: Params{Port: 443}, Enabled: true}
	for name, tc := range map[string]struct {
		c    func(Check) Check
		code string
	}{
		"none":     {func(c Check) Check { c.Vantages = []string{}; return c }, "vantage_required"},
		"bad form": {func(c Check) Check { c.Vantages = []string{"edge"}; return c }, "vantage_invalid"},
		"reserved": {func(c Check) Check { c.Vantages = []string{"agent:server"}; return c }, "vantage_reserved_name"},
		"no host":  {func(c Check) Check { c.Vantages = []string{"agent:ghost"}; return c }, "vantage_agent_unknown"},
		"no agent": {func(c Check) Check { c.Vantages = []string{"agent:noagent"}; return c }, "vantage_agent_unknown"},
		"too old":  {func(c Check) Check { c.Vantages = []string{"agent:old"}; return c }, "vantage_agent_too_old"},
		"off":      {func(c Check) Check { c.Vantages = []string{"agent:off"}; return c }, "vantage_agent_off"},
		"kind":     {func(c Check) Check { c.Vantages = []string{"agent:pingonly"}; return c }, "vantage_kind_not_allowed"},
		"rule":     {func(c Check) Check { c.Vantages, c.VantageRule = []string{"server"}, "most"; return c }, "invalid_choice"},
		"speed": {func(c Check) Check {
			c.Type, c.Params, c.IntervalS, c.Vantages = TypeSpeed, Params{PlanDownMbps: 100}, 3600, []string{"agent:edge"}
			return c
		}, "vantage_speed"},
		"secret": {func(c Check) Check {
			c.Type, c.Params, c.Vantages = TypeHTTP, Params{URL: "https://192.0.2.4/", AuthKind: "bearer"}, []string{"agent:edge"}
			return c
		}, "vantage_secret_not_allowed"},
		"post": {func(c Check) Check {
			c.Type, c.Params, c.Vantages = TypeHTTP, Params{URL: "https://192.0.2.4/", Method: "POST"}, []string{"agent:edge"}
			return c
		}, "vantage_request_not_allowed"},
		"content": {func(c Check) Check {
			c.Type, c.Params, c.Vantages = TypeHTTP, Params{URL: "https://192.0.2.4/", ExpectedContent: "ok"}, []string{"agent:edge"}
			return c
		}, "vantage_content_not_allowed"},
		"json": {func(c Check) Check {
			c.Type, c.Params, c.Vantages = TypeHTTP, Params{URL: "https://192.0.2.4/", JSONPath: "status", JSONOp: "exists"}, []string{"agent:edge"}
			return c
		}, "vantage_content_not_allowed"},
	} {
		c := tc.c(base)
		c.Name = "c-" + string(rune('a'+len(name)%26))
		secret := ""
		if c.Params.AuthKind != "" {
			secret = "token"
		}
		if _, err := s.CreateCheck(ctx, c, secret); fieldCode(err) != tc.code {
			t.Errorf("%s: %v, want %s", name, err, tc.code)
		}
	}

	c := base
	c.Vantages, c.VantageRule = []string{"agent:edge", "server", "agent:edge"}, RuleAny
	got, err := s.CreateCheck(ctx, c, "")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.Vantages, []string{"server", "agent:edge"}) || got.VantageRule != RuleAny || !got.FromServer() ||
		!slices.Equal(got.AgentVantages(), []string{"edge"}) {
		t.Fatalf("stored: %v %s", got.Vantages, got.VantageRule)
	}

	// An agent that later allows nothing does not lock the check: an edit that keeps it is saved.
	if err := s.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE agents SET probe_policy = '' WHERE host_id = (SELECT id FROM hosts WHERE name = 'edge')`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	got.Severity = Medium
	if got, err = s.UpdateCheck(ctx, got, ""); err != nil || !slices.Equal(got.Vantages, []string{"server", "agent:edge"}) {
		t.Fatalf("kept vantage: %v %v", got.Vantages, err)
	}
	// Agents alone: the check is no longer probed over the server's path.
	got.Vantages = []string{"agent:edge"}
	if got, err = s.UpdateCheck(ctx, got, ""); err != nil || got.FromServer() {
		t.Fatalf("agents only: %v %v", got.Vantages, err)
	}
	nodes, _ := s.Nodes(ctx)
	for _, n := range nodes {
		if n.Key == got.Key() && n.Probe {
			t.Error("a check run only from agents is marked as probed from the server")
		}
	}

	// Removing the agent's host removes the vantage: the check runs from nowhere until it is edited.
	if _, err := s.DeleteHost(ctx, "edge", hostVersion(t, s, "edge")); err != nil {
		t.Fatal(err)
	}
	after, _ := s.GetCheck(ctx, got.ID)
	if len(after.Vantages) != 0 {
		t.Errorf("after the host went: %v", after.Vantages)
	}
	if _, err := s.UpdateCheck(ctx, after, ""); fieldCode(err) != "vantage_required" {
		t.Errorf("editing a check with no vantage: %v", err)
	}
}

func hostVersion(t *testing.T, s *Store, name string) int64 {
	t.Helper()
	h, err := s.GetHost(ctx, name)
	if err != nil {
		t.Fatal(err)
	}
	return h.Version
}

func TestVantageWarnings(t *testing.T) {
	pols := []VantagePolicy{
		{Host: "lan", CanProbe: true, Report: &agentproto.ProbePolicy{State: agentproto.PolicyOn, Targets: []string{"192.0.2.0/24"}, Kinds: []string{"tcp", "http"}, Ports: []int{443}}},
		{Host: "off", CanProbe: true, Report: &agentproto.ProbePolicy{State: agentproto.PolicyOff}},
	}
	for _, tc := range []struct {
		c    Check
		want []VantageWarning
	}{
		{Check{Type: TypeTCP, Params: Params{Address: "192.0.2.4", Port: 443}, Vantages: []string{"agent:lan"}}, nil},
		{Check{Type: TypeTCP, Params: Params{Address: "198.51.100.4", Port: 443}, Vantages: []string{"agent:lan"}},
			[]VantageWarning{{"agent:lan", "vantage_outside_scope"}}},
		{Check{Type: TypeTCP, Params: Params{Address: "192.0.2.4", Port: 22}, Vantages: []string{"agent:lan"}},
			[]VantageWarning{{"agent:lan", "vantage_port_not_allowed"}}},
		{Check{Type: TypeHTTP, Params: Params{URL: "https://shop.example.com/"}, Vantages: []string{"server", "agent:lan", "agent:off"}},
			[]VantageWarning{{"agent:lan", "vantage_name_unlisted"}}},
		{Check{Type: TypeHTTP, Params: Params{URL: "http://192.0.2.9/"}, Vantages: []string{"agent:lan"}},
			[]VantageWarning{{"agent:lan", "vantage_port_not_allowed"}}},
		// An empty address follows the host's.
		{Check{Type: TypeTCP, Params: Params{Port: 443}, Vantages: []string{"agent:lan"}}, nil},
	} {
		if got := VantageWarnings(tc.c, "192.0.2.50", pols); !slices.Equal(got, tc.want) {
			t.Errorf("%+v: %v, want %v", tc.c.Params, got, tc.want)
		}
	}
}

func TestVantageMethodIsComparedInUpperCase(t *testing.T) {
	v := VantagePolicy{Host: "edge", CanProbe: true, Report: onPolicy("http")}
	for method, want := range map[string]string{"": "", "get": "", "Head": "", "post": "vantage_request_not_allowed", "DELETE": "vantage_request_not_allowed"} {
		c := Check{Type: TypeHTTP, Params: Params{URL: "https://192.0.2.4/", Method: method}}
		if got := fieldCode(CheckVantage(c, v)); got != want {
			t.Errorf("method %q: %q, want %q", method, got, want)
		}
	}
}

func TestWriteVantagesFailsWhenTheHostIsGone(t *testing.T) {
	s := newStore(t)
	mustHost(t, s, "web1")
	c, err := s.CreateCheck(ctx, Check{Host: "web1", Name: "web", Type: TypeTCP, Params: Params{Port: 443}, Enabled: true}, "")
	if err != nil {
		t.Fatal(err)
	}
	c.Vantages = []string{"server", "agent:ghost"}
	err = s.db.Write(ctx, func(tx *sql.Tx) error { return writeVantages(ctx, tx, c.ID, c) })
	if fieldCode(err) != "vantage_agent_unknown" {
		t.Errorf("a vanished host: %v", err)
	}
}
