// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package knowledge

import (
	"strings"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/db"
)

// TestFacts (spec 090, FR-001, FR-002): every fact of the document has an id that says what it is,
// the Markdown form carries it before the fact, the same fact gets the same id when the document is
// built again, and the model's own earlier text is no fact.
func TestFacts(t *testing.T) {
	b, s := newBuilder(t)
	put(t, s, incRow{id: 1, root: "host:web-01", name: "web-01", opened: t0.Add(-48 * time.Hour), down: 14 * time.Minute, notified: true})
	e, _ := s.Create(ctx, alex, Input{Type: Resolution, Title: "web-01 NIC", Subjects: []string{"host:web-01"}, Incidents: []int64{1},
		Fields: map[string]string{"symptom": "no reply to ping", "fix": "reboot the NIC"}})
	exec(t, s, `INSERT INTO incidents (id, root, root_name, severity, state, reason, opened_at) VALUES (3, 'host:web-01', 'web-01', 'critical', 'open', 'no reply to ping', ?)`,
		db.FormatTime(t0))
	exec(t, s, `INSERT INTO incident_events (id, incident_id, at, kind, actor, detail) VALUES (41, 3, ?, 'opened', '', '{}'), (42, 3, ?, 'acknowledged', 'alex', '{}')`,
		db.FormatTime(t0), db.FormatTime(t0.Add(3*time.Minute)))
	exec(t, s, `INSERT INTO incident_impacts (incident_id, object, name, since) VALUES (3, 'host:app-01', 'app-01', ?)`, db.FormatTime(t0))
	bu, err := b.ForIncident(ctx, 3, "en")
	if err != nil {
		t.Fatal(err)
	}
	bu.Signals["probable_cause"] = &CauseSignal{ModelText: "the model says so", Model: "m",
		Candidates: []CauseLine{{Fact: "audit:7", Kind: "change", At: t0.Add(-5 * time.Minute), Text: "web-01 changed by alex", Ref: "audit:7"}}}
	facts := b.Facts(bu)
	md := b.Markdown(bu)
	for id, kind := range map[string]string{"incident:3": FactIncident, "incident:1": FactIncident, "event:41": FactEvent, "event:42": FactEvent,
		"object:host:web-01": FactObject, "object:host:sw-2": FactObject, "impact:host:app-01": FactImpact, "audit:7": FactAudit,
		KnowledgeFact(e.ID): FactKnowledge} {
		f, ok := facts[id]
		if !ok || f.Kind != kind || f.Text == "" {
			t.Errorf("fact %s: %+v (have %v)", id, f, keys(facts))
		}
		if !strings.Contains(md, "["+id+"]") {
			t.Errorf("the Markdown does not mark %s:\n%s", id, md)
		}
	}
	for _, f := range facts {
		if strings.Contains(f.Text, "the model says so") {
			t.Errorf("the model's text became a fact: %+v", f)
		}
	}
	again, _ := b.ForIncident(ctx, 3, "en")
	if again.Timeline.Events[1].Fact != "event:42" || again.Subject.Incident.Fact != "incident:3" {
		t.Errorf("ids moved: %+v", again.Timeline.Events)
	}
}

func keys(m map[string]Fact) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}
