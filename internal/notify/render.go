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
	"github.com/rbferreira/epiak/internal/kfault"
	"github.com/rbferreira/epiak/internal/oomwhere"
)

// Template events (contracts/templates.md). The first group are incident events; the headers and
// lines are parts of edited messages; the last group has no incident.
var Events = []string{
	incident.EventOpened, incident.EventReminder, incident.EventUnstable, incident.EventStillDown,
	incident.EventResolved, "resolved_header", "acknowledged_line", "merged_header", incident.EventWatch,
	"started", "restarted", "stopping", "test",
	incident.EventSettling, incident.EventSettled, // spec 101: the partial and the summary after an outage
	incident.EventHostRestarted, // spec 116: one message says a restart
}

// Variables a template may use (contracts/templates.md).
var Variables = []string{
	"severity_marker", "severity_name", "target", "event", "reason", "impacted_count", "impacted_list",
	"started_at", "duration", "acknowledged_by", "changes", "summary", "incident_id", "merged_into", "link",
	"epiak_version", "downtime",
	"last_fix", "runbook", "knowledge_link", // spec 009
	"probable_cause", // spec 010
	"watch",          // spec 090
	"outcome",        // spec 099: resolved, or closed when it did not come back
	"title",          // spec 099: the situation as a sentence ("O host web1 está com pouca memória")
	"closing",        // spec 099: what ended or was done ("O host web1 voltou a responder")
	"closed_after",   // spec 099: "O incidente foi encerrado após 12 min."
	"subject",        // spec 099: who the incident is about, by kind ("O host web1")
	"changes_line",   // spec 099: how often an unstable incident went down and up, as a sentence
	// Spec 101: a start that settles, and the settling's partial and summary.
	"settle_wait", "stopped_at", "unclean_hosts", "unclean_count", "still_out", "still_out_count",
	"not_back", "not_back_count", "left_off", "settling_head", "settle_rest", "settled_head", "settled_tail",
	// Spec 116: a host restart message.
	"restart_text",
}

// An info incident is seen, not taken (spec 117): its button says "Got it" and the line that follows
// the press says the person has seen it. The callback is the same. The seen line is not an event a
// channel edits: it always has the catalog's sentence.
func ackButtonKey(severity string) string {
	if severity == inventory.Info {
		return "notify_button_seen"
	}
	return "notify_button_ack"
}

func ackLineEvent(severity string) string {
	if severity == inventory.Info {
		return "acknowledged_line_info"
	}
	return "acknowledged_line"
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
	// HostOf is the host an object belongs to, as the incident engine knows it, and whether it knows
	// the object at all (spec 099): a check's name is not reliable for it. nil: the name is used.
	HostOf func(key string) (host string, known bool)
	// ContainerTitle is the name a person knows a container by (its Coolify resource, spec 098), or
	// "" to keep its own name; nil keeps every container's own name (spec 099).
	ContainerTitle func(host, name string) string
	// OOMKills are the kills a host's agent reported in a window, with their places named (issue
	// #329); nil, or none found, leaves the generic sentences. A zero to leaves the end open.
	OOMKills func(host string, from, to time.Time) []oomwhere.Kill
	// KernelFault is what a host's agent read in the kernel log about the incident of one of its
	// fault flags that opened at opened and closed at until, zero while open (specs 120 and 121); nil, or
	// nothing found, leaves the generic sentence.
	KernelFault func(host, flag string, opened, until time.Time) kfault.Found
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
		if event == incident.EventResolved {
			return upgradeClosing(t)
		}
		return t
	}
	return r.Catalog.Message(c.Language, "notify_tpl_"+event, nil)
}

// oldClosings are the closing lines of templates written before spec 099 (the defaults of 0.1.1
// and "{target}: {summary}"): glued to a closing sentence they read "web1: alex disabled the host
// web1." or "web1 resolved after 12 min" for a host that was only switched off. Each becomes the
// closing as the default now writes it.
var oldClosings = []struct{ old, now string }{
	{"{target} resolvido após {duration}\n{summary}", "{closing}\n{closed_after}\n{changes_line}"},
	{"{target} resolved after {duration}\n{summary}", "{closing}\n{closed_after}\n{changes_line}"},
	{"{target} resolvido após {duration}", "{closing}\n{closed_after}"},
	{"{target} resolved after {duration}", "{closing}\n{closed_after}"},
	{"{target}: {summary}", "{closing}\n{closed_after}"},
}

