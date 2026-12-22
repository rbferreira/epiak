// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package knowledge

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/i18n"
	"github.com/rbferreira/epiak/internal/incident"
	"github.com/rbferreira/epiak/internal/untrusted"
)

// Schema is the context bundle's schema id (ADR-0015). A field is never removed or renamed within
// v1.
const Schema = "epiak.context/v1"

// MaxBundle is the most characters the Markdown form may have.
const MaxBundle = 32000

// Bundle is everything Epiak knows about an incident or an object, as one document (ADR-0015, The
// context bundle; research R5). It is built from an allow-list: nothing else can enter it.
type Bundle struct {
	Schema       string         `json:"schema"`
	GeneratedAt  time.Time      `json:"generated_at"`
	Language     string         `json:"language"`
	Subject      BundleSubject  `json:"subject"`
	Dependencies Dependencies   `json:"dependencies"`
	Timeline     Timeline       `json:"timeline"`
	History      []HistoryItem  `json:"history"`
	Knowledge    []BundleEntry  `json:"knowledge"`
	Signals      map[string]any `json:"signals"`
	Omitted      []string       `json:"omitted"`
}

// BundleSubject is the incident and its object, or the object alone.
type BundleSubject struct {
	Kind     string          `json:"kind"` // incident or object
	Incident *BundleIncident `json:"incident,omitempty"`
	Object   BundleObject    `json:"object"`
}

// BundleIncident is an incident's facts.
type BundleIncident struct {
	Fact           string     `json:"fact"` // spec 090: "incident:<id>"
	ID             int64      `json:"id"`
	Severity       string     `json:"severity"`
	State          string     `json:"state"`
	Reason         string     `json:"reason" i18n:"translated"`
	OpenedAt       time.Time  `json:"opened_at"`
	AcknowledgedBy *string    `json:"acknowledged_by"`
	AcknowledgedAt *time.Time `json:"acknowledged_at"`
	ResolvedAt     *time.Time `json:"resolved_at"`
	Resolution     *string    `json:"resolution"`
}

// BundleObject is a monitored object.
type BundleObject struct {
	Fact   string            `json:"fact"` // spec 090: "object:<key>"
	Key    string            `json:"key"`
	Name   string            `json:"name"`
	Kind   string            `json:"kind"`
	State  string            `json:"state"`
	Labels map[string]string `json:"labels,omitempty"`
}

// Dependencies are the direct neighbours in the dependency graph.
type Dependencies struct {
	DependsOn  []BundleObject `json:"depends_on"`
	Dependents []BundleObject `json:"dependents"`
}

// Timeline is an incident's events and impacted objects.
type Timeline struct {
	Events   []TimelineEvent  `json:"events"`
	Impacted []TimelineImpact `json:"impacted"`
}

// TimelineEvent is one event; detail keeps only known keys (research R5).
type TimelineEvent struct {
	Fact   string            `json:"fact"` // spec 090: "event:<id>"
	At     time.Time         `json:"at"`
	Kind   string            `json:"kind"`
	Actor  string            `json:"actor,omitempty"`
	Detail map[string]string `json:"detail,omitempty" i18n:"data"`
}

// TimelineImpact is an object an incident impacted.
type TimelineImpact struct {
	Fact        string     `json:"fact"` // spec 090: "impact:<key>"
	Key         string     `json:"key"`
	Name        string     `json:"name"`
	Since       time.Time  `json:"since"`
	RecoveredAt *time.Time `json:"recovered_at"`
}

// HistoryItem is a past incident of the same object.
type HistoryItem struct {
	Fact        string     `json:"fact"` // spec 090: "incident:<id>"
	ID          int64      `json:"id"`
	OpenedAt    time.Time  `json:"opened_at"`
	ResolvedAt  *time.Time `json:"resolved_at"`
	DurationS   *int64     `json:"duration_s"`
	Reason      string     `json:"reason" i18n:"translated"`
	Resolutions []int64    `json:"resolutions"` // confirmed resolution entries linked to it
}

