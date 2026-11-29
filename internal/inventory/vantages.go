// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package inventory

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"slices"
	"strings"

	"github.com/rbferreira/epiak/internal/agentproto"
	"github.com/rbferreira/epiak/internal/probepolicy"
)

// Vantages of a check (spec 092, ADR-0021): where it runs from.
const (
	VantageServer      = "server"
	AgentVantagePrefix = "agent:"
	RuleAll            = "all" // down when every vantage that knows fails
	RuleAny            = "any" // down when one does
)

// AgentVantage is the vantage of host's agent.
func AgentVantage(host string) string { return AgentVantagePrefix + host }

// FromServer says whether the server itself runs the check. Nil vantages are the default, the
// server; an empty list is a check whose agents' hosts were all removed: it runs from nowhere.
func (c Check) FromServer() bool {
	return c.Vantages == nil || slices.Contains(c.Vantages, VantageServer)
}

// AgentVantages are the hosts whose agents run the check.
func (c Check) AgentVantages() []string {
	var out []string
	for _, v := range c.Vantages {
		if h, ok := strings.CutPrefix(v, AgentVantagePrefix); ok {
			out = append(out, h)
		}
	}
	return out
}

// ServerOnly says whether the check runs from the server alone, as every check did before spec 092.
func (c Check) ServerOnly() bool { return len(c.AgentVantages()) == 0 }

func vantageError(code string, params map[string]any) error {
	return &FieldError{Field: "vantages", Code: code, Params: params}
}

// normalizeVantages fills the defaults (the server alone, rule all), checks the form, and orders
// them: the server first, then the agents by name.
func normalizeVantages(c *Check) error {
	if c.VantageRule == "" {
		c.VantageRule = RuleAll
	}
	if c.VantageRule != RuleAll && c.VantageRule != RuleAny {
		return &FieldError{Field: "vantage_rule", Code: "invalid_choice", Params: map[string]any{"field": "vantage_rule", "allowed": "all, any"}}
	}
	if c.Vantages == nil {
		c.Vantages = []string{VantageServer}
		return nil
	}
	if len(c.Vantages) == 0 {
		return vantageError("vantage_required", nil)
	}
	server := false
	var agents []string
	for _, v := range c.Vantages {
		switch h, isAgent := strings.CutPrefix(v, AgentVantagePrefix); {
		case v == VantageServer:
			server = true
		case isAgent && h == VantageServer: // its series would share the server's label
			return vantageError("vantage_reserved_name", nil)
		case isAgent && namePattern.MatchString(h):
			if !slices.Contains(agents, h) {
				agents = append(agents, h)
			}
		default:
			return vantageError("vantage_invalid", map[string]any{"vantage": v})
		}
	}
	if len(agents) > 0 && (c.Type == TypeSpeed || c.Type == TypeLocal) {
		return vantageError("vantage_speed", nil)
	}
	slices.Sort(agents)
	out := make([]string, 0, len(agents)+1)
	if server {
		out = append(out, VantageServer)
	}
	for _, h := range agents {
		out = append(out, AgentVantage(h))
	}
	c.Vantages = out
	return nil
}

// VantagePolicy is what a host's agent allows, as the server knows it.
type VantagePolicy struct {
	Host      string
	CanProbe  bool                    // the agent announced it can run checks for the server
	Report    *agentproto.ProbePolicy // its last report; nil when it never sent one
	Connected bool                    // filled by the API, not stored
}

// Policy is the report read back as a policy; ok is false when the agent allows nothing.
func (v VantagePolicy) Policy() (probepolicy.Policy, bool) {
	if !v.CanProbe || v.Report == nil {
		return probepolicy.Policy{}, false
	}
	return probepolicy.FromReport(*v.Report)
}