// upgradeClosing rewrites the old closing lines of a channel's own template (oldClosings).
func upgradeClosing(t string) string {
	for _, o := range oldClosings {
		if strings.Contains(t, o.old) {
			return strings.Replace(t, o.old, o.now, 1)
		}
	}
	return t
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
	f := r.oomLook(s) // the kernel log is read once for the title, the situation and the reason
	title, reason := r.titleOf(lang, s, f), r.reasonOf(lang, s, f)
	situation := title
	if !f.ok {
		situation = r.situation(lang, s)
	}
	v := map[string]string{
		"severity_marker": markers[s.Severity],
		"severity_name":   msg("notify_severity_"+s.Severity, nil),
		"target":          title,
		"event":           r.event(lang, s),
		"reason":          reason,
		"started_at":      Stamp(s.OpenedAt, r.Location()),
		"duration":        Duration(end.Sub(s.OpenedAt)),
		"incident_id":     strconv.FormatInt(s.ID, 10),
		"link":            r.Link(s.ID),
		"epiak_version":   r.Version,
		"changes":         strconv.Itoa(s.Changes),
		"outcome":         msg("notify_outcome_resolved", nil),
		"title":           situation,
		"subject":         sentence(r.subject(lang, s)),
	}
	if s.ImpactedCount > 0 {
		v["impacted_count"] = msg("notify_impacted_count", map[string]any{"count": s.ImpactedCount})
		var names []string
		for i, imp := range s.Impacted {
			if i == 5 {
				names = append(names, fmt.Sprintf("+%d", len(s.Impacted)-5))
				break
			}
			names = append(names, r.Name(lang, imp.Name))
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
		// Changes counts every step down and every step up; the sentence counts the times it went down.
		code, times := "notify_summary_changes_other", (s.Changes+1)/2
		if times == 1 {
			code = "notify_summary_changes_one"
		}
		v["summary"] = msg(code, map[string]any{"changes": times, "duration": v["duration"], "subject": v["subject"]})
		v["changes_line"] = v["summary"]
	}
	// How it ended (MESSAGES.md, rule 4): what ended or was done, then that the incident closed
	// and after how long. Closed without coming back is "closed", not "resolved".
	{ // only the closing's templates use these
		what, closed := r.Closing(lang, s)
		v["closing"] = what
		// {summary} says why it closed when it did not come back, for templates that use it alone;
		// the old closing lines are rewritten (upgradeClosing). A recovery keeps its own summary.
		if s.Resolution != nil && *s.Resolution != incident.Recovered && what != "" {
			v["summary"] = joinSentences(what, "")
		}
		switch {
		case closed == "":
		case s.EndRecoveryS > 0:
			v["closed_after"] = msg("notify_closed_stable_after", map[string]any{"stable": Duration(time.Duration(s.EndRecoveryS) * time.Second), "duration": v["duration"]})
		case closed == msg("notify_closed", nil):
			v["closed_after"] = msg("notify_closed_after", map[string]any{"duration": v["duration"]})
		default:
			v["closed_after"] = closed
		}
		// A closing that is about the host (it switched off, was disabled or removed) names what
		// closed, since its first sentence does not; and says every incident that event closed in
		// this one message (issue 832).
		if s.Resolution != nil && closed != "" && (*s.Resolution == incident.OnDemand || *s.Resolution == incident.Disabled || s.EndRemovedHost != "") {
			if len(s.EndWith) > 0 {
				v["closed_after"] = msg("notify_closed_together", map[string]any{"n": len(s.EndWith) + 1, "list": r.closedList(lang, s)})
			} else if part := r.Part(lang, s); part != "" {
				v["closed_after"] = msg("notify_closed_part_after", map[string]any{"part": part, "duration": v["duration"]})
			}
		}
		if s.Resolution != nil && *s.Resolution != incident.Recovered {
			v["outcome"] = msg("notify_outcome_closed", nil) // it did not get resolved: it was closed
		}
	}
	return v
}

// closedList names s and the incidents that closed with it, each as a host's row calls it ("porta
// nova tcp/8554") or by its subject, the first maxRestartOthers and then how many more.
func (r *Renderer) closedList(lang string, s incident.Snapshot) string {
	items := make([]string, 0, len(s.EndWith)+1)
	for _, p := range append([]incident.Peer{{Root: s.Root, RootName: s.RootName}}, s.EndWith...) {
		one := incident.Snapshot{Root: p.Root, RootName: p.RootName}
		if part := r.Part(lang, one); part != "" {
			items = append(items, part)
		} else {
			items = append(items, r.subject(lang, one))
		}
	}
	if len(items) > maxRestartOthers {
		return r.Catalog.Message(lang, "notify_restart_list_more", map[string]any{
			"hosts": strings.Join(items[:maxRestartOthers], ", "), "n": len(items) - maxRestartOthers})
	}
	return r.Catalog.Message(lang, "notify_restart_list_last", map[string]any{
		"a": strings.Join(items[:len(items)-1], ", "), "b": items[len(items)-1]})
}

// Away fills {downtime} of a started or restarted message: how long Epiak was stopped, or about
// how long it was away after a crash. Nothing when unknown, so its line is dropped.
func (r *Renderer) Away(vars map[string]string, lang, event string, downS int64) {
	if downS <= 0 || (event != "started" && event != "restarted") {
		return
	}
	vars["downtime"] = r.Catalog.Message(lang, "notify_downtime_"+event, map[string]any{"duration": Duration(time.Duration(downS) * time.Second)})
}

// event is the words after the title in a first line: what happened to the object. A package
// threshold's title already says it ("Low memory on web1"), so it has none (spec 099).
func (r *Renderer) event(lang string, s incident.Snapshot) string {
	kind := kindOf(s.Root)
	if kind == "threshold" && strings.HasPrefix(s.RootName, "@") {
		return ""
	}
	return r.Catalog.Message(lang, "notify_event_"+kind, nil)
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
	parts := strings.Split(rest, "|")
	params := map[string]any{}
	for i, p := range parts {
		params[strconv.Itoa(i+1)] = p
	}
	// A container is called what a person calls it, its Coolify resource, never its uuid (#323).
	if (code == "container" || strings.HasPrefix(code, "linux_container_")) && len(parts) >= 2 && r.ContainerTitle != nil {
		if t := r.ContainerTitle(parts[0], parts[1]); t != "" {
			params["2"] = t
		}
	}
	// A firewall's loss, a kernel's fault flag, a UniFi port are said in words, not by their code.
	if len(parts) >= 2 {
		word := map[string]string{"linux_firewall_reduced": "notify_firewall_", "linux_kernel_fault": "notify_kernel_fault_"}[code]
		if word != "" && r.Catalog.Has(word+parts[1]) {
			params["2"] = r.Catalog.Message(lang, word+parts[1], nil)
		}
		if strings.HasPrefix(code, "unifi_port_") {
			params["2"] = r.portLabel(lang, parts[1])
		}
		if code == "linux_unit_failed" || code == "linux_task_failed" { // "chronyd", not "chronyd.service": what a person calls it
			params["2"] = strings.TrimSuffix(parts[1], ".service")
		}
	}
	out := r.Catalog.Message(lang, "notify_name_"+code, params)
	if code == "container" || code == "docker" {
		return out // a name, not a situation
	}
	return sentence(out) // a package's limit names a situation as a sentence (MESSAGES.md)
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
	// A count is a whole number said with its unit ("3 vezes", "9 dias"), never "3,00".
	if v, ok := params["1"].(string); ok && code == "threshold" {
		if n, ok := wholeNumber(v); ok {
			params["times"], params["days"], params["hours"] = r.times(lang, n), r.unit(lang, "days", n), r.unit(lang, "hours", n)
		}
	}
	// A count of things that happened is a whole number with its noun: "8 times", never "8.00".
	if id, _ := params["5"].(string); code == "threshold" && countThresholds[id] {
		if n, ok := wholeNumber(params["1"]); ok {
			params["1"] = r.times(lang, n)
		}
	}
	if code == "threshold" { // the value and the limit as the reader writes numbers: 4,2 in Portuguese
		if v, ok := params["4"].(string); ok {
			if n, ok := wholeNumber(v); ok {
				params["limit_hours"] = r.unit(lang, "hours", n)
			}
		}
		for _, k := range []string{"1", "4"} {
			if v, ok := params[k].(string); ok {
				params[k] = localNumber(lang, trimZeros(v))
			}
		}
		// An exit code: what it usually means, then the code as a detail (137: killed).
		if id, _ := params["5"].(string); id == "linux_container_exited" {
			params["how"] = r.Catalog.Message(lang, "notify_exit_other", nil)
			if v, ok := params["1"].(string); ok && r.Catalog.Has("notify_exit_"+v) {
				params["how"] = r.Catalog.Message(lang, "notify_exit_"+v, nil)
			}
		}
	}
	if code == "coolify_status" { // Coolify's words for a state ("exited:unhealthy"), in the reader's language
		if v, ok := params["1"].(string); ok {
			words := strings.Split(v, ":")
			for i, w := range words {
				if r.Catalog.Has("notify_status_" + w) {
					words[i] = r.Catalog.Message(lang, "notify_status_"+w, nil)
				}
			}
			params["1"] = strings.Join(words, ", ")
		}
	}
	// A threshold may have words of its own ("the unit failed"), by its package and name.
	if id, ok := params["5"].(string); code == "threshold" && ok && id != "" {
		if own := r.Catalog.Message(lang, "notify_reason_threshold_"+id, params); own != "notify_reason_threshold_"+id {
			return own
		}
	}
	if code == "threshold" { // value, unit, comparison, threshold
		switch unit, _ := params["2"].(string); unit {
		case "percent":
			params["2"] = "%"
		case "":
			params["2"] = ""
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
	if code == "tls_expires" { // the days left, with their unit: "1 day", "less than a day"
		if n, ok := wholeNumber(params["1"]); ok {
			params["1"] = r.unit(lang, "days", n)
			if n == 0 {
				params["1"] = r.Catalog.Message(lang, "notify_less_than_a_day", nil)
			}
		}
	}
	if code == "blips" { // count and window in seconds
		if secs, err := strconv.Atoi(fmt.Sprint(params["2"])); err == nil {
			params["2"] = Duration(time.Duration(secs) * time.Second)
		}
	}
	if code == "clock_behind" { // how far behind, in seconds
		if secs, err := strconv.Atoi(fmt.Sprint(params["1"])); err == nil {
			params["1"] = Duration(time.Duration(secs) * time.Second)
		}
	}
	return r.Catalog.Message(lang, "notify_reason_"+code, params)
}

// localNumber writes a number with the decimal comma where the language uses it, digits unchanged.
func localNumber(lang, v string) string {
	if _, err := strconv.ParseFloat(v, 64); err != nil {
		return v
	}
	if p, _, _ := strings.Cut(lang, "-"); p == "pt" {
		return strings.Replace(v, ".", ",", 1)
	}
	return v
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
		return variableRegex.ReplaceAllStringFunc(t, func(m string) string {
			v := vars[m[1:len(m)-1]]
			if strings.HasSuffix(v, ":") { // a variable's own colon introduces what follows: not a dangling separator
				v = v[:len(v)-1] + keptColon
			}
			return v
		})
	}
	first, rest, _ := strings.Cut(tmpl, "\n")
	line := tidy(fill(first))
	if utf8.RuneCountInString(line) > maxFirstLine {
		line = tidy(fill(strings.ReplaceAll(first, "{impacted_count}", "")))
	}
	if utf8.RuneCountInString(line) > maxFirstLine {
		keep := tidy(fill(cutAfterTarget(strings.ReplaceAll(first, "{impacted_count}", ""))))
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
	return strings.ReplaceAll(strings.TrimRight(strings.Join(out, "\n"), "\n"), keptColon, ":")
}

// keptColon stands for a colon that ends a variable's value while a line is tidied.
const keptColon = "\uE000"

// cutAfterTarget keeps a template line up to and including {target}.
func cutAfterTarget(line string) string {
	end := -1
	for _, v := range []string{"{target}", "{title}", "{closing}", "{subject}"} {
		if i := strings.Index(line, v); i >= 0 && (end < 0 || i+len(v) < end) {
			end = i + len(v) // the earliest of them in the line
		}
	}
	if end < 0 {
		return line
	}
	return line[:end]
}

// joinSentences joins a closing's two sentences: a period after the first unless it ends one.
func joinSentences(what, tail string) string {
	what = strings.TrimSpace(what)
	if what != "" && !strings.ContainsAny(what[len(what)-1:], ".!?") {
		what += "."
	}
	if tail == "" {
		return what
	}
	return what + " " + tail
}

// tidy removes separators left dangling by empty variables and doubled spaces.
func tidy(s string) string {
	for strings.Contains(s, "  ") {
		s = strings.ReplaceAll(s, "  ", " ")
	}
	return strings.TrimRight(strings.TrimSpace(s), " ·:-")
}

// Duration formats d in its two largest units, as every screen writes it: "45 s", "12 min",
// "1 h 12 min", "2 d 3 h" (MESSAGES.md).
func Duration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	d = d.Round(time.Second)
	days, d := d/(24*time.Hour), d%(24*time.Hour)
	hours, d := d/time.Hour, d%time.Hour
	mins, secs := d/time.Minute, (d%time.Minute)/time.Second
	switch {
	case days > 0 && hours > 0:
		return fmt.Sprintf("%d d %d h", days, hours)
	case days > 0:
		return fmt.Sprintf("%d d", days)
	case hours > 0 && mins > 0:
		return fmt.Sprintf("%d h %d min", hours, mins)
	case hours > 0:
		return fmt.Sprintf("%d h", hours)
	case mins > 0:
		return fmt.Sprintf("%d min", mins)
	}
	return fmt.Sprintf("%d s", secs)
}

// Stamp is a time in Epiak's zone with the zone written after it, "2026-11-17 21:48 -03": a message
// read on a phone in another zone, or sent while the zone is the machine's UTC, says so (#247).
func Stamp(t time.Time, loc *time.Location) string {
	if loc == nil {
		loc = time.UTC
	}
	return t.In(loc).Format("2006-01-02 15:04 MST")
}

// countThresholds are the package thresholds whose value is a count of things that happened.
var countThresholds = map[string]bool{
	"linux_oom_kill": true, "linux_oom_kill_many": true, "linux_container_oom_killed": true, "linux_container_restart_loop": true,
}

// wholeNumber reads a stored count ("8", "8.00") as an integer.
func wholeNumber(v any) (int, bool) {
	f, err := strconv.ParseFloat(strings.TrimSpace(fmt.Sprint(v)), 64)
	if err != nil || f < 0 || f > 1e9 {
		return 0, false
	}
	return int(f + 0.5), true
}

// unit says a whole number with its unit, singular or plural: "1 day", "9 days" ("1 dia").
func (r *Renderer) unit(lang, unit string, n int) string {
	code := "notify_" + unit + "_other"
	if n == 1 {
		code = "notify_" + unit + "_one"
	}
	return r.Catalog.Message(lang, code, map[string]any{"n": n})
}

// trimZeros drops the zeros a stored number carries after its point ("3.00" is "3", "4.20" is
// "4.2"); anything else is returned as it is.
func trimZeros(v string) string {
	if !strings.Contains(v, ".") {
		return v
	}
	if _, err := strconv.ParseFloat(v, 64); err != nil {
		return v
	}
	return strings.TrimSuffix(strings.TrimRight(v, "0"), ".")
}

// times says how many times: "1 time", "8 times" ("1 vez", "8 vezes").
func (r *Renderer) times(lang string, n int) string {
	code := "notify_times_other"
	if n == 1 {
		code = "notify_times_one"
	}
	return r.Catalog.Message(lang, code, map[string]any{"n": n})
}

// oomWindow is how far before an out-of-memory incident opened its kills can be: the count it
// watches is over the last 30 minutes.
const oomWindow = 35 * time.Minute

// oomAfter is how long after it opened the kills still belong to an incident's sentence: the ones
// that raised it, not whatever the host went on to suffer while it stayed open.
const oomAfter = 5 * time.Minute

// oomSummary finds what the incident of the oom_kill or oom_kill_many threshold of a host is
// about: the kills its agent reported around the moment it opened, open or closed alike, so its
// sentence keeps describing the event that raised it.
func (r *Renderer) oomSummary(s incident.Snapshot) (host string, sum oomwhere.Summary, ok bool) {
	if r.OOMKills == nil || !strings.HasPrefix(s.RootName, "@linux_oom_kill") {
		return "", sum, false
	}
	code, rest, _ := strings.Cut(s.RootName[1:], "|")
	host, _, _ = strings.Cut(rest, "|")
	if (code != "linux_oom_kill" && code != "linux_oom_kill_many") || host == "" {
		return "", sum, false
	}
	sum, ok = oomwhere.Summarize(r.OOMKills(host, s.OpenedAt.Add(-oomWindow), s.OpenedAt.Add(oomAfter)))
	return host, sum, ok
}

// place is where a cgroup that hit its limit is, in words a person knows it by: the guest's or the
// container's name, the service without its suffix, or the id when Epiak does not know the name.
func (r *Renderer) place(lang, host string, sum oomwhere.Summary) string {
	name := sum.Name
	switch sum.Kind {
	case oomwhere.KindLXC:
		if name == "" {
			return r.Catalog.Message(lang, "notify_oom_place_lxc", map[string]any{"id": sum.Ref})
		}
		return r.Catalog.Message(lang, "notify_oom_place_named", map[string]any{"name": name})
	case oomwhere.KindContainer:
		if name == "" {
			return r.Catalog.Message(lang, "notify_oom_place_container", map[string]any{"id": sum.Ref})
		}
		if r.ContainerTitle != nil {
			if t := r.ContainerTitle(host, name); t != "" {
				name = t
			}
		}
		return r.Catalog.Message(lang, "notify_oom_place_named", map[string]any{"name": name})
	case oomwhere.KindService:
		return strings.TrimSuffix(sum.Ref, ".service")
	case oomwhere.KindOther:
		return sum.Ref
	}
	return name
}

// Title is the name of an incident's object in lang. For an out-of-memory incident it says what
// the agent read in the kernel log: that the machine ran out, or which guest, container or service
// reached its own limit, which is not the machine's (issue #329); for the rest it is Name.
func (r *Renderer) Title(lang string, s incident.Snapshot) string {
	return r.titleOf(lang, s, r.oomLook(s))
}

// oomFound is what oomSummary found, so a caller that needs the title and the reason reads once.
type oomFound struct {
	host string
	sum  oomwhere.Summary
	ok   bool
}

func (r *Renderer) oomLook(s incident.Snapshot) oomFound {
	host, sum, ok := r.oomSummary(s)
	return oomFound{host, sum, ok}
}

// Words is the title and the reason of an incident in lang, reading the kernel log's kills once.
func (r *Renderer) Words(lang string, s incident.Snapshot) (title, reason string) {
	f := r.oomLook(s)
	return r.titleOf(lang, s, f), r.reasonOf(lang, s, f)
}

func (r *Renderer) titleOf(lang string, s incident.Snapshot, f oomFound) string {
	host, sum, ok := f.host, f.sum, f.ok
	if !ok {
		return r.Name(lang, s.RootName)
	}
	again := ""
	if strings.HasPrefix(s.RootName, "@linux_oom_kill_many|") {
		again = r.Catalog.Message(lang, "notify_oom_again", nil)
	}
	p := map[string]any{"1": host, "again": again}
	code := "notify_oom_title_host"
	if sum.Scope == oomwhere.ScopeCgroup {
		switch place := r.place(lang, host, sum); {
		case place == "":
			code = "notify_oom_title_group"
		case sum.Kind == oomwhere.KindService:
			code, p["place"] = "notify_oom_title_service", place
		default:
			code, p["place"] = "notify_oom_title_place", place
		}
	}
	return sentence(r.Catalog.Message(lang, code, p))
}

// ReasonOf is the reason of an incident in lang: Reason, and for an out-of-memory incident the
// sentence that says which program the kernel stopped, how often, and whose limit it was.
func (r *Renderer) ReasonOf(lang string, s incident.Snapshot) string {
	return r.reasonOf(lang, s, r.oomLook(s))
}

func (r *Renderer) reasonOf(lang string, s incident.Snapshot, f oomFound) string {
	host, sum, ok := f.host, f.sum, f.ok
	if !ok {
		if own := r.kernelFaultReason(lang, s); own != "" {
			return own
		}
		return r.Reason(lang, s.Reason)
	}
	count := sum.Kills
	if parts := strings.Split(strings.TrimPrefix(s.Reason, "@threshold|"), "|"); strings.HasPrefix(s.Reason, "@threshold|") && len(parts) > 0 {
		if n, ok := wholeNumber(parts[0]); ok && n > 0 {
			count = n
		}
	}
	what := r.Catalog.Message(lang, "notify_oom_what_unknown", nil)
	switch {
	case sum.Process != "":
		what = sum.Process
	case sum.Programs > 1:
		what = r.Catalog.Message(lang, "notify_oom_what_several", nil)
	}
	p := map[string]any{"what": what, "times": r.times(lang, count), "1": host}
	if sum.Scope != oomwhere.ScopeCgroup {
		return r.Catalog.Message(lang, "notify_oom_reason_host", p)
	}
	owner := "notify_oom_owner_group"
	switch sum.Kind {
	case oomwhere.KindLXC, oomwhere.KindContainer:
		owner = "notify_oom_owner_container"
	case oomwhere.KindService:
		owner = "notify_oom_owner_service"
	}
	p["owner"] = r.Catalog.Message(lang, owner, nil)
	return r.Catalog.Message(lang, "notify_oom_reason_limit", p)
}

// kernelFaultReason is the reason of a kernel fault incident when the agent read the fault in the
// kernel log: what the kernel said and where, on which kernel, and whether it came back after a
// restart, which the flag alone cannot tell (specs 120 and 121). "" for any other incident, and when the log
// said nothing: the generic reason stands.
func (r *Renderer) kernelFaultReason(lang string, s incident.Snapshot) string {
	rest, ok := strings.CutPrefix(s.RootName, "@linux_kernel_fault|")
	if !ok || r.KernelFault == nil || !strings.HasPrefix(s.Reason, "@threshold|") {
		return ""
	}
	host, flag, _ := strings.Cut(rest, "|")
	flag, _, _ = strings.Cut(flag, "|")
	if host == "" || flag == "" {
		return ""
	}
	var until time.Time
	if s.ResolvedAt != nil {
		until = *s.ResolvedAt
	}
	f := r.KernelFault(host, flag, s.OpenedAt, until)
	detail := f.Where
	if detail != "" && f.Func != "" {
		detail += ", " + f.Func
	}
	switch {
	case f.Msg != "" && detail != "":
		detail = f.Msg + " (" + detail + ")"
	case f.Msg != "":
		detail = f.Msg
	}
	if !f.OK || detail == "" {
		if f.Again == nil {
			return ""
		}
		detail = ""
	}
	what := r.Catalog.Message(lang, "notify_kernel_fault_flagged", nil)
	switch {
	case detail != "" && f.Release != "":
		what = r.Catalog.Message(lang, "notify_kernel_fault_logged_on", map[string]any{"detail": detail, "release": f.Release})
	case detail != "":
		what = r.Catalog.Message(lang, "notify_kernel_fault_logged", map[string]any{"detail": detail})
	}
	then := r.Catalog.Message(lang, "notify_kernel_fault_until_boot", nil)
	if f.Again != nil {
		then = r.Catalog.Message(lang, "notify_kernel_fault_again", map[string]any{"at": Stamp(*f.Again, r.Location())})
	}
	return what + "; " + then
}
