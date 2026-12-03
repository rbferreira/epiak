// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/rbferreira/epiak/internal/ai"
	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/hostaccess"
	"github.com/rbferreira/epiak/internal/investigate"
	"github.com/rbferreira/epiak/internal/server"
)

// Spec 104 (proof of concept): accesses that let the AI into a host over SSH, and its sessions on
// an incident. Only an administrator manages accesses; an operator starts a session and approves a
// repair; a viewer sees sessions without outputs (FR-006). Every route answers 404 while no agent
// plugin is on: the host AI exists only with one (spec 109, User Story 3).
func (a *API) registerHostAI() {
	admin := access{perm: auth.PermAdmin}
	adminSession := access{perm: auth.PermAdmin, sessionOnly: true}
	a.handle("GET", "/ai/host-access", admin, a.agentOnly(a.getHostAI))
	a.handle("PUT", "/ai/host-access", access{perm: auth.PermAdmin, sessionOnly: true, reauth: reauthAlways}, a.agentOnly(a.putHostAI))
	a.handle("GET", "/ai/host-accesses", admin, a.agentOnly(a.listHostAccesses))
	a.handle("POST", "/ai/host-accesses", access{perm: auth.PermAdmin, sessionOnly: true, reauth: reauthSome}, a.agentOnly(a.createHostAccess))
	a.handle("GET", "/ai/host-accesses/{id}", admin, a.agentOnly(a.getHostAccess))
	a.handle("PUT", "/ai/host-accesses/{id}", access{perm: auth.PermAdmin, sessionOnly: true, reauth: reauthSome}, a.agentOnly(a.putHostAccess))
	a.handle("DELETE", "/ai/host-accesses/{id}", adminSession, a.agentOnly(a.deleteHostAccess))
	a.handle("POST", "/ai/host-accesses/{id}/hosts/{host}/test", adminSession, a.agentOnly(a.testHostAccess))
	a.handle("POST", "/ai/host-accesses/{id}/hosts/{host}/approve", adminSession, a.agentOnly(a.approveHostKey))
	a.handle("GET", "/incidents/{id}/investigations", access{perm: auth.PermRead}, a.agentOnly(a.listInvestigations))
	a.handle("POST", "/incidents/{id}/investigations", access{perm: auth.PermOperate}, a.agentOnly(a.startInvestigation))
	a.handle("GET", "/investigations/{id}", access{perm: auth.PermRead}, a.agentOnly(a.getInvestigation))
	// Approving runs commands with sudo on a host: a person in a session, never a token.
	a.handle("POST", "/investigations/{id}/approve", access{perm: auth.PermOperate, sessionOnly: true}, a.agentOnly(a.approveRepair))
	a.handle("POST", "/investigations/{id}/decline", access{perm: auth.PermOperate}, a.agentOnly(a.declineRepair))
	a.handle("POST", "/investigations/{id}/rating", access{perm: auth.PermOperate}, a.agentOnly(a.rateInvestigation))
}

func hostAIError(err error) (error, bool) {
	var fe *hostaccess.FieldError
	var hk *hostaccess.HostKeyError
	switch {
	case errors.As(err, &fe):
		return fieldError(fe.Field, fe.Code, fe.Params), true
	case errors.As(err, &hk):
		return server.Errorf(http.StatusConflict, "host_key_changed", map[string]any{"fingerprint": hk.Fingerprint}), true
	case errors.Is(err, hostaccess.ErrNotFound), errors.Is(err, investigate.ErrNotFound):
		return server.Errorf(http.StatusNotFound, "not_found", nil), true
	case errors.Is(err, hostaccess.ErrVersionConflict):
		return server.Errorf(http.StatusConflict, "version_conflict", nil), true
	case errors.Is(err, hostaccess.ErrOff):
		return server.Errorf(http.StatusConflict, "host_ai_off", nil), true
	case errors.Is(err, hostaccess.ErrNoAccess):
		return server.Errorf(http.StatusConflict, "host_ai_no_access", nil), true
	case errors.Is(err, hostaccess.ErrNotReady):
		return server.Errorf(http.StatusConflict, "host_ai_not_ready", nil), true
	case errors.Is(err, hostaccess.ErrRootUser):
		return server.Errorf(http.StatusConflict, "host_access_root_user", nil), true
	case errors.Is(err, investigate.ErrRunning):
		return server.Errorf(http.StatusConflict, "investigation_running", nil), true
	case errors.Is(err, investigate.ErrNoHost):
		return server.Errorf(http.StatusConflict, "investigation_no_host", nil), true
	case errors.Is(err, investigate.ErrClosed):
		return server.Errorf(http.StatusConflict, "incident_not_open", nil), true
	case errors.Is(err, investigate.ErrNoProposal):
		return server.Errorf(http.StatusConflict, "repair_no_proposal", nil), true
	case errors.Is(err, investigate.ErrExpired):
		return server.Errorf(http.StatusConflict, "repair_expired", nil), true
	case errors.Is(err, investigate.ErrModeChanged):
		return server.Errorf(http.StatusConflict, "repair_mode_changed", nil), true
	case errors.Is(err, investigate.ErrBadRating):
		return server.Errorf(http.StatusBadRequest, "invalid_choice", map[string]any{"field": "verdict", "allowed": "up, down"}), true
	}
	return nil, false
}

