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
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/rbferreira/epiak/internal/audit"
	"github.com/rbferreira/epiak/internal/cause"
	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/i18n"
	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/knowledge"
)

// proposalLife is how long a rewrite proposal waits to be accepted. A day, and not the hour of research
// R7: a queue of hundreds takes most of an hour to rewrite, and its card waits after that (#453).
const proposalLife = 24 * time.Hour

// summaryPoll is how often the summarizer looks without being nudged.
const summaryPoll = 10 * time.Second

// Assist runs the features that call a model: the probable cause when an incident opens, the
// summary when one closes, and rewriting drafts on demand.
type Assist struct {
	Runner    *Runner
	Store     *Store
	Bundles   *knowledge.Builder
	Knowledge *knowledge.Store
	Causes    *cause.Store
	DB        *db.DB
	Catalog   *i18n.Catalog
	Clock     clock.Clock
	Log       *slog.Logger
	Audit     *audit.Log // nil: not recorded
	Graph     func() []inventory.Node
	Name      func(lang, name string) string                   // an object's coded name in words; nil: as it is
	Threshold func(ctx context.Context) (time.Duration, error) // the drafter's threshold (spec 009)
	Query     Matrixer                                         // nil: no raw metrics
	// CauseWritten is told when the model's cause is stored, to edit the opening message.
	CauseWritten func(ctx context.Context, incident int64)
	// Drafted is told when a draft was written; nil: nobody.
	Drafted func(id int64)
	// HealthUser is the user message of the health report's summary for the latest report kept;
	// "" when there is none yet (spec 044). nil: the feature shows its example.
	HealthUser func(ctx context.Context) (string, error)
	// PromQL is the query engine of the PromQL feature (spec 072); nil: the feature refuses.
	PromQL PromQLEngine
	// Proposed is told the condition the model proposed to watch a fix with (spec 090); it checks
	// it against the incident's context and keeps it as a proposal. nil: proposals are dropped.
	Proposed func(ctx context.Context, incident int64, idea WatchIdea, model string)

	mu          sync.Mutex
	proposals   map[string]Proposal
	suggestions map[string]Suggestion
	once        sync.Once
	nudge       chan struct{}
}

// Proposal is a rewrite of a draft waiting for a person.
type Proposal struct {
	ID      string            `json:"rewrite"`
	Model   string            `json:"model"`
	Title   string            `json:"title"`
	Body    string            `json:"body"`
	Fields  map[string]string `json:"fields"`
	entry   int64
	version int64
	created time.Time
}

// ErrRewriteExpired means the proposal is gone or the draft changed since.
var ErrRewriteExpired = errors.New("ai: rewrite expired")

func (a *Assist) language(ctx context.Context) string {
	return knowledge.InstallationLanguage(ctx, a.DB)
}

// incidentUser is the user message about an incident: its bundle, and the raw metrics when chosen.
// The probable cause is asked from the rules' facts only: a cause the model already wrote is left
// out, so the request is the same whenever it is built (the preview, SC-005).
func (a *Assist) incidentUser(id int64) func(ctx context.Context, f Feature) (string, error) {
	return a.incidentDoc(id, nil)
}

// incidentDoc is incidentUser that also keeps the facts of the document it built in facts, when
// set, so the answer is checked against exactly what the model was given (spec 090).
func (a *Assist) incidentDoc(id int64, facts *map[string]knowledge.Fact) func(ctx context.Context, f Feature) (string, error) {
	return func(ctx context.Context, f Feature) (string, error) {
		lang := a.language(ctx)
		bu, err := a.Bundles.ForIncident(ctx, id, lang)
		if err != nil {
			return "", err
		}
		if c, ok := bu.Signals["probable_cause"].(*knowledge.CauseSignal); ok && f.Feature == ProbableCause {
			rules := *c
			rules.ModelText, rules.Model = "", ""
			bu.Signals["probable_cause"] = &rules
		}
		text := a.Bundles.Markdown(bu)
		if facts != nil {
			*facts = a.Bundles.Facts(bu)
		}
		if f.RawMetrics && a.Query != nil {
			raw, err := a.raw(ctx, id)
			if err != nil {
				return "", err
			}
			if raw != "" {
				text += "\n" + raw
			}
		}
		return text, nil
	}
}

