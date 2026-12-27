// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package notify

import (
	"context"
	"database/sql"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/incident"
)

// Spec 101: after an outage Epiak says it once. The start says that Epiak waits for everything to
// come up; the partial (settling) says what is still out; the summary (settled) says what did not
// come back, which machines restarted without a clean shutdown, and which guests stay off because
// they do not start at boot. They have no incident of their own and reach every channel, as the
// start does.

// payloadSettle is what a settling message says, as the engine reported it.
type payloadSettle struct {
	Start        time.Time           `json:"start"`
	StoppedAt    time.Time           `json:"stopped_at"`
	UncleanStop  bool                `json:"unclean_stop,omitempty"` // Epiak's own stop was not clean
	Out          []incident.Snapshot `json:"out,omitempty"`
	UncleanHosts []string            `json:"unclean_hosts,omitempty"` // machines that restarted without a clean shutdown
	LeftOff      []string            `json:"left_off,omitempty"`

	Outage *incident.OutageSummary `json:"outage,omitempty"` // the possible power cut (spec 119)
}

// maxSettleLines is how many things a settling message lists before "and N more" (FR-008).
const maxSettleLines = 10

// EnqueueStart queues the start message (started, restarted), saying how long Epiak was away and,
// when it settles, that it waits until settleUntil before opening alerts (zero: it does not).
func (s *Service) EnqueueStart(ctx context.Context, kind string, away time.Duration, settleUntil time.Time) error {
	p := payload{Event: kind, At: s.Clock.Now(), DownS: int64(away / time.Second)}
	if !settleUntil.IsZero() {
		u := settleUntil.UTC()
		p.SettleUntil = &u
	}
	err := s.DB.Write(ctx, func(tx *sql.Tx) error { return s.enqueue(ctx, tx, p, 0) })
	if err == nil {
		s.Committed()
	}
	return err
}

// EnqueueSettle queues the partial or the summary of a settling, inside the engine's transaction
// (incident.SettleNotifier).
func (s *Service) EnqueueSettle(ctx context.Context, tx *sql.Tx, kind string, r incident.SettleReport) error {
	ps := &payloadSettle{Start: r.Start.UTC(), StoppedAt: r.StoppedAt.UTC(), UncleanStop: r.Unclean, Out: r.Out, LeftOff: r.LeftOff, Outage: r.Outage}
	for _, o := range r.Occurred {
		if h := uncleanHost(o); h != "" && !slices.Contains(ps.UncleanHosts, h) {
			ps.UncleanHosts = append(ps.UncleanHosts, h)
		}
	}
	return s.enqueue(ctx, tx, payload{Event: kind, At: s.Clock.Now(), Settle: ps}, 0)
}

// uncleanHost is the machine of a "restarted without a clean shutdown" record, or "".
func uncleanHost(o incident.Snapshot) string {
	code, _, _ := strings.Cut(strings.TrimPrefix(o.RootName, "@"), "|")
	if !strings.HasPrefix(o.RootName, "@") || !strings.HasSuffix(code, "_reboot_unclean") {
		return ""
	}
	return codedPart(o.RootName, 0)
}

// lifecycle fills the variables of Epiak's own messages: how long it was away and whether it waits
// (started, restarted), the words of the settling's partial and summary, and a host restart.
func (r *Renderer) lifecycle(vars map[string]string, lang string, p payload) {
	r.Away(vars, lang, p.Event, p.DownS)
	if p.SettleUntil != nil && (p.Event == "started" || p.Event == "restarted") {
		vars["settle_wait"] = r.Catalog.Message(lang, "notify_settle_wait", map[string]any{"duration": Duration(incident.SettleMax)})
	}
	if p.Settle != nil && (p.Event == incident.EventSettling || p.Event == incident.EventSettled) {
		r.settleVars(vars, lang, p.Event, *p.Settle)
	}
	if p.Restart != nil && p.Event == incident.EventHostRestarted {
		r.restartVars(vars, lang, *p.Restart)
	}
}

