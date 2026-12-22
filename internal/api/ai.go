// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/ai"
	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/server"
)

// Settings › AI (spec 010, contracts/rest-api.yaml): the provider, the features, what they would
// send and what they used. Administrators only; the key is write-only.
func (a *API) registerAI() {
	admin := access{perm: auth.PermAdmin}
	a.handle("GET", "/ai/provider", admin, a.getProvider)
	a.handle("PUT", "/ai/provider", access{perm: auth.PermAdmin, sessionOnly: true, reauth: reauthAlways}, a.putProvider)
	a.handle("DELETE", "/ai/provider", access{perm: auth.PermAdmin, sessionOnly: true, reauth: reauthAlways}, a.deleteProvider)
	a.handle("POST", "/ai/provider/test", admin, a.testProvider)
	a.handle("GET", "/ai/features", admin, a.listFeatures)
	a.handle("PUT", "/ai/features/{feature}", admin, a.putFeature)
	a.handle("GET", "/ai/features/{feature}/preview", admin, a.previewFeature)
	a.handle("GET", "/ai/usage", admin, a.aiUsage)
	a.handle("GET", "/ai/cap", admin, a.getCap)
	a.handle("PUT", "/ai/cap", admin, a.putCap)
	a.handle("GET", "/ai/status", access{perm: auth.PermRead}, a.aiStatus)
	a.handle("POST", "/knowledge/{id}/rewrite", access{perm: auth.PermOperate}, a.rewriteKnowledge)
	a.handle("POST", "/knowledge/{id}/rewrite/accept", access{perm: auth.PermOperate}, a.acceptRewrite)
	a.registerPromQL()
}

func (a *API) getProvider(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	p, err := a.AI.Get(r.Context())
	if errors.Is(err, ai.ErrNoProvider) {
		return server.Errorf(http.StatusNotFound, "ai_no_provider", nil)
	}
	if err != nil {
		return err
	}
	w.Header().Set("ETag", strconv.FormatInt(p.Version, 10))
	server.WriteJSON(w, http.StatusOK, p)
	return nil
}

func (a *API) putProvider(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	var in ai.ProviderInput
	if err := decode(r, &in); err != nil {
		return err
	}
	version := int64(0) // creating: no If-Match
	if r.Header.Get("If-Match") != "" {
		v, err := ifMatch(r)
		if err != nil {
			return err
		}
		version = v
	}
	saved, err := a.AI.Put(r.Context(), in, version, p.User.Username)
	if err != nil {
		return err
	}
	a.record(r.Context(), r, p, "ai.provider.update", "ai:provider", map[string]any{"kind": saved.Kind, "model": saved.Model,
		"key_changed": in.Key != nil})
	w.Header().Set("ETag", strconv.FormatInt(saved.Version, 10))
	server.WriteJSON(w, http.StatusOK, saved)
	return nil
}

func (a *API) deleteProvider(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	version, err := ifMatch(r)
	if err != nil {
		return err
	}
	if err := a.AI.Delete(r.Context(), version, p.User.Username); err != nil {
		return err
	}
	a.AIRunner.Drop("provider_removed")
	a.record(r.Context(), r, p, "ai.provider.delete", "ai:provider", nil)
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// testProvider sends the fixed test prompt with the saved provider, or with the form as typed.
func (a *API) testProvider(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	call := ai.Call{Feature: ai.Test, Trigger: p.User.Username}
	if r.ContentLength != 0 {
		var in ai.ProviderInput
		if err := decode(r, &in); err != nil {
			return err
		}
		if err := in.Clean(); err != nil {
			return err
		}
		if in.Key != nil && *in.Key == "" { // the saved key, when the form leaves it as it is
			in.Key = nil
		}
		call.Provider = &in
	} else if _, err := a.AI.Get(r.Context()); err != nil {
		return err
	}
	res := a.AIRunner.Do(r.Context(), call)
	if res.Err != nil {
		return res.Err
	}
	server.WriteJSON(w, http.StatusOK, map[string]any{"model": res.Model, "duration_ms": res.Answer.Duration.Milliseconds(),
		"tokens_in": res.Answer.TokensIn, "tokens_out": res.Answer.TokensOut, "answer": clipText(res.Answer.Text, 200)})
	return nil
}

func clipText(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

func (a *API) listFeatures(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	fs, err := a.AI.Features(r.Context())
	if err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusOK, fs)
	return nil
}

func (a *API) putFeature(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	version, err := ifMatch(r)
	if err != nil {
		return err
	}
	var in ai.FeaturePatch
	if err := decode(r, &in); err != nil {
		return err
	}
	name := r.PathValue("feature")
	if !slices.Contains(ai.Features, name) { // host_investigation has its own, re-authenticated route
		return ai.ErrUnknownFeature
	}
	f, err := a.AI.SetFeature(r.Context(), name, in, version, p.User.Username)
	if err != nil {
		return err
	}
	var fields []string
	for k, set := range map[string]bool{"enabled": in.Enabled != nil, "model": in.Model != nil, "raw_metrics": in.RawMetrics != nil} {
		if set {
			fields = append(fields, k)
		}
	}
	a.record(r.Context(), r, p, "ai.feature.update", "ai:"+name, map[string]any{"fields": fields, "enabled": f.Enabled})
	if name == ai.IncidentSummary && a.Assist != nil {
		a.Assist.Nudge()
	}
	w.Header().Set("ETag", strconv.FormatInt(f.Version, 10))
	server.WriteJSON(w, http.StatusOK, f)
	return nil
}

func (a *API) previewFeature(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	var raw *bool
	if v := r.URL.Query().Get("raw_metrics"); v != "" {
		b := v == "true" || v == "1"
		raw = &b
	}
	out, err := a.Assist.Preview(r.Context(), r.PathValue("feature"), raw)
	if err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusOK, out)
	return nil
}

