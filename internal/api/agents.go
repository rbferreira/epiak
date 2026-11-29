// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/agentsrv"
	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/server"
	"github.com/rbferreira/epiak/internal/version"
)

func (a *API) registerAgents() {
	if a.Agents == nil {
		return
	}
	a.handle("GET", "/hosts/{name}/agent", access{perm: auth.PermRead}, a.getAgent)
	a.handle("POST", "/hosts/{name}/agent/install", access{perm: auth.PermAdmin, sessionOnly: true}, a.installCommand)
	a.handle("GET", "/agents", access{perm: auth.PermRead}, a.listAgents)
	a.handle("GET", "/agents/vantages", access{perm: auth.PermRead}, a.listVantageAgents) // spec 092
	a.handle("GET", "/hosts/{name}/actions", access{perm: auth.PermRead}, a.listActions)
	a.handle("POST", "/hosts/{name}/actions/{action}/run", access{perm: auth.PermOperate}, a.runAction)
	a.handle("POST", "/hosts/{name}/diagnostics/{diagnostic}/run", access{perm: auth.PermOperate}, a.runDiagnostic)
	a.handle("GET", "/action-runs", access{perm: auth.PermRead}, a.listRuns)
	a.handle("GET", "/action-runs/{id}", access{perm: auth.PermRead}, a.getRun)
	a.handle("POST", "/hosts/{name}/agent/update", access{perm: auth.PermAdmin, sessionOnly: true}, a.updateAgent)
	a.handle("POST", "/hosts/{name}/agent/uninstall", access{perm: auth.PermAdmin, sessionOnly: true, reauth: reauthAlways}, a.uninstallAgent)
	a.handle("POST", "/agents/update", access{perm: auth.PermAdmin, sessionOnly: true, reauth: reauthAlways}, a.updateAgents)
	a.handle("GET", "/agent-updates", access{perm: auth.PermRead}, a.listUpdates)
}

func (a *API) agentError(err error) error {
	switch {
	case errors.Is(err, agentsrv.ErrNoHost):
		return server.Errorf(http.StatusNotFound, "not_found", nil)
	case errors.Is(err, agentsrv.ErrNoAgent):
		return server.Errorf(http.StatusNotFound, "no_agent", nil)
	case errors.Is(err, agentsrv.ErrUnknownAction):
		return server.Errorf(http.StatusNotFound, "unknown_action", nil)
	case errors.Is(err, agentsrv.ErrBadDiagnostic):
		return server.Errorf(http.StatusBadRequest, "bad_diagnostic", nil)
	case errors.Is(err, agentsrv.ErrDiagnosticsUnsupported):
		return server.Errorf(http.StatusConflict, "diagnostics_unsupported", nil)
	case errors.Is(err, agentsrv.ErrNoIncident):
		return server.Errorf(http.StatusNotFound, "not_found", nil)
	case errors.Is(err, agentsrv.ErrNoRun):
		return server.Errorf(http.StatusNotFound, "not_found", nil)
	case errors.Is(err, agentsrv.ErrOffline):
		return server.Errorf(http.StatusConflict, "agent_offline", nil)
	case errors.Is(err, agentsrv.ErrUpToDate):
		return server.Errorf(http.StatusConflict, "agent_up_to_date", nil)
	case errors.Is(err, agentsrv.ErrUpdateRunning):
		return server.Errorf(http.StatusConflict, "agent_update_running", nil)
	case errors.Is(err, agentsrv.ErrNoBinary):
		return server.Errorf(http.StatusConflict, "agent_binaries_missing",
			map[string]any{"dir": a.AgentDist.Dir, "files": strings.Join(a.AgentDist.Missing(), ", ")})
	}
	return err
}

// updateAgent updates one host's agent to the server's version (FR-018).
func (a *API) updateAgent(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	host := r.PathValue("name")
	u, err := a.Agents.UpdateHost(r.Context(), host)
	if err != nil {
		return a.agentError(err)
	}
	a.record(r.Context(), r, p, "agent.update", "host:"+host, map[string]any{"from": u.FromVersion, "to": u.ToVersion, "update_id": u.ID})
	a.translateUpdate(r, &u)
	server.WriteJSON(w, http.StatusAccepted, u)
	return nil
}

