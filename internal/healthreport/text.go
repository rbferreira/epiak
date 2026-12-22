// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package healthreport

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/i18n"
	"github.com/rbferreira/epiak/internal/notify"
	"github.com/rbferreira/epiak/internal/untrusted"
)

// Writer turns a page's content into the message a channel receives, in a language.
type Writer struct {
	Catalog *i18n.Catalog
	BaseURL func() string // Epiak's public address, or ""; nil: none
}

const stamp = "2006-01-02 15:04"

// Text is the message of one page in lang. id is the page's number (0 before it is stored); summary
// is the model's text, "" when there is none.
func (w *Writer) Text(c Content, lang string, id int64, summary string, loc *time.Location) string {
	if loc == nil {
		loc = time.UTC
	}
	m := func(code string, p map[string]any) string { return w.Catalog.Message(lang, code, p) }
	var out []string
	title := "hr_title_report"
	if c.Kind == KindCheckup {
		title = "hr_title_checkup"
	}
	out = append(out, m(title, nil))
	if c.Kind == KindReport {
		out = append(out, m("hr_period", map[string]any{"from": c.From.In(loc).Format(stamp), "to": c.To.In(loc).Format(stamp)}))
	}
	if summary != "" {
		out = append(out, "", summary)
	}
	if b := c.Report; b != nil {
		out = append(out, "")
		out = append(out, w.reportLines(b, c, lang, m)...)
	}
	if c.Checkup != nil {
		out = append(out, "")
		if c.Kind == KindReport {
			out = append(out, m("hr_checkup_title", nil))
		}
		out = append(out, w.checkupLines(c.Checkup, c.To, loc, m)...)
	}
	if c.Failed {
		out = append(out, "", m("hr_failed", nil))
	}
	if c.Excluded {
		out = append(out, "", m("hr_excluded", nil))
	}
	if link := w.link(id); link != "" {
		out = append(out, "", m("hr_link", map[string]any{"url": link}))
	}
	return strings.Join(out, "\n")
}

func (w *Writer) link(id int64) string {
	if w.BaseURL == nil || id == 0 {
		return ""
	}
	base := strings.TrimSuffix(w.BaseURL(), "/")
	if base == "" {
		return ""
	}
	return base + "/reports/" + strconv.FormatInt(id, 10)
}

func dur(s float64) string { return notify.Duration(time.Duration(s * float64(time.Second))) }

