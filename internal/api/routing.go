// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"
	"reflect"
	"slices"

	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/notify"
	"github.com/rbferreira/epiak/internal/server"
)

func (a *API) registerRouting() {
	a.handle("GET", "/routing", access{perm: auth.PermRead}, a.getRouting)
	a.handle("PUT", "/routing", access{perm: auth.PermAdmin}, a.putRouting)
}

type routingView struct {
	notify.Routing
	Version int64              `json:"version"` // what a save is based on: see Routing.Revision
	OnCall  []notify.OnCallNow `json:"on_call"`
}

func (a *API) routingView(r *http.Request, rt notify.Routing) (routingView, error) {
	on, err := a.Channels.OnCall(r.Context())
	if err != nil {
		return routingView{}, err
	}
	return routingView{Routing: rt, Version: rt.Revision(), OnCall: on}, nil
}

// getRouting is the rules, the schedules, and who is on call now and next (spec 060).
func (a *API) getRouting(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	rt, err := a.Channels.Routing(r.Context())
	if err != nil {
		return err
	}
	v, err := a.routingView(r, rt)
	if err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusOK, v)
	return nil
}

// putRouting replaces the rules and the schedules together, if they are still as the caller read them.
func (a *API) putRouting(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	version, err := ifMatch(r)
	if err != nil {
		return err
	}
	var in notify.Routing
	if err := decode(r, &in); err != nil {
		return err
	}
	old, err := a.Channels.Routing(r.Context())
	if err != nil {
		return err
	}
	rt, err := a.Channels.SetRoutingIf(r.Context(), in, version)
	if err != nil {
		return err
	}
	var added, changed, removed []string
	oldByName := map[string]notify.Schedule{}
	for _, s := range old.Schedules {
		oldByName[s.Name] = s
	}
	for _, s := range rt.Schedules {
		switch o, ok := oldByName[s.Name]; {
		case !ok:
			added = append(added, s.Name)
		case !reflect.DeepEqual(o, s):
			changed = append(changed, s.Name)
		}
		delete(oldByName, s.Name)
	}
	for name := range oldByName {
		removed = append(removed, name)
	}
	slices.Sort(removed)
	a.record(r.Context(), r, p, "routing.update", "routing", map[string]any{"rules": len(rt.Rules), "schedules": len(rt.Schedules),
		"schedules_added": added, "schedules_changed": changed, "schedules_removed": removed})
	v, err := a.routingView(r, rt)
	if err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusOK, v)
	return nil
}