// BundleEntry is a retrieved entry, with only what a reader needs.
type BundleEntry struct {
	Fact        string            `json:"fact"` // spec 090: "knowledge:<id>"
	Rank        int               `json:"rank"`
	Reason      string            `json:"reason" i18n:"code"`
	Via         string            `json:"via"`
	ID          int64             `json:"id"`
	Type        string            `json:"type"`
	Origin      string            `json:"origin"` // who wrote it: what Epiak drafted from an incident carries a check's own words
	Title       string            `json:"title"`
	Fields      map[string]string `json:"fields,omitempty"`
	Body        string            `json:"body,omitempty"`
	ConfirmedBy *string           `json:"confirmed_by"`
	ConfirmedAt *time.Time        `json:"confirmed_at"`
}

// timelineKeys are the timeline detail keys a bundle carries: those the incident engine writes,
// except the opening reason, which the subject already carries in words.
var timelineKeys = []string{"event", "resolution", "into", "object", "failing",
	// Spec 045: a check after an action (action, fixed, rechecked, failing) and a diagnostic's
	// result (action, param, state, output). The output is host text: cut here, fenced when shown.
	"action", "fixed", "rechecked", "param", "state", "output"}

// diagnosticOutputMax is how much of a diagnostic's output a bundle carries.
const diagnosticOutputMax = 2 << 10

// Builder builds bundles.
type Builder struct {
	Retriever *Retriever
	Catalog   *i18n.Catalog
	States    func() map[string]incident.ObjectState // the engine's object states now
	Reason    func(lang, reason string) string       // a failure reason in words
	Name      func(lang, name string) string         // an object's coded name ("@code|param") in words
	// Cause is an incident's probable cause in lang (spec 010), for signals.probable_cause; nil or
	// a nil answer leaves it out.
	Cause func(ctx context.Context, id int64, lang string) *CauseSignal
}

// CauseSignal is the probable cause of an incident as the bundle carries it (spec 010, FR-017).
type CauseSignal struct {
	Candidates []CauseLine `json:"candidates"`
	ModelText  string      `json:"model_text,omitempty"`
	Model      string      `json:"model,omitempty"`
}

// CauseLine is one candidate, already in words.
type CauseLine struct {
	Fact string    `json:"fact"` // spec 090: the candidate's ref, which names its evidence
	Kind string    `json:"kind"`
	At   time.Time `json:"at"`
	Text string    `json:"text" i18n:"translated"`
	Ref  string    `json:"ref"`
}

const historyDays = 90
const historyItems = 5

// ForIncident builds the bundle of an incident in lang.
func (b *Builder) ForIncident(ctx context.Context, id int64, lang string) (Bundle, error) {
	s := b.Retriever.Store
	d, err := incident.Get(ctx, s.DB, id)
	if err != nil {
		if errors.Is(err, incident.ErrNotFound) {
			return Bundle{}, ErrNotFound
		}
		return Bundle{}, err
	}
	bu := b.start(lang)
	bu.Subject = BundleSubject{Kind: "incident", Object: b.object(ctx, d.Root, b.name(lang, d.RootName)), Incident: &BundleIncident{
		Fact: IncidentFact(d.ID), ID: d.ID, Severity: d.Severity, State: d.State, Reason: b.reason(lang, d.Reason), OpenedAt: d.OpenedAt.UTC(),
		AcknowledgedBy: d.AcknowledgedBy, AcknowledgedAt: d.AcknowledgedAt, ResolvedAt: d.ResolvedAt, Resolution: d.Resolution,
	}}
	bu.Timeline = timeline(d)
	if b.Cause != nil {
		if c := b.Cause(ctx, id, lang); c != nil {
			bu.Signals["probable_cause"] = c
		}
	}
	res, err := b.Retriever.ForIncident(ctx, id)
	if err != nil {
		return Bundle{}, err
	}
	return b.finish(ctx, bu, d.Root, id, res)
}

