// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"

	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/server"
	"github.com/rbferreira/epiak/internal/settings"
)

// registerHeartbeat: the heartbeat's fields are written through PATCH /settings; this route only
// tries the saved address now (spec 046, FR-004).
func (a *API) registerHeartbeat() {
	a.handle("POST", "/settings/heartbeat/test", access{perm: auth.PermAdmin}, a.testHeartbeat)
}

// testHeartbeat sends one ping to the saved address, whether the heartbeat is on or off, and
// answers the result. Without a saved address there is nothing to send to.
func (a *API) testHeartbeat(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	cur, err := a.Settings.Get(r.Context())
	if err != nil {
		return err
	}
	if cur.HeartbeatURL == "" {
		return &settings.ChoiceError{Field: "heartbeat_url", Allowed: []string{"a saved address: save one first"}}
	}
	res := a.Heartbeat.Send(r.Context(), cur.HeartbeatURL)
	a.record(r.Context(), r, p, "settings.heartbeat_test", "settings", map[string]any{"ok": res.OK, "status": res.Status})
	st, err := a.Heartbeat.Status(r.Context())
	if err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusOK, st)
	return nil
}