func (a *Assist) raw(ctx context.Context, id int64) (string, error) {
	var root, opened string
	var resolved sql.NullString
	if err := a.DB.Read().QueryRowContext(ctx, `SELECT root, opened_at, resolved_at FROM incidents WHERE id = ?`, id).
		Scan(&root, &opened, &resolved); err != nil {
		return "", err
	}
	host := cause.HostOf(a.Graph(), root)
	if host == "" {
		return "", nil
	}
	o, err := db.ParseTime(opened)
	if err != nil {
		return "", err
	}
	var r *time.Time
	if resolved.Valid {
		t, err := db.ParseTime(resolved.String)
		if err != nil {
			return "", err
		}
		r = &t
	}
	return RawMetrics(ctx, a.Query, host, o, r, a.Clock.Now())
}

// mattersAtOpening is the drafter's filter as far as it is known when an incident opens: not in
// maintenance, not merged, not micro-outages, and notified at all (not Info).
func (a *Assist) mattersAtOpening(ctx context.Context, id int64) (bool, error) {
	var root, severity string
	var maint bool
	var merged sql.NullInt64
	err := a.DB.Read().QueryRowContext(ctx, `SELECT root, severity, maintenance, merged_into FROM incidents WHERE id = ?`, id).
		Scan(&root, &severity, &maint, &merged)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return !maint && !merged.Valid && severity != inventory.Info && !strings.HasSuffix(root, "/blips"), nil
}

// CauseFound asks the model for an incident's cause, once its rules' candidates are stored.
func (a *Assist) CauseFound(ctx context.Context, id int64) {
	f, err := a.Store.Feature(ctx, ProbableCause)
	if err != nil || !f.Enabled {
		return
	}
	if ok, err := a.mattersAtOpening(ctx, id); err != nil || !ok {
		return
	}
	var facts map[string]knowledge.Fact
	a.Runner.Submit(Call{Feature: ProbableCause, IncidentID: id, User: a.incidentDoc(id, &facts), Check: CheckCited,
		Failed: func(ctx context.Context, err error) {
			// Past the monthly cap the cause says so where the model's would have been.
			var ce *CallError
			if errors.As(err, &ce) && ce.Reason == ReasonCapReached {
				if err := a.Causes.SetModelSkipped(ctx, id, ReasonCapReached); err != nil {
					a.Log.Error("recording the skipped cause failed", "incident", id, "err", err)
				}
			}
		},
		Done: func(ctx context.Context, ans Answer) {
			model := ans.Model
			if model == "" {
				model = "model"
			}
			model = a.modelOf(ctx, ProbableCause, model)
			// Spec 090: the answer is read against the facts of the document sent; what cites
			// nothing is left out, and nothing the model wrote reaches a page uncleaned.
			cited, ok := ReadCited(ans.Text, facts)
			if !ok {
				if err := a.Causes.SetModelSkipped(ctx, id, ReasonBadAnswer); err != nil {
					a.Log.Error("recording the unreadable cause failed", "incident", id, "err", err)
				}
				return
			}
			cited.Model, cited.At = model, a.Clock.Now().UTC()
			b, err := json.Marshal(cited)
			if err != nil {
				return
			}
			if err := a.Causes.SetModelAnswer(ctx, id, cited.Summary, b, model); err != nil {
				a.Log.Error("storing the model's cause failed", "incident", id, "err", err)
				return
			}
			if cited.Watch != nil && a.Proposed != nil {
				a.Proposed(ctx, id, *cited.Watch, model)
			}
			if a.CauseWritten != nil {
				a.CauseWritten(ctx, id)
			}
		}})
}

// ReasonBadAnswer is why the model's cause is missing when its answer could not be read twice.
const ReasonBadAnswer = "bad_answer"

// modelOf is the model a call was sent to: the feature's, which is what the person chose; the name
// a provider answers with is only a fallback.
func (a *Assist) modelOf(ctx context.Context, feature, answered string) string {
	p, err := a.Store.Get(ctx)
	if err != nil {
		return answered
	}
	f, err := a.Store.Feature(ctx, feature)
	if err != nil {
		return answered
	}
	if m := ModelFor(p, f); m != "" {
		return m
	}
	return answered
}

// Nudge makes the summarizer look now; it never blocks.
func (a *Assist) Nudge() {
	select {
	case a.ch() <- struct{}{}:
	default:
	}
}

func (a *Assist) ch() chan struct{} {
	a.once.Do(func() { a.nudge = make(chan struct{}, 1) })
	return a.nudge
}