// ForObject builds the bundle of an object in lang; its timeline is its open incident's.
func (b *Builder) ForObject(ctx context.Context, key, lang string) (Bundle, error) {
	g := b.Retriever.graph()
	name := g.nodes[key].Name
	if name == "" {
		_, name, _ = strings.Cut(key, ":")
	}
	bu := b.start(lang)
	bu.Subject = BundleSubject{Kind: "object", Object: b.object(ctx, key, b.name(lang, name))}
	var current int64
	if st, ok := b.states()[key]; ok && st.Incident != nil {
		current = *st.Incident
		if d, err := incident.Get(ctx, b.Retriever.Store.DB, current); err == nil {
			bu.Timeline = timeline(d)
		}
	}
	res, err := b.Retriever.ForObject(ctx, key)
	if err != nil {
		return Bundle{}, err
	}
	return b.finish(ctx, bu, key, current, res)
}

func (b *Builder) start(lang string) Bundle {
	return Bundle{Schema: Schema, GeneratedAt: b.Retriever.Store.Clock.Now().UTC(), Language: lang,
		Timeline: Timeline{Events: []TimelineEvent{}, Impacted: []TimelineImpact{}}, History: []HistoryItem{},
		Knowledge: []BundleEntry{}, Signals: map[string]any{}, Omitted: []string{}}
}

func (b *Builder) states() map[string]incident.ObjectState {
	if b.States == nil {
		return map[string]incident.ObjectState{}
	}
	return b.States()
}

// name words an object's coded name; any other name is returned as it is.
func (b *Builder) name(lang, name string) string {
	if b.Name != nil {
		return b.Name(lang, name)
	}
	return name
}

func (b *Builder) reason(lang, reason string) string {
	if b.Reason != nil {
		if r := b.Reason(lang, reason); r != "" {
			return r
		}
	}
	return reason
}

// object describes key with its kind, state and its host's labels.
func (b *Builder) object(ctx context.Context, key, name string) BundleObject {
	kind, _, _ := strings.Cut(key, ":")
	o := BundleObject{Fact: ObjectFact(key), Key: key, Name: name, Kind: kind, State: "unknown"}
	if st, ok := b.states()[key]; ok {
		o.State = st.State
	}
	if host := b.Retriever.graph().hostOf(key); host != "" && b.Retriever.Labels != nil {
		if m, err := b.Retriever.Labels(ctx, strings.TrimPrefix(host, "host:")); err == nil && len(m) > 0 {
			o.Labels = m
		}
	}
	return o
}

func timeline(d incident.Detail) Timeline {
	t := Timeline{Events: []TimelineEvent{}, Impacted: []TimelineImpact{}}
	for _, e := range d.Timeline {
		ev := TimelineEvent{Fact: EventFact(e.ID), At: e.At.UTC(), Kind: e.Kind, Actor: e.Actor}
		for _, k := range timelineKeys {
			if v, ok := e.Detail[k]; ok {
				if ev.Detail == nil {
					ev.Detail = map[string]string{}
				}
				ev.Detail[k] = fmt.Sprint(v)
				if v := ev.Detail[k]; k == "output" && len(v) > diagnosticOutputMax {
					cut := diagnosticOutputMax
					for cut > 0 && !utf8.RuneStart(v[cut]) { // never in the middle of a character
						cut--
					}
					ev.Detail[k] = v[:cut] + "…"
				}
			}
		}
		t.Events = append(t.Events, ev)
	}
	for _, i := range d.Impacted {
		t.Impacted = append(t.Impacted, TimelineImpact{Fact: ImpactFact(i.Object), Key: i.Object, Name: i.Name, Since: i.Since.UTC(), RecoveredAt: i.RecoveredAt})
	}
	return t
}