// settleVars are the variables of the partial and the summary (FR-011).
func (r *Renderer) settleVars(vars map[string]string, lang, event string, ps payloadSettle) {
	msg := func(code string, p map[string]any) string { return r.Catalog.Message(lang, code, p) }
	count := func(code string, n int) string {
		if n == 1 {
			return msg(code+"_one", map[string]any{"n": n})
		}
		return msg(code+"_other", map[string]any{"n": n})
	}
	if !ps.StoppedAt.IsZero() {
		vars["stopped_at"] = ps.StoppedAt.In(r.loc()).Format("15:04")
	}
	vars["unclean_count"] = strconv.Itoa(len(ps.UncleanHosts))
	vars["unclean_hosts"] = strings.Join(ps.UncleanHosts, ", ")
	vars["left_off"] = strings.Join(ps.LeftOff, ", ")
	lines := r.settleLines(lang, ps.Out, event == incident.EventSettled)
	n := len(ps.Out)
	if event == incident.EventSettling {
		vars["still_out"], vars["still_out_count"] = lines, strconv.Itoa(n)
		vars["settle_rest"] = Duration(incident.SettleMax - incident.SettlePartial) // what is left of the wait
		vars["settling_head"] = msg("notify_settling_head", map[string]any{"after": Duration(incident.SettlePartial), "out": count("notify_settling_out", n)})
		return
	}
	vars["not_back"], vars["not_back_count"] = lines, strconv.Itoa(n)
	// "1 machine restarted without a clean shutdown (…)." Whether the power went is the outage's to
	// say: only machines apart from each other point to it (spec 119, FR-001).
	unclean := ""
	if k := len(ps.UncleanHosts); k > 0 {
		unclean = msg("notify_settled_unclean", map[string]any{"machines": count("notify_settled_machines", k), "hosts": vars["unclean_hosts"]}) + "."
	}
	head := ""
	switch {
	case ps.Outage != nil:
		o := ps.Outage
		head = msg("notify_settled_outage", map[string]any{"at": o.StartedAt.In(r.loc()).Format("15:04"), "hosts": o.HostsBack,
			"n": len(o.Machines), "machines": r.nameList(lang, o.Machines)})
		if n == 0 {
			head += " " + msg("notify_settled_all_back_after", nil)
		} else {
			head += " " + sentence(count("notify_settled_not_back", n))
		}
	case n == 0 && unclean == "":
		head = msg("notify_settled_all_back", map[string]any{"at": vars["stopped_at"]})
	case n == 0:
		head = msg("notify_settled_head", map[string]any{"at": vars["stopped_at"], "unclean": unclean}) + " " + msg("notify_settled_all_back_after", nil)
	case unclean == "":
		head = msg("notify_settled_not_back_plain", map[string]any{"at": vars["stopped_at"], "not_back": count("notify_settled_not_back", n)})
	default:
		head = msg("notify_settled_head", map[string]any{"at": vars["stopped_at"], "unclean": unclean}) + " " + sentence(count("notify_settled_not_back", n))
	}
	vars["settled_head"] = head
	var tail []string
	if n > 0 && ps.Outage == nil {
		tail = append(tail, msg("notify_settled_rest_back", nil))
	}
	if len(ps.LeftOff) > 0 {
		tail = append(tail, count("notify_settled_left_off", len(ps.LeftOff))+" "+vars["left_off"]+".")
	}
	vars["settled_tail"] = strings.Join(tail, " ")
}

// nameList writes names as a sentence does, "a, b and c", at most maxSettleLines of them.
func (r *Renderer) nameList(lang string, names []string) string {
	switch n := len(names); {
	case n > maxSettleLines:
		return r.Catalog.Message(lang, "notify_restart_list_more", map[string]any{"hosts": strings.Join(names[:maxSettleLines], ", "), "n": n - maxSettleLines})
	case n > 1:
		return r.Catalog.Message(lang, "notify_restart_list_last", map[string]any{"a": strings.Join(names[:n-1], ", "), "b": names[n-1]})
	}
	return strings.Join(names, "")
}

