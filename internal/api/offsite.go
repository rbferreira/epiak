// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/offsite"
	"github.com/rbferreira/epiak/internal/server"
)

// Settings › Backups › Off-site copy (spec 040, contracts/rest-api.yaml). Administrators only; the
// secret is write-only.
func (a *API) registerOffsite() {
	admin := access{perm: auth.PermAdmin}
	a.handle("GET", "/settings/backup-offsite", admin, a.getOffsite)
	a.handle("PUT", "/settings/backup-offsite", access{perm: auth.PermAdmin, sessionOnly: true, reauth: reauthAlways}, a.putOffsite)
	a.handle("POST", "/settings/backup-offsite/test", admin, a.testOffsite)
}

func (a *API) getOffsite(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	v, err := a.Offsite.Get(r.Context())
	if err != nil {
		return err
	}
	w.Header().Set("ETag", strconv.FormatInt(v.Version, 10))
	server.WriteJSON(w, http.StatusOK, v)
	return nil
}

func (a *API) putOffsite(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	var in offsite.Input
	if err := decode(r, &in); err != nil {
		return err
	}
	version := int64(0) // none saved yet: no If-Match
	if r.Header.Get("If-Match") != "" {
		v, err := ifMatch(r)
		if err != nil {
			return err
		}
		version = v
	}
	saved, err := a.Offsite.Put(r.Context(), in, version, p.User.Username)
	if err != nil {
		return err
	}
	a.record(r.Context(), r, p, "settings.backup_offsite", "settings", map[string]any{"kind": saved.Kind, "secret_changed": in.Secret != nil})
	w.Header().Set("ETag", strconv.FormatInt(saved.Version, 10))
	server.WriteJSON(w, http.StatusOK, saved)
	return nil
}

// testOffsite tries the target as typed. A refusal by the target is a 502 with its own words; a
// value Epiak itself refuses is the usual field error.
func (a *API) testOffsite(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	var in offsite.Input
	if err := decode(r, &in); err != nil {
		return err
	}
	res, err := a.Offsite.Test(r.Context(), in)
	if err != nil {
		var fe *offsite.FieldError
		var hk *offsite.HostKeyError
		switch {
		case errors.As(err, &fe):
			return err
		case errors.As(err, &hk):
			return server.Errorf(http.StatusBadGateway, "offsite_host_key_changed", map[string]any{"fingerprint": hk.Fingerprint, "type": hk.Type})
		}
		return server.Errorf(http.StatusBadGateway, "offsite_test_failed", map[string]any{"detail": clipText(err.Error(), 300)})
	}
	server.WriteJSON(w, http.StatusOK, res)
	return nil
}

// offsiteError maps the offsite package's errors (mapError calls it).
func offsiteError(err error) (error, bool) {
	var fe *offsite.FieldError
	switch {
	case errors.As(err, &fe):
		return fieldError(fe.Field, fe.Code, fe.Params), true
	case errors.Is(err, offsite.ErrVersionConflict):
		return server.Errorf(http.StatusConflict, "version_conflict", nil), true
	}
	return nil, false
}
