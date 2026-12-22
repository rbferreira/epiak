// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strconv"

	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/coolify"
	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/secrets"
	"github.com/rbferreira/epiak/internal/server"
)

// CoolifyReaders are the running instance readers (spec 012): their state.
type CoolifyReaders interface {
	Status(name string) coolify.Status
}

func (a *API) registerCoolify() {
	a.handle("GET", "/coolify/instances", access{perm: auth.PermRead}, a.listCoolify)
	a.handle("POST", "/coolify/instances", access{perm: auth.PermAdmin}, a.createCoolify)
	a.handle("POST", "/coolify/test", access{perm: auth.PermAdmin}, a.testNewCoolify)
	a.handle("GET", "/coolify/instances/{name}", access{perm: auth.PermRead}, a.getCoolify)
	a.handle("PATCH", "/coolify/instances/{name}", access{perm: auth.PermAdmin}, a.updateCoolify)
	a.handle("DELETE", "/coolify/instances/{name}", access{perm: auth.PermAdmin}, a.deleteCoolify)
	a.handle("POST", "/coolify/instances/{name}/test", access{perm: auth.PermAdmin}, a.testCoolify)
}

// coolifyView is an instance as the API shows it: the stored instance, never its token, and its reader.
type coolifyView struct {
	coolify.InstanceConfig
	Status coolify.Status `json:"status"`
	// URLHasCredentials: see channelView (spec 034).
	URLHasCredentials bool `json:"url_has_credentials"`
}

func (a *API) coolifyView(r *http.Request, c coolify.InstanceConfig) coolifyView {
	// Validate has refused a user or password in the address since the reader was written, so
	// this finds nothing in a database this version made; it is kept for a row put in by hand,
	// which must never be shown (legacyurl_test pins it).
	var has bool
	c.URL, has = secrets.RedactURL(c.URL)
	v := coolifyView{InstanceConfig: c, URLHasCredentials: has}
	if a.CoolifyReaders != nil {
		v.Status = a.CoolifyReaders.Status(c.Name)
	} else {
		v.Status = coolify.Status{Health: "unknown"}
	}
	v.Status.LastErrorCode = codeOf(v.Status.LastError)
	v.Status.LastError = a.reasonText(r, v.Status.LastError)
	return v
}

func (a *API) listCoolify(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	cs, err := a.Coolify.List(r.Context())
	if err != nil {
		return err
	}
	out := make([]coolifyView, len(cs))
	for i, c := range cs {
		out[i] = a.coolifyView(r, c)
	}
	server.WriteJSON(w, http.StatusOK, out)
	return nil
}

func (a *API) getCoolify(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	c, err := a.Coolify.Get(r.Context(), r.PathValue("name"))
	if err != nil {
		return err
	}
	w.Header().Set("ETag", strconv.FormatInt(c.Version, 10))
	server.WriteJSON(w, http.StatusOK, a.coolifyView(r, c))
	return nil
}

// coolifyInput is the instance a request describes. Absent fields keep their value on PATCH; an
// empty secret keeps the stored one.
type coolifyInput struct {
	Name           *string `json:"name"`
	URL            *string `json:"url"`
	Secret         *string `json:"secret"`
	TLSFingerprint *string `json:"tls_fingerprint"`
	TLSCAPEM       *string `json:"tls_ca_pem"`
	IntervalS      *int64  `json:"interval_s"`
	Enabled        *bool   `json:"enabled"`
}

