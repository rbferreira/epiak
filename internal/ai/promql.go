// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package ai

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/query"
)

// The PromQL feature of spec 072 (AIOps item 4): a person's question becomes a query, which the
// person runs, edits or discards. The model sees the names of what exists, never a value.
const (
	maxQuestion    = 1000
	maxMetricNames = 300
	maxLabelNames  = 50
	catalogWindow  = 7 * 24 * time.Hour
	suggestionLife = time.Hour
	checkSample    = 10
)

// ErrSuggestionExpired means the suggestion is gone: an hour went by or the process restarted.
var ErrSuggestionExpired = errors.New("ai: suggestion expired")

// PromQLEngine is what the feature needs of the query engine: the names that exist, and the one
// run that checks a proposed query (query.Engine).
type PromQLEngine interface {
	LabelNames(ctx context.Context, sel []string, start, end time.Time, limit int) ([]string, error)
	LabelValues(ctx context.Context, name string, sel []string, start, end time.Time, limit int) ([]string, error)
	Vector(ctx context.Context, qs string, ts time.Time) ([]query.Sample, error)
}

// RefusedError is an answer that is not a PromQL query: it is shown as a failure and offered to
// nobody.
type RefusedError struct {
	Detail string
}

func (e *RefusedError) Error() string { return "ai: not a PromQL query: " + e.Detail }

// PromQLCheck is what the engine said when it ran a proposed query once: how many series it
// returns and a few of them, or the engine's message when the run failed.
type PromQLCheck struct {
	Series int                 `json:"series"`
	Sample []map[string]string `json:"sample"`
	Error  string              `json:"error,omitempty" i18n:"external"` // the engine's words, as the parser wrote them
}

// Suggestion is a query written from a question. It is kept in memory for an hour under its token,
// as a rewrite proposal is, and is stored only when a person rates it.
type Suggestion struct {
	Token   string          `json:"token"`
	Query   string          `json:"query"`
	Model   string          `json:"model"`
	Check   PromQLCheck     `json:"check"`
	Request json.RawMessage `json:"request"`
	created time.Time
}

// Catalog is what exists in Epiak's database over the last seven days: metric names and label
// names, and no value of any series (spec 072, FR-005).
type Catalog struct {
	Metrics []string
	Labels  []string
}

// PromQLUser is the user message of a question: the question, then the catalog.
func PromQLUser(question string, c Catalog) string {
	var w strings.Builder
	fmt.Fprintf(&w, "# Question\n\n%s\n\n", question)
	w.WriteString("# Metric names in Epiak (seen in the last seven days)\n\n")
	writeNames(&w, c.Metrics)
	w.WriteString("\n# Label names in Epiak (seen in the last seven days)\n\n")
	writeNames(&w, c.Labels)
	return w.String()
}

func writeNames(w *strings.Builder, names []string) {
	if len(names) == 0 {
		w.WriteString("(none yet)\n")
		return
	}
	for _, n := range names {
		fmt.Fprintf(w, "- %s\n", n)
	}
}

// catalog reads the names of the last seven days, bounded.
func (a *Assist) catalog(ctx context.Context) (Catalog, error) {
	now := a.Clock.Now()
	from := now.Add(-catalogWindow)
	metrics, err := a.PromQL.LabelValues(ctx, "__name__", nil, from, now, maxMetricNames)
	if err != nil {
		return Catalog{}, err
	}
	names, err := a.PromQL.LabelNames(ctx, nil, from, now, maxLabelNames+1)
	if err != nil {
		return Catalog{}, err
	}
	labels := make([]string, 0, len(names))
	for _, n := range names {
		if n != "__name__" && len(labels) < maxLabelNames {
			labels = append(labels, n)
		}
	}
	return Catalog{Metrics: metrics, Labels: labels}, nil
}

// ParseQuery reads the query a model answered: one JSON object with a "promql" string that the
// PromQL parser accepts. Anything else is refused (spec 072, FR-008).
func ParseQuery(text string) (string, error) {
	fields, ok := ParseObject(text)
	if !ok {
		return "", &RefusedError{Detail: "no JSON object in the answer"}
	}
	q := strings.TrimSpace(fields["promql"])
	if q == "" {
		return "", &RefusedError{Detail: `no "promql" field`}
	}
	if err := query.Parse(q); err != nil {
		return "", &RefusedError{Detail: err.Error()}
	}
	return q, nil
}