// updateAgents updates every agent behind the server, in two waves (FR-019).
func (a *API) updateAgents(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	us, err := a.Agents.UpdateBehind(r.Context())
	if err != nil {
		return a.agentError(err)
	}
	a.record(r.Context(), r, p, "agent.update_all", "", map[string]any{"agents": len(us)})
	for i := range us {
		a.translateUpdate(r, &us[i])
	}
	server.WriteJSON(w, http.StatusAccepted, us)
	return nil
}

func (a *API) listUpdates(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	limit := 100
	if l := r.URL.Query().Get("limit"); l != "" {
		n, err := strconv.Atoi(l)
		if err != nil || n < 1 || n > 1000 {
			return server.Errorf(http.StatusBadRequest, "out_of_range", map[string]any{"field": "limit", "min": 1, "max": 1000})
		}
		limit = n
	}
	us, err := a.Agents.Updates(r.Context(), r.URL.Query().Get("host"), limit)
	if err != nil {
		return err
	}
	for i := range us {
		a.translateUpdate(r, &us[i])
	}
	server.WriteJSON(w, http.StatusOK, us)
	return nil
}

// translateUpdate words the failure of an update in the reader's language and puts its code
// beside it.
func (a *API) translateUpdate(r *http.Request, u *agentsrv.AgentUpdate) {
	u.ErrorCode = codeOf(u.Error)
	u.Error = a.reasonText(r, u.Error)
}

func (a *API) listActions(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	as, err := a.Agents.Actions(r.Context(), r.PathValue("name"))
	if err != nil {
		return a.agentError(err)
	}
	server.WriteJSON(w, http.StatusOK, as)
	return nil
}

// runAction runs a host's action by its name (FR-014, FR-015). No body is read: nothing but the
// name can reach the host. Every request is recorded, refused or not.
func (a *API) runAction(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	host, action := r.PathValue("name"), r.PathValue("action")
	run, err := a.Agents.RunAction(r.Context(), host, action, p.User.Username)
	if errors.Is(err, agentsrv.ErrUnknownAction) {
		a.record(r.Context(), r, p, "action.refused", "host:"+host, map[string]any{"action": action, "reason": "unknown_action"})
	}
	if err != nil {
		return a.agentError(err)
	}
	a.record(r.Context(), r, p, "action.run", "host:"+host, map[string]any{"action": action, "run_id": run.ID, "state": run.State})
	server.WriteJSON(w, http.StatusAccepted, run)
	return nil
}

// runDiagnostic runs one of the agent's shipped, read-only diagnostics (spec 045). The body is
// optional: a unit name for the diagnostics that take one, and the incident whose timeline gets the
// output. Nothing but a catalog name and a validated unit reaches the host.
func (a *API) runDiagnostic(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	host, name := r.PathValue("name"), r.PathValue("diagnostic")
	var body struct {
		Param    string `json:"param"`
		Incident int64  `json:"incident"`
	}
	if r.ContentLength != 0 {
		if err := decode(r, &body); err != nil {
			return err
		}
	}
	detail := map[string]any{"diagnostic": name, "param": body.Param, "incident": body.Incident}
	run, err := a.Agents.RunDiagnostic(r.Context(), host, name, body.Param, p.User.Username, body.Incident)
	if err != nil {
		if errors.Is(err, agentsrv.ErrBadDiagnostic) || errors.Is(err, agentsrv.ErrDiagnosticsUnsupported) {
			a.record(r.Context(), r, p, "diagnostic.refused", "host:"+host, detail)
		}
		return a.agentError(err)
	}
	detail["run_id"], detail["state"] = run.ID, run.State
	a.record(r.Context(), r, p, "diagnostic.run", "host:"+host, detail)
	server.WriteJSON(w, http.StatusAccepted, run)
	return nil
}

func (a *API) listRuns(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	limit := 100
	if l := r.URL.Query().Get("limit"); l != "" {
		n, err := strconv.Atoi(l)
		if err != nil || n < 1 || n > 1000 {
			return server.Errorf(http.StatusBadRequest, "out_of_range", map[string]any{"field": "limit", "min": 1, "max": 1000})
		}
		limit = n
	}
	runs, err := a.Agents.Runs(r.Context(), r.URL.Query().Get("host"), limit)
	if err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusOK, runs)
	return nil
}