func (a *API) getHostAI(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	st, err := a.HostAccess.Settings(r.Context())
	if err != nil {
		return err
	}
	w.Header().Set("ETag", strconv.FormatInt(st.Version, 10))
	server.WriteJSON(w, http.StatusOK, st)
	return nil
}

// putHostAI switches the feature: it needs a provider and the administrator's password again.
func (a *API) putHostAI(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	version, err := ifMatch(r)
	if err != nil {
		return err
	}
	var in struct {
		Enabled bool `json:"enabled"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if _, err := a.AI.SetFeature(r.Context(), ai.HostInvestigation, ai.FeaturePatch{Enabled: &in.Enabled}, version, p.User.Username); err != nil {
		return err
	}
	a.record(r.Context(), r, p, "host_ai.update", "ai:host_investigation", map[string]any{"enabled": in.Enabled})
	return a.getHostAI(w, r, p)
}

func (a *API) listHostAccesses(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	list, err := a.HostAccess.List(r.Context())
	if err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusOK, list)
	return nil
}

func (a *API) getHostAccess(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	acc, err := a.HostAccess.Get(r.Context(), id)
	if err != nil {
		return err
	}
	w.Header().Set("ETag", strconv.FormatInt(acc.Version, 10))
	server.WriteJSON(w, http.StatusOK, acc)
	return nil
}

// createHostAccess adds an access. "Repair by itself" asks for the password again (ADR-0020).
func (a *API) createHostAccess(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	var in hostaccess.Input
	if err := decode(r, &in); err != nil {
		return err
	}
	if in.Mode == hostaccess.RepairAuto {
		if err := a.requireReauth(p); err != nil {
			return err
		}
	}
	acc, err := a.HostAccess.Create(r.Context(), in, p.User.Username)
	if err != nil {
		return err
	}
	a.record(r.Context(), r, p, "host_access.create", "host_access:"+strconv.FormatInt(acc.ID, 10), map[string]any{"name": acc.Name,
		"user": acc.User, "mode": acc.Mode, "hosts": in.Hosts, "key_pasted": in.PrivateKey != nil})
	w.Header().Set("ETag", strconv.FormatInt(acc.Version, 10))
	server.WriteJSON(w, http.StatusCreated, acc)
	return nil
}

func (a *API) putHostAccess(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	version, err := ifMatch(r)
	if err != nil {
		return err
	}
	var in hostaccess.Input
	if err := decode(r, &in); err != nil {
		return err
	}
	old, err := a.HostAccess.Get(r.Context(), id)
	if err != nil {
		return err
	}
	if in.Mode == hostaccess.RepairAuto && old.Mode != hostaccess.RepairAuto {
		if err := a.requireReauth(p); err != nil {
			return err
		}
	}
	acc, err := a.HostAccess.Update(r.Context(), id, in, version, p.User.Username)
	if err != nil {
		return err
	}
	a.record(r.Context(), r, p, "host_access.update", "host_access:"+strconv.FormatInt(id, 10), map[string]any{"name": acc.Name,
		"user": acc.User, "mode": acc.Mode, "mode_before": old.Mode, "hosts": in.Hosts, "key_changed": in.PrivateKey != nil})
	w.Header().Set("ETag", strconv.FormatInt(acc.Version, 10))
	server.WriteJSON(w, http.StatusOK, acc)
	return nil
}

func (a *API) deleteHostAccess(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	version, err := ifMatch(r)
	if err != nil {
		return err
	}
	old, err := a.HostAccess.Get(r.Context(), id)
	if err != nil {
		return err
	}
	if err := a.HostAccess.Delete(r.Context(), id, version); err != nil {
		return err
	}
	a.record(r.Context(), r, p, "host_access.delete", "host_access:"+strconv.FormatInt(id, 10), map[string]any{"name": old.Name})
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// testHostAccess connects to one host of an access: the host key to approve the first time, then
// who the user is, whether sudo works and the system.
func (a *API) testHostAccess(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	host := r.PathValue("host")
	res, err := a.HostAccess.Test(r.Context(), id, host)
	detail := map[string]any{"host": host, "needs_approval": res.NeedsApproval, "changed": res.Changed}
	if res.Found != nil {
		detail["user"], detail["sudo"], detail["mode"] = res.Found.User, res.Found.Sudo, res.Mode
	}
	if err != nil {
		detail["error"] = clipText(err.Error(), 200)
	}
	a.record(r.Context(), r, p, "host_access.test", "host_access:"+strconv.FormatInt(id, 10), detail)
	if err != nil {
		if _, ok := hostAIError(err); ok {
			return err
		}
		return server.Errorf(http.StatusBadGateway, "host_access_test_failed", map[string]any{"detail": clipText(err.Error(), 300)})
	}
	server.WriteJSON(w, http.StatusOK, res)
	return nil
}

func (a *API) approveHostKey(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var in struct {
		Fingerprint string `json:"fingerprint"`
		KeyType     string `json:"key_type"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	host := r.PathValue("host")
	if err := a.HostAccess.Approve(r.Context(), id, host, in.Fingerprint, in.KeyType, p.User.Username); err != nil {
		return err
	}
	a.record(r.Context(), r, p, "host_access.approve_key", "host_access:"+strconv.FormatInt(id, 10),
		map[string]any{"host": host, "fingerprint": in.Fingerprint})
	return a.getHostAccess(w, r, p)
}

func (a *API) listInvestigations(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	list, err := a.Investigations.List(r.Context(), id, p.Allows(auth.PermOperate))
	if err != nil {
		return err
	}
	mode, available := "", false
	if host, ok := a.incidentHost(r, id); ok {
		mode, available = a.HostAccess.Has(r.Context(), host)
	}
	server.WriteJSON(w, http.StatusOK, map[string]any{"sessions": list, "available": available, "mode": mode})
	return nil
}

func (a *API) incidentHost(r *http.Request, id int64) (string, bool) {
	var root string
	if err := a.DB.Read().QueryRowContext(r.Context(), `SELECT root FROM incidents WHERE id = ?`, id).Scan(&root); err != nil {
		return "", false
	}
	return a.Investigations.HostOf(root)
}

func (a *API) startInvestigation(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	sid, err := a.Investigations.Start(r.Context(), id, p.User.Username)
	if err != nil {
		return err
	}
	x, err := a.Investigations.Get(r.Context(), sid, true)
	if err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusAccepted, x)
	return nil
}

func (a *API) getInvestigation(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	x, err := a.Investigations.Get(r.Context(), id, p.Allows(auth.PermOperate))
	if err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusOK, x)
	return nil
}

func (a *API) approveRepair(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	if err := a.Investigations.Approve(r.Context(), id, p.User.Username); err != nil {
		return err
	}
	return a.getInvestigation(w, r, p)
}

func (a *API) declineRepair(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var in struct {
		Reason string `json:"reason" i18n:"external"`
	}
	if r.ContentLength != 0 {
		if err := decode(r, &in); err != nil {
			return err
		}
	}
	if err := a.Investigations.Decline(r.Context(), id, in.Reason, p.User.Username); err != nil {
		return err
	}
	return a.getInvestigation(w, r, p)
}

func (a *API) rateInvestigation(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var in struct {
		Verdict string `json:"verdict"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if err := a.Investigations.Rate(r.Context(), id, in.Verdict, p.User.Username); err != nil {
		return err
	}
	a.record(r.Context(), r, p, "investigation.rated", "investigation:"+strconv.FormatInt(id, 10), map[string]any{"verdict": in.Verdict})
	return a.getInvestigation(w, r, p)
}