// settleLines lists things by their titles, one per line, at most maxSettleLines, then "and N
// more". In the summary each line carries its incident's link, as an opening does.
func (r *Renderer) settleLines(lang string, out []incident.Snapshot, links bool) string {
	var lines []string
	for i, s := range out {
		if i == maxSettleLines {
			lines = append(lines, "• "+r.Catalog.Message(lang, "notify_settle_more", map[string]any{"n": len(out) - maxSettleLines}))
			break
		}
		line := "• " + joinSentences(r.Situation(lang, s), "")
		if link := r.Link(s.ID); links && link != "" {
			line += " " + link
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

func (r *Renderer) loc() *time.Location {
	if r.Location == nil {
		return time.UTC
	}
	if l := r.Location(); l != nil {
		return l
	}
	return time.UTC
}

// SettleSample is what the settling's variables look like, for the template preview.
func (r *Renderer) SettleSample(lang, event string, vars map[string]string) {
	stopped := time.Date(2026, 12, 2, 15, 59, 0, 0, r.loc())
	ps := payloadSettle{Start: stopped.Add(7 * time.Minute), StoppedAt: stopped, UncleanStop: true,
		UncleanHosts: []string{"pve1", "web1"}, LeftOff: []string{"lab1"},
		Outage: &incident.OutageSummary{StartedAt: stopped, HostsBack: 6, Machines: []string{"pve1", "web1"}},
		Out:    []incident.Snapshot{{ID: 42, Root: "host:nas2", RootName: "nas2", Severity: "critical", OpenedAt: stopped.Add(7 * time.Minute)}}}
	r.lifecycle(vars, lang, payload{Event: event, Settle: &ps, SettleUntil: &stopped})
}

// webhookSettle is a settling message's facts as lists (FR-011).
type webhookSettle struct {
	CameBackAt   time.Time           `json:"came_back_at"`
	StoppedAt    *time.Time          `json:"stopped_at"`
	UncleanStop  bool                `json:"unclean_stop"`
	UncleanHosts []string            `json:"unclean_hosts"`
	StillOut     *[]webhookSettleOut `json:"still_out,omitempty"` // settling
	NotBack      *[]webhookSettleOut `json:"not_back,omitempty"`  // settled
	LeftOff      []string            `json:"left_off"`

	Outage *incident.OutageSummary `json:"outage"` // the possible power cut; null when there is none (spec 119)
}

type webhookSettleOut struct {
	Object   string    `json:"object"`
	Name     string    `json:"name"`
	Title    string    `json:"title" i18n:"translated"`
	Severity string    `json:"severity"`
	Since    time.Time `json:"since"`
	Incident *int64    `json:"incident_id,omitempty"` // settled: the incident that opened
	URL      *string   `json:"url,omitempty"`
}

func (s *Service) webhookSettle(lang, event string, ps payloadSettle) *webhookSettle {
	w := &webhookSettle{CameBackAt: ps.Start, UncleanStop: ps.UncleanStop, UncleanHosts: nonNilStrings(ps.UncleanHosts), LeftOff: nonNilStrings(ps.LeftOff), Outage: ps.Outage}
	if !ps.StoppedAt.IsZero() {
		at := ps.StoppedAt
		w.StoppedAt = &at
	}
	out := []webhookSettleOut{}
	for _, o := range ps.Out {
		line := webhookSettleOut{Object: o.Root, Name: o.RootName, Title: s.Renderer.Situation(lang, o), Severity: o.Severity, Since: o.OpenedAt.UTC()}
		if o.ID != 0 {
			id := o.ID
			line.Incident = &id
			if link := s.Renderer.Link(id); link != "" {
				line.URL = &link
			}
		}
		out = append(out, line)
	}
	if event == incident.EventSettling {
		w.StillOut = &out
	} else {
		w.NotBack = &out
	}
	return w
}

func nonNilStrings(l []string) []string {
	if l == nil {
		return []string{}
	}
	return l
}
