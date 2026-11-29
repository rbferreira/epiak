// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package notify

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/rbferreira/epiak/internal/i18n"
	"github.com/rbferreira/epiak/internal/incident"
	"github.com/rbferreira/epiak/internal/inventory"
)

// Template events (contracts/templates.md). The first group are incident events; the headers and
// lines are parts of edited messages; the last group has no incident.
var Events = []string{
	incident.EventOpened, incident.EventReminder, incident.EventUnstable, incident.EventStillDown,
	incident.EventResolved, "resolved_header", "acknowledged_line", "merged_header", incident.EventWatch,
	"started", "restarted", "stopping", "test",
}

// Variables a template may use (contracts/templates.md).
var Variables = []string{
	"severity_marker", "severity_name", "target", "event", "reason", "impacted_count", "impacted_list",
	"started_at", "duration", "acknowledged_by", "changes", "summary", "incident_id", "merged_into", "link",
	"epiak_version", "downtime",
	"last_fix", "runbook", "knowledge_link", // spec 009
	"probable_cause", // spec 010
	"watch",          // spec 090
}

func isEvent(e string) bool    { return slices.Contains(Events, e) }
func isVariable(v string) bool { return slices.Contains(Variables, v) }

// maxFirstLine keeps the first line inside a phone notification preview (ADR-0005).
const maxFirstLine = 64

// markers show severity by color in the first line (ADR-0005).
var markers = map[string]string{
	inventory.Critical: "🔴", inventory.High: "🟠", inventory.Medium: "🟡", inventory.Info: "🔵",
}

// Renderer turns events into text in a channel's language.
type Renderer struct {
	Catalog  *i18n.Catalog
	Version  string
	Location func() *time.Location
	BaseURL  func() string // Epiak's public address, or ""
	// Knowledge fills {last_fix}, {runbook} and {knowledge_link} for an incident (spec 009); nil
	// leaves them empty, so their lines are dropped.
	Knowledge func(ctx context.Context, lang string, s incident.Snapshot) map[string]string
	// Cause is the probable cause of an incident in lang (spec 010): the model's text or the first
	// candidate; wait lets it wait for the rules until shortly after the opening. nil or "" drops
	// the {probable_cause} line.
	Cause func(ctx context.Context, lang string, s incident.Snapshot, wait bool) string
}

// addCause fills {probable_cause} for an incident.
func (r *Renderer) addCause(ctx context.Context, lang string, s incident.Snapshot, vars map[string]string, wait bool) {
	if r.Cause == nil || s.ID == 0 {
		return
	}
	if text := r.Cause(ctx, lang, s, wait); text != "" {
		vars["probable_cause"] = r.Catalog.Message(lang, "notify_probable_cause", map[string]any{"cause": text})
	}
}

// addKnowledge merges the knowledge variables of an incident into vars.
func (r *Renderer) addKnowledge(ctx context.Context, lang string, s incident.Snapshot, vars map[string]string) {
	if r.Knowledge == nil {
		return
	}
	for k, v := range r.Knowledge(ctx, lang, s) {
		vars[k] = v
	}
}

// KnowledgeSample is what the knowledge variables look like, for the template preview.
func (r *Renderer) KnowledgeSample(lang string, vars map[string]string) {
	msg := func(code string, p map[string]any) string { return r.Catalog.Message(lang, code, p) }
	vars["last_fix"] = msg("notify_last_fix", map[string]any{"fix": msg("notify_sample_fix", nil)})
	vars["probable_cause"] = msg("notify_probable_cause", map[string]any{"cause": msg("notify_sample_cause", nil)})
	vars["watch"] = msg("notify_sample_watch", nil)
	vars["runbook"] = msg("notify_runbook", map[string]any{"title": msg("notify_sample_runbook", nil), "link": "https://wiki.example.com/runbooks/web"})
	if link := r.Link(42); link != "" {
		vars["knowledge_link"] = msg("notify_knowledge_link", map[string]any{"link": link + "#knowledge"})
	}
}

// Template returns the text of event for a channel: its override, or the default of its
// language.
func (r *Renderer) Template(c Channel, event string) string {
	if t, ok := c.Templates[event]; ok {
		return t
	}
	return r.Catalog.Message(c.Language, "notify_tpl_"+event, nil)
}

// Link is the address of an incident in Epiak, or "" without a public address.
func (r *Renderer) Link(id int64) string {
	base := strings.TrimSuffix(r.BaseURL(), "/")
	if base == "" || id == 0 {
		return ""
	}
	return base + "/incidents/" + strconv.FormatInt(id, 10)
}