// RunSummaries writes postmortem drafts for incidents that matter as they resolve, until ctx ends.
func (a *Assist) RunSummaries(ctx context.Context) {
	nudge := a.ch()
	t := a.Clock.NewTicker(summaryPoll)
	defer t.Stop()
	for {
		if err := a.SummarizeStep(ctx); err != nil && ctx.Err() == nil {
			a.Log.Error("AI summaries failed", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C():
		case <-nudge:
		}
	}
}

// SummarizeStep asks for the summary of every incident resolved since the cursor that matters, and
// moves the cursor past them. Nothing moves while the feature is off: switching it on moves the
// cursor to now.
func (a *Assist) SummarizeStep(ctx context.Context) error {
	f, err := a.Store.Feature(ctx, IncidentSummary)
	if err != nil || !f.Enabled {
		return err
	}
	threshold, err := a.Threshold(ctx)
	if err != nil {
		return err
	}
	var at string
	var id int64
	if err := a.DB.Read().QueryRowContext(ctx, `SELECT resolved_at, incident_id FROM ai_summary_cursor WHERE id = 1`).Scan(&at, &id); err != nil {
		return fmt.Errorf("ai: summary cursor: %w", err)
	}
	incs, err := a.Knowledge.ResolvedSince(ctx, at, id, 100)
	if err != nil {
		return err
	}
	for _, inc := range incs {
		ok, err := a.Knowledge.Matters(ctx, inc, threshold, a.Graph)
		if err != nil {
			return err
		}
		if ok {
			a.summarize(inc)
		}
		if err := a.DB.Write(ctx, func(tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, `UPDATE ai_summary_cursor SET resolved_at = ?, incident_id = ? WHERE id = 1`,
				db.FormatTime(inc.ResolvedAt), inc.ID)
			return err
		}); err != nil {
			return err
		}
	}
	return nil
}

func (a *Assist) name(lang, name string) string {
	if a.Name != nil {
		return a.Name(lang, name)
	}
	return name
}

func (a *Assist) summarize(inc knowledge.Incident) {
	var facts map[string]knowledge.Fact
	a.Runner.Submit(Call{Feature: IncidentSummary, IncidentID: inc.ID, User: a.incidentDoc(inc.ID, &facts),
		Check: func(text string) error { _, err := readObject(text); return err },
		Done: func(ctx context.Context, ans Answer) {
			lang := a.language(ctx)
			fields, ok := ParseObject(ans.Text)
			if !ok || fields["summary"] == "" {
				fields = map[string]string{"summary": ans.Text}
			}
			in := knowledge.Input{Type: knowledge.Postmortem, Fields: map[string]string{},
				Title:     a.Catalog.Message(lang, "ai_postmortem_title", map[string]any{"id": inc.ID, "name": a.name(lang, inc.RootName)}),
				Subjects:  a.subjects(ctx, inc),
				Incidents: []int64{inc.ID}}
			for _, k := range knowledge.FieldNames(knowledge.Postmortem) {
				if v := fields[k]; v != "" && v != "unknown" {
					in.Fields[k] = v
				}
			}
			in.Body = a.evidence(lang, ans.Text, facts)
			e, err := a.Knowledge.CreateByAI(ctx, a.modelOf(ctx, IncidentSummary, ans.Model), in)
			if err != nil {
				a.Log.Error("writing the AI summary failed", "incident", inc.ID, "err", err)
				return
			}
			if a.Audit != nil {
				_ = a.Audit.Record(ctx, audit.Entry{ActorKind: audit.ActorSystem, ActorName: knowledge.AIName, Action: "knowledge.draft",
					Object: fmt.Sprintf("knowledge:%d", e.ID), Detail: map[string]any{"incident": inc.ID, "model": e.Model}})
			}
			if a.Drafted != nil {
				a.Drafted(e.ID)
			}
		}})
}

// evidence is the body of a postmortem draft: each claim of the summary with the facts it rests
// on, in Epiak's words, and how many claims cited nothing (spec 090). "" when it made none.
func (a *Assist) evidence(lang, text string, facts map[string]knowledge.Fact) string {
	claims, dropped := ReadClaims(text, facts)
	if len(claims) == 0 && dropped == 0 {
		return ""
	}
	var w strings.Builder
	w.WriteString(a.Catalog.Message(lang, "ai_postmortem_evidence", nil) + "\n")
	for _, c := range claims {
		var on []string
		for _, f := range c.Facts {
			on = append(on, f.Text+" ["+f.ID+"]")
		}
		w.WriteString("- " + c.Text + " — " + strings.Join(on, "; ") + "\n")
	}
	if dropped > 0 {
		w.WriteString(a.Catalog.Message(lang, "ai_postmortem_dropped", map[string]any{"count": dropped}) + "\n")
	}
	return strings.TrimRight(w.String(), "\n")
}

