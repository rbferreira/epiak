// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"
	"strconv"

	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/server"
)

// One object from several sources (spec 069, contracts/rest-api.yaml). Administrators only: a link
// joins what a plugin reads into a host, and undoing it splits it again.
func (a *API) registerMatches() {
	admin := access{perm: auth.PermAdmin}
	a.handle("GET", "/host-matches", admin, a.listMatches)
	a.handle("POST", "/host-matches/confirm", admin, a.confirmMatch)
	a.handle("POST", "/host-matches/dismiss", admin, a.dismissMatch)
	a.handle("DELETE", "/host-matches/links/{id}", admin, a.undoMatch)
}

func (a *API) listMatches(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	m, err := a.Inventory.Matches(r.Context())
	if err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusOK, m)
	return nil
}

// matchInput names a suggestion by the two hosts it is about.
type matchInput struct {
	Host string `json:"host"` // the host that keeps going
	With string `json:"with"` // the host made for the plugin's object
	// Name is the name the joined host keeps: host's (the default) or with's, which renames host
	// once with is gone (#237).
	Name string `json:"name,omitempty"`
}

func (a *API) readMatchInput(r *http.Request) (matchInput, error) {
	var in matchInput
	if err := decode(r, &in); err != nil {
		return in, err
	}
	if in.Host == "" {
		return in, fieldError("host", "invalid_input", nil)
	}
	if in.With == "" {
		return in, fieldError("with", "invalid_input", nil)
	}
	if in.Name != "" && in.Name != in.Host && in.Name != in.With {
		return in, fieldError("name", "invalid_input", nil)
	}
	return in, nil
}

func (a *API) confirmMatch(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	in, err := a.readMatchInput(r)
	if err != nil {
		return err
	}
	j, err := a.Inventory.ConfirmMatch(r.Context(), in.Host, in.With)
	if err != nil {
		return err
	}
	a.record(r.Context(), r, p, "host.match.link", "host:"+j.Host,
		map[string]any{"with": j.With, "plugin": j.Plugin, "object": j.Object, "auto": false, "reasons": j.Reasons})
	a.matchesChanged(r)
	if in.Name == in.With {
		// The plugin's name stays: the kept host takes it, now that the plugin's host is gone. A
		// rename carries the history, the dependencies and the checks with it (spec 036).
		h, err := a.Inventory.GetHost(r.Context(), j.Host)
		if err != nil {
			return err
		}
		if _, err := a.applyRename(r, p, j.Host, in.With, h.Version, true); err != nil {
			return err
		}
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (a *API) dismissMatch(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	in, err := a.readMatchInput(r)
	if err != nil {
		return err
	}
	s, err := a.Inventory.DismissMatch(r.Context(), in.Host, in.With)
	if err != nil {
		return err
	}
	a.record(r.Context(), r, p, "host.match.dismiss", "host:"+s.Host,
		map[string]any{"with": s.With, "plugin": s.Plugin, "object": s.Object, "reasons": s.Reasons})
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (a *API) undoMatch(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return server.Errorf(http.StatusNotFound, "not_found", nil)
	}
	j, err := a.Inventory.UndoMatch(r.Context(), id)
	if err != nil {
		return err
	}
	a.record(r.Context(), r, p, "host.match.undo", "host:"+j.Host,
		map[string]any{"with": j.With, "plugin": j.Plugin, "object": j.Object, "auto": j.Auto})
	a.matchesChanged(r)
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// matchesChanged applies what a link or an undo did to the running parts: a host went away or came
// back, with its maintenance windows.
func (a *API) matchesChanged(r *http.Request) {
	if err := a.Windows.Load(r.Context()); err != nil {
		a.Log.ErrorContext(r.Context(), "reloading maintenance windows failed", "err", err)
	}
	a.changed(r.Context())
}