// VantagePolicies lists every host with an enrolled agent, by name, with what its agent allows.
func (s *Store) VantagePolicies(ctx context.Context) ([]VantagePolicy, error) {
	rows, err := s.db.Read().QueryContext(ctx, `SELECT h.name, a.can_probe, a.probe_policy FROM agents a JOIN hosts h ON h.id = a.host_id
		ORDER BY h.name`)
	if err != nil {
		return nil, fmt.Errorf("inventory: vantage policies: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []VantagePolicy{}
	for rows.Next() {
		var v VantagePolicy
		var raw string
		if err := rows.Scan(&v.Host, &v.CanProbe, &raw); err != nil {
			return nil, err
		}
		v.Report = decodePolicy(raw)
		out = append(out, v)
	}
	return out, rows.Err()
}

func decodePolicy(raw string) *agentproto.ProbePolicy {
	if raw == "" {
		return nil
	}
	var p agentproto.ProbePolicy
	if json.Unmarshal([]byte(raw), &p) != nil {
		return nil
	}
	return &p
}

// vantagePolicy is one host's, or ErrNotFound when the host has no agent.
func vantagePolicy(ctx context.Context, q querier, host string) (VantagePolicy, error) {
	v := VantagePolicy{Host: host}
	var raw string
	err := q.QueryRowContext(ctx, `SELECT a.can_probe, a.probe_policy FROM agents a JOIN hosts h ON h.id = a.host_id WHERE h.name = ?`,
		host).Scan(&v.CanProbe, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return v, ErrNotFound
	}
	if err != nil {
		return v, fmt.Errorf("inventory: vantage of %s: %w", host, err)
	}
	v.Report = decodePolicy(raw)
	return v, nil
}

// CheckVantage says why the agent's policy would refuse every run of c, as a FieldError, or nil.
func CheckVantage(c Check, v VantagePolicy) error {
	params := map[string]any{"host": v.Host}
	if !v.CanProbe {
		return vantageError("vantage_agent_too_old", params)
	}
	pol, ok := v.Policy()
	if !ok {
		return vantageError("vantage_agent_off", params)
	}
	if !pol.AllowsKind(c.Type) {
		return vantageError("vantage_kind_not_allowed", params)
	}
	p := c.Params
	if c.usesSecret() && !pol.Allow.Secrets {
		return vantageError("vantage_secret_not_allowed", params)
	}
	if c.Type == TypeHTTP {
		method := strings.ToUpper(p.Method)
		if (method != "" && method != "GET" && method != "HEAD" || len(p.Headers) > 0 || p.Body != "") && !pol.Allow.Requests {
			return vantageError("vantage_request_not_allowed", params)
		}
		if (p.ExpectedContent != "" || p.JSONPath != "") && !pol.Allow.Content { // a JSON expectation (spec 080) reads the answer too
			return vantageError("vantage_content_not_allowed", params)
		}
	}
	return nil
}

// VantageWarning is an agent whose scope may not cover the check's target.
type VantageWarning struct {
	Vantage string `json:"vantage"`
	Code    string `json:"code"` // vantage_outside_scope, vantage_port_not_allowed, vantage_name_unlisted
}

// Target is the host and port a check connects to, as far as the server can tell; port 0 when it
// has none. hostAddress fills an empty address.
func (c Check) Target(hostAddress string) (string, int) {
	p := c.Params
	addr := p.Address
	if addr == "" {
		addr = hostAddress
	}
	switch c.Type {
	case TypePing:
		return addr, 0
	case TypeTCP, TypeTLS:
		return addr, p.Port
	case TypeDNS:
		if p.Server == "" {
			return "", 0
		}
		h, port, err := net.SplitHostPort(p.Server)
		if err != nil {
			return p.Server, 53
		}
		n := 0
		_, _ = fmt.Sscan(port, &n)
		return h, n
	case TypeHTTP:
		u, err := url.Parse(p.URL)
		if err != nil {
			return "", 0
		}
		port := 80
		if u.Scheme == "https" {
			port = 443
		}
		if u.Port() != "" {
			_, _ = fmt.Sscan(u.Port(), &port)
		}
		return u.Hostname(), port
	}
	return "", 0
}

// VantageWarnings says which of c's agents may not reach its target, by what each reported.
func VantageWarnings(c Check, hostAddress string, policies []VantagePolicy) []VantageWarning {
	host, port := c.Target(hostAddress)
	if host == "" {
		return nil
	}
	var out []VantageWarning
	for _, h := range c.AgentVantages() {
		i := slices.IndexFunc(policies, func(v VantagePolicy) bool { return v.Host == h })
		if i < 0 {
			continue
		}
		pol, ok := policies[i].Policy()
		if !ok {
			continue // the agent allows nothing: its row says so
		}
		code := ""
		switch pol.Covers(host, port) {
		case probepolicy.NotCovered:
			code = "vantage_outside_scope"
		case probepolicy.PortNotAllowed:
			code = "vantage_port_not_allowed"
		case probepolicy.DependsOnName:
			code = "vantage_name_unlisted"
		}
		if code != "" {
			out = append(out, VantageWarning{Vantage: AgentVantage(h), Code: code})
		}
	}
	return out
}

// checkNewVantages refuses an agent vantage c adds to prev, the vantages it had, that its agent
// would refuse. A vantage it already had is not checked again: an agent that later allows less
// refuses its runs, and the check's page says so, but the check stays editable.
func checkNewVantages(ctx context.Context, q querier, c Check, prev []string) error {
	for _, h := range c.AgentVantages() {
		if slices.Contains(prev, AgentVantage(h)) {
			continue
		}
		v, err := vantagePolicy(ctx, q, h)
		if errors.Is(err, ErrNotFound) {
			return vantageError("vantage_agent_unknown", map[string]any{"host": h})
		}
		if err != nil {
			return err
		}
		if err := CheckVantage(c, v); err != nil {
			return err
		}
	}
	return nil
}

// writeVantages stores c's vantages and rule on its row.
func writeVantages(ctx context.Context, tx *sql.Tx, id int64, c Check) error {
	if _, err := tx.ExecContext(ctx, `UPDATE checks SET vantage_server = ?, vantage_rule = ? WHERE id = ?`, c.FromServer(), c.VantageRule, id); err != nil {
		return fmt.Errorf("inventory: check vantages: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM check_vantages WHERE check_id = ?`, id); err != nil {
		return fmt.Errorf("inventory: check vantages: %w", err)
	}
	for _, h := range c.AgentVantages() {
		res, err := tx.ExecContext(ctx, `INSERT INTO check_vantages (check_id, host_id) SELECT ?, id FROM hosts WHERE name = ?`, id, h)
		if err != nil {
			return fmt.Errorf("inventory: check vantages: %w", err)
		}
		if n, err := res.RowsAffected(); err != nil || n != 1 { // the host went away since the form was checked
			return vantageError("vantage_agent_unknown", map[string]any{"host": h})
		}
	}
	return nil
}

// vantagesOf builds a check's vantages from its row: the server flag and the agents' names.
func vantagesOf(server bool, agentsJSON string) []string {
	var agents []string
	_ = json.Unmarshal([]byte(agentsJSON), &agents)
	slices.Sort(agents)
	out := make([]string, 0, len(agents)+1)
	if server {
		out = append(out, VantageServer)
	}
	for _, h := range agents {
		out = append(out, AgentVantage(h))
	}
	return out
}