// finish adds the dependencies, the history and the knowledge, then applies the size rule.
func (b *Builder) finish(ctx context.Context, bu Bundle, key string, current int64, res Result) (Bundle, error) {
	g := b.Retriever.graph()
	states := b.states()
	neighbour := func(k string) BundleObject {
		o := BundleObject{Fact: ObjectFact(k), Key: k, Name: g.nodes[k].Name, State: "unknown"}
		o.Kind, _, _ = strings.Cut(k, ":")
		if st, ok := states[k]; ok {
			o.State = st.State
		}
		return o
	}
	bu.Dependencies = Dependencies{DependsOn: []BundleObject{}, Dependents: []BundleObject{}}
	for _, p := range g.nodes[key].Parents {
		bu.Dependencies.DependsOn = append(bu.Dependencies.DependsOn, neighbour(p))
	}
	for _, c := range g.children[key] {
		bu.Dependencies.Dependents = append(bu.Dependencies.Dependents, neighbour(c))
	}
	hist, err := b.history(ctx, key, current, bu.Language)
	if err != nil {
		return Bundle{}, err
	}
	bu.History = hist
	for _, r := range res.Entries {
		e := r.Entry
		bu.Knowledge = append(bu.Knowledge, BundleEntry{Fact: KnowledgeFact(e.ID), Rank: r.Rank, Reason: r.Reason, Via: r.Via, ID: e.ID, Type: e.Type, Origin: e.Origin,
			Title: e.Title, Fields: e.Fields, Body: e.Body, ConfirmedBy: e.ConfirmedBy, ConfirmedAt: e.ConfirmedAt})
	}
	b.fit(&bu)
	return bu, nil
}

// history is the last incidents of the same object within 90 days, newest first, with the
// confirmed resolutions linked to each.
func (b *Builder) history(ctx context.Context, key string, current int64, lang string) ([]HistoryItem, error) {
	s := b.Retriever.Store
	since := db.FormatTime(s.Clock.Now().Add(-historyDays * 24 * time.Hour))
	rows, err := s.DB.Read().QueryContext(ctx, `SELECT id, opened_at, resolved_at, reason FROM incidents
		WHERE root = ? AND opened_at >= ? AND id <> ? AND IFNULL(resolution, '') <> 'merged'
		ORDER BY opened_at DESC, id DESC LIMIT ?`, key, since, current, historyItems)
	if err != nil {
		return nil, fmt.Errorf("knowledge: history: %w", err)
	}
	out := []HistoryItem{}
	for rows.Next() {
		var h HistoryItem
		var opened string
		var resolved *string
		if err := rows.Scan(&h.ID, &opened, &resolved, &h.Reason); err != nil {
			_ = rows.Close()
			return nil, err
		}
		h.OpenedAt, _ = db.ParseTime(opened)
		h.Fact = IncidentFact(h.ID)
		h.Reason = b.reason(lang, h.Reason)
		if resolved != nil {
			t, _ := db.ParseTime(*resolved)
			d := int64(t.Sub(h.OpenedAt).Seconds())
			h.ResolvedAt, h.DurationS = &t, &d
		}
		h.Resolutions = []int64{}
		out = append(out, h)
	}
	_ = rows.Close()
	for i := range out {
		rows, err := s.DB.Read().QueryContext(ctx, `SELECT e.id FROM knowledge_incidents ki JOIN knowledge_entries e ON e.id = ki.entry_id
			WHERE ki.incident_id = ? AND e.type = 'resolution' AND e.status = 'confirmed' ORDER BY e.id`, out[i].ID)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				_ = rows.Close()
				return nil, err
			}
			out[i].Resolutions = append(out[i].Resolutions, id)
		}
		_ = rows.Close()
	}
	return out, nil
}