func (w *Writer) reportLines(b *Body, c Content, lang string, m func(string, map[string]any) string) []string {
	var out []string
	if b.Opened == 0 && b.DownS == 0 {
		out = append(out, m("hr_incidents_none", nil))
	} else {
		out = append(out, m("hr_incidents", map[string]any{"opened": b.Opened, "down": dur(b.DownS)}))
		var sev []string
		for _, s := range b.BySeverity {
			sev = append(sev, fmt.Sprintf("%s %d", m("notify_severity_"+s.Severity, nil), s.Count))
		}
		if len(sev) > 0 {
			out = append(out, m("hr_by_severity", map[string]any{"list": strings.Join(sev, ", ")}))
		}
	}
	if len(b.TakenBy) > 0 || b.NotTaken > 0 {
		var who []string
		for _, t := range b.TakenBy {
			who = append(who, fmt.Sprintf("%s %d", t.By, t.Count))
		}
		line := m("hr_taken", map[string]any{"list": strings.Join(who, ", ")})
		if len(who) == 0 {
			line = m("hr_taken_none", nil)
		}
		if b.NotTaken > 0 {
			line += " · " + m("hr_not_taken", map[string]any{"n": b.NotTaken})
		}
		out = append(out, line)
	}
	if len(b.Open) > 0 {
		title := m("hr_open_title", map[string]any{"n": len(b.Open)})
		if b.OpenTotal > len(b.Open) {
			title = m("hr_open_title_cut", map[string]any{"n": len(b.Open), "total": b.OpenTotal})
		}
		out = append(out, "", title)
		for _, o := range b.Open {
			out = append(out, "- "+m("hr_open_item", map[string]any{"severity": m("notify_severity_"+o.Severity, nil), "name": o.Name,
				"age": notify.Duration(c.openAge(o.Since))}))
		}
	} else {
		out = append(out, m("hr_open_none", nil))
	}
	if len(b.Objects) > 0 {
		out = append(out, "", m("hr_objects_title", nil))
		for i, o := range b.Objects {
			if i == 5 {
				break
			}
			out = append(out, "- "+m("hr_object_item", map[string]any{"name": o.Name, "n": o.Incidents, "down": dur(o.DownS)}))
		}
	}
	if len(b.Intermittent) > 0 || b.Unstable > 0 {
		out = append(out, "", m("hr_intermittent_title", nil))
		for i, x := range b.Intermittent {
			if i == 5 {
				break
			}
			out = append(out, "- "+m("hr_intermittent_item", map[string]any{"name": x.Name, "share": int(x.Share*100 + 0.5)}))
		}
		if b.Unstable > 0 {
			out = append(out, "- "+m("hr_unstable", map[string]any{"n": b.Unstable}))
		}
	}
	switch {
	case len(b.Availability) > 0:
		out = append(out, "", m("hr_avail_title", map[string]any{"n": b.AvailabilityHosts}))
		for i, a := range b.Availability {
			if i == 5 {
				break
			}
			out = append(out, "- "+m("hr_avail_item", map[string]any{"host": a.Host, "percent": strconv.FormatFloat(a.Percent, 'f', 2, 64)}))
		}
	case b.AvailabilityHosts > 0:
		out = append(out, "", m("hr_avail_all", map[string]any{"n": b.AvailabilityHosts}))
	}
	if b.AvailabilityHosts > 0 && b.AwayS >= awayShown { // spec 111: said once, never "100%" over it alone
		out = append(out, m("hr_avail_away", map[string]any{"duration": dur(b.AwayS)}))
	}
	return out
}

func (w *Writer) checkupLines(k *Checkup, now time.Time, loc *time.Location, m func(string, map[string]any) string) []string {
	if k.Empty() {
		return []string{m("hr_checkup_clean", nil)}
	}
	var out []string
	section := func(title string, p map[string]any, items []string) {
		if len(items) == 0 {
			return
		}
		if len(out) > 0 {
			out = append(out, "")
		}
		out = append(out, m(title, p))
		for _, it := range items {
			out = append(out, "- "+it)
		}
	}
	day := func(t time.Time) string { return t.In(loc).Format("2006-01-02") }
	var items []string
	for _, x := range k.Certificates {
		when := m("hr_cert_on", map[string]any{"date": day(x.Expires)})
		if !x.Expires.After(now) {
			when = m("hr_cert_expired", map[string]any{"date": day(x.Expires)})
		}
		items = append(items, m("hr_cert_item", map[string]any{"name": join(x.Host, x.Check), "when": when}))
	}
	section("hr_cert_title", map[string]any{"days": certDays}, items)
	items = nil
	for _, x := range k.Disks {
		line := m("hr_disk_item", map[string]any{"name": join(x.Host, x.Mount), "percent": strconv.FormatFloat(x.Percent, 'f', 1, 64)})
		if x.FullInDays > 0 {
			code := "hr_disk_forecast"
			if x.FullInDays == 1 {
				code += "_one"
			}
			line += " · " + m(code, map[string]any{"days": x.FullInDays})
		}
		items = append(items, line)
	}
	section("hr_disk_title", nil, items)
	items = nil
	for _, x := range k.Backups {
		items = append(items, m("hr_backup_item", map[string]any{"name": join(x.Host, x.ID), "last": day(x.Last)}))
	}
	section("hr_backup_title", map[string]any{"days": backupDays}, items)
	items = nil
	for _, x := range k.Disabled {
		items = append(items, join(x.Host, x.Check))
	}
	section("hr_disabled_title", nil, items)
	items = nil
	for _, x := range k.Maintenance {
		line := m("hr_maint_item", map[string]any{"object": x.Object, "since": day(x.Since)})
		if x.Note != "" {
			line += " · " + x.Note
		}
		items = append(items, line)
	}
	section("hr_maint_title", map[string]any{"days": forgottenDays}, items)
	items = nil
	for _, x := range k.Agents {
		items = append(items, m("hr_agent_item", map[string]any{"host": x.Host, "version": x.Version}))
	}
	section("hr_agents_title", nil, items)
	return out
}