// subjects are an incident's root and the objects it impacted, at most 20.
func (a *Assist) subjects(ctx context.Context, inc knowledge.Incident) []string {
	out := []string{inc.Root}
	rows, err := a.DB.Read().QueryContext(ctx, `SELECT object FROM incident_impacts WHERE incident_id = ? ORDER BY since LIMIT 19`, inc.ID)
	if err != nil {
		return out
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var o string
		if rows.Scan(&o) == nil && o != inc.Root {
			out = append(out, o)
		}
	}
	return out
}

// rewriteUser is the user message of a rewrite: the draft, then what Epiak knows of its subject.
func (a *Assist) rewriteUser(e knowledge.Entry) func(ctx context.Context, f Feature) (string, error) {
	return func(ctx context.Context, f Feature) (string, error) {
		lang := a.language(ctx)
		text := DraftText(e.Type, e.Title, e.Body, e.Fields, knowledge.FieldNames(e.Type))
		var bu knowledge.Bundle
		var err error
		switch {
		case len(e.Subjects) > 0:
			bu, err = a.Bundles.ForObject(ctx, e.Subjects[0], lang)
		case len(e.Incidents) > 0:
			bu, err = a.Bundles.ForIncident(ctx, e.Incidents[0], lang)
		default:
			return text, nil
		}
		if errors.Is(err, knowledge.ErrNotFound) {
			return text, nil
		}
		if err != nil {
			return "", err
		}
		return text + a.Bundles.Markdown(bu), nil
	}
}

// Rewrite asks the model to rewrite a draft for who, and keeps the proposal for proposalLife.
func (a *Assist) Rewrite(ctx context.Context, who string, e knowledge.Entry) (Proposal, error) {
	if e.Status != knowledge.Draft {
		return Proposal{}, knowledge.ErrNotDraft
	}
	f, err := a.Store.Feature(ctx, DraftRewrite)
	if err != nil {
		return Proposal{}, err
	}
	if !f.Enabled {
		return Proposal{}, ErrFeatureOff
	}
	res := a.Runner.Do(ctx, Call{Feature: DraftRewrite, Trigger: who, EntryID: e.ID, User: a.rewriteUser(e)})
	if res.Err != nil {
		return Proposal{}, res.Err
	}
	fields, ok := ParseObject(res.Answer.Text)
	p := Proposal{Model: res.Model, Title: e.Title, Body: res.Answer.Text, Fields: map[string]string{}, entry: e.ID, version: e.Version,
		created: a.Clock.Now()}
	if ok {
		if t := fields["title"]; t != "" {
			p.Title = t
		}
		p.Body = fields["body"]
		for _, k := range knowledge.FieldNames(e.Type) {
			p.Fields[k] = e.Fields[k]
			// What the draft does not say, the rewrite does not either: a model fills an empty "fix"
			// with a likely one, and what fixed it is known only to who did.
			if v := fields[k]; v != "" && strings.TrimSpace(e.Fields[k]) != "" {
				p.Fields[k] = v
			}
		}
	} else {
		for k, v := range e.Fields {
			p.Fields[k] = v
		}
	}
	if strings.TrimSpace(p.Body) == "" { // an answer without a body must never wipe the draft's
		p.Body = e.Body
	}
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	p.ID = hex.EncodeToString(b)
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.proposals == nil {
		a.proposals = map[string]Proposal{}
	}
	for id, old := range a.proposals {
		if a.Clock.Now().Sub(old.created) > proposalLife {
			delete(a.proposals, id)
		}
	}
	a.proposals[p.ID] = p
	return p, nil
}

// Accept applies a proposal to its draft, if the draft has not changed since.
func (a *Assist) Accept(ctx context.Context, actor knowledge.Actor, entry, version int64, rewrite string) (knowledge.Entry, error) {
	a.mu.Lock()
	p, ok := a.proposals[rewrite]
	if ok {
		delete(a.proposals, rewrite)
	}
	a.mu.Unlock()
	if !ok || p.entry != entry || p.version != version || a.Clock.Now().Sub(p.created) > proposalLife {
		return knowledge.Entry{}, ErrRewriteExpired
	}
	return a.Knowledge.AcceptRewrite(ctx, actor, entry, version, p.Title, p.Body, p.Fields, p.Model)
}

// PreviewResult is the exact request a feature would send (FR-006, research R9).
type PreviewResult struct {
	Example    bool            `json:"example"`
	IncidentID int64           `json:"incident_id,omitempty"`
	EntryID    int64           `json:"entry_id,omitempty"`
	Request    json.RawMessage `json:"request"`
}

