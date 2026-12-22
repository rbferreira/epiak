// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/rbferreira/epiak/internal/audit"
	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/server"
)

func (a *API) registerAuth() {
	a.handle("POST", "/auth/login", access{public: true, maxBody: 4 << 10}, a.login)
	a.handle("POST", "/auth/login/second-factor", access{public: true, maxBody: 4 << 10}, a.secondFactor)
	a.handle("POST", "/auth/logout", access{perm: auth.PermRead, duringFirstStart: true, duringSetUp: true, sessionOnly: true}, a.logout)
	a.handle("POST", "/auth/password", access{perm: auth.PermRead, duringFirstStart: true, duringSetUp: true, sessionOnly: true, reauth: reauthAlways}, a.changePassword)
	a.handle("GET", "/me", access{perm: auth.PermRead, duringFirstStart: true, duringSetUp: true, panel: true}, a.me)
	a.registerTwoFactor()
}

type loginResponse struct {
	User      auth.User `json:"user"`
	CSRFToken string    `json:"csrf_token"`
	// MustSetUpTwoFactor: the session reaches only the two-factor set-up (spec 089).
	MustSetUpTwoFactor bool `json:"must_set_up_two_factor,omitempty"`
	// RecoveryCodesLeft follows a sign-in with a recovery code.
	RecoveryCodesLeft *int `json:"recovery_codes_left,omitempty"`
	// BackupPasswordOnce carries the generated automatic-backup password the first time an
	// administrator completes the first start; it is never returned again (FR-022).
	BackupPasswordOnce string `json:"backup_password_once,omitempty"`
}

func (a *API) login(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	var in struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if !auth.ValidUsername(in.Username) {
		a.recordLoginFailure(r, "(invalid)", auth.ErrInvalidCredentials)
		return auth.ErrInvalidCredentials
	}
	attempt := auth.Attempt{Username: in.Username, Password: in.Password, Source: a.source(r), UserAgent: r.UserAgent()}
	if c, err := r.Cookie(DeviceCookie); err == nil {
		attempt.Device = c.Value
	}
	signed, err := a.Auth.SignIn(r.Context(), attempt)
	if err != nil {
		a.recordLoginFailure(r, in.Username, err)
		retryAfter(w, err)
		return err
	}
	if signed.Pending != "" {
		// The password was right; the account asks for a code. No cookie, no session (spec 089).
		server.WriteJSON(w, http.StatusOK, map[string]any{
			"second_factor_required": true, "pending": signed.Pending, "expires_at": signed.PendingExpires,
		})
		return nil
	}
	return a.signedIn(w, r, signed, nil)
}

