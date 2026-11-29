// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"
	"time"

	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/backup"
	"github.com/rbferreira/epiak/internal/heartbeat"
	"github.com/rbferreira/epiak/internal/server"
	"github.com/rbferreira/epiak/internal/store"
	"github.com/rbferreira/epiak/internal/tlscert"
	"github.com/rbferreira/epiak/internal/version"
)

// Health is Epiak's own state, for the status endpoint (FR-019, FR-026, FR-032).
type Health struct {
	Started           time.Time
	PreviousStopClean bool
	Storage           func() store.Overview
	// Demo is set by `epiak demo` (spec 041): the data is generated, and the UI says so.
	Demo bool
}

// backupsView is the automatic backup state in the status (FR-026).
type backupsView = backup.AutomaticStatus

type statusView struct {
	Version           string         `json:"version"`
	Revision          string         `json:"revision"`
	Started           time.Time      `json:"started"`
	UptimeSeconds     int64          `json:"uptime_seconds"`
	PreviousStopClean bool           `json:"previous_stop_clean"`
	Storage           store.Overview `json:"storage"`
	Backups           backupsView    `json:"backups"`
	TLS               tlscert.Info   `json:"tls"`
	Demo              bool           `json:"demo"`
	// Spec 046: the external heartbeat, when the server has one (no URL is ever in it).
	Heartbeat *heartbeat.Status `json:"heartbeat,omitempty"`
	// #247: the machine's own zone, the one in use while the time zone setting is empty.
	MachineZone machineZone `json:"machine_zone"`
	// Spec 082: the reverse proxies whose X-Forwarded-For names the client (EPIAK_TRUSTED_PROXIES),
	// for administrators only: the rest have no use for the network's layout (review finding 18).
	TrustedProxies *[]string `json:"trusted_proxies,omitempty"`
}

// machineZone is a zone as the machine names it, "UTC" or "-03", and its offset from UTC.
type machineZone struct {
	Name    string `json:"name"`
	OffsetS int    `json:"offset_s"`
}

func (a *API) registerStatus() {
	a.handle("GET", "/status", access{perm: auth.PermRead}, a.status)
}

func (a *API) status(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	v := statusView{
		Version: version.Version, Revision: version.Revision,
		Started: a.Health.Started, UptimeSeconds: int64(a.Clock.Now().Sub(a.Health.Started).Seconds()),
		PreviousStopClean: a.Health.PreviousStopClean, TLS: a.Certs.Info(), Demo: a.Health.Demo,
	}
	v.MachineZone.Name, v.MachineZone.OffsetS = a.Clock.Now().In(time.Local).Zone()
	if p.Allows(auth.PermAdmin) {
		proxies := []string{}
		for _, tp := range a.TrustedProxies {
			proxies = append(proxies, tp.String())
		}
		v.TrustedProxies = &proxies
	}
	if a.Health.Storage != nil {
		v.Storage = a.Health.Storage()
	}
	if a.Backups != nil {
		st, err := a.Backups.Automatic(r.Context())
		if err != nil {
			return err
		}
		v.Backups = st
	}
	if a.Heartbeat != nil {
		hb, err := a.Heartbeat.Status(r.Context())
		if err != nil {
			return err
		}
		v.Heartbeat = &hb
	}
	server.WriteJSON(w, http.StatusOK, v)
	return nil
}
