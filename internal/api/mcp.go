// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"

	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/mcp"
	"github.com/rbferreira/epiak/internal/server"
	"github.com/rbferreira/epiak/internal/version"
)

// MCPPath is the Model Context Protocol endpoint (spec 010, contracts/mcp.md). It is a protocol
// endpoint, not a route of its own: every tool calls a route of this API, which has its screen.
const MCPPath = Prefix + "/mcp"

// registerMCP serves the endpoint. API tokens only: a session or a panel is refused, and the
// endpoint answers nothing until an administrator switches it on. It is readOnly for the scope
// check because each tool goes through the API again with the same token, where the route's own
// check applies (writing tools are not even listed to a read token).
func (a *API) registerMCP() {
	s := &mcp.Server{API: a.Server.Handler, Version: version.Version, Now: a.Clock.Now}
	a.Server.Handle("POST "+MCPPath, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, maxBody)
		p, err := a.Authenticate(r)
		if err != nil {
			a.Server.WriteError(w, r, a.mapError(err))
			return
		}
		r = r.WithContext(server.WithLanguage(r.Context(), p.User.Language))
		if p.TokenID == 0 || p.Panel != 0 {
			a.Server.WriteError(w, r, server.Errorf(http.StatusUnauthorized, "token_required", nil))
			return
		}
		if err := a.authorize(r, p, access{perm: auth.PermRead, readOnly: true}); err != nil {
			a.Server.WriteError(w, r, err)
			return
		}
		set, err := a.Settings.Get(r.Context())
		if err != nil {
			a.Server.WriteError(w, r, err)
			return
		}
		if !set.MCPEnabled {
			a.Server.WriteError(w, r, server.Errorf(http.StatusForbidden, "mcp_disabled", nil))
			return
		}
		ctx := mcp.WithLanguage(r.Context(), r.Header.Get("Accept-Language"))
		s.Serve(w, r.WithContext(ctx), r.Header.Get("Authorization"), p.Allows(auth.PermOperate))
	}))
	a.Server.Handle("GET "+MCPPath, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Allow", http.MethodPost)
		w.WriteHeader(http.StatusMethodNotAllowed)
	}))
}
