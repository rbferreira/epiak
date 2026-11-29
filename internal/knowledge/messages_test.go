// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package knowledge

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/i18n"
	"github.com/rbferreira/epiak/internal/incident"
	"github.com/rbferreira/epiak/internal/notify"
	"github.com/rbferreira/epiak/locales"
)

func TestMessageLines(t *testing.T) {
	r, s := newRetriever(t)
	cat, err := i18n.Load(locales.FS)
	if err != nil {
		t.Fatal(err)
	}
	base := "https://epiak.example.com"
	l := &Lines{Retriever: r, Catalog: cat, BaseURL: func() string { return base },
		Threshold: func(context.Context) (time.Duration, error) { return 5 * time.Minute, nil }}
	opened := t0
	put(t, s, incRow{id: 7, root: "check:12", name: "web-01/nginx", opened: opened, down: 20 * time.Minute, notified: true})
	snap := incident.Snapshot{ID: 7, Root: "check:12", RootName: "web-01/nginx", Severity: "high", State: "open",
		Reason: "connection refused", OpenedAt: opened}
	tmpl := cat.Message("en", "notify_tpl_opened", nil)

	// Nothing known yet: no variable, and the message is the one Epiak sent before spec 009.
	v := l.Vars(ctx, "en", snap)
	if len(v) != 0 {
		t.Errorf("vars without knowledge: %v", v)
	}
	if text := notify.Render(tmpl, v); strings.Contains(text, "Last time") || strings.Contains(text, "\n\n") {
		t.Errorf("message without knowledge:\n%s", text)
	}

	add(t, s, Resolution, "nginx worker leak", []string{"host:web-01"}, fixOf("reload nginx\nthen watch the workers"))
	add(t, s, Runbook, "Web tier", []string{"label:role=web"}, map[string]string{"when": "a web host fails", "url": "https://wiki.example.com/web"})
	v = l.Vars(ctx, "en", snap)
	if v["last_fix"] != "Last time: reload nginx" || v["runbook"] != "Runbook: Web tier https://wiki.example.com/web" {
		t.Errorf("vars %v", v)
	}
	if v["knowledge_link"] != "" {
		t.Error("knowledge link on an open incident")
	}
	if text := notify.Render(tmpl, v); !strings.Contains(text, "Last time: reload nginx\nRunbook: Web tier") {
		t.Errorf("opened message:\n%s", text)
	}

	// Resolved: the link to write down what fixed it, when a draft will be written.
	end, rec := opened.Add(20*time.Minute), "recovered"
	snap.ResolvedAt, snap.Resolution = &end, &rec
	if v = l.Vars(ctx, "en", snap); v["knowledge_link"] != "What fixed it? https://epiak.example.com/incidents/7#knowledge" {
		t.Errorf("resolved vars %v", v)
	}
	short := opened.Add(time.Minute)
	snap.ResolvedAt = &short
	if v = l.Vars(ctx, "en", snap); v["knowledge_link"] != "" {
		t.Error("link for a short unattended incident, which writes no draft")
	}
	snap.ResolvedAt = &end
	base = ""
	if v = l.Vars(ctx, "en", snap); v["knowledge_link"] != "" {
		t.Error("link without a public address")
	}
}