// secondFactor finishes a sign-in with the code of an authenticator app or a recovery code (spec
// 089, FR-006).
func (a *API) secondFactor(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	var in struct {
		Pending      string `json:"pending"`
		Code         string `json:"code"`
		RecoveryCode string `json:"recovery_code"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	st := auth.SecondStep{Pending: in.Pending, Code: in.Code, RecoveryCode: in.RecoveryCode, Source: a.source(r), UserAgent: r.UserAgent()}
	if c, err := r.Cookie(DeviceCookie); err == nil {
		st.Device = c.Value
	}
	signed, err := a.Auth.CompleteSignIn(r.Context(), st)
	if err != nil {
		a.recordLoginFailure(r, "(second step)", err)
		retryAfter(w, err)
		return err
	}
	var left *int
	if signed.RecoveryLeft >= 0 {
		left = &signed.RecoveryLeft
		a.record(r.Context(), r, signed.Principal, "two_factor.recovery_used", "user "+signed.Principal.User.Username, map[string]any{"left": signed.RecoveryLeft})
	}
	return a.signedIn(w, r, signed, left)
}

// signedIn sets the cookies of a completed sign-in and answers the caller.
func (a *API) signedIn(w http.ResponseWriter, r *http.Request, signed auth.SignedIn, recoveryLeft *int) error {
	p := signed.Principal
	http.SetCookie(w, &http.Cookie{
		Name: SessionCookie, Value: signed.Session, Path: "/",
		HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode,
	})
	setDeviceCookie(w, signed.Device)
	var detail map[string]any
	if p.SecondFactor != "" {
		detail = map[string]any{"second_factor": p.SecondFactor}
	}
	a.record(r.Context(), r, p, "login", "", detail)
	resp := loginResponse{User: p.User, CSRFToken: p.CSRFToken, MustSetUpTwoFactor: p.MustSetUp, RecoveryCodesLeft: recoveryLeft}
	if pw, err := a.backupPasswordOnce(r, p.User); err != nil {
		return err
	} else if pw != "" {
		resp.BackupPasswordOnce = pw
	}
	server.WriteJSON(w, http.StatusOK, resp)
	return nil
}

// retryAfter sets Retry-After for a throttled attempt.
func retryAfter(w http.ResponseWriter, err error) {
	var th *auth.ThrottledError
	if errors.As(err, &th) {
		w.Header().Set("Retry-After", strconv.Itoa(int(th.RetryAfter.Seconds()+0.999)))
	}
}

// setDeviceCookie sets the cookie that says this browser signed in before (spec 082, E7), sent back
// only to the login.
func setDeviceCookie(w http.ResponseWriter, value string) {
	http.SetCookie(w, &http.Cookie{
		Name: DeviceCookie, Value: value, Path: Prefix + "/auth/login", MaxAge: int(auth.DeviceLifetime.Seconds()),
		HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode,
	})
}

// backupPasswordOnce returns the generated backup password when an administrator who no longer
// has to change their password reaches it for the first time: after the forced change, or at the
// first login of an unattended install.
func (a *API) backupPasswordOnce(r *http.Request, u auth.User) (string, error) {
	if u.Role != auth.RoleAdmin || u.MustChangePassword {
		return "", nil
	}
	pw, err := a.Settings.TakeBackupPasswordOnce(r.Context())
	if err != nil || pw == "" {
		return "", err
	}
	a.record(r.Context(), r, auth.Principal{User: u}, "backup_password.shown", "", nil)
	return pw, nil
}

func (a *API) recordLoginFailure(r *http.Request, username string, cause error) {
	reason := "invalid_credentials"
	var th *auth.ThrottledError
	switch {
	case errors.As(cause, &th):
		reason = "throttled"
	case errors.Is(cause, auth.ErrInvalidCode):
		reason = "invalid_code"
	case errors.Is(cause, auth.ErrSignInExpired):
		reason = "sign_in_expired"
	}
	ctx, cancel := auditContext(r.Context())
	defer cancel()
	err := a.Audit.Record(ctx, audit.Entry{
		ActorKind: audit.ActorUser, ActorName: username, Action: "login.failed",
		Detail: map[string]any{"reason": reason}, Source: a.source(r),
	})
	if err != nil {
		a.Log.ErrorContext(ctx, "audit record failed", "action", "login.failed", "err", err)
	}
}

func (a *API) logout(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	if c, err := r.Cookie(SessionCookie); err == nil {
		if err := a.Auth.Logout(r.Context(), c.Value); err != nil {
			return err
		}
	}
	http.SetCookie(w, &http.Cookie{Name: SessionCookie, Path: "/", MaxAge: -1, HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode})
	a.record(r.Context(), r, p, "logout", "", nil)
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (a *API) changePassword(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	var in struct {
		Current      string `json:"current_password"`
		New          string `json:"new_password"`
		RevokeTokens bool   `json:"revoke_tokens"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	changed, err := a.Auth.ChangePasswordFrom(r.Context(), p.User.ID, in.Current, in.New, a.newSession(r, p), in.RevokeTokens)
	if err != nil {
		retryAfter(w, err)
		return err
	}
	// Every session of the user ended, this one too: the caller goes on with a new one (spec 082).
	http.SetCookie(w, &http.Cookie{
		Name: SessionCookie, Value: changed.Session, Path: "/",
		HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode,
	})
	setDeviceCookie(w, changed.Device) // every earlier device cookie of the user stopped counting
	a.record(r.Context(), r, p, "password.change", "user "+p.User.Username, map[string]any{"tokens_revoked": in.RevokeTokens})
	u, err := a.Auth.GetUser(r.Context(), p.User.ID)
	if err != nil {
		return err
	}
	var resp struct {
		CSRFToken          string `json:"csrf_token"`
		BackupPasswordOnce string `json:"backup_password_once,omitempty"`
	}
	resp.CSRFToken = changed.CSRF
	if resp.BackupPasswordOnce, err = a.backupPasswordOnce(r, u); err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusOK, resp)
	return nil
}

// meView is the caller: their user, what kind of caller they are, and, for a session, the CSRF
// token, so a reloaded page can go on making changes (spec 004, research R3).
type meView struct {
	auth.User
	Kind      string `json:"kind"`
	CSRFToken string `json:"csrf_token,omitempty"`
	// MustSetUpTwoFactor: the policy requires two-factor of this user, who has not turned it on.
	MustSetUpTwoFactor bool `json:"must_set_up_two_factor,omitempty"`
}

func (a *API) me(w http.ResponseWriter, _ *http.Request, p auth.Principal) error {
	kind := "user"
	if p.Panel != 0 {
		kind = "panel"
	}
	server.WriteJSON(w, http.StatusOK, meView{User: p.User, Kind: kind, CSRFToken: p.CSRFToken, MustSetUpTwoFactor: p.MustSetUp})
	return nil
}
