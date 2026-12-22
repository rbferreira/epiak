// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"

	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/server"
)

// PromQL from a question (spec 072, AIOps item 4): the review of what would be sent, the ask, and the
// rating of a suggestion. Operators and administrators only: a question spends tokens, and a rating
// judges an answer.
func (a *API) registerPromQL() {
	op := access{perm: auth.PermOperate}
	a.handle("POST", "/ai/promql/preview", op, a.previewPromQL)
	a.handle("POST", "/ai/promql", op, a.askPromQL)
	a.handle("POST", "/ai/promql/rating", op, a.ratePromQL)
}

type promqlQuestion struct {
	Question string `json:"question"`
}

// previewPromQL is the request a question would send, word for word; nothing is sent.
func (a *API) previewPromQL(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	var in promqlQuestion
	if err := decode(r, &in); err != nil {
		return err
	}
	req, err := a.Assist.PreviewPromQL(r.Context(), in.Question)
	if err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusOK, map[string]any{"request": req})
	return nil
}

// askPromQL sends the question once and returns the checked proposal. The call is recorded in
// ai_calls like every call; it is not audited, as an ask of a probable cause is not.
func (a *API) askPromQL(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	var in promqlQuestion
	if err := decode(r, &in); err != nil {
		return err
	}
	s, err := a.Assist.AskPromQL(forAgentIf(r.Context(), p), p.User.Username, in.Question)
	if err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusOK, s)
	return nil
}

// ratePromQL stores a verdict on a suggestion; the latest rating counts (FR-012, FR-013).
func (a *API) ratePromQL(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	var in struct {
		Token   string `json:"token"`
		Verdict string `json:"verdict"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if in.Verdict != "up" && in.Verdict != "down" {
		return server.Errorf(http.StatusBadRequest, "invalid_choice", map[string]any{"field": "verdict", "allowed": "up, down"})
	}
	if err := a.Assist.RatePromQL(r.Context(), p.User.Username, in.Token, in.Verdict); err != nil {
		return err
	}
	a.record(r.Context(), r, p, "promql.rating", "ai:promql_assist", map[string]any{"verdict": in.Verdict})
	w.WriteHeader(http.StatusNoContent)
	return nil
}
