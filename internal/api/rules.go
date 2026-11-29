// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"net/http"
	"sort"
	"strconv"
	"time"

	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/query"
	"github.com/rbferreira/epiak/internal/server"
	"github.com/rbferreira/epiak/internal/thresholds"
)

// Alert rules written in PromQL (spec 062), apart from the package thresholds.
func (a *API) registerRules() {
	a.handle("GET", "/alert-rules", access{perm: auth.PermRead}, a.listRules)
	a.handle("POST", "/alert-rules", access{perm: auth.PermAdmin}, a.createRule)
	a.handle("POST", "/alert-rules/check", access{perm: auth.PermAdmin}, a.checkRule)
	a.handle("GET", "/alert-rules/{id}", access{perm: auth.PermRead}, a.getRule)
	a.handle("PATCH", "/alert-rules/{id}", access{perm: auth.PermAdmin}, a.updateRule)
	a.handle("DELETE", "/alert-rules/{id}", access{perm: auth.PermAdmin}, a.deleteRule)
}

// ruleCheck is what an expression returns now: how many series, and a few of them.
type ruleCheck struct {
	Series int                 `json:"series"`
	Sample []map[string]string `json:"sample"`
}

type ruleView struct {
	thresholds.Rule
	Check *ruleCheck `json:"check,omitempty"`
}

const ruleSample = 10

// check runs the expression now, within the query limits. A parse or execution failure is a
// field error carrying the engine's words.
func (a *API) check(r *http.Request, expr string) (*ruleCheck, error) {
	if a.Query == nil {
		return &ruleCheck{Sample: []map[string]string{}}, nil
	}
	samples, err := a.Query.Vector(r.Context(), expr, time.Now())
	if err != nil {
		var qe *query.Error
		if errors.As(err, &qe) && qe.Kind != query.KindInternal && qe.Kind != query.KindUnavailable {
			return nil, fieldError("expr", "rule_expr_invalid", map[string]any{"detail": qe.Error()})
		}
		return nil, err
	}
	out := &ruleCheck{Series: len(samples), Sample: []map[string]string{}}
	for _, s := range samples {
		if len(out.Sample) == ruleSample {
			break
		}
		out.Sample = append(out.Sample, s.Labels)
	}
	sort.SliceStable(out.Sample, func(i, j int) bool { return len(out.Sample[i]) < len(out.Sample[j]) })
	return out, nil
}

func (a *API) listRules(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	rules, err := a.Thresholds.Rules(r.Context())
	if err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusOK, rules)
	return nil
}

func (a *API) getRule(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	rule, err := a.Thresholds.Rule(r.Context(), id)
	if err != nil {
		return err
	}
	w.Header().Set("ETag", strconv.FormatInt(rule.Version, 10))
	server.WriteJSON(w, http.StatusOK, rule)
	return nil
}

func (a *API) checkRule(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	var in struct {
		Expr string `json:"expr"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if in.Expr == "" {
		return fieldError("expr", "invalid_input", nil)
	}
	c, err := a.check(r, in.Expr)
	if err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusOK, c)
	return nil
}

func (a *API) createRule(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	var in struct {
		Name     string            `json:"name"`
		Expr     string            `json:"expr"`
		ForS     int64             `json:"for_s"`
		Severity string            `json:"severity"`
		Labels   map[string]string `json:"labels"`
		Enabled  *bool             `json:"enabled"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	rule := thresholds.Rule{Name: in.Name, Expr: in.Expr, ForS: in.ForS, Severity: in.Severity, Labels: in.Labels,
		Enabled: in.Enabled == nil || *in.Enabled}
	if err := rule.Validate(); err != nil {
		return err
	}
	c, err := a.check(r, rule.Expr)
	if err != nil {
		return err
	}
	created, err := a.Thresholds.CreateRule(r.Context(), rule)
	if err != nil {
		return err
	}
	a.record(r.Context(), r, p, "rule.create", "rule:"+strconv.FormatInt(created.ID, 10), map[string]any{"name": created.Name})
	w.Header().Set("ETag", strconv.FormatInt(created.Version, 10))
	server.WriteJSON(w, http.StatusCreated, ruleView{created, c})
	return nil
}

func (a *API) updateRule(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	version, err := ifMatch(r)
	if err != nil {
		return err
	}
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var in struct {
		Name     *string            `json:"name"`
		Expr     *string            `json:"expr"`
		ForS     *int64             `json:"for_s"`
		Severity *string            `json:"severity"`
		Labels   *map[string]string `json:"labels"`
		Enabled  *bool              `json:"enabled"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	rule, err := a.Thresholds.Rule(r.Context(), id)
	if err != nil {
		return err
	}
	rule.Version = version
	var fields []string
	if in.Name != nil {
		rule.Name, fields = *in.Name, append(fields, "name")
	}
	if in.Expr != nil {
		rule.Expr, fields = *in.Expr, append(fields, "expr")
	}
	if in.ForS != nil {
		rule.ForS, fields = *in.ForS, append(fields, "for_s")
	}
	if in.Severity != nil {
		rule.Severity, fields = *in.Severity, append(fields, "severity")
	}
	if in.Labels != nil {
		rule.Labels, fields = *in.Labels, append(fields, "labels")
	}
	if in.Enabled != nil {
		rule.Enabled, fields = *in.Enabled, append(fields, "enabled")
	}
	if err := rule.Validate(); err != nil {
		return err
	}
	var c *ruleCheck
	if in.Expr != nil { // only a new expression is run again
		if c, err = a.check(r, rule.Expr); err != nil {
			return err
		}
	}
	updated, err := a.Thresholds.UpdateRule(r.Context(), rule)
	if err != nil {
		return err
	}
	a.record(r.Context(), r, p, "rule.update", "rule:"+strconv.FormatInt(id, 10), map[string]any{"name": updated.Name, "fields": fields})
	w.Header().Set("ETag", strconv.FormatInt(updated.Version, 10))
	server.WriteJSON(w, http.StatusOK, ruleView{updated, c})
	return nil
}

func (a *API) deleteRule(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	rule, err := a.Thresholds.Rule(r.Context(), id)
	if err != nil {
		return err
	}
	if err := a.Thresholds.DeleteRule(r.Context(), id); err != nil {
		return err
	}
	a.record(r.Context(), r, p, "rule.delete", "rule:"+strconv.FormatInt(id, 10), map[string]any{"name": rule.Name})
	w.WriteHeader(http.StatusNoContent)
	return nil
}