// apply merges in onto c and returns the new secret, and the changed fields for the audit log.
func (in coolifyInput) apply(c *coolify.InstanceConfig) (secret string, fields []string) {
	set := func(name string, present bool, fn func()) {
		if present {
			fn()
			fields = append(fields, name)
		}
	}
	// The client trusts the authority before the pin, so of the two the one changed now is the newer
	// choice and replaces the other: "confirm this fingerprint" would otherwise change nothing (#540).
	newPin := in.TLSFingerprint != nil && *in.TLSFingerprint != "" && *in.TLSFingerprint != c.TLSFingerprint
	newCA := in.TLSCAPEM != nil && *in.TLSCAPEM != "" && *in.TLSCAPEM != c.TLSCAPEM
	set("url", in.URL != nil, func() { c.URL = *in.URL })
	set("secret", in.Secret != nil && *in.Secret != "", func() { secret = *in.Secret })
	set("tls_fingerprint", in.TLSFingerprint != nil, func() { c.TLSFingerprint = *in.TLSFingerprint })
	set("tls_ca_pem", in.TLSCAPEM != nil, func() { c.TLSCAPEM = *in.TLSCAPEM })
	if newPin && !newCA && c.TLSCAPEM != "" {
		set("tls_ca_pem", true, func() { c.TLSCAPEM = "" })
	}
	if newCA && !newPin && c.TLSFingerprint != "" {
		set("tls_fingerprint", true, func() { c.TLSFingerprint = "" })
	}
	set("interval_s", in.IntervalS != nil, func() { c.IntervalS = *in.IntervalS })
	set("enabled", in.Enabled != nil, func() { c.Enabled = *in.Enabled })
	return secret, fields
}

// coolifyTest is what a test read found.
type coolifyTest struct {
	Version    string   `json:"version"`
	Servers    int      `json:"servers"`
	Resources  int      `json:"resources"`
	Skipped    int      `json:"skipped"`
	WouldAdd   []string `json:"would_add"`
	WouldAdopt []string `json:"would_adopt"`
}

// contactCoolify makes the first contact with an instance: it answers, the certificate is the one
// the administrator confirmed, and the token is accepted.
func contactCoolify(ctx context.Context, conn coolify.Conn) (*coolify.Client, error) {
	client, err := coolify.NewClient(conn)
	if err != nil {
		return nil, fieldError("url", "invalid_coolify_url", nil)
	}
	if _, err := client.Check(ctx); err != nil {
		return nil, coolifyContactError(err)
	}
	return client, nil
}

// coolifyContactError turns a failed first contact into 422 codes.
func coolifyContactError(err error) error {
	var tlsErr *coolify.TLSUnknownError
	switch {
	case errors.As(err, &tlsErr):
		return server.Errorf(http.StatusUnprocessableEntity, "coolify_tls_unknown", map[string]any{"fingerprint": tlsErr.Fingerprint})
	case errors.Is(err, coolify.ErrTokenRefused):
		return server.Errorf(http.StatusUnprocessableEntity, "coolify_token_refused", nil)
	}
	return server.Errorf(http.StatusUnprocessableEntity, "coolify_unreachable", map[string]any{"error": err.Error()})
}

// testCoolify reads the instance once and says what its first read would add and adopt, changing
// nothing.
func (a *API) testCoolifyConn(ctx context.Context, name string, conn coolify.Conn) (coolifyTest, error) {
	client, err := contactCoolify(ctx, conn)
	if err != nil {
		return coolifyTest{}, err
	}
	s, err := client.Read(ctx, a.Clock.Now())
	if err != nil {
		return coolifyTest{}, coolifyContactError(err)
	}
	ch, err := a.Inventory.PreviewCoolify(ctx, name, inventory.CoolifyMembers(s))
	if err != nil {
		return coolifyTest{}, err
	}
	return coolifyTest{Version: s.Version, Servers: len(s.Servers), Resources: len(s.Resources), Skipped: s.Skipped,
		WouldAdd: nonNil(ch.Added), WouldAdopt: nonNil(ch.Adopted)}, nil
}

// testNewCoolify tests an instance that is not saved yet: the form's "Test" before "Add".
func (a *API) testNewCoolify(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	var in coolifyInput
	if err := decode(r, &in); err != nil {
		return err
	}
	if in.Name == nil {
		return server.Errorf(http.StatusBadRequest, "invalid_input", nil)
	}
	c := coolify.InstanceConfig{Name: *in.Name, Enabled: true}
	secret, _ := in.apply(&c)
	if err := coolify.Validate(&c, secret, false); err != nil {
		return err
	}
	res, err := a.testCoolifyConn(r.Context(), c.Name, coolify.Resolved{InstanceConfig: c, Secret: secret}.Conn())
	if err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusOK, res)
	return nil
}

func (a *API) testCoolify(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	c, err := a.Coolify.Resolve(r.Context(), r.PathValue("name"))
	if err != nil {
		return err
	}
	res, err := a.testCoolifyConn(r.Context(), c.Name, c.Conn())
	if err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusOK, res)
	return nil
}

