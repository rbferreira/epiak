// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"github.com/rbferreira/epiak/internal/agentproto"
	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/server"
)

// vantageAgent is one agent the check editor may offer as a vantage (spec 092,
// contracts/rest-api.yaml): what its host allows, as the agent reported it, read-only.
type vantageAgent struct {
	Host      string                  `json:"host"`
	Connected bool                    `json:"connected"`
	Eligible  bool                    `json:"eligible"`
	Reason    string                  `json:"reason,omitempty" i18n:"code"` // agent_too_old, off, ignored
	File      string                  `json:"file_reason,omitempty" i18n:"translated"`
	Policy    *agentproto.ProbePolicy `json:"policy,omitempty"`
}

// listVantageAgents lists every host with an agent and whether the server may run checks from it.
func (a *API) listVantageAgents(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	pols, err := a.Inventory.VantagePolicies(r.Context())
	if err != nil {
		return err
	}
	out := make([]vantageAgent, 0, len(pols))
	for _, p := range pols {
		v := vantageAgent{Host: p.Host, Connected: a.Agents.Connected(p.Host), Policy: p.Report}
		_, on := p.Policy()
		switch {
		case !p.CanProbe:
			v.Reason = "agent_too_old"
		case p.Report == nil || p.Report.State == agentproto.PolicyOff:
			v.Reason = "off"
		case p.Report.State == agentproto.PolicyIgnored || !on:
			v.Reason = "ignored"
			v.File = a.fileReason(r, p.Report.Reason)
		default:
			v.Eligible = true
		}
		if v.Policy != nil && v.Policy.Reason != "" {
			cp := *v.Policy
			cp.Reason = a.fileReason(r, cp.Reason)
			v.Policy = &cp
		}
		out = append(out, v)
	}
	server.WriteJSON(w, http.StatusOK, out)
	return nil
}

// fileReason words the reason an agent gave for an ignored host file, as for actions.d files.
func (a *API) fileReason(r *http.Request, reason string) string {
	code, ok := strings.CutPrefix(reason, "@")
	if !ok || a.Renderer == nil {
		return reason
	}
	lang := a.Renderer.Catalog.Negotiate(server.LanguageFrom(r.Context()), r.Header.Get("Accept-Language"))
	parts := strings.Split(code, "|")
	params := map[string]any{}
	for j, p := range parts[1:] {
		params[strconv.Itoa(j+1)] = p
	}
	return a.Renderer.Catalog.Message(lang, "agent_file_"+parts[0], params)
}

// vantageWarnings says which agents of c may not reach its target; nil for a check run from the
// server alone, which never asks the database.
// A list of checks reads the policies and the addresses once and passes them (vi); one check asks
// for them itself (vi nil).
func (a *API) vantageWarnings(ctx context.Context, c inventory.Check, vi *vantageInputs) []inventory.VantageWarning {
	if c.ServerOnly() {
		return nil
	}
	if vi == nil {
		vi = &vantageInputs{}
		if c.Host != "" && c.Params.Address == "" {
			if h, err := a.Inventory.GetHost(ctx, c.Host); err == nil {
				vi.addr = map[string]string{h.Name: h.Address}
			}
		}
	}
	if !vi.loaded {
		vi.loaded = true
		var err error
		if vi.pols, err = a.Inventory.VantagePolicies(ctx); err != nil {
			vi.failed = true
		}
	}
	if vi.failed {
		return nil
	}
	addr := ""
	if c.Host != "" && c.Params.Address == "" {
		addr = vi.addr[c.Host]
	}
	return inventory.VantageWarnings(c, addr, vi.pols)
}

// vantageInputs is what vantageWarnings reads for a check: every agent's policy and the address of
// each host.
type vantageInputs struct {
	pols   []inventory.VantagePolicy
	loaded bool // pols were asked for: a list of server-only checks never asks
	failed bool
	addr   map[string]string
}
