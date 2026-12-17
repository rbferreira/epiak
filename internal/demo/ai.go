// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package demo

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/ai"
	"github.com/rbferreira/epiak/internal/audit"
	"github.com/rbferreira/epiak/internal/cause"
	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/containers"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/i18n"
	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/knowledge"
	"github.com/rbferreira/epiak/internal/notify"
	"github.com/rbferreira/epiak/internal/query"
	"github.com/rbferreira/epiak/internal/secrets"
	"github.com/rbferreira/epiak/internal/thresholds"
	"github.com/rbferreira/epiak/internal/watch"
	"github.com/rbferreira/epiak/locales"
)

// CannedModel is the name the demo's canned answer is stored under (spec 097): no model wrote it,
// and the page says so where it names the model. Nothing else in Epiak writes it.
const CannedModel = "demo-canned-answer"

// Notes the people of the story wrote when they took an incident and said what they did.
const (
	gitNote = "Restarted the git service after the update; waiting for its database migration to finish."
	dbNote  = "Restarted PostgreSQL and moved the nightly vacuum out of the busy hours."
)

// aiKit is what the canned answer and the watches need of the server: its catalog, the words of
// coded names and reasons, the dependency graph, and the watch service with a clock of their own.
type aiKit struct {
	catalog  *i18n.Catalog
	renderer *notify.Renderer
	graph    func() []inventory.Node
	inv      *inventory.Store
	database *db.DB
	log      *slog.Logger
}

func (d *Demo) newAIKit(ctx context.Context, database *db.DB, inv *inventory.Store, log *slog.Logger) (*aiKit, error) {
	catalog, err := i18n.Load(locales.FS)
	if err != nil {
		return nil, err
	}
	now := d.Scenario.Now
	graph := func() []inventory.Node {
		nodes, _ := inv.Nodes(ctx)
		more, _ := (&containers.Store{DB: database, Clock: clock.NewFake(now)}).Nodes(ctx)
		return append(nodes, more...)
	}
	return &aiKit{catalog: catalog, renderer: &notify.Renderer{Catalog: catalog}, graph: graph, inv: inv, database: database, log: log}, nil
}

// watches is the watch service the server runs, on clk, its reads of check results answered from
// the scenario.
func (k *aiKit) watches(sc *Scenario, clk *clock.Fake) *watch.Service {
	database := k.database
	return &watch.Service{DB: database, Clock: clk, Log: k.log, Query: scenarioQuery{sc}, Threshold: thresholds.NewStore(database, clk).Get,
		Checks: k.inv.Enabled, Graph: k.graph, Catalog: k.catalog, Name: k.renderer.Name, Watched: k.renderer.Watched, Audit: audit.New(database, clk),
		Language: func(ctx context.Context) string { return knowledge.InstallationLanguage(ctx, database) }}
}

// seedWatchedFix is the database incident of last week (spec 097): admin took it, said what they
// did and watched the fix; it resolved, and the fix held fifteen minutes later. Everything goes
// through the watch service the server runs, in the order it happened, so the timeline, the audit
// log and the knowledge draft the server writes at start say it as they would.
func (d *Demo) seedWatchedFix(ctx context.Context, database *db.DB, sealer *secrets.Sealer, log *slog.Logger) error {
	sc := d.Scenario
	var o *outage
	for i := range sc.outages {
		if sc.outages[i].watched {
			o = &sc.outages[i]
		}
	}
	if o == nil {
		return nil
	}
	id := last(d.incidentIDs[o.host+"/"+o.check])
	if id == 0 {
		return nil
	}
	inv := inventory.New(database, clock.NewFake(sc.Now), sealer)
	k, err := d.newAIKit(ctx, database, inv, log)
	if err != nil {
		return err
	}
	taken := o.from.Add(inventory.DefaultConfirmS*time.Second + 7*time.Minute)
	if err := takeIncident(ctx, database, id, taken); err != nil {
		return err
	}
	clk := clock.NewFake(taken.Add(2 * time.Minute))
	ws := k.watches(sc, clk)
	if err := startWatch(ctx, database, ws, clk, id, fmt.Sprintf("check:%d", d.ids[o.host+"/"+o.check]), dbNote); err != nil {
		return err
	}
	if err := d.resolve(ctx, database, id, o); err != nil {
		return err
	}
	// Watched until it held: one round a minute from the time it answered again.
	clk.Advance(o.to.Sub(clk.Now()))
	for range 60 {
		if err := ws.Step(ctx); err != nil {
			return err
		}
		var state string
		if err := database.Read().QueryRowContext(ctx, `SELECT state FROM incident_watches WHERE incident_id = ? ORDER BY id DESC LIMIT 1`, id).
			Scan(&state); err != nil {
			return err
		}
		if state != watch.Watching {
			break
		}
		clk.Advance(watch.Every)
	}
	return nil
}