// fit applies the size rule: while the Markdown is over MaxBundle characters, drop the body of
// note entries (lowest ranked first), then the lowest-ranked entry, then the oldest history item,
// then the oldest timeline events, and say what was left out.
func (b *Builder) fit(bu *Bundle) {
	over := func() bool { return utf8.RuneCountInString(b.Markdown(*bu)) > MaxBundle }
	for i := len(bu.Knowledge) - 1; i >= 0 && over(); i-- {
		if e := &bu.Knowledge[i]; e.Type == Note && e.Body != "" {
			e.Body = ""
			bu.Omitted = append(bu.Omitted, fmt.Sprintf("body of note #%d", e.ID))
		}
	}
	for len(bu.Knowledge) > 0 && over() {
		e := bu.Knowledge[len(bu.Knowledge)-1]
		bu.Knowledge = bu.Knowledge[:len(bu.Knowledge)-1]
		bu.Omitted = append(bu.Omitted, fmt.Sprintf("entry #%d", e.ID))
	}
	for len(bu.History) > 0 && over() {
		h := bu.History[len(bu.History)-1]
		bu.History = bu.History[:len(bu.History)-1]
		bu.Omitted = append(bu.Omitted, fmt.Sprintf("incident #%d from history", h.ID))
	}
	dropped := 0
	for len(bu.Timeline.Events) > 1 && over() {
		n := max(1, len(bu.Timeline.Events)/10) // a tenth at a time: a long unstable incident has thousands
		bu.Timeline.Events = bu.Timeline.Events[n:]
		dropped += n
	}
	if dropped > 0 {
		bu.Omitted = append(bu.Omitted, fmt.Sprintf("%d oldest timeline events", dropped))
	}
}

