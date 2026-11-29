// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"net/http"
	"slices"
	"strconv"

	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/server"
	"github.com/rbferreira/epiak/internal/tlscert"
)

func (a *API) registerSettings() {
	a.handle("GET", "/settings", access{perm: auth.PermRead}, a.getSettings)
	a.handle("PATCH", "/settings", access{perm: auth.PermAdmin}, a.updateSettings)
	a.handle("PUT", "/settings/backup-password", access{perm: auth.PermAdmin, sessionOnly: true, reauth: reauthAlways}, a.setBackupPassword)
	a.handle("GET", "/tls", access{perm: auth.PermRead}, a.getTLS)
	a.handle("PUT", "/tls", access{perm: auth.PermAdmin, sessionOnly: true, reauth: reauthAlways}, a.putTLS)
	a.handle("POST", "/tls/check", access{perm: auth.PermAdmin}, a.checkTLS)
}

func (a *API) getSettings(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	s, err := a.Settings.Get(r.Context())
	if err != nil {
		return err
	}
	w.Header().Set("ETag", strconv.FormatInt(s.Version, 10))
	server.WriteJSON(w, http.StatusOK, s)
	return nil
}

// updateSettings applies a partial change: fields absent from the body keep their value.
// history_retention_days set to null goes back to following the total retention.
func (a *API) updateSettings(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	version, err := ifMatch(r)
	if err != nil {
		return err
	}
	cur, err := a.Settings.Get(r.Context())
	if err != nil {
		return err
	}
	var in struct {
		RawRetentionDays         *int64           `json:"raw_retention_days"`
		TotalRetentionDays       *int64           `json:"total_retention_days"`
		HistoryRetentionDays     optional[*int64] `json:"history_retention_days"`
		DefaultSeriesLimit       *int64           `json:"default_series_limit"`
		QueryTimeoutS            *int64           `json:"query_timeout_s"`
		QueryMaxSamples          *int64           `json:"query_max_samples"`
		QueryConcurrency         *int64           `json:"query_concurrency"`
		BackupEnabled            *bool            `json:"backup_enabled"`
		BackupFrequency          *string          `json:"backup_frequency"`
		BackupKeep               *int64           `json:"backup_keep"`
		BackupDir                *string          `json:"backup_dir"`
		PublicURL                *string          `json:"public_url"`
		Timezone                 *string          `json:"timezone"`
		CheckRetryS              *int64           `json:"check_retry_s"`
		FlapChanges              *int64           `json:"flap_changes"`
		FlapWindowS              *int64           `json:"flap_window_s"`
		FlapQuietS               *int64           `json:"flap_quiet_s"`
		ReminderCriticalS        *int64           `json:"reminder_critical_s"`
		ReminderHighS            *int64           `json:"reminder_high_s"`
		BlipCount                *int64           `json:"blip_count"`
		BlipWindowS              *int64           `json:"blip_window_s"`
		KnowledgeDraftThresholdS *int64           `json:"knowledge_draft_threshold_s"`
		BlipSeverity             *string          `json:"blip_severity"`
		AgentAutoUpdate          *bool            `json:"agent_auto_update"`
		MCPEnabled               *bool            `json:"mcp_enabled"`
		AgentURL                 *string          `json:"agent_url"`
		VantageHosts             *[]string        `json:"vantage_hosts"`
		SelfProfile              *string          `json:"self_profile"`
		EscalationCount          *int64           `json:"escalation_count"`
		EscalationWindowS        *int64           `json:"escalation_window_s"`
		HeartbeatEnabled         *bool            `json:"heartbeat_enabled"`
		HeartbeatURL             *string          `json:"heartbeat_url"`
		HeartbeatIntervalS       *int64           `json:"heartbeat_interval_s"`
		RemoteWriteEnabled       *bool            `json:"remote_write_enabled"`
		RemoteWriteSeriesCap     *int64           `json:"remote_write_series_cap"`
		TelegramAckLinkedOnly    *bool            `json:"telegram_ack_linked_only"`
		PortsProbe               *bool            `json:"ports_probe"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	next := cur
	next.Version = version
	var fields []string
	set := func(name string, present bool, apply func()) {
		if present {
			apply()
			fields = append(fields, name)
		}
	}
	set("raw_retention_days", in.RawRetentionDays != nil, func() { next.RawRetentionDays = *in.RawRetentionDays })
	set("total_retention_days", in.TotalRetentionDays != nil, func() { next.TotalRetentionDays = *in.TotalRetentionDays })
	set("history_retention_days", in.HistoryRetentionDays.set, func() { next.HistoryRetentionDays = in.HistoryRetentionDays.value })
	set("default_series_limit", in.DefaultSeriesLimit != nil, func() { next.DefaultSeriesLimit = *in.DefaultSeriesLimit })
	set("query_timeout_s", in.QueryTimeoutS != nil, func() { next.QueryTimeoutS = *in.QueryTimeoutS })
	set("query_max_samples", in.QueryMaxSamples != nil, func() { next.QueryMaxSamples = *in.QueryMaxSamples })
	set("query_concurrency", in.QueryConcurrency != nil, func() { next.QueryConcurrency = *in.QueryConcurrency })
	set("backup_enabled", in.BackupEnabled != nil, func() { next.BackupEnabled = *in.BackupEnabled })
	set("backup_frequency", in.BackupFrequency != nil, func() { next.BackupFrequency = *in.BackupFrequency })
	set("backup_keep", in.BackupKeep != nil, func() { next.BackupKeep = *in.BackupKeep })
	set("backup_dir", in.BackupDir != nil, func() { next.BackupDir = *in.BackupDir })
	set("public_url", in.PublicURL != nil, func() { next.PublicURL = *in.PublicURL })
	set("timezone", in.Timezone != nil, func() { next.Timezone = *in.Timezone })
	set("check_retry_s", in.CheckRetryS != nil, func() { next.CheckRetryS = *in.CheckRetryS })
	set("flap_changes", in.FlapChanges != nil, func() { next.FlapChanges = *in.FlapChanges })
	set("flap_window_s", in.FlapWindowS != nil, func() { next.FlapWindowS = *in.FlapWindowS })
	set("flap_quiet_s", in.FlapQuietS != nil, func() { next.FlapQuietS = *in.FlapQuietS })
	set("reminder_critical_s", in.ReminderCriticalS != nil, func() { next.ReminderCriticalS = *in.ReminderCriticalS })
	set("reminder_high_s", in.ReminderHighS != nil, func() { next.ReminderHighS = *in.ReminderHighS })
	set("blip_count", in.BlipCount != nil, func() { next.BlipCount = *in.BlipCount })
	set("blip_window_s", in.BlipWindowS != nil, func() { next.BlipWindowS = *in.BlipWindowS })
	set("knowledge_draft_threshold_s", in.KnowledgeDraftThresholdS != nil, func() { next.KnowledgeDraftThresholdS = *in.KnowledgeDraftThresholdS })
	set("blip_severity", in.BlipSeverity != nil, func() { next.BlipSeverity = *in.BlipSeverity })
	set("agent_auto_update", in.AgentAutoUpdate != nil, func() { next.AgentAutoUpdate = *in.AgentAutoUpdate })
	set("mcp_enabled", in.MCPEnabled != nil, func() { next.MCPEnabled = *in.MCPEnabled })
	set("agent_url", in.AgentURL != nil, func() { next.AgentURL = *in.AgentURL })
	set("vantage_hosts", in.VantageHosts != nil, func() { next.VantageHosts = *in.VantageHosts })
	set("self_profile", in.SelfProfile != nil, func() { next.SelfProfile = *in.SelfProfile })
	set("escalation_count", in.EscalationCount != nil, func() { next.EscalationCount = *in.EscalationCount })
	set("escalation_window_s", in.EscalationWindowS != nil, func() { next.EscalationWindowS = *in.EscalationWindowS })
	set("heartbeat_enabled", in.HeartbeatEnabled != nil, func() { next.HeartbeatEnabled = *in.HeartbeatEnabled })
	set("heartbeat_url", in.HeartbeatURL != nil, func() { next.HeartbeatURL = *in.HeartbeatURL })
	set("heartbeat_interval_s", in.HeartbeatIntervalS != nil, func() { next.HeartbeatIntervalS = *in.HeartbeatIntervalS })
	set("remote_write_enabled", in.RemoteWriteEnabled != nil, func() { next.RemoteWriteEnabled = *in.RemoteWriteEnabled })
	set("remote_write_series_cap", in.RemoteWriteSeriesCap != nil, func() { next.RemoteWriteSeriesCap = *in.RemoteWriteSeriesCap })
	set("telegram_ack_linked_only", in.TelegramAckLinkedOnly != nil, func() { next.TelegramAckLinkedOnly = *in.TelegramAckLinkedOnly })
	set("ports_probe", in.PortsProbe != nil, func() { next.PortsProbe = *in.PortsProbe })
	updated, err := a.Settings.Update(r.Context(), next)
	if err != nil {
		return err
	}
	slices.Sort(fields)
	a.record(r.Context(), r, p, "settings.update", "settings", map[string]any{"fields": fields})
	a.changed(r.Context())
	w.Header().Set("ETag", strconv.FormatInt(updated.Version, 10))
	server.WriteJSON(w, http.StatusOK, updated)
	return nil
}

func (a *API) setBackupPassword(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	var in struct {
		Password string `json:"password"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if err := auth.ValidatePassword(in.Password); err != nil {
		return err
	}
	if err := a.Settings.SetBackupPassword(r.Context(), in.Password); err != nil {
		return err
	}
	a.record(r.Context(), r, p, "settings.backup_password", "settings", nil)
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (a *API) getTLS(w http.ResponseWriter, _ *http.Request, _ auth.Principal) error {
	server.WriteJSON(w, http.StatusOK, a.Certs.Info())
	return nil
}

// checkTLS answers what PUT /tls would install, without installing it (spec 006, R10).
func (a *API) checkTLS(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	var in struct {
		CertificatePEM string `json:"certificate_pem"`
		KeyPEM         string `json:"key_pem"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	info, err := tlscert.Check([]byte(in.CertificatePEM), []byte(in.KeyPEM), a.Clock.Now())
	if err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusOK, info)
	return nil
}

func (a *API) putTLS(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	var in struct {
		CertificatePEM string `json:"certificate_pem"`
		KeyPEM         string `json:"key_pem"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if err := a.Certs.Install([]byte(in.CertificatePEM), []byte(in.KeyPEM), a.Clock.Now()); err != nil {
		return err
	}
	info := a.Certs.Info()
	a.record(r.Context(), r, p, "tls.install", "tls", map[string]any{"fingerprint_sha256": info.Fingerprint})
	server.WriteJSON(w, http.StatusOK, info)
	return nil
}

// optional distinguishes a JSON field that is absent from one set to null.
type optional[T any] struct {
	set   bool
	value T
}

func (o *optional[T]) UnmarshalJSON(b []byte) error {
	o.set = true
	return json.Unmarshal(b, &o.value)
}