// Vars computes every variable for an incident snapshot, in lang.
func (r *Renderer) Vars(lang string, s incident.Snapshot, now time.Time) map[string]string {
	msg := func(code string, params map[string]any) string { return r.Catalog.Message(lang, code, params) }
	end := now
	if s.ResolvedAt != nil {
		end = *s.ResolvedAt
	}
	v := map[string]string{
		"severity_marker": markers[s.Severity],
		"severity_name":   msg("notify_severity_"+s.Severity, nil),
		"target":          r.Name(lang, s.RootName),
		"event":           msg("notify_event_"+kindOf(s.Root), nil),
		"reason":          r.Reason(lang, s.Reason),
		"started_at":      Stamp(s.OpenedAt, r.Location()),
		"duration":        Duration(end.Sub(s.OpenedAt)),
		"incident_id":     strconv.FormatInt(s.ID, 10),
		"link":            r.Link(s.ID),
		"epiak_version":   r.Version,
		"changes":         strconv.Itoa(s.Changes),
	}
	if s.ImpactedCount > 0 {
		v["impacted_count"] = msg("notify_impacted_count", map[string]any{"count": s.ImpactedCount})
		var names []string
		for i, imp := range s.Impacted {
			if i == 5 {
				names = append(names, fmt.Sprintf("+%d", len(s.Impacted)-5))
				break
			}
			names = append(names, imp.Name)
		}
		v["impacted_list"] = msg("notify_impacted_list", map[string]any{"list": strings.Join(names, ", ")})
	}
	if s.AcknowledgedBy != nil {
		v["acknowledged_by"] = *s.AcknowledgedBy
	}
	if s.MergedInto != nil {
		v["merged_into"] = strconv.FormatInt(*s.MergedInto, 10)
	}
	if s.Changes > 0 {
		v["summary"] = msg("notify_summary_changes", map[string]any{"changes": s.Changes, "duration": v["duration"]})
	}
	// Closed without recovering: the resolved message must not read as if it had come back.
	if s.Resolution != nil && (*s.Resolution == incident.Removed || *s.Resolution == incident.NoData) {
		v["summary"] = msg("notify_summary_"+*s.Resolution, nil)
	}
	return v
}

// Away fills {downtime} of a started or restarted message: how long Epiak was stopped, or about
// how long it was away after a crash. Nothing when unknown, so its line is dropped.
func (r *Renderer) Away(vars map[string]string, lang, event string, downS int64) {
	if downS <= 0 || (event != "started" && event != "restarted") {
		return
	}
	vars["downtime"] = r.Catalog.Message(lang, "notify_downtime_"+event, map[string]any{"duration": Duration(time.Duration(downS) * time.Second)})
}

// kindOf is the kind of object a key names, for the wording of {event}.
func kindOf(key string) string {
	switch {
	case strings.HasSuffix(key, "/blips"):
		return "blips"
	case strings.HasSuffix(key, "/notice"):
		return "notice"
	case strings.HasPrefix(key, "threshold:"):
		return "threshold"
	case strings.HasPrefix(key, "target:"):
		return "target"
	case strings.HasPrefix(key, "agent:"):
		return "agent"
	case strings.HasPrefix(key, "epiak:"):
		return "epiak"
	case strings.HasPrefix(key, "proxmox:"), strings.HasPrefix(key, "coolify:"), strings.HasPrefix(key, "plugin:"):
		// A reader's own incident: the cluster may be fine, Epiak cannot read it (#256).
		k, _, _ := strings.Cut(key, ":")
		return k
	}
	return "down"
}

// Name translates the coded name of an object Epiak names itself, a package threshold's
// ("@linux_filesystem_used|web1|/var"); other names are shown as they are.
func (r *Renderer) Name(lang, name string) string {
	if !strings.HasPrefix(name, "@") {
		return name
	}
	code, rest, _ := strings.Cut(name[1:], "|")
	params := map[string]any{}
	for i, p := range strings.Split(rest, "|") {
		params[strconv.Itoa(i+1)] = p
	}
	return r.Catalog.Message(lang, "notify_name_"+code, params)
}

// Reason translates reasons Epiak writes itself ("@code|param|…"); others are shown as they are.
func (r *Renderer) Reason(lang, reason string) string {
	code, rest, ok := strings.Cut(strings.TrimPrefix(reason, "@"), "|")
	if !strings.HasPrefix(reason, "@") {
		return reason
	}
	if !ok {
		return r.Catalog.Message(lang, "notify_reason_"+code, nil)
	}
	params := map[string]any{}
	for i, p := range strings.Split(rest, "|") {
		params[strconv.Itoa(i+1)] = r.nested(lang, p)
	}
	// A threshold may have words of its own ("the unit failed"), by its package and name.
	if id, ok := params["5"].(string); code == "threshold" && ok && id != "" {
		if own := r.Catalog.Message(lang, "notify_reason_threshold_"+id, params); own != "notify_reason_threshold_"+id {
			return own
		}
	}
	if code == "threshold" { // value, unit, comparison, threshold
		switch unit := fmt.Sprint(params["2"]); unit {
		case "percent":
			params["2"] = "%"
		case "":
		default:
			params["2"] = " " + unit
		}
	}
	if code == "speed_down_below" || code == "speed_up_below" { // measured, needed, contracted
		// Speeds as the reader writes numbers: "424,5" in Portuguese, and no "630.0" (#276). The
		// tenth stays, so a speed just under what the plan needs never reads as equal to it.
		for _, k := range []string{"1", "2", "3"} {
			params[k] = decimal(lang, fmt.Sprint(params[k]))
		}
	}
	if code == "blips" { // count and window in seconds
		if secs, err := strconv.Atoi(fmt.Sprint(params["2"])); err == nil {
			params["2"] = Duration(time.Duration(secs) * time.Second)
		}
	}
	return r.Catalog.Message(lang, "notify_reason_"+code, params)
}