// resolve writes the end of an outage's incident as seedIncidents writes the others'.
func (d *Demo) resolve(ctx context.Context, database *db.DB, id int64, o *outage) error {
	return database.Write(ctx, func(tx *sql.Tx) error {
		event := func(kind string, detail map[string]any) error {
			b, _ := json.Marshal(detail)
			_, err := tx.ExecContext(ctx, `INSERT INTO incident_events (incident_id, at, kind, actor, detail) VALUES (?, ?, ?, '', ?)`,
				id, db.FormatTime(o.to), kind, string(b))
			return err
		}
		for _, im := range d.impacted(o) {
			if err := event("impact_recovered", map[string]any{"object": im.key}); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE incidents SET state = 'resolved', resolved_at = ?, resolution = 'recovered' WHERE id = ?`,
			db.FormatTime(o.to), id); err != nil {
			return err
		}
		return event("resolved", map[string]any{"resolution": "recovered"})
	})
}

// seedAnswer writes what the AI assistance (spec 090) would have left on the git incident that is
// open now, with no provider and nothing sent anywhere (spec 097): a cited answer stored as the
// probable cause feature stores one, read and checked against the facts of the document Epiak would
// have sent, the condition it proposes to watch, and admin taking the incident and watching a fix.
func (d *Demo) seedAnswer(ctx context.Context, database *db.DB, inv *inventory.Store, log *slog.Logger) error {
	sc := d.Scenario
	k, err := d.newAIKit(ctx, database, inv, log)
	if err != nil {
		return err
	}
	gitInc := last(d.incidentIDs["git1/http"])
	git, ok := d.outageOf("git1", "http", true)
	if gitInc == 0 || !ok {
		return nil // a history too short for the story
	}
	gitOpened := git.from.Add(inventory.DefaultConfirmS * time.Second)
	gitTaken := gitOpened.Add(min(9*time.Minute, sc.Now.Sub(gitOpened)/3))

	causes := &cause.Store{DB: database, Clock: clock.NewFake(sc.Now)}
	words := cause.Words{Catalog: k.catalog, Reason: k.renderer.Reason, Name: k.renderer.Name}
	builder := &knowledge.Builder{Catalog: k.catalog, Reason: k.renderer.Reason, Name: k.renderer.Name,
		Retriever: &knowledge.Retriever{Store: &knowledge.Store{DB: database, Clock: clock.NewFake(sc.Now)}, Graph: k.graph,
			Labels: func(ctx context.Context, host string) (map[string]string, error) {
				h, err := inv.GetHost(ctx, host)
				return h.Labels, err
			}},
		Cause: func(ctx context.Context, id int64, lang string) *knowledge.CauseSignal {
			got, err := causes.Get(ctx, id)
			if err != nil {
				return nil
			}
			s := &knowledge.CauseSignal{Candidates: []knowledge.CauseLine{}}
			for _, c := range got.Candidates {
				s.Candidates = append(s.Candidates, knowledge.CauseLine{Fact: c.Ref, Kind: c.Kind, At: c.At.UTC(), Text: words.Text(lang, c), Ref: c.Ref})
			}
			return s
		}}
	bu, err := builder.ForIncident(ctx, gitInc, knowledge.InstallationLanguage(ctx, database))
	if err != nil {
		return fmt.Errorf("demo: the document of incident %d: %w", gitInc, err)
	}
	facts := builder.Facts(bu)
	answered := gitOpened.Add(gitTaken.Sub(gitOpened) / 3) // a model answers while the incident is new, before anyone took it
	refs, err := d.refsOf(ctx, database, gitInc, d.ids["git1/http"], gitOpened)
	if err != nil {
		return err
	}
	cited, ok := ai.ReadCited(cannedCause(facts, refs), facts)
	if !ok {
		return fmt.Errorf("demo: the canned answer could not be read")
	}
	cited.Model, cited.At = CannedModel, answered.UTC()
	b, err := json.Marshal(cited)
	if err != nil {
		return err
	}
	if err := (&cause.Store{DB: database, Clock: clock.NewFake(answered)}).SetModelAnswer(ctx, gitInc, cited.Summary, b, CannedModel); err != nil {
		return fmt.Errorf("demo: the canned answer: %w", err)
	}

	if err := takeIncident(ctx, database, gitInc, gitTaken); err != nil {
		return err
	}
	clk := clock.NewFake(gitTaken.Add(time.Minute))
	ws := k.watches(sc, clk)
	if err := startWatch(ctx, database, ws, clk, gitInc, fmt.Sprintf("check:%d", d.ids["git1/http"]), gitNote); err != nil {
		return err
	}
	// What the answer proposed to watch instead, checked and kept for a person to accept, as the
	// server keeps a model's proposal (spec 090, US4).
	if w := cited.Watch; w != nil {
		if err := ws.Propose(ctx, gitInc, w.Condition, w.Fact, w.Value, w.Minutes, w.Times, CannedModel); err != nil {
			return fmt.Errorf("demo: the proposed watch: %w", err)
		}
	}
	return nil
}

func last(ids []int64) int64 {
	if len(ids) == 0 {
		return 0
	}
	return ids[len(ids)-1]
}

// outageOf is the last outage of a check that opened an incident: still going on (open) or over.
func (d *Demo) outageOf(host, check string, open bool) (outage, bool) {
	var found outage
	ok := false
	for _, o := range d.Scenario.outages {
		if o.host == host && o.check == check && o.incident && o.to.After(d.Scenario.Now) == open {
			found, ok = o, true
		}
	}
	return found, ok
}

// takeIncident records that admin took an incident at a moment, as the engine records it.
func takeIncident(ctx context.Context, database *db.DB, id int64, at time.Time) error {
	err := database.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE incidents SET acknowledged_by = 'admin', acknowledged_at = ? WHERE id = ?`, db.FormatTime(at), id); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO incident_events (incident_id, at, kind, actor, detail) VALUES (?, ?, 'acknowledged', 'admin', '{}')`,
			id, db.FormatTime(at))
		return err
	})
	if err != nil {
		return fmt.Errorf("demo: taking incident %d: %w", id, err)
	}
	return audit.New(database, clock.NewFake(at)).Record(ctx, audit.Entry{ActorKind: audit.ActorUser, ActorName: "admin",
		Action: "incident.acknowledge", Object: "incident:" + strconv.FormatInt(id, 10), Source: "web"})
}

// startWatch starts the watch a person chose, with what they did, as the incident page does.
func startWatch(ctx context.Context, database *db.DB, ws *watch.Service, clk clock.Clock, id int64, target, note string) error {
	w, err := ws.Start(ctx, id, watch.Input{Target: target, Note: note}, "admin")
	if err != nil {
		return fmt.Errorf("demo: watching the fix of incident %d: %w", id, err)
	}
	return audit.New(database, clk).Record(ctx, audit.Entry{ActorKind: audit.ActorUser, ActorName: "admin", Action: "incident.watch_start",
		Object: "incident:" + strconv.FormatInt(id, 10), Source: "web",
		Detail: map[string]any{"kind": w.Kind, "target": w.Target, "value": w.Value, "minutes": w.Minutes, "times": w.Times, "source": w.Source}})
}

// cannedClaim is a claim as a model writes it, citing fact ids.
type cannedClaim struct {
	Text  string   `json:"text" i18n:"external"` // the words of the answer it stands for, a model's
	Facts []string `json:"facts"`
}

// cannedRefs anchor the canned answer to facts of this incident, by what they are, never by the
// order of their ids (review of spec 097).
type cannedRefs struct {
	opened  string  // the fact id of this incident's own "opened" event
	change  string  // the fact id of the audit entry of the change to the check before it failed
	past    []int64 // the earlier incidents of the same check
	checkID int64
}

// unsupportedFact is what the deliberately unsupported claim cites: a row id of 0 never exists, so
// no document can hold it and the claim is always left out.
const unsupportedFact = "host_event:proxy1/0"

// cannedCause is the answer a model could have given for the git incident that is open now, as the
// JSON the probable cause feature asks for, citing the facts of the document it would have been
// sent. The last claim cites a fact no document can hold, so the page shows it left out, as it
// would show a model's invention.
func cannedCause(facts map[string]knowledge.Fact, r cannedRefs) string {
	has := func(ids ...string) []string {
		var out []string
		for _, id := range ids {
			if _, ok := facts[id]; ok && id != "" {
				out = append(out, id)
			}
		}
		return out
	}
	var past []string
	for _, id := range r.past {
		past = append(past, has(knowledge.IncidentFact(id))...)
	}
	var known, busy []string
	for id, f := range facts {
		switch {
		case f.Kind == knowledge.FactKnowledge && strings.Contains(f.Text, "503"):
			known = append(known, id)
		case strings.HasPrefix(id, knowledge.FactChart+":git1/") && f.At != nil:
			busy = append(busy, id)
		}
	}
	slices.Sort(known)
	slices.SortFunc(busy, func(a, b string) int { // the first chart to move, by time
		if c := facts[a].At.Compare(*facts[b].At); c != 0 {
			return c
		}
		return strings.Compare(a, b)
	})
	var claims []cannedClaim
	add := func(text string, ids ...[]string) {
		var all []string
		for _, l := range ids {
			all = append(all, l...)
		}
		if len(all) > 0 {
			claims = append(claims, cannedClaim{Text: text, Facts: all})
		}
	}
	add("The check has answered 503 since it opened, the same answer it gave the two times before.", has(r.opened), past)
	add("Both times before, the service had just restarted and its database migration was still running; the note written then says to wait for it.", known, past)
	add("git1 has been busy since about half an hour before the check failed, which is what the migration does to it.", first(busy))
	add("The check was changed shortly before it began to fail, so it now gives up sooner while the migration runs.", has(r.change))
	claims = append(claims, cannedClaim{Text: "The proxy in front of git1 restarted at the same moment.", Facts: []string{unsupportedFact}})
	answer := map[string]any{
		"summary":     "git1/http most likely answers 503 because the git service restarted and is still running its database migration, as it did the last two times.",
		"check_first": "Let the migration finish before restarting the service again.",
		"confidence":  "medium",
		"claims":      claims,
		"watch":       map[string]any{"condition": "passes", "fact": "object:check:" + strconv.FormatInt(r.checkID, 10), "value": nil, "minutes": nil, "times": 20},
	}
	b, _ := json.Marshal(answer)
	return string(b)
}

// refsOf finds the facts the canned answer rests on for incident id of the check: its opening
// event and the last change to the check before it opened.
func (d *Demo) refsOf(ctx context.Context, database *db.DB, id, checkID int64, opened time.Time) (cannedRefs, error) {
	r := cannedRefs{checkID: checkID}
	ids := d.incidentIDs["git1/http"]
	r.past = ids[:max(len(ids)-1, 0)]
	var ev, au int64
	err := database.Read().QueryRowContext(ctx, `SELECT id FROM incident_events WHERE incident_id = ? AND kind = 'opened' ORDER BY id LIMIT 1`, id).Scan(&ev)
	if err != nil {
		return r, fmt.Errorf("demo: the opening of incident %d: %w", id, err)
	}
	r.opened = knowledge.EventFact(ev)
	err = database.Read().QueryRowContext(ctx, `SELECT id FROM audit_log WHERE action = 'check.update' AND object = ? AND at <= ?
		ORDER BY at DESC, id DESC LIMIT 1`, fmt.Sprintf("check:%d", checkID), db.FormatTime(opened)).Scan(&au)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return r, err
	}
	if au != 0 {
		r.change = knowledge.FactAudit + ":" + strconv.FormatInt(au, 10)
	}
	return r, nil
}

func first(l []string) []string {
	if len(l) == 0 {
		return nil
	}
	return l[:1]
}

// scenarioQuery answers the watch service's reads of check results from the scenario, one result a
// minute, as the scheduler stores them: the history written for the demo is sparser than that
// before its last three days.
type scenarioQuery struct{ sc *Scenario }

var checkUp = regexp.MustCompile(`^epiak_check_up\{check=("(?:[^"\\]|\\.)*"),host=("(?:[^"\\]|\\.)*")\}\[(\d+)s\]$`)

func (q scenarioQuery) Matrix(context.Context, string, time.Time, time.Time, time.Duration) ([]query.Series, error) {
	return nil, nil
}

func (q scenarioQuery) Raw(_ context.Context, qs string, at time.Time) ([]query.Series, error) {
	m := checkUp.FindStringSubmatch(qs)
	if m == nil {
		return nil, nil
	}
	check, err1 := strconv.Unquote(m[1])
	host, err2 := strconv.Unquote(m[2])
	secs, err3 := strconv.Atoi(m[3])
	if err1 != nil || err2 != nil || err3 != nil {
		return nil, nil
	}
	s := query.Series{Labels: map[string]string{"__name__": "epiak_check_up", "check": check, "host": host}}
	from := at.Add(-time.Duration(secs) * time.Second)
	for t := from.Truncate(time.Minute).Add(time.Minute); !t.After(at); t = t.Add(time.Minute) {
		if !t.After(from) {
			continue
		}
		v := 1.0
		if q.sc.Down(host, check, t) {
			v = 0
		}
		s.Times, s.Values = append(s.Times, t.UnixMilli()), append(s.Values, v)
	}
	return []query.Series{s}, nil
}
