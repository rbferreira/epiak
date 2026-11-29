// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/rbferreira/epiak/internal/agentsrv"
	"github.com/rbferreira/epiak/internal/collect"
	"github.com/rbferreira/epiak/internal/notify"
	"github.com/rbferreira/epiak/internal/proxmox"
)

type downReaders struct{ reason string }

func (d downReaders) Status(string) proxmox.Status {
	return proxmox.Status{Health: "down", LastError: d.reason}
}

func asking(lang string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.Header.Set("Accept-Language", lang)
	return r
}

// TestCodedFailuresAreWordedForTheReader: what Epiak writes about a failure travels as a code with
// parameters and reaches a person in their language, with the code beside it; text from outside
// stays as it is (the decision of 2026-11-13 that Epiak is bilingual).
func TestCodedFailuresAreWordedForTheReader(t *testing.T) {
	e := newEnv(t, newPassword)
	a := e.api

	t.Run("an update that failed", func(t *testing.T) {
		for _, tc := range []struct{ lang, raw, text, code string }{
			{"en", "@update_no_binary|arm64", "this server has no agent binary for arm64", "update_no_binary"},
			{"pt-BR", "@update_no_binary|arm64", "este servidor não tem binário do agente para arm64", "update_no_binary"},
			{"pt-BR", "@update_not_connected", "o agente não estava conectado", "update_not_connected"},
			{"en", "downloading the new agent: boom", "downloading the new agent: boom", ""}, // an older agent's plain text
		} {
			u := agentsrv.AgentUpdate{Error: tc.raw}
			a.translateUpdate(asking(tc.lang), &u)
			if u.Error != tc.text || u.ErrorCode != tc.code {
				t.Errorf("%s %q: %q (%q), want %q (%q)", tc.lang, tc.raw, u.Error, u.ErrorCode, tc.text, tc.code)
			}
		}
		state := "failed: @update_no_binary|arm64"
		ag := agentsrv.Agent{Update: &state}
		a.translateUpdateState(asking("pt-BR"), &ag)
		if *ag.Update != "failed: este servidor não tem binário do agente para arm64" {
			t.Errorf("update state: %q", *ag.Update)
		}
	})

	t.Run("a cluster that does not answer", func(t *testing.T) {
		for _, tc := range []struct{ lang, raw, text string }{
			{"en", "@proxmox_token_refused", "Proxmox VE refused the API token"},
			{"pt-BR", "@proxmox_token_refused", "O Proxmox VE recusou o token de API"},
			{"en", "@proxmox|connection refused", "the Proxmox VE API does not answer: connection refused"}, // the upstream's words stay
		} {
			a.ProxmoxReaders = downReaders{tc.raw}
			v := a.clusterView(asking(tc.lang), proxmox.ClusterConfig{Name: "lab"})
			if v.Status.LastError != tc.text || v.Status.LastErrorCode == "" {
				t.Errorf("%s %q: %q (%q), want %q", tc.lang, tc.raw, v.Status.LastError, v.Status.LastErrorCode, tc.text)
			}
		}
	})

	t.Run("a target and a delivery", func(t *testing.T) {
		st := collect.Status{LastError: "@target_series_limit|900|500|500"}
		a.translateScrape(asking("pt-BR"), &st)
		if st.LastError != "limite de séries atingido: 900 oferecidas, 500 mantidas (limite 500)" || st.LastErrorCode != "target_series_limit" {
			t.Errorf("target: %+v", st)
		}
		ds := []notify.Delivery{{LastError: "@webhook_http|502"}, {LastError: "telegram sendMessage: chat not found"}}
		a.translateDeliveries(asking("pt-BR"), ds)
		if ds[0].LastError != "o webhook respondeu HTTP 502" || ds[0].LastErrorCode != "webhook_http" {
			t.Errorf("delivery: %+v", ds[0])
		}
		if ds[1].LastError != "telegram sendMessage: chat not found" || ds[1].LastErrorCode != "" {
			t.Errorf("an answer of the other side is kept: %+v", ds[1])
		}
	})
}