// aiStatus says which features are on, for any reader: buttons show only when they would work.
func (a *API) aiStatus(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	out := map[string]bool{"provider": false, "mcp": false}
	_, err := a.AI.Get(r.Context())
	out["provider"] = err == nil
	fs, err := a.AI.Features(r.Context())
	if err != nil {
		return err
	}
	for _, f := range fs {
		out[f.Feature] = f.Enabled && out["provider"]
	}
	s, err := a.Settings.Get(r.Context())
	if err != nil {
		return err
	}
	out["mcp"] = s.MCPEnabled
	server.WriteJSON(w, http.StatusOK, out)
	return nil
}

// aiUsage is a month's calls per feature, in the installation's time zone.
func (a *API) aiUsage(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	loc := a.Windows.Location()
	now := a.Clock.Now().In(loc)
	from := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, loc)
	if m := r.URL.Query().Get("month"); m != "" {
		t, err := time.ParseInLocation("2006-01", m, loc)
		if err != nil {
			return fieldError("month", "invalid_input", nil)
		}
		from = t
	}
	use, err := ai.Usage(r.Context(), a.DB, from, from.AddDate(0, 1, 0))
	if err != nil {
		return err
	}
	last, err := ai.LastFailure(r.Context(), a.DB)
	if err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusOK, map[string]any{"month": from.Format("2006-01"), "features": use, "last_failure": last})
	return nil
}

// getCap is this month's use against the monthly token cap (spec 015).
func (a *API) getCap(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	st, err := a.AI.Cap(r.Context())
	if err != nil {
		return err
	}
	w.Header().Set("ETag", strconv.FormatInt(st.Version, 10))
	server.WriteJSON(w, http.StatusOK, st)
	return nil
}

// putCap sets the cap; 0 removes it.
func (a *API) putCap(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	version, err := ifMatch(r)
	if err != nil {
		return err
	}
	var in struct {
		MonthlyTokens int64 `json:"monthly_tokens"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	st, err := a.AI.SetCap(r.Context(), in.MonthlyTokens, version, p.User.Username)
	if err != nil {
		return err
	}
	a.record(r.Context(), r, p, "ai.cap.update", "ai:cap", map[string]any{"monthly_tokens": st.MonthlyTokens})
	w.Header().Set("ETag", strconv.FormatInt(st.Version, 10))
	server.WriteJSON(w, http.StatusOK, st)
	return nil
}

func (a *API) rewriteKnowledge(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	version, err := ifMatch(r)
	if err != nil {
		return err
	}
	e, err := a.Knowledge.Get(r.Context(), id)
	if err != nil {
		return err
	}
	if e.Version != version {
		return server.Errorf(http.StatusConflict, "version_conflict", nil)
	}
	prop, err := a.Assist.Rewrite(forAgentIf(r.Context(), p), p.User.Username, e)
	if err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusOK, prop)
	return nil
}

func (a *API) acceptRewrite(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	version, err := ifMatch(r)
	if err != nil {
		return err
	}
	var in struct {
		Rewrite string `json:"rewrite"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	e, err := a.Assist.Accept(r.Context(), actor(p), id, version, strings.TrimSpace(in.Rewrite))
	if err != nil {
		return err
	}
	a.record(r.Context(), r, p, "knowledge.rewrite", "knowledge:"+strconv.FormatInt(id, 10), map[string]any{"model": e.Model})
	w.Header().Set("ETag", strconv.FormatInt(e.Version, 10))
	server.WriteJSON(w, http.StatusOK, e)
	return nil
}

// forAgentIf marks the call as an agent's when the request is a plan's item: the monthly cap stops it.
func forAgentIf(ctx context.Context, p auth.Principal) context.Context {
	if p.Agent != "" {
		return ai.ForAgent(ctx)
	}
	return ctx
}

// aiError maps the ai package's errors (mapError calls it first).
func aiError(err error) (error, bool) {
	var fe *ai.FieldError
	var ce *ai.CallError
	var re *ai.RefusedError
	switch {
	case errors.As(err, &fe):
		return fieldError(fe.Field, fe.Code, fe.Params), true
	case errors.As(err, &re):
		return server.Errorf(http.StatusBadGateway, "ai_promql_invalid", map[string]any{"detail": re.Detail}), true
	case errors.Is(err, ai.ErrSuggestionExpired):
		return server.Errorf(http.StatusConflict, "suggestion_expired", nil), true
	case errors.Is(err, ai.ErrNoProvider):
		return server.Errorf(http.StatusConflict, "ai_no_provider", nil), true
	case errors.Is(err, ai.ErrFeatureOff):
		return server.Errorf(http.StatusConflict, "ai_feature_off", nil), true
	case errors.Is(err, ai.ErrVersionConflict):
		return server.Errorf(http.StatusConflict, "version_conflict", nil), true
	case errors.Is(err, ai.ErrUnknownFeature):
		return server.Errorf(http.StatusNotFound, "not_found", nil), true
	case errors.Is(err, ai.ErrRewriteExpired):
		return server.Errorf(http.StatusConflict, "rewrite_expired", nil), true
	case errors.As(err, &ce):
		return server.Errorf(http.StatusBadGateway, "ai_provider_failed", map[string]any{"reason": ce.Reason, "reason_text": server.Word("ai_reason_" + ce.Reason), "detail": ce.Detail}), true
	}
	return nil, false
}
