// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"
	"slices"

	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/server"
	"github.com/rbferreira/epiak/internal/trafficdeps"
)

func (a *API) registerTraffic() {
	if a.Traffic == nil {
		return
	}
	a.handle("GET", "/hosts/{name}/dependency-suggestions", access{perm: auth.PermRead}, a.listSuggestions)
	a.handle("POST", "/hosts/{name}/dependency-suggestions/accept", access{perm: auth.PermAdmin}, a.acceptSuggestion)
	a.handle("POST", "/hosts/{name}/dependency-suggestions/dismiss", access{perm: auth.PermAdmin}, a.dismissSuggestion)
}

type suggestionTarget struct {
	Target string `json:"target"`
}

func (a *API) listSuggestions(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	name := r.PathValue("name")
	if _, err := a.Inventory.GetHost(r.Context(), name); err != nil {
		return err
	}
	out, err := a.Traffic.Suggestions(r.Context(), name)
	if err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusOK, out)
	return nil
}

// acceptSuggestion adds the dependency through the host's ordinary change, so its validation and
// the cycle refusal are the same as an edit's. Only a target currently suggested is accepted: this
// is not a general way to add dependencies.
func (a *API) acceptSuggestion(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	var in suggestionTarget
	if err := decode(r, &in); err != nil {
		return err
	}
	name := r.PathValue("name")
	h, err := a.Inventory.GetHost(r.Context(), name)
	if err != nil {
		return err
	}
	sugg, err := a.Traffic.Suggestions(r.Context(), name)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(sugg, func(s trafficdeps.Suggestion) bool { return s.Target == in.Target }) {
		return server.Errorf(http.StatusNotFound, "not_found", nil)
	}
	h.DependsOn = append(h.DependsOn, in.Target)
	updated, err := a.Inventory.UpdateHost(r.Context(), h)
	if err != nil {
		return err
	}
	a.record(r.Context(), r, p, "host.update", updated.Key(),
		map[string]any{"fields": []string{"depends_on"}, "source": "traffic", "added": in.Target})
	a.changed(r.Context())
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (a *API) dismissSuggestion(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	var in suggestionTarget
	if err := decode(r, &in); err != nil {
		return err
	}
	name := r.PathValue("name")
	h, err := a.Inventory.GetHost(r.Context(), name)
	if err != nil {
		return err
	}
	if _, err := a.Inventory.GetHost(r.Context(), in.Target); err != nil {
		return err
	}
	if err := a.Traffic.Dismiss(r.Context(), name, in.Target); err != nil {
		return err
	}
	a.record(r.Context(), r, p, "host.dependency_dismiss", h.Key(), map[string]any{"target": in.Target})
	w.WriteHeader(http.StatusNoContent)
	return nil
}
