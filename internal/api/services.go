// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/hostservices"
	"github.com/rbferreira/epiak/internal/server"
)

// registerServices adds the routes of spec 118: a host's services, and leaving one out of
// monitoring or bringing it back.
func (a *API) registerServices() {
	if a.Services == nil {
		return
	}
	a.handle("GET", "/hosts/{name}/services", access{perm: auth.PermRead}, a.hostServices)
	a.handle("PUT", "/hosts/{name}/services/{unit}/watched", access{perm: auth.PermOperate}, a.watchService)
}

type serviceRow struct {
	hostservices.Service
	Incident *int64 `json:"incident,omitempty"` // the open incident of its failure, if any
}

type servicesAnswer struct {
	hostservices.View
	Services []serviceRow `json:"services"`
}

func (a *API) hostServices(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	name := r.PathValue("name")
	ctx := r.Context()
	if _, err := a.Inventory.GetHost(ctx, name); err != nil {
		return err
	}
	view, err := a.Services.List(ctx, name)
	if err != nil {
		return servicesError(err)
	}
	open := a.serviceIncidents(name)
	out := servicesAnswer{View: view, Services: make([]serviceRow, 0, len(view.Services))}
	for _, s := range view.Services {
		row := serviceRow{Service: s}
		if id, ok := open[s.Unit]; ok {
			row.Incident = &id
		}
		out.Services = append(out.Services, row)
	}
	server.WriteJSON(w, http.StatusOK, out)
	return nil
}

// serviceIncidents is, by unit, the oldest open incident of a failed service or scheduled task of
// host: the objects of unit_failed and task_failed are named "@linux_unit_failed|host|unit".
func (a *API) serviceIncidents(host string) map[string]int64 {
	out := map[string]int64{}
	if a.Engine == nil {
		return out
	}
	objects := a.Engine.Objects(a.Clock.Now())
	for _, n := range a.Engine.Graph() {
		o, ok := objects[n.Key]
		if !ok || o.Incident == nil {
			continue
		}
		for _, code := range []string{"@linux_unit_failed|", "@linux_task_failed|"} {
			unit, ok := strings.CutPrefix(n.Name, code+host+"|")
			if old, seen := out[unit]; ok && (!seen || *o.Incident < old) {
				out[unit] = *o.Incident
			}
		}
	}
	return out
}

func servicesError(err error) error {
	switch {
	case errors.Is(err, hostservices.ErrNoHost):
		return server.Errorf(http.StatusNotFound, "not_found", nil)
	case errors.Is(err, hostservices.ErrBadUnit):
		return server.Errorf(http.StatusBadRequest, "invalid_input", nil)
	}
	return err
}

// watchService leaves a service of a host out of monitoring, or brings it back (FR-009). The
// service need not be in the host's list: an agent from before spec 118 sends none (FR-010). Each
// change is recorded in the audit log.
func (a *API) watchService(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	var in struct {
		Watched *bool `json:"watched"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	name, unit := r.PathValue("name"), r.PathValue("unit")
	if in.Watched == nil || !hostservices.ValidUnit(unit) {
		return server.Errorf(http.StatusBadRequest, "invalid_input", nil)
	}
	h, err := a.Inventory.GetHost(r.Context(), name)
	if err != nil {
		return err
	}
	changed, err := a.Services.SetWatched(r.Context(), name, unit, p.User.Username, *in.Watched)
	if err != nil {
		return servicesError(err)
	}
	if changed {
		action := "service.watch"
		if !*in.Watched {
			action = "service.unwatch"
		}
		a.record(r.Context(), r, p, action, h.Key(), map[string]any{"unit": unit})
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
