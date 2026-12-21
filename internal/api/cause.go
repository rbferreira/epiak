// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/rbferreira/epiak/internal/ai"
	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/cause"
	"github.com/rbferreira/epiak/internal/server"
)

// causeView is an incident's probable cause with each candidate in the reader's words
// (contracts/rest-api.yaml ProbableCause, spec 010).
type causeView struct {
	FoundAt    time.Time       `json:"found_at"`
	Candidates []candidateView `json:"candidates"`
	ModelText  *string         `json:"model_text"`
	Model      *string         `json:"model"`
	ModelAt    *time.Time      `json:"model_at"`
	// ModelSkipped is why the model was not asked: "cap_reached" (spec 015), or why its answer
	// could not be used: "bad_answer" (spec 090).
	ModelSkipped *string `json:"model_skipped"`
	// ModelAnswer is the model's cited answer (spec 090); nil without one.
	ModelAnswer *ai.CitedAnswer `json:"model_answer"`
}

type candidateView struct {
	cause.Candidate
	Text string `json:"text" i18n:"translated"`
}

func (a *API) registerCauses() {
	a.handle("POST", "/incidents/{id}/cause/rating", access{perm: auth.PermOperate}, a.rateCause)
}

func (a *API) language(r *http.Request) string {
	return a.Renderer.Catalog.Negotiate(server.LanguageFrom(r.Context()), r.Header.Get("Accept-Language"))
}

// causeRatings are an incident's ratings by author (spec 090).
type causeRatings struct {
	Rules *cause.Rating `json:"rules"`
	Model *cause.Rating `json:"model"`
}

// incidentRatings returns an incident's ratings by author.
func (a *API) incidentRatings(ctx context.Context, id int64) (causeRatings, error) {
	var out causeRatings
	if a.Causes == nil {
		return out, nil
	}
	all, err := a.Causes.Ratings(ctx, id)
	if err != nil {
		return out, err
	}
	if r, ok := all[cause.OfRules]; ok {
		out.Rules = &r
	}
	if r, ok := all[cause.OfModel]; ok {
		out.Model = &r
	}
	return out, nil
}

// incidentCause returns an incident's cause and rating for the API; nil when there is none.
func (a *API) incidentCause(ctx context.Context, r *http.Request, id int64) (*causeView, *cause.Rating, error) {
	if a.Causes == nil {
		return nil, nil, nil
	}
	c, err := a.Causes.Get(ctx, id)
	if errors.Is(err, cause.ErrNotFound) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	var answer *ai.CitedAnswer
	if len(c.ModelAnswer) > 0 {
		var ans ai.CitedAnswer
		if json.Unmarshal(c.ModelAnswer, &ans) == nil {
			answer = &ans
		}
	}
	lang := a.language(r)
	v := &causeView{FoundAt: c.FoundAt.UTC(), Candidates: []candidateView{}, ModelText: c.ModelText, Model: c.Model, ModelAt: c.ModelAt,
		ModelSkipped: c.ModelSkipped, ModelAnswer: answer}
	words := a.CauseWords
	if words.Location == nil && a.Renderer != nil {
		words.Location = a.Renderer.Location
	}
	for _, cand := range c.Candidates {
		v.Candidates = append(v.Candidates, candidateView{Candidate: cand, Text: words.Text(lang, cand)})
	}
	rating, err := a.Causes.Rating(ctx, id)
	if errors.Is(err, cause.ErrNotFound) {
		return v, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	return v, &rating, nil
}

func (a *API) rateCause(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var in struct {
		Verdict string `json:"verdict"`
		Of      string `json:"of"` // spec 090: rules or model; "" is what is shown first
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if in.Verdict != "up" && in.Verdict != "down" {
		return server.Errorf(http.StatusBadRequest, "invalid_choice", map[string]any{"field": "verdict", "allowed": "up, down"})
	}
	if in.Of != "" && in.Of != cause.OfRules && in.Of != cause.OfModel {
		return server.Errorf(http.StatusBadRequest, "invalid_choice", map[string]any{"field": "of", "allowed": "rules, model"})
	}
	if a.Causes == nil {
		return server.Errorf(http.StatusConflict, "no_probable_cause", nil)
	}
	c, err := a.Causes.Get(r.Context(), id)
	if errors.Is(err, cause.ErrNotFound) || err == nil && c.ModelText == nil && len(c.Candidates) == 0 {
		return server.Errorf(http.StatusConflict, "no_probable_cause", nil)
	}
	if err != nil {
		return err
	}
	of := in.Of
	if of == "" {
		of = cause.OfRules
		if c.ModelText != nil {
			of = cause.OfModel
		}
	}
	if of == cause.OfModel && c.ModelText == nil || of == cause.OfRules && len(c.Candidates) == 0 {
		return server.Errorf(http.StatusConflict, "no_probable_cause", nil)
	}
	source := "rules"
	if of == cause.OfModel {
		source = *c.Model
	}
	rating := cause.Rating{Of: of, Verdict: in.Verdict, Source: source, RatedBy: p.User.Username, RatedAt: a.Clock.Now()}
	if err := a.Causes.Rate(r.Context(), id, rating); err != nil {
		return err
	}
	a.record(r.Context(), r, p, "incident.cause_rating", "incident:"+strconv.FormatInt(id, 10), map[string]any{"verdict": in.Verdict, "source": source, "of": of})
	server.WriteJSON(w, http.StatusOK, rating)
	return nil
}