// promqlRequest is the request a question sends and the user message inside it. The review and the
// send both use it, so what is shown is what leaves (FR-006). It refuses before any call when the
// feature is off, no provider is set, or the question is empty or too long.
func (a *Assist) promqlRequest(ctx context.Context, question string) ([]byte, string, error) {
	question = strings.TrimSpace(question)
	if question == "" {
		return nil, "", fieldErr("question", "promql_question_required", nil)
	}
	if utf8.RuneCountInString(question) > maxQuestion {
		return nil, "", fieldErr("question", "ai_too_long", map[string]any{"max": maxQuestion})
	}
	p, err := a.Store.Get(ctx)
	if err != nil {
		return nil, "", err
	}
	f, err := a.Store.Feature(ctx, PromQLAssist)
	if err != nil {
		return nil, "", err
	}
	if !f.Enabled {
		return nil, "", ErrFeatureOff
	}
	if a.PromQL == nil {
		return nil, "", errors.New("ai: no query engine for the PromQL feature")
	}
	cat, err := a.catalog(ctx)
	if err != nil {
		return nil, "", err
	}
	user := PromQLUser(question, cat)
	return Body(PromQLAssist, ModelFor(p, f), a.language(ctx), user), user, nil
}

// PreviewPromQL is the exact request a question would send, word for word; nothing is sent.
func (a *Assist) PreviewPromQL(ctx context.Context, question string) (json.RawMessage, error) {
	req, _, err := a.promqlRequest(ctx, question)
	if err != nil {
		return nil, err
	}
	return req, nil
}

// AskPromQL sends a question as a call the person triggered (never stopped by the cap, spec 015),
// checks the answer and runs its query once. The suggestion is kept in memory until rated or an
// hour goes by.
func (a *Assist) AskPromQL(ctx context.Context, who, question string) (Suggestion, error) {
	req, user, err := a.promqlRequest(ctx, question)
	if err != nil {
		return Suggestion{}, err
	}
	res := a.Runner.Do(ctx, Call{Feature: PromQLAssist, Trigger: who,
		User: func(context.Context, Feature) (string, error) { return user, nil }})
	if res.Err != nil {
		return Suggestion{}, res.Err
	}
	q, err := ParseQuery(res.Answer.Text)
	if err != nil {
		return Suggestion{}, err
	}
	check, err := a.checkPromQL(ctx, q)
	if err != nil {
		return Suggestion{}, err
	}
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	now := a.Clock.Now()
	s := Suggestion{Token: hex.EncodeToString(b), Query: q, Model: res.Model, Check: check, Request: req, created: now}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.suggestions == nil {
		a.suggestions = map[string]Suggestion{}
	}
	for t, old := range a.suggestions {
		if now.Sub(old.created) > suggestionLife {
			delete(a.suggestions, t)
		}
	}
	kept := s
	kept.Request = nil // the question is not kept, only the query the person may rate
	a.suggestions[s.Token] = kept
	return s, nil
}

// checkPromQL runs a parsed query once at now, within the query limits. A failed run is the
// engine's message, not an error of the feature.
func (a *Assist) checkPromQL(ctx context.Context, q string) (PromQLCheck, error) {
	samples, err := a.PromQL.Vector(ctx, q, a.Clock.Now())
	if err != nil {
		var qe *query.Error
		if errors.As(err, &qe) && qe.Kind != query.KindInternal && qe.Kind != query.KindUnavailable {
			return PromQLCheck{Sample: []map[string]string{}, Error: qe.Error()}, nil
		}
		return PromQLCheck{}, err
	}
	out := PromQLCheck{Series: len(samples), Sample: []map[string]string{}}
	for _, s := range samples {
		if len(out.Sample) == checkSample {
			break
		}
		out.Sample = append(out.Sample, s.Labels)
	}
	return out, nil
}

// RatePromQL stores a person's verdict on a suggestion; the latest rating of a token counts
// (spec 072, FR-012). An expired suggestion cannot be rated.
func (a *Assist) RatePromQL(ctx context.Context, who, token, verdict string) error {
	now := a.Clock.Now()
	a.mu.Lock()
	s, ok := a.suggestions[token]
	a.mu.Unlock()
	if !ok || now.Sub(s.created) > suggestionLife {
		return ErrSuggestionExpired
	}
	return a.DB.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO promql_ratings (token, verdict, model, query, rated_by, rated_at)
			VALUES (?, ?, ?, ?, ?, ?)
			ON CONFLICT (token) DO UPDATE SET verdict = excluded.verdict, model = excluded.model, query = excluded.query,
			rated_by = excluded.rated_by, rated_at = excluded.rated_at`,
			token, verdict, s.Model, s.Query, who, db.FormatTime(now))
		return err
	})
}
