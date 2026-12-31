// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/incident"
	"github.com/rbferreira/epiak/internal/kfault"
	"github.com/rbferreira/epiak/internal/server"
)

// KernelFaults is what the API needs of the kernel faults a person accepted as known (spec 121).
type KernelFaults interface {
	State(ctx context.Context, host, flag string) (kfault.State, error)
	// Accept records the acceptance and has the thresholds evaluated, so the incident is closed
	// when it returns.
	Accept(ctx context.Context, host, flag, by string) (kfault.Accept, error)
	// Remove ends it and has the thresholds evaluated.
	Remove(ctx context.Context, host, flag string) (bool, error)
}

// Spec 121: accepting the fault of a kernel fault incident for the kernel it happens on. The same
// permission as a host's own values for a threshold: both stop a limit from being watched.
func (a *API) registerKernelFaults() {
	a.handle("POST", "/incidents/{id}/kernel-fault/accept", access{perm: auth.PermAdmin}, a.acceptKernelFault)
	a.handle("DELETE", "/incidents/{id}/kernel-fault/accept", access{perm: auth.PermAdmin}, a.unacceptKernelFault)
}

// kernelFaultView is the kernel fault of an incident, on its page: what could be accepted, and
// what is.
type kernelFaultView struct {
	Host string `json:"host"`
	Flag string `json:"flag"`
	kfault.State
}

// kernelFaultOf is the host and the flag of a kernel fault incident, by its coded name
// ("@linux_kernel_fault|pve2|warning").
func kernelFaultOf(rootName string) (host, flag string, ok bool) {
	rest, ok := strings.CutPrefix(rootName, "@linux_kernel_fault|")
	if !ok {
		return "", "", false
	}
	host, flag, _ = strings.Cut(rest, "|")
	flag, _, _ = strings.Cut(flag, "|")
	return host, flag, host != "" && flag != ""
}

// kernelFault fills the kernel fault of an incident's page; nil for any other incident.
func (a *API) kernelFault(ctx context.Context, rootName string) (*kernelFaultView, error) {
	host, flag, ok := kernelFaultOf(rootName)
	if !ok || a.KernelFaults == nil {
		return nil, nil
	}
	st, err := a.KernelFaults.State(ctx, host, flag)
	if err != nil {
		return nil, err
	}
	return &kernelFaultView{Host: host, Flag: flag, State: st}, nil
}

// kernelFaultIncident is the incident of the request, when it is a kernel fault's.
func (a *API) kernelFaultIncident(r *http.Request) (d incident.Detail, host, flag string, err error) {
	id, err := pathID(r)
	if err != nil {
		return d, "", "", err
	}
	if d, err = incident.Get(r.Context(), a.DB, id); err != nil {
		return d, "", "", err
	}
	host, flag, ok := kernelFaultOf(d.RootName)
	if !ok || a.KernelFaults == nil {
		return d, "", "", server.Errorf(http.StatusConflict, "kernel_fault_not_one", nil)
	}
	return d, host, flag, nil
}

func (a *API) acceptKernelFault(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	d, host, flag, err := a.kernelFaultIncident(r)
	if err != nil {
		return err
	}
	if d.State == "resolved" {
		return incident.ErrNotOpen
	}
	acc, err := a.KernelFaults.Accept(r.Context(), host, flag, p.User.Username)
	switch {
	case errors.Is(err, kfault.ErrSeveral):
		return server.Errorf(http.StatusConflict, "kernel_fault_several", nil)
	case errors.Is(err, kfault.ErrUnread), errors.Is(err, kfault.ErrNoHost):
		return server.Errorf(http.StatusConflict, "kernel_fault_unread", nil)
	case err != nil:
		return err
	}
	a.record(r.Context(), r, p, "kernel_fault.accept", "host:"+host,
		map[string]any{"flag": flag, "fault": acc.Fault, "release": acc.Release, "incident": d.ID})
	v, err := a.kernelFault(r.Context(), d.RootName)
	if err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusOK, v)
	return nil
}

func (a *API) unacceptKernelFault(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	d, host, flag, err := a.kernelFaultIncident(r)
	if err != nil {
		return err
	}
	had, err := a.KernelFaults.Remove(r.Context(), host, flag)
	if err != nil {
		return err
	}
	if had {
		a.record(r.Context(), r, p, "kernel_fault.accept_removed", "host:"+host, map[string]any{"flag": flag, "incident": d.ID})
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
