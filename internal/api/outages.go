// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"
	"time"

	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/outage"
	"github.com/rbferreira/epiak/internal/server"
)

// outageView is a possible power cut as the screens show it (spec 119).
type outageView struct {
	outage.Outage
	Hosts []outageHost `json:"hosts"`
	// Settling: Epiak still waits for things to come up, so what is not back yet is not said as such.
	Settling bool `json:"settling"`
}

// outageHost is a host that went down in it. State is back, out (it should be back and is not) or
// off (it is not back and Epiak expects it off: On demand, or a guest that does not start at boot).
type outageHost struct {
	outage.Host
	State string `json:"state"`
}

// maxOutages is the most outages one answer lists.
const maxOutages = 200

// outages lists the possible power cuts that began between since and until (RFC 3339; everything
// kept by default), newest first.
func (a *API) outages(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	now := a.Clock.Now()
	from, to := time.Time{}, now
	for name, t := range map[string]*time.Time{"since": &from, "until": &to} {
		v := r.URL.Query().Get(name)
		if v == "" {
			continue
		}
		parsed, err := time.Parse(time.RFC3339Nano, v)
		if err != nil {
			return server.Errorf(http.StatusBadRequest, "invalid_input", nil)
		}
		*t = parsed
	}
	list, err := outage.List(r.Context(), a.DB, from, to, maxOutages)
	if err != nil {
		return err
	}
	states := a.Engine.Objects(now)
	_, settling := a.Engine.Settling()
	out := make([]outageView, len(list))
	for i, o := range list {
		v := outageView{Outage: o, Hosts: make([]outageHost, len(o.Hosts)), Settling: settling && i == 0 && now.Sub(o.EndedAt) < time.Hour}
		for j, h := range o.Hosts {
			state := "back"
			if h.BackAt == nil {
				state = "out"
				if st := states["host:"+h.Host].State; st == "maintenance" || st == "disabled" {
					state = "off"
				}
			}
			v.Hosts[j] = outageHost{Host: h, State: state}
		}
		out[i] = v
	}
	server.WriteJSON(w, http.StatusOK, out)
	return nil
}