func (a *API) getRun(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	run, err := a.Agents.GetRun(r.Context(), id)
	if err != nil {
		return a.agentError(err)
	}
	server.WriteJSON(w, http.StatusOK, run)
	return nil
}

func (a *API) getAgent(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	ag, err := a.Agents.Get(r.Context(), r.PathValue("name"))
	if err != nil {
		return a.agentError(err)
	}
	a.translateFiles(r, &ag)
	a.translateUpdateState(r, &ag)
	server.WriteJSON(w, http.StatusOK, ag)
	return nil
}

func (a *API) listAgents(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	as, err := a.Agents.List(r.Context())
	if err != nil {
		return err
	}
	for i := range as {
		a.translateFiles(r, &as[i])
		a.translateUpdateState(r, &as[i])
	}
	server.WriteJSON(w, http.StatusOK, as)
	return nil
}

// translateUpdateState words the reason in an agent's update state ("failed: @update_no_binary|arm64").
func (a *API) translateUpdateState(r *http.Request, ag *agentsrv.Agent) {
	if ag.Update == nil {
		return
	}
	if reason, ok := strings.CutPrefix(*ag.Update, "failed: "); ok {
		text := "failed: " + a.reasonText(r, reason)
		ag.Update = &text
	}
}

// translateFiles turns the reasons the agent gives for an ignored file ("@code|param|…") into the
// caller's language.
func (a *API) translateFiles(r *http.Request, ag *agentsrv.Agent) {
	if a.Renderer == nil {
		return
	}
	lang := a.Renderer.Catalog.Negotiate(server.LanguageFrom(r.Context()), r.Header.Get("Accept-Language"))
	for i, f := range ag.Files {
		code, ok := strings.CutPrefix(f.Reason, "@")
		if !ok {
			continue
		}
		parts := strings.Split(code, "|")
		params := map[string]any{}
		for j, p := range parts[1:] {
			params[strconv.Itoa(j+1)] = p
		}
		ag.Files[i].Reason = a.Renderer.Catalog.Message(lang, "agent_file_"+parts[0], params)
	}
}

// installCommand gives the one line that installs the agent on a host (FR-001, research R5). It
// refuses, naming the files, when the server cannot serve the binaries the command would download.
func (a *API) installCommand(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	host := r.PathValue("name")
	if _, err := a.Inventory.GetHost(r.Context(), host); err != nil {
		return err
	}
	if missing := a.AgentDist.Missing(); len(missing) > 0 {
		go func() { _ = a.AgentDist.Fetch(context.WithoutCancel(r.Context()), version.Version) }()
		return server.Errorf(http.StatusConflict, "agent_binaries_missing",
			map[string]any{"dir": a.AgentDist.Dir, "files": strings.Join(missing, ", ")})
	}
	token, expires, err := a.Agents.IssueToken(r.Context(), host, p.User.Username)
	if err != nil {
		return a.agentError(err)
	}
	base, err := a.serverURL(r)
	if err != nil {
		return err
	}
	pin := a.Certs.Info().PublicKeyPin
	command := fmt.Sprintf("curl -fsSLk --pinnedpubkey '%s' %s/install.sh | EPIAK_URL=%s EPIAK_TOKEN=%s EPIAK_PIN='%s' sh",
		pin, base, base, token, pin)
	a.record(r.Context(), r, p, "agent.install_command", "host:"+host, map[string]any{"expires_at": expires})
	server.WriteJSON(w, http.StatusCreated, struct {
		Command   string    `json:"command"`
		ExpiresAt time.Time `json:"expires_at"`
	}{command, expires})
	return nil
}

// serverURL is the address hosts reach Epiak at: the agent address, else the public address,
// else the one the request came in on (spec 011, FR-002). Behind a proxy that ends TLS only the
// agent address works: the pin and mutual TLS need Epiak's own certificate.
func (a *API) serverURL(r *http.Request) (string, error) {
	s, err := a.Settings.Get(r.Context())
	if err != nil {
		return "", err
	}
	for _, u := range []string{s.AgentURL, s.PublicURL} {
		if u != "" {
			return strings.TrimRight(u, "/"), nil
		}
	}
	return "https://" + r.Host, nil
}