func (a *API) createCoolify(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	var in coolifyInput
	if err := decode(r, &in); err != nil {
		return err
	}
	if in.Name == nil {
		return server.Errorf(http.StatusBadRequest, "invalid_input", nil)
	}
	c := coolify.InstanceConfig{Name: *in.Name, Enabled: true}
	secret, _ := in.apply(&c)
	if err := coolify.Validate(&c, secret, false); err != nil {
		return err
	}
	if _, err := contactCoolify(r.Context(), coolify.Resolved{InstanceConfig: c, Secret: secret}.Conn()); err != nil {
		return err
	}
	created, err := a.Coolify.Create(r.Context(), c, secret)
	if err != nil {
		return err
	}
	a.record(r.Context(), r, p, "coolify.create", "coolify:"+created.Name,
		map[string]any{"url": created.URL, "tls_fingerprint": created.TLSFingerprint})
	a.changed(r.Context())
	w.Header().Set("ETag", strconv.FormatInt(created.Version, 10))
	server.WriteJSON(w, http.StatusCreated, a.coolifyView(r, created))
	return nil
}

func (a *API) updateCoolify(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	version, err := ifMatch(r)
	if err != nil {
		return err
	}
	name := r.PathValue("name")
	var in coolifyInput
	if err := decode(r, &in); err != nil {
		return err
	}
	if in.Name != nil && *in.Name != name {
		return server.Errorf(http.StatusBadRequest, "coolify_rename", nil)
	}
	cur, err := a.Coolify.Resolve(r.Context(), name)
	if err != nil {
		return err
	}
	c := cur.InstanceConfig
	c.Version = version
	secret, fields := in.apply(&c)
	if err := coolify.Validate(&c, secret, true); err != nil {
		return err
	}
	// The stored token is sent only to the host it was made for: a new host needs a new token, and
	// is refused before anything is contacted.
	if secret == "" && !coolify.SameEndpoint(cur.URL, c.URL) {
		return fieldError("secret", "new_address_needs_key", nil)
	}
	// A new address, token or certificate is contacted again before it is saved.
	if c.URL != cur.URL || secret != "" || c.TLSFingerprint != cur.TLSFingerprint || c.TLSCAPEM != cur.TLSCAPEM {
		conn := coolify.Resolved{InstanceConfig: c, Secret: cur.Secret}
		if secret != "" {
			conn.Secret = secret
		}
		if _, err := contactCoolify(r.Context(), conn.Conn()); err != nil {
			return err
		}
	}
	updated, err := a.Coolify.Update(r.Context(), c, secret)
	if err != nil {
		return err
	}
	a.record(r.Context(), r, p, "coolify.update", "coolify:"+name, map[string]any{"fields": fields})
	a.changed(r.Context())
	w.Header().Set("ETag", strconv.FormatInt(updated.Version, 10))
	server.WriteJSON(w, http.StatusOK, a.coolifyView(r, updated))
	return nil
}

// deleteCoolify stops reading an instance: the hosts it created go, their history kept; the hosts
// it adopted stay, unlinked.
func (a *API) deleteCoolify(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	version, err := ifMatch(r)
	if err != nil {
		return err
	}
	name := r.PathValue("name")
	c, err := a.Coolify.Get(r.Context(), name)
	if err != nil {
		return err
	}
	if c.Version != version {
		return coolify.ErrVersionConflict
	}
	// One change: an instance that cannot be removed keeps the hosts it created (#388).
	var ch inventory.CoolifyChanges
	err = a.DB.Write(r.Context(), func(tx *sql.Tx) error {
		var err error
		if ch, err = a.Inventory.SyncCoolifyTx(r.Context(), tx, name, nil); err != nil {
			return err
		}
		return a.Coolify.DeleteTx(r.Context(), tx, name, version)
	})
	if err != nil {
		return err
	}
	a.record(r.Context(), r, p, "coolify.delete", "coolify:"+name,
		map[string]any{"hosts_removed": nonNil(ch.Removed), "hosts_unlinked": nonNil(ch.Unlinked)})
	a.changed(r.Context())
	w.WriteHeader(http.StatusNoContent)
	return nil
}
