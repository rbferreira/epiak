// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/rbferreira/epiak/internal/agentproto"
	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/portwatch"
	"github.com/rbferreira/epiak/internal/server"
)

// registerPorts adds the routes of spec 087, part 2: a host's listening ports and firewall, and
// accepting a port.
func (a *API) registerPorts() {
	if a.Ports == nil {
		return
	}
	a.handle("GET", "/hosts/{name}/ports", access{perm: auth.PermRead}, a.hostPorts)
	a.handle("PUT", "/hosts/{name}/ports/{proto}/{port}/accepted", access{perm: auth.PermOperate}, a.acceptPort)
}

// dockerProxy is the owner of a port Docker publishes, which bypasses the host's firewall rules.
const dockerProxy = "docker-proxy"

type portListener struct {
	portwatch.Listener
	// Docker: the container engine publishes it, so ufw and the like do not apply to it.
	Docker bool `json:"docker,omitempty"`
	// Container names the container whose published port it is, when the host's container list does.
	Container string `json:"container,omitempty"`
}

type portsAnswer struct {
	// Probe is the setting ports_probe: whether the server connects to find out what is reachable.
	Probe      bool                    `json:"probe"`
	HasReport  bool                    `json:"has_report"`
	ReceivedAt any                     `json:"received_at,omitempty"`
	Listeners  []portListener          `json:"listeners"`
	Firewall   *portwatch.FirewallView `json:"firewall"`
}

func (a *API) hostPorts(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	name := r.PathValue("name")
	ctx := r.Context()
	if _, err := a.Inventory.GetHost(ctx, name); err != nil {
		return err
	}
	view, err := a.Ports.Ports(ctx, name)
	if err != nil {
		return portsError(err)
	}
	fw, err := a.Ports.Firewall(ctx, name)
	if err != nil {
		return err
	}
	set, err := a.Settings.Get(ctx)
	if err != nil {
		return err
	}
	// The containers whose published ports these are (spec 081).
	published := map[string]string{}
	if rep, _, err := a.Agents.Containers(ctx, name); err == nil && rep != nil {
		for _, c := range rep.Containers {
			for _, p := range c.Ports {
				if p.Public > 0 {
					published[p.Proto+"/"+strconv.Itoa(p.Public)] = c.Name
				}
			}
		}
	}
	out := portsAnswer{Probe: set.PortsProbe, HasReport: view.HasReport, Listeners: make([]portListener, 0, len(view.Listeners)), Firewall: fw}
	if view.ReceivedAt != nil {
		out.ReceivedAt = view.ReceivedAt
	}
	for _, l := range view.Listeners {
		pl := portListener{Listener: l, Container: published[l.Proto+"/"+strconv.Itoa(l.Port)]}
		pl.Docker = l.Process == dockerProxy || pl.Container != ""
		out.Listeners = append(out.Listeners, pl)
	}
	server.WriteJSON(w, http.StatusOK, out)
	return nil
}

func portsError(err error) error {
	switch {
	case errors.Is(err, portwatch.ErrNoHost), errors.Is(err, portwatch.ErrNoPort):
		return server.Errorf(http.StatusNotFound, "not_found", nil)
	}
	return err
}

// acceptPort accepts a port of a host, so it stops alerting, or takes the acceptance back. It is
// recorded in the audit log.
func (a *API) acceptPort(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	var in struct {
		Accepted *bool `json:"accepted"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if in.Accepted == nil {
		return server.Errorf(http.StatusBadRequest, "invalid_input", nil)
	}
	name, proto := r.PathValue("name"), r.PathValue("proto")
	port, err := strconv.Atoi(r.PathValue("port"))
	if err != nil || (proto != agentproto.ProtoTCP && proto != agentproto.ProtoUDP) {
		return server.Errorf(http.StatusBadRequest, "invalid_input", nil)
	}
	h, err := a.Inventory.GetHost(r.Context(), name)
	if err != nil {
		return err
	}
	changed, err := a.Ports.SetAccepted(r.Context(), name, proto, port, p.User.Username, *in.Accepted)
	if err != nil {
		return portsError(err)
	}
	if changed {
		action := "host.port_accept"
		if !*in.Accepted {
			action = "host.port_unaccept"
		}
		a.record(r.Context(), r, p, action, h.Key(), map[string]any{"proto": proto, "port": port})
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