func join(host, rest string) string {
	if host == "" {
		return rest
	}
	return host + " / " + rest
}

// Markdown is the figures of a page as the model reads them (the feature's request): English
// labels, every name from a host or a person fenced as data (spec 034), nothing written by the
// model. The model is asked to summarize these and to add nothing.
func Markdown(c Content, loc *time.Location) string {
	if loc == nil {
		loc = time.UTC
	}
	var w strings.Builder
	fmt.Fprintf(&w, "# Health report, %s to %s\n", c.From.In(loc).Format(stamp), c.To.In(loc).Format(stamp))
	var data strings.Builder
	if b := c.Report; b != nil {
		fmt.Fprintf(&w, "\n- incidents opened: %d, time down in total: %s\n", b.Opened, dur(b.DownS))
		for _, s := range b.BySeverity {
			fmt.Fprintf(&w, "- severity %s: %d\n", s.Severity, s.Count)
		}
		fmt.Fprintf(&w, "- incidents taken by someone: %d, not taken: %d\n", takenTotal(b), b.NotTaken)
		fmt.Fprintf(&w, "- still open now: %d\n", max(b.OpenTotal, len(b.Open)))
		for _, o := range b.Open {
			fmt.Fprintf(&data, "open (%s): %s, for %s\n", o.Severity, o.Name, notify.Duration(c.openAge(o.Since)))
		}
		for _, o := range b.Objects {
			fmt.Fprintf(&data, "failed: %s, %d incidents, %s down\n", o.Name, o.Incidents, dur(o.DownS))
		}
		for _, x := range b.Intermittent {
			fmt.Fprintf(&data, "failed again after a fix: %s (%d%% of fixes did not hold)\n", x.Name, int(x.Share*100+0.5))
		}
		if b.Unstable > 0 {
			fmt.Fprintf(&w, "- incidents that ended as unstable (flapping): %d\n", b.Unstable)
		}
		if b.AvailabilityHosts > 0 {
			fmt.Fprintf(&w, "- hosts with an availability: %d\n", b.AvailabilityHosts)
			if b.AwayS >= awayShown {
				fmt.Fprintf(&w, "- Epiak itself was not running for %s of the period: that time is not measured, for every host\n", dur(b.AwayS))
			}
		}
		for _, a := range b.Availability {
			fmt.Fprintf(&data, "availability: %s %.2f%%\n", a.Host, a.Percent)
		}
	}
	if k := c.Checkup; k != nil {
		if k.Empty() {
			w.WriteString("\n- nothing is about to become a problem\n")
		}
		for _, x := range k.Certificates {
			fmt.Fprintf(&data, "certificate expires %s: %s\n", x.Expires.UTC().Format("2006-01-02"), join(x.Host, x.Check))
		}
		for _, x := range k.Disks {
			fmt.Fprintf(&data, "disk %.1f%% used (full in %d days, 0 if no forecast): %s\n", x.Percent, x.FullInDays, join(x.Host, x.Mount))
		}
		for _, x := range k.Backups {
			fmt.Fprintf(&data, "no backup since %s: %s\n", x.Last.UTC().Format("2006-01-02"), join(x.Host, x.ID))
		}
		for _, x := range k.Disabled {
			fmt.Fprintf(&data, "check disabled: %s\n", join(x.Host, x.Check))
		}
		for _, x := range k.Maintenance {
			fmt.Fprintf(&data, "maintenance with no end since %s: %s\n", x.Since.UTC().Format("2006-01-02"), x.Object)
		}
		for _, x := range k.Agents {
			fmt.Fprintf(&data, "agent behind the server: %s (%s)\n", x.Host, x.Version)
		}
	}
	if data.Len() > 0 {
		w.WriteString("\n" + untrusted.Fence(data.String()) + "\n")
	}
	return w.String()
}

func takenTotal(b *Body) int {
	n := 0
	for _, t := range b.TakenBy {
		n += t.Count
	}
	return n
}
