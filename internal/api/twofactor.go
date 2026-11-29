// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"net/http"
	"time"

	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/server"
)

// Spec 089 (ADR-0020): two-factor sign-in, re-authentication and the session list. Every route
// here is session-only: a token has no second factor and no window.
func (a *API) registerTwoFactor() {
	setUp := access{perm: auth.PermRead, sessionOnly: true, duringSetUp: true, duringFirstStart: true}
	a.handle("GET", "/auth/reauth", setUp, a.reauthState)
	a.handle("POST", "/auth/reauth", access{perm: auth.PermRead, sessionOnly: true, duringSetUp: true, duringFirstStart: true, maxBody: 4 << 10}, a.reauthenticate)

	a.handle("GET", "/me/two-factor", access{perm: auth.PermRead, sessionOnly: true, duringSetUp: true}, a.twoFactorState)
	a.handle("POST", "/me/two-factor/setup", access{perm: auth.PermRead, sessionOnly: true, duringSetUp: true}, a.twoFactorSetup)
	a.handle("POST", "/me/two-factor/enable", access{perm: auth.PermRead, sessionOnly: true, duringSetUp: true, reauth: reauthAlways}, a.twoFactorEnable)
	a.handle("POST", "/me/two-factor/disable", access{perm: auth.PermRead, sessionOnly: true, reauth: reauthAlways}, a.twoFactorDisable)
	a.handle("POST", "/me/two-factor/recovery-codes", access{perm: auth.PermRead, sessionOnly: true, reauth: reauthAlways}, a.recoveryCodes)

	a.handle("GET", "/me/sessions", access{perm: auth.PermRead, sessionOnly: true}, a.mySessions)
	a.handle("DELETE", "/me/sessions/{id}", access{perm: auth.PermRead, sessionOnly: true}, a.endMySession)
	a.handle("POST", "/me/sessions/end-others", access{perm: auth.PermRead, sessionOnly: true}, a.endMyOtherSessions)

	a.handle("GET", "/users/{id}/sessions", access{perm: auth.PermAdmin, sessionOnly: true}, a.userSessions)
	a.handle("DELETE", "/users/{id}/sessions", access{perm: auth.PermAdmin, sessionOnly: true}, a.endUserSessions)
	a.handle("DELETE", "/users/{id}/sessions/{sid}", access{perm: auth.PermAdmin, sessionOnly: true}, a.endUserSession)
	a.handle("POST", "/users/{id}/two-factor/reset", access{perm: auth.PermAdmin, sessionOnly: true, reauth: reauthAlways}, a.resetTwoFactor)

	a.handle("GET", "/settings/two-factor", access{perm: auth.PermAdmin, sessionOnly: true}, a.getTwoFactorPolicy)
	a.handle("PUT", "/settings/two-factor", access{perm: auth.PermAdmin, sessionOnly: true, reauth: reauthAlways}, a.putTwoFactorPolicy)
}

// newSession is what a session the caller is moved to starts with: where the request comes from,
// and how the caller's sign-in passed its second step.
func (a *API) newSession(r *http.Request, p auth.Principal) auth.NewSession {
	return auth.NewSession{Source: a.source(r), UserAgent: r.UserAgent(), SecondFactor: p.SecondFactor}
}

type reauthView struct {
	Active    bool       `json:"active"`
	Until     *time.Time `json:"until,omitempty"`
	TwoFactor bool       `json:"two_factor"` // a code is asked for too
}

func (a *API) reauthState(w http.ResponseWriter, _ *http.Request, p auth.Principal) error {
	v := reauthView{Active: p.Reauthenticated(a.Clock.Now()), TwoFactor: p.User.TwoFactor}
	if v.Active {
		v.Until = &p.ReauthUntil
	}
	server.WriteJSON(w, http.StatusOK, v)
	return nil
}

func (a *API) reauthenticate(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	var in struct {
		Password     string `json:"password"`
		Code         string `json:"code"`
		RecoveryCode string `json:"recovery_code"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	until, left, err := a.Auth.Reauthenticate(r.Context(), p, in.Password, in.Code, in.RecoveryCode)
	if err != nil {
		a.record(r.Context(), r, p, "reauth.failed", "", map[string]any{"reason": failureReason(err)})
		retryAfter(w, err)
		return err
	}
	a.record(r.Context(), r, p, "reauth", "", nil)
	if left >= 0 {
		a.record(r.Context(), r, p, "two_factor.recovery_used", "user "+p.User.Username, map[string]any{"left": left})
	}
	server.WriteJSON(w, http.StatusOK, reauthView{Active: true, Until: &until, TwoFactor: p.User.TwoFactor})
	return nil
}

// failureReason names a failed sign-in or re-authentication in the audit log.
func failureReason(err error) string {
	var th *auth.ThrottledError
	switch {
	case errors.As(err, &th):
		return "throttled"
	case errors.Is(err, auth.ErrInvalidCode):
		return "invalid_code"
	}
	return "invalid_credentials"
}

func (a *API) twoFactorState(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	st, err := a.Auth.TwoFactor(r.Context(), p.User.ID)
	if err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusOK, st)
	return nil
}

func (a *API) twoFactorSetup(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	st, err := a.Auth.SetUpTwoFactor(r.Context(), p.User.ID)
	if err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusOK, st)
	return nil
}

// rotate moves the caller to the new session a change opened.
func rotate(w http.ResponseWriter, value string) {
	http.SetCookie(w, &http.Cookie{
		Name: SessionCookie, Value: value, Path: "/",
		HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode,
	})
}

func (a *API) twoFactorEnable(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	var in struct {
		Code string `json:"code"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	rot, err := a.Auth.EnableTwoFactor(r.Context(), p.User.ID, in.Code, a.newSession(r, p))
	if err != nil {
		return err
	}
	rotate(w, rot.Session)
	a.record(r.Context(), r, p, "two_factor.enable", "user "+p.User.Username, nil)
	server.WriteJSON(w, http.StatusOK, map[string]any{"recovery_codes": rot.RecoveryCodes, "csrf_token": rot.CSRF})
	return nil
}

func (a *API) twoFactorDisable(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	rot, err := a.Auth.DisableTwoFactor(r.Context(), p.User.ID, a.newSession(r, p))
	if err != nil {
		return err
	}
	rotate(w, rot.Session)
	a.record(r.Context(), r, p, "two_factor.disable", "user "+p.User.Username, nil)
	server.WriteJSON(w, http.StatusOK, map[string]any{"csrf_token": rot.CSRF})
	return nil
}

func (a *API) recoveryCodes(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	codes, err := a.Auth.RegenerateRecoveryCodes(r.Context(), p.User.ID)
	if err != nil {
		return err
	}
	a.record(r.Context(), r, p, "two_factor.recovery_codes", "user "+p.User.Username, nil)
	server.WriteJSON(w, http.StatusOK, map[string]any{"recovery_codes": codes})
	return nil
}

func (a *API) mySessions(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	list, err := a.Auth.ListSessions(r.Context(), p.User.ID, p.SessionID)
	if err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusOK, list)
	return nil
}