// decimal writes a stored number ("424.5", "630.0", "900") with at most one decimal, dropping a
// zero one, and the comma where the language uses it. Anything else is returned as it is.
func decimal(lang, v string) string {
	f, err := strconv.ParseFloat(v, 64)
	if err != nil {
		return v
	}
	out := strings.TrimSuffix(strconv.FormatFloat(f, 'f', 1, 64), ".0")
	if p, _, _ := strings.Cut(lang, "-"); p == "pt" {
		out = strings.Replace(out, ".", ",", 1)
	}
	return out
}

// nested translates a parameter that is itself a coded reason, as i18n.Coded writes one inside
// another ("@webhook_http/500": the "|" of the inner one became "/"). Anything else, including a
// text that merely starts with "@", is returned as it is.
func (r *Renderer) nested(lang, p string) string {
	rest, ok := strings.CutPrefix(p, "@")
	if !ok {
		return p
	}
	code, _, _ := strings.Cut(rest, "/")
	if !r.Catalog.Has("notify_reason_" + code) {
		return p
	}
	return r.Reason(lang, strings.ReplaceAll(p, "/", "|"))
}

// Render fills tmpl with vars and applies the first-line rule: within maxFirstLine characters,
// dropping {impacted_count} first and then cutting the text after the target, never the marker
// or the target. Lines left empty by missing variables are removed.
func Render(tmpl string, vars map[string]string) string {
	fill := func(t string) string {
		return variableRegex.ReplaceAllStringFunc(t, func(m string) string { return vars[m[1:len(m)-1]] })
	}
	first, rest, _ := strings.Cut(tmpl, "\n")
	line := tidy(fill(first))
	if utf8.RuneCountInString(line) > maxFirstLine {
		line = tidy(fill(strings.ReplaceAll(first, "{impacted_count}", "")))
	}
	if utf8.RuneCountInString(line) > maxFirstLine {
		keep := tidy(fill(cutAfterTarget(first)))
		room := maxFirstLine - utf8.RuneCountInString(keep) - 1
		tail := []rune(strings.TrimPrefix(line, keep))
		if room > 0 && len(tail) > room {
			line = keep + string(tail[:room]) + "…"
		} else if room <= 0 {
			line = keep
		}
	}
	out := []string{line}
	for _, l := range strings.Split(rest, "\n") {
		if l == "" && rest == "" {
			continue
		}
		filled := tidy(fill(l))
		if filled == "" && strings.TrimSpace(l) != "" {
			continue // only variables, all empty
		}
		out = append(out, filled)
	}
	return strings.TrimRight(strings.Join(out, "\n"), "\n")
}

// cutAfterTarget keeps a template line up to and including {target}.
func cutAfterTarget(line string) string {
	i := strings.Index(line, "{target}")
	if i < 0 {
		return line
	}
	return line[:i+len("{target}")]
}

// tidy removes separators left dangling by empty variables and doubled spaces.
func tidy(s string) string {
	for strings.Contains(s, "  ") {
		s = strings.ReplaceAll(s, "  ", " ")
	}
	return strings.TrimRight(strings.TrimSpace(s), " ·:-")
}

// Duration formats d in its two largest units: "45s", "12m", "1h 12m", "2d 3h".
func Duration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	d = d.Round(time.Second)
	days, d := d/(24*time.Hour), d%(24*time.Hour)
	hours, d := d/time.Hour, d%time.Hour
	mins, secs := d/time.Minute, (d%time.Minute)/time.Second
	switch {
	case days > 0:
		return fmt.Sprintf("%dd %dh", days, hours)
	case hours > 0:
		return fmt.Sprintf("%dh %dm", hours, mins)
	case mins > 0:
		return fmt.Sprintf("%dm", mins)
	}
	return fmt.Sprintf("%ds", secs)
}

// Stamp is a time in Epiak's zone with the zone written after it, "2026-11-17 21:48 -03": a message
// read on a phone in another zone, or sent while the zone is the machine's UTC, says so (#247).
func Stamp(t time.Time, loc *time.Location) string {
	if loc == nil {
		loc = time.UTC
	}
	return t.In(loc).Format("2006-01-02 15:04 MST")
}