// Markdown renders a bundle for a model or a person: section titles in the bundle's language,
// values as stored.
func (b *Builder) Markdown(bu Bundle) string {
	msg := func(code string, p map[string]any) string { return b.Catalog.Message(bu.Language, code, p) }
	ts := func(t time.Time) string { return t.UTC().Format("2006-01-02 15:04 UTC") }
	var w strings.Builder
	line := func(format string, args ...any) { fmt.Fprintf(&w, format+"\n", args...) }
	line("<!-- %s -->", bu.Schema)
	o := bu.Subject.Object
	if inc := bu.Subject.Incident; inc != nil {
		line("# %s", msg("bundle_incident_title", map[string]any{"id": inc.ID, "name": o.Name}))
		line("- [%s] severity: %s · state: %s", inc.Fact, inc.Severity, inc.State)
		line("- reason:\n%s", untrusted.Fence(inc.Reason))
		line("- opened: %s", ts(inc.OpenedAt))
		if inc.AcknowledgedBy != nil && inc.AcknowledgedAt != nil {
			line("- taken by %s at %s", *inc.AcknowledgedBy, ts(*inc.AcknowledgedAt))
		}
		if inc.ResolvedAt != nil {
			line("- resolved: %s (%s)", ts(*inc.ResolvedAt), deref(inc.Resolution))
		}
	} else {
		line("# %s", o.Name)
	}
	line("- [%s] object: %s (%s), state %s", o.Fact, o.Key, o.Kind, o.State)
	if l := labelText(o.Labels); l != "" {
		line("- labels:\n%s", untrusted.Fence(l))
	}
	line("")
	line("## %s", msg("bundle_dependencies", nil))
	objs := func(title string, list []BundleObject) {
		if len(list) == 0 {
			return
		}
		var parts []string
		for _, n := range list {
			parts = append(parts, fmt.Sprintf("[%s] %s (%s, %s)", n.Fact, n.Name, n.Key, n.State))
		}
		line("- %s: %s", title, strings.Join(parts, "; "))
	}
	objs(msg("bundle_depends_on", nil), bu.Dependencies.DependsOn)
	objs(msg("bundle_dependents", nil), bu.Dependencies.Dependents)
	if len(bu.Dependencies.DependsOn)+len(bu.Dependencies.Dependents) == 0 {
		line("- %s", msg("bundle_none", nil))
	}
	if len(bu.Timeline.Events)+len(bu.Timeline.Impacted) > 0 {
		line("")
		line("## %s", msg("bundle_timeline", nil))
		for _, e := range bu.Timeline.Events {
			var extra []string
			keys := make([]string, 0, len(e.Detail))
			for k := range e.Detail {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				if k != "output" {
					extra = append(extra, k+"="+e.Detail[k])
				}
			}
			who := ""
			if e.Actor != "" {
				who = " · " + e.Actor
			}
			detail := ""
			if len(extra) > 0 {
				detail = " · " + strings.Join(extra, ", ")
			}
			if out := e.Detail["output"]; out != "" {
				line("- %s%s %s%s%s:\n%s", factMark(e.Fact), ts(e.At), e.Kind, who, detail, untrusted.Fence(out))
				continue
			}
			line("- %s%s %s%s%s", factMark(e.Fact), ts(e.At), e.Kind, who, detail)
		}
		for _, i := range bu.Timeline.Impacted {
			rec := ""
			if i.RecoveredAt != nil {
				rec = ", recovered " + ts(*i.RecoveredAt)
			}
			line("- [%s] impacted: %s (%s) since %s%s", i.Fact, i.Name, i.Key, ts(i.Since), rec)
		}
	}
	if c, ok := bu.Signals["probable_cause"].(*CauseSignal); ok && (len(c.Candidates) > 0 || c.ModelText != "") {
		line("")
		line("## %s", msg("bundle_probable_cause", nil))
		if c.ModelText != "" {
			line("- %s: %s", c.Model, c.ModelText)
		}
		for _, l := range c.Candidates {
			line("- %s%s %s:\n%s", factMark(l.Fact), ts(l.At), l.Kind, untrusted.Fence(l.Text))
		}
	}
	line("")
	line("## %s", msg("bundle_history", map[string]any{"days": historyDays}))
	if len(bu.History) == 0 {
		line("- %s", msg("bundle_none", nil))
	}
	for _, h := range bu.History {
		dur := "open"
		if h.DurationS != nil {
			dur = (time.Duration(*h.DurationS) * time.Second).String()
		}
		fixed := ""
		if len(h.Resolutions) > 0 {
			var ids []string
			for _, id := range h.Resolutions {
				ids = append(ids, fmt.Sprintf("#%d", id))
			}
			fixed = " · " + msg("bundle_fixed_by", map[string]any{"entries": strings.Join(ids, ", ")})
		}
		line("- [%s] #%d %s, %s%s:\n%s", h.Fact, h.ID, ts(h.OpenedAt), dur, fixed, untrusted.Fence(h.Reason))
	}
	line("")
	line("## %s", msg("bundle_knowledge", nil))
	if len(bu.Knowledge) == 0 {
		line("- %s", msg("bundle_none", nil))
	}
	for _, e := range bu.Knowledge {
		line("")
		// What a person wrote is the team's word. What Epiak drafted from an incident (or a model
		// rewrote from it) copies a failure reason a host controls, however a person confirmed it:
		// its title, fields and body go inside a fence.
		drafted := e.Origin != ByPerson
		if drafted {
			line("### [%s] #%d %s:", e.Fact, e.ID, e.Type)
		} else {
			line("### [%s] #%d %s: %s", e.Fact, e.ID, e.Type, e.Title)
		}
		line("- %s", msg("bundle_why_"+e.Reason, map[string]any{"via": e.Via}))
		var text strings.Builder
		if drafted {
			text.WriteString(e.Title + "\n")
		}
		for _, k := range fieldsOf[e.Type] {
			if v := e.Fields[k]; v != "" {
				fmt.Fprintf(&text, "- %s: %s\n", k, v)
			}
		}
		if e.Body != "" {
			text.WriteString("\n" + e.Body)
		}
		switch {
		case drafted && strings.TrimSpace(text.String()) != "":
			line("%s", untrusted.Fence(text.String()))
		case !drafted && text.Len() > 0:
			line("%s", strings.TrimRight(text.String(), "\n"))
		}
	}
	if len(bu.Omitted) > 0 {
		line("")
		line("## %s", msg("bundle_left_out", nil))
		for _, o := range bu.Omitted {
			line("- %s", o)
		}
	}
	return w.String()
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func labelText(m map[string]string) string {
	if len(m) == 0 {
		return ""
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var parts []string
	for _, k := range keys {
		parts = append(parts, k+"="+m[k])
	}
	return strings.Join(parts, " ")
}