func (a *API) endMySession(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	id := r.PathValue("id")
	if err := a.Auth.EndSession(r.Context(), p.User.ID, id); err != nil {
		return err
	}
	a.record(r.Context(), r, p, "session.end", "user "+p.User.Username, nil)
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (a *API) endMyOtherSessions(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	n, err := a.Auth.EndSessions(r.Context(), p.User.ID, p.SessionID)
	if err != nil {
		return err
	}
	a.record(r.Context(), r, p, "session.end_others", "user "+p.User.Username, map[string]any{"ended": n})
	server.WriteJSON(w, http.StatusOK, map[string]any{"ended": n})
	return nil
}

// targetUser is the user of a /users/{id}/… route.
func (a *API) targetUser(r *http.Request) (auth.User, error) {
	id, err := pathID(r)
	if err != nil {
		return auth.User{}, err
	}
	return a.Auth.GetUser(r.Context(), id)
}

func (a *API) userSessions(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	u, err := a.targetUser(r)
	if err != nil {
		return err
	}
	current := ""
	if u.ID == p.User.ID {
		current = p.SessionID
	}
	list, err := a.Auth.ListSessions(r.Context(), u.ID, current)
	if err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusOK, list)
	return nil
}

func (a *API) endUserSessions(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	u, err := a.targetUser(r)
	if err != nil {
		return err
	}
	keep := ""
	if u.ID == p.User.ID {
		keep = p.SessionID // an administrator ending their own sessions keeps the one they use
	}
	n, err := a.Auth.EndSessions(r.Context(), u.ID, keep)
	if err != nil {
		return err
	}
	a.record(r.Context(), r, p, "session.end_others", "user "+u.Username, map[string]any{"ended": n})
	server.WriteJSON(w, http.StatusOK, map[string]any{"ended": n})
	return nil
}

func (a *API) endUserSession(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	u, err := a.targetUser(r)
	if err != nil {
		return err
	}
	if err := a.Auth.EndSession(r.Context(), u.ID, r.PathValue("sid")); err != nil {
		return err
	}
	a.record(r.Context(), r, p, "session.end", "user "+u.Username, nil)
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (a *API) resetTwoFactor(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	u, err := a.targetUser(r)
	if err != nil {
		return err
	}
	if u.ID == p.User.ID {
		// One's own goes through disable, which the policy can refuse; a reset is for someone else.
		return server.Errorf(http.StatusBadRequest, "reset_own_two_factor", nil)
	}
	had, err := a.Auth.ResetTwoFactor(r.Context(), u.ID)
	if err != nil {
		return err
	}
	a.record(r.Context(), r, p, "two_factor.reset", "user "+u.Username, map[string]any{"had_two_factor": had})
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (a *API) getTwoFactorPolicy(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	pol, err := a.Auth.TwoFactorPolicy(r.Context())
	if err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusOK, map[string]any{"policy": pol})
	return nil
}

func (a *API) putTwoFactorPolicy(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	var in struct {
		Policy auth.Policy `json:"policy"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if !in.Policy.Valid() {
		return server.Errorf(http.StatusBadRequest, "invalid_choice", map[string]any{"field": "policy", "allowed": "off, admins, everyone"})
	}
	// Requiring it of others while signing in without it would lock the caller into the set-up.
	if in.Policy != auth.PolicyOff && !p.User.TwoFactor {
		return auth.ErrTwoFactorFirst
	}
	before, err := a.Auth.TwoFactorPolicy(r.Context())
	if err != nil {
		return err
	}
	if err := a.Auth.SetTwoFactorPolicy(r.Context(), in.Policy); err != nil {
		return err
	}
	a.record(r.Context(), r, p, "two_factor.policy", "", map[string]any{"from": before, "to": in.Policy})
	server.WriteJSON(w, http.StatusOK, map[string]any{"policy": in.Policy})
	return nil
}
