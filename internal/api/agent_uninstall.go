// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/rbferreira/epiak/internal/agentsrv"
	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/server"
)

// uninstallAgent removes the host's agent (spec 059, #82). By default it asks the agent to uninstall
// itself over its connection and revokes the agent's certificate once the agent answers done. With
// revoke_only it revokes the certificate at once and asks the agent nothing. Every request is
// recorded, refused or not.
func (a *API) uninstallAgent(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	host := r.PathValue("name")
	var body struct {
		RevokeOnly bool `json:"revoke_only"`
	}
	if r.ContentLength != 0 {
		if err := decode(r, &body); err != nil {
			return err
		}
	}
	if body.RevokeOnly {
		err := a.Agents.RevokeOnly(r.Context(), host)
		if err != nil {
			a.record(r.Context(), r, p, "agent.revoke", "host:"+host, map[string]any{"outcome": "refused"})
			return a.uninstallError(err)
		}
		a.record(r.Context(), r, p, "agent.revoke", "host:"+host, map[string]any{"outcome": "revoked"})
		a.changed(r.Context())
		server.WriteJSON(w, http.StatusOK, map[string]string{"outcome": "revoked"})
		return nil
	}
	err := a.Agents.Uninstall(r.Context(), host)
	if err != nil {
		a.record(r.Context(), r, p, "agent.uninstall", "host:"+host, map[string]any{"outcome": uninstallCode(err)})
		return a.uninstallError(err)
	}
	a.record(r.Context(), r, p, "agent.uninstall", "host:"+host, map[string]any{"outcome": "uninstalled"})
	a.changed(r.Context())
	server.WriteJSON(w, http.StatusOK, map[string]string{"outcome": "uninstalled"})
	return nil
}

// uninstallError maps the uninstall errors to the API's codes; the rest go through agentError.
func (a *API) uninstallError(err error) error {
	switch {
	case errors.Is(err, agentsrv.ErrTooOld):
		return server.Errorf(http.StatusConflict, "agent_too_old", nil)
	case errors.Is(err, agentsrv.ErrNoAnswer):
		return server.Errorf(http.StatusConflict, "agent_no_answer", nil)
	case errors.Is(err, agentsrv.ErrUninstallFailed):
		reason := strings.TrimPrefix(err.Error(), agentsrv.ErrUninstallFailed.Error()+": ")
		return server.Errorf(http.StatusConflict, "agent_uninstall_failed", map[string]any{"reason": reason})
	}
	return a.agentError(err)
}

// uninstallCode names the outcome of a refused or unanswered uninstall, for the audit log.
func uninstallCode(err error) string {
	switch {
	case errors.Is(err, agentsrv.ErrOffline):
		return "agent_offline"
	case errors.Is(err, agentsrv.ErrTooOld):
		return "agent_too_old"
	case errors.Is(err, agentsrv.ErrNoAnswer):
		return "agent_no_answer"
	case errors.Is(err, agentsrv.ErrUninstallFailed):
		return "agent_uninstall_failed"
	case errors.Is(err, agentsrv.ErrNoAgent):
		return "no_agent"
	}
	return "error"
}
