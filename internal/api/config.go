// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"io"
	"net/http"

	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/server"
)

// maxConfigFile bounds an imported configuration file.
const maxConfigFile = 16 << 20

func (a *API) registerConfig() {
	a.handle("GET", "/config/export", access{perm: auth.PermAdmin, sessionOnly: true}, a.exportConfig)
	a.handle("POST", "/config/import/preview", access{perm: auth.PermAdmin, sessionOnly: true, maxBody: maxConfigFile}, a.previewImport)
	a.handle("POST", "/config/import/apply", access{perm: auth.PermAdmin, sessionOnly: true, reauth: reauthAlways, maxBody: maxConfigFile}, a.applyImport)
}

func (a *API) exportConfig(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	raw, err := a.Config.Export(r.Context())
	if err != nil {
		return err
	}
	a.record(r.Context(), r, p, "config.export", "configuration", nil)
	w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="epiak-configuration.yaml"`)
	_, _ = w.Write(raw)
	return nil
}

func readBody(r *http.Request) ([]byte, error) {
	raw, err := io.ReadAll(r.Body)
	var tooBig *http.MaxBytesError
	if errors.As(err, &tooBig) {
		return nil, server.Errorf(http.StatusRequestEntityTooLarge, "body_too_large", nil)
	}
	return raw, err // a client that left is not a file too large
}

func (a *API) previewImport(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	raw, err := readBody(r)
	if err != nil {
		return err
	}
	d, err := a.Config.Preview(r.Context(), raw, r.URL.Query().Get("remove_missing") == "true")
	if err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusOK, d)
	return nil
}

func (a *API) applyImport(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	raw, err := readBody(r)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	d, err := a.Config.Apply(r.Context(), raw, q.Get("remove_missing") == "true", q.Get("diff_hash"))
	if err != nil {
		return err
	}
	a.record(r.Context(), r, p, "config.import", "configuration",
		map[string]any{"added": len(d.Added), "changed": len(d.Changed), "removed": len(d.Removed)})
	a.reloadCollection(r.Context())
	a.changed(r.Context())
	server.WriteJSON(w, http.StatusOK, d)
	return nil
}
