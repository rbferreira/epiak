// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/containers"
	"github.com/rbferreira/epiak/internal/packages"
	"github.com/rbferreira/epiak/internal/server"
)

// registerContainers serves the containers of spec 081: the reads of part 2, and the two writes
// of part 3, which the Containers section of the host page sends.
func (a *API) registerContainers() {
	a.handle("GET", "/hosts/{name}/containers", access{perm: auth.PermRead}, a.hostContainers)
	a.handle("GET", "/containers", access{perm: auth.PermRead}, a.listContainers)
	a.handle("GET", "/containers/counts", access{perm: auth.PermRead}, a.containerCounts)
	a.handle("GET", "/containers/events", access{perm: auth.PermRead}, a.containerEvents)
	a.handle("GET", "/hosts/{name}/containers/{container}/charts", access{perm: auth.PermRead}, a.containerCharts)
	a.handle("PATCH", "/hosts/{name}/containers/{container}", access{perm: auth.PermOperate}, a.setContainerExpected)
	a.handle("DELETE", "/hosts/{name}/containers/{container}", access{perm: auth.PermOperate}, a.forgetContainer)
}

// Views of the containers list (contracts/rest-api.yaml).
var containerViews = []string{"attention", "running", "stopped", "all"}

// hostContainers answers a host's containers and what its agent said of the engine.
func (a *API) hostContainers(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	name := r.PathValue("name")
	ctx := r.Context()
	if _, err := a.Inventory.GetHost(ctx, name); err != nil {
		return err
	}
	engine, err := a.Containers.Engine(ctx, name)
	if err != nil {
		return err
	}
	cs, err := a.containersWithIncidents(ctx, containers.Filter{Host: name})
	if err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusOK, map[string]any{"engine": engine, "containers": cs})
	return nil
}

// setContainerExpected turns a container's expected switch on or off (spec 081, FR-025): an
// expected container that vanishes opens an incident, so the engine must learn the change.
func (a *API) setContainerExpected(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	host, name := r.PathValue("name"), r.PathValue("container")
	var in struct {
		Expected *bool `json:"expected"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if in.Expected == nil {
		return fieldError("expected", "invalid_input", nil)
	}
	if _, err := a.Inventory.GetHost(r.Context(), host); err != nil {
		return err
	}
	c, err := a.Containers.SetExpected(r.Context(), host, name, *in.Expected)
	if err != nil {
		return err
	}
	a.record(r.Context(), r, p, "container.update", c.Key(), map[string]any{"host": host, "container": name, "expected": *in.Expected})
	a.changed(r.Context())
	// The answer is the container as the list serves it, with its open incident.
	if cs, err := a.containersWithIncidents(r.Context(), containers.Filter{Host: host}); err == nil {
		for _, x := range cs {
			if x.Name == name {
				c = x
			}
		}
	}
	server.WriteJSON(w, http.StatusOK, c)
	return nil
}

// containerCharts answers the charts of one container (spec 081, T030): its host's package's
// charts for a container, with the host and the container filled.
func (a *API) containerCharts(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	host, name := r.PathValue("name"), r.PathValue("container")
	h, err := a.Inventory.GetHost(r.Context(), host)
	if err != nil {
		return err
	}
	if _, err := a.Containers.Get(r.Context(), host, name); err != nil {
		return err
	}
	charts := []packages.Chart{}
	if a.Packages != nil {
		charts = a.Packages.ContainerCharts(host, name, h.Package)
	}
	server.WriteJSON(w, http.StatusOK, charts)
	return nil
}

// forgetContainer removes a container that is gone; one the agent still lists is refused.
func (a *API) forgetContainer(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	host, name := r.PathValue("name"), r.PathValue("container")
	if _, err := a.Inventory.GetHost(r.Context(), host); err != nil {
		return err
	}
	if err := a.Containers.Forget(r.Context(), host, name); err != nil {
		return err
	}
	a.record(r.Context(), r, p, "container.forget", containers.Key(host, name), map[string]any{"host": host, "container": name})
	a.changed(r.Context())
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// listContainers answers every host's containers in one view.
func (a *API) listContainers(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	view := r.URL.Query().Get("view")
	if view == "" {
		view = "all"
	}
	if !slices.Contains(containerViews, view) {
		return fieldError("view", "invalid_input", nil)
	}
	cs, err := a.containersWithIncidents(r.Context(), containers.Filter{Q: r.URL.Query().Get("q")})
	if err != nil {
		return err
	}
	out := make([]containers.Container, 0, len(cs))
	for _, c := range cs {
		if inView(c, view) {
			out = append(out, c)
		}
	}
	server.WriteJSON(w, http.StatusOK, out)
	return nil
}

// containerCounts answers how many containers each view holds, for the same search.
func (a *API) containerCounts(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	ctx := r.Context()
	cs, err := a.containersWithIncidents(ctx, containers.Filter{Q: r.URL.Query().Get("q")})
	if err != nil {
		return err
	}
	counts := map[string]int{"attention": 0, "running": 0, "stopped": 0, "all": 0}
	for _, c := range cs {
		for _, v := range containerViews {
			if inView(c, v) {
				counts[v]++
			}
		}
	}
	omitted, err := a.Containers.Omitted(ctx)
	if err != nil {
		return err
	}
	counts["omitted"] = omitted
	server.WriteJSON(w, http.StatusOK, counts)
	return nil
}

// containerEvents answers the container entries of the overview's timeline since a time (the last
// day when not given).
func (a *API) containerEvents(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	since := a.Clock.Now().Add(-24 * time.Hour)
	if v := r.URL.Query().Get("since"); v != "" {
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			return fieldError("since", "invalid_input", nil)
		}
		since = t
	}
	evs, err := a.Containers.Events(r.Context(), since)
	if err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusOK, map[string]any{"events": evs})
	return nil
}

// inView says whether a container belongs to a view of the list.
func inView(c containers.Container, view string) bool {
	switch view {
	case "attention":
		return c.Incident != nil || c.Attention()
	case "running":
		return containers.Running(c.State)
	case "stopped":
		return !containers.Running(c.State) && c.State != containers.StateGone
	}
	return true
}

// containersWithIncidents lists containers with the open incident each is the root of or, for a
// container rule, the oldest open one held by its container object.
func (a *API) containersWithIncidents(ctx context.Context, f containers.Filter) ([]containers.Container, error) {
	cs, err := a.Containers.List(ctx, f)
	if err != nil {
		return nil, err
	}
	if len(cs) == 0 {
		return cs, nil
	}
	objects := a.Engine.Objects(a.Clock.Now())
	open := map[string]int64{}
	note := func(key string, id int64) {
		if old, ok := open[key]; !ok || id < old {
			open[key] = id
		}
	}
	for _, n := range a.Engine.Graph() {
		o, ok := objects[n.Key]
		if !ok || o.Incident == nil {
			continue
		}
		if strings.HasPrefix(n.Key, "container:") {
			note(n.Key, *o.Incident)
		}
		for _, p := range n.Parents {
			if strings.HasPrefix(p, "container:") {
				note(p, *o.Incident)
			}
		}
	}
	for i := range cs {
		if id, ok := open[cs[i].Key()]; ok {
			cs[i].Incident = &id
		}
	}
	return cs, nil
}