// Preview builds the request feature would send now for the most recent incident (or draft) it
// would have run on, or for an example when there is none. raw overrides the saved "Include raw
// metrics" when set.
func (a *Assist) Preview(ctx context.Context, feature string, raw *bool) (PreviewResult, error) {
	f, err := a.Store.Feature(ctx, feature)
	if err != nil {
		return PreviewResult{}, err
	}
	if raw != nil {
		f.RawMetrics = *raw
	}
	p, err := a.Store.Get(ctx)
	if err != nil && !errors.Is(err, ErrNoProvider) {
		return PreviewResult{}, err
	}
	lang := a.language(ctx)
	out := PreviewResult{}
	var user string
	switch feature {
	case ProbableCause, IncidentSummary:
		id, err := a.latest(ctx, feature)
		if err != nil {
			return PreviewResult{}, err
		}
		if id == 0 {
			out.Example, user = true, a.Catalog.Message(lang, "ai_example_bundle", nil)
			break
		}
		out.IncidentID = id
		if user, err = a.incidentUser(id)(ctx, f); err != nil {
			return PreviewResult{}, err
		}
	case DraftRewrite:
		var eid int64
		err := a.DB.Read().QueryRowContext(ctx, `SELECT id FROM knowledge_entries WHERE status = 'draft' ORDER BY created_at DESC, id DESC LIMIT 1`).Scan(&eid)
		if errors.Is(err, sql.ErrNoRows) {
			out.Example, user = true, a.Catalog.Message(lang, "ai_example_draft", nil)
			break
		}
		if err != nil {
			return PreviewResult{}, err
		}
		e, err := a.Knowledge.Get(ctx, eid)
		if err != nil {
			return PreviewResult{}, err
		}
		out.EntryID = eid
		if user, err = a.rewriteUser(e)(ctx, f); err != nil {
			return PreviewResult{}, err
		}
	case PromQLAssist:
		// The question is typed per use; the settings page shows an example question with the names
		// that exist now (spec 072).
		out.Example = true
		cat := Catalog{}
		if a.PromQL != nil {
			if cat, err = a.catalog(ctx); err != nil {
				return PreviewResult{}, err
			}
		}
		user = PromQLUser(a.Catalog.Message(lang, "ai_example_promql", nil), cat)
	case Agent:
		// What the plugin asks is its own, turn by turn: the screen shows the shape of a request and
		// says that tool results and the output of reading commands go to the provider (FR-006).
		out.Example, user = true, a.Catalog.Message(lang, "ai_example_agent", nil)
		out.Request = BodyWith(feature, ModelFor(p, f), lang, a.Catalog.Message(lang, "ai_example_agent_system", nil), user, nil, false)
		return out, nil
	case HealthSummary:
		if a.HealthUser != nil {
			if user, err = a.HealthUser(ctx); err != nil {
				return PreviewResult{}, err
			}
		}
		if user == "" {
			out.Example, user = true, a.Catalog.Message(lang, "ai_example_health", nil)
		}
	default:
		return PreviewResult{}, ErrUnknownFeature
	}
	model := ModelFor(p, f)
	out.Request = BodyFor(feature, model, lang, user, Schema(feature) != nil && (a.Runner == nil || a.Runner.Structured(p.BaseURL, model)))
	return out, nil
}

// latest is the most recent incident a feature would have run on: for the cause, the latest that
// mattered at opening; for the summary, the latest resolved that writes a draft. 0 when none.
func (a *Assist) latest(ctx context.Context, feature string) (int64, error) {
	if feature == ProbableCause {
		var id int64
		err := a.DB.Read().QueryRowContext(ctx, `SELECT id FROM incidents WHERE maintenance = 0 AND merged_into IS NULL
			AND severity != 'info' AND root NOT LIKE '%/blips' ORDER BY opened_at DESC, id DESC LIMIT 1`).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return 0, nil
		}
		return id, err
	}
	threshold, err := a.Threshold(ctx)
	if err != nil {
		return 0, err
	}
	incs, err := a.Knowledge.RecentlyResolved(ctx, 200)
	if err != nil {
		return 0, err
	}
	for _, inc := range incs {
		ok, err := a.Knowledge.Matters(ctx, inc, threshold, a.Graph)
		if err != nil {
			return 0, err
		}
		if ok {
			return inc.ID, nil
		}
	}
	return 0, nil
}
