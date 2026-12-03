// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/server"
	"github.com/rbferreira/epiak/internal/sla"
)

func (a *API) registerAvailability() {
	a.handle("GET", "/availability", access{perm: auth.PermRead}, a.availability)
}

// ownHost is Epiak's own host, "" when there is none (spec 111).
func (a *API) ownHost(ctx context.Context) (string, error) {
	if a.MachineID == "" {
		return "", nil
	}
	return a.Inventory.OwnHost(ctx, a.MachineID)
}

// availability reports a check or a host over a period (FR-031). A host is reported by its host
// check.
func (a *API) availability(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	q := r.URL.Query()
	from, err1 := time.Parse(time.RFC3339, q.Get("from"))
	to, err2 := time.Parse(time.RFC3339, q.Get("to"))
	if err1 != nil || err2 != nil || !to.After(from) {
		return server.Errorf(http.StatusBadRequest, "invalid_period", nil)
	}
	include := q.Get("include_maintenance") == "true"
	var subject sla.Subject
	switch {
	case q.Get("check") != "" && q.Get("host") == "":
		id, err := strconv.ParseInt(q.Get("check"), 10, 64)
		if err != nil {
			return server.Errorf(http.StatusBadRequest, "invalid_input", nil)
		}
		c, err := a.Inventory.GetCheck(r.Context(), id)
		if err != nil {
			return err
		}
		subject = sla.Subject{Host: c.Host, Check: c.Name, Key: c.Key()}
		if a.isHostCheck(r.Context(), c) {
			subject.Key = "host:" + c.Host
		}
	case q.Get("host") != "" && q.Get("check") == "":
		h, err := a.Inventory.GetHost(r.Context(), q.Get("host"))
		if err != nil {
			return err
		}
		if h.HostCheck == nil {
			return server.Errorf(http.StatusBadRequest, "host_without_check", nil)
		}
		subject = sla.Subject{Host: h.Name, Check: *h.HostCheck, Key: h.Key()}
	default:
		return server.Errorf(http.StatusBadRequest, "invalid_input", nil)
	}
	own, err := a.ownHost(r.Context())
	if err != nil {
		return err
	}
	subject.Own = own != "" && subject.Key == "host:"+own
	rep, err := sla.Compute(r.Context(), a.Query, a.DB, subject, from, to, include)
	if err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusOK, rep)
	return nil
}
