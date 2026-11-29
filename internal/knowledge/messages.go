// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package knowledge

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/i18n"
	"github.com/rbferreira/epiak/internal/incident"
)

// maxLine is how long a knowledge line in a message may be (research R6).
const maxLine = 200

// Lines fills the message variables of spec 009 for an incident: {last_fix}, {runbook} and
// {knowledge_link}. An empty variable drops its line, so messages without knowledge are as before.
type Lines struct {
	Retriever *Retriever
	Catalog   *i18n.Catalog
	BaseURL   func() string                                    // Epiak's public address, or ""
	Threshold func(ctx context.Context) (time.Duration, error) // the draft threshold
}

// Vars returns the three variables for an incident snapshot in lang.
func (l *Lines) Vars(ctx context.Context, lang string, s incident.Snapshot) map[string]string {
	v := map[string]string{}
	if s.ID == 0 {
		return v
	}
	msg := func(code string, p map[string]any) string { return clip(l.Catalog.Message(lang, code, p), maxLine) }
	base := strings.TrimSuffix(l.BaseURL(), "/")
	if res, err := l.Retriever.ForIncident(ctx, s.ID); err == nil {
		byID := map[int64]Entry{}
		for _, e := range res.Entries {
			byID[e.Entry.ID] = e.Entry
		}
		if len(res.LastTime) > 0 {
			e := byID[res.LastTime[0]]
			fix := e.Fields["fix"]
			if fix == "" {
				fix = e.Title
			}
			v["last_fix"] = msg("notify_last_fix", map[string]any{"fix": oneLine(fix)})
		}
		for _, e := range res.Entries {
			if e.Entry.Type != Runbook {
				continue
			}
			link := e.Entry.Fields["url"]
			if link == "" && base != "" {
				link = base + "/knowledge/" + strconv.FormatInt(e.Entry.ID, 10)
			}
			v["runbook"] = msg("notify_runbook", map[string]any{"title": oneLine(e.Entry.Title), "link": link})
			break
		}
	}
	if base != "" && s.ResolvedAt != nil && s.Resolution != nil {
		threshold, err := l.Threshold(ctx)
		if err == nil && l.qualifies(ctx, s, threshold) {
			v["knowledge_link"] = msg("notify_knowledge_link", map[string]any{"link": base + "/incidents/" + strconv.FormatInt(s.ID, 10) + "#knowledge"})
		}
	}
	return v
}

// qualifies is Qualifies for a snapshot. A resolved message is sent only for a notified incident.
func (l *Lines) qualifies(ctx context.Context, s incident.Snapshot, threshold time.Duration) bool {
	inc := Incident{ID: s.ID, Root: s.Root, Maintenance: s.Maintenance, Notified: true, AckAt: s.AcknowledgedAt,
		OpenedAt: s.OpenedAt, ResolvedAt: *s.ResolvedAt, Resolution: *s.Resolution}
	host := strings.TrimPrefix(l.Retriever.graph().hostOf(s.Root), "host:")
	acts, err := l.Retriever.Store.actions(ctx, l.Retriever.Store.DB.Read(), host, inc)
	return err == nil && Qualifies(inc, threshold, len(acts) > 0)
}

// oneLine keeps the first line of a text, for a message line.
func oneLine(s string) string {
	first, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return strings.TrimSpace(first)
}
