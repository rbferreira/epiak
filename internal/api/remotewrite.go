// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/server"
	"github.com/rbferreira/epiak/internal/store"
)

// RemoteWritePath is where a Prometheus sends its remote-write 1.0 requests (spec 058). Like the
// MCP endpoint it is a protocol endpoint, not a route of the UI: the screen reads
// GET /remote-write and edits the two settings.
const RemoteWritePath = Prefix + "/write"

// maxRemoteWriteBody is the compressed size of one request, as on the agents' path.
const maxRemoteWriteBody = 8 << 20

// registerRemoteWrite serves the endpoint and the numbers of the Settings screen. The endpoint
// does not exist (404) until an administrator switches it on; it takes API tokens only, of scope
// read-write and an owner who may operate: the closest existing scope (spec 058, Assumptions).
func (a *API) registerRemoteWrite() {
	a.Server.Handle("POST "+RemoteWritePath, http.HandlerFunc(a.remoteWrite))
	a.handle("GET", "/remote-write", access{perm: auth.PermAdmin}, func(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
		set, err := a.Settings.Get(r.Context())
		if err != nil {
			return err
		}
		sources := a.RemoteWrite.Stats()
		server.WriteJSON(w, http.StatusOK, map[string]any{
			"enabled": set.RemoteWriteEnabled, "series_cap": set.RemoteWriteSeriesCap, "sources": sources,
		})
		return nil
	})
}

func (a *API) remoteWrite(w http.ResponseWriter, r *http.Request) {
	set, err := a.Settings.Get(r.Context())
	if err != nil {
		a.Server.WriteError(w, r, err)
		return
	}
	if !set.RemoteWriteEnabled {
		a.Server.WriteError(w, r, server.Errorf(http.StatusNotFound, "not_found", nil))
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxRemoteWriteBody)
	p, err := a.Authenticate(r)
	if err != nil {
		a.Server.WriteError(w, r, a.mapError(err))
		return
	}
	if p.TokenID == 0 || p.Panel != 0 {
		a.Server.WriteError(w, r, server.Errorf(http.StatusUnauthorized, "token_required", nil))
		return
	}
	if err := a.authorize(r, p, access{perm: auth.PermOperate}); err != nil {
		a.Server.WriteError(w, r, err)
		return
	}
	// Remote-write 2.0 names its message in the content type; only 1.0 is understood.
	if enc := r.Header.Get("Content-Encoding"); (enc != "" && !strings.EqualFold(enc, "snappy")) ||
		strings.Contains(r.Header.Get("Content-Type"), "io.prometheus.write.v2") ||
		strings.HasPrefix(r.Header.Get("X-Prometheus-Remote-Write-Version"), "2.") {
		a.Server.WriteError(w, r, server.Errorf(http.StatusUnsupportedMediaType, "remote_write_unsupported", nil))
		return
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			a.Server.WriteError(w, r, server.Errorf(http.StatusRequestEntityTooLarge, "body_too_large", nil))
			return
		}
		a.Server.WriteError(w, r, server.Errorf(http.StatusBadRequest, "remote_write_malformed", nil))
		return
	}
	res, err := a.RemoteWrite.Ingest(r.Context(), p.TokenID, p.TokenName, body, int(set.RemoteWriteSeriesCap))
	switch {
	case errors.Is(err, store.ErrMalformed):
		a.Server.WriteError(w, r, server.Errorf(http.StatusBadRequest, "remote_write_malformed", nil))
	case err != nil:
		a.Server.WriteError(w, r, err)
	case res.Capped > 0:
		// A 4xx: Prometheus drops the batch and logs it, where a 429 would be retried for ever.
		a.Server.WriteError(w, r, server.Errorf(http.StatusBadRequest, "remote_write_capped",
			map[string]any{"cap": set.RemoteWriteSeriesCap, "samples": res.Capped, "source": p.TokenName}))
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}
