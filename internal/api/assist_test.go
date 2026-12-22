// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"fmt"
	"testing"
	"time"
)

// enableAI sets the fake provider and switches features on.
func enableAI(t *testing.T, e *env, a *client, features ...string) {
	t.Helper()
	e.expect(a.do("PUT", "/ai/provider", map[string]any{"kind": "openai", "base_url": e.aiURL, "model": "fake-1", "key": aiKey}), 200, "")
	for _, f := range features {
		var version any
		for _, x := range a.do("GET", "/ai/features", nil).list {
			if m := x.(map[string]any); m["feature"] == f {
				version = m["version"]
			}
		}
		e.expect(a.do("PUT", "/ai/features/"+f, map[string]any{"enabled": true}, "If-Match", fmt.Sprint(version)), 200, "")
	}
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// TestSummaryDraft is spec 010's story 4, scenarios 1 and 2: an incident that matters writes one
// postmortem draft by the model; one that does not costs no call.
func TestSummaryDraft(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	enableAI(t, e, a, "incident_summary")
	e.ai.Answer("```json\n{\"summary\": \"pve1 stopped answering ping for 2 minutes.\", \"impact\": \"nothing else\", \"cause\": \"unknown\", \"fix\": \"it came back by itself\", \"follow_ups\": [\"check the NIC\"]}\n```")
	eng := e.api.Engine.(interface {
		Report(string, bool, string, time.Time)
	})
	// One that matters (someone took it), one that does not (short, nobody took it).
	id := openIncident(t, e, a)
	e.expect(a.do("POST", fmt.Sprintf("/incidents/%d/ack", id), nil), 200, "")
	e.clock.Advance(time.Minute)
	eng.Report("host:pve1", false, "", e.clock.Now())
	e.expect(a.do("POST", "/hosts", map[string]any{"name": "nas", "address": "192.0.2.9"}), 201, "")
	for range 8 {
		e.clock.Advance(10 * time.Second)
		eng.Report("host:nas", true, "no reply to ping", e.clock.Now())
	}
	eng.Report("host:nas", false, "", e.clock.Now())

	ctx := context.Background()
	if err := e.api.Assist.SummarizeStep(ctx); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the postmortem draft", func() bool { return len(a.do("GET", "/knowledge?status=draft", nil).body["entries"].([]any)) == 1 })
	if e.ai.Count() != 1 {
		t.Errorf("%d calls; the short unattended incident must cost none", e.ai.Count())
	}
	d := a.do("GET", "/knowledge?status=draft", nil).body["entries"].([]any)[0].(map[string]any)
	if d["type"] != "postmortem" || d["origin"] != "ai" || d["model"] != "fake-1" || d["created_by"] != "Epiak AI" {
		t.Errorf("draft: %v", d)
	}
	full := a.do("GET", fmt.Sprintf("/knowledge/%v", d["id"]), nil).body
	fields := full["fields"].(map[string]any)
	if fields["summary"] != "pve1 stopped answering ping for 2 minutes." || fields["follow_ups"] != "- check the NIC" || fields["cause"] != nil {
		t.Errorf("fields: %v", fields)
	}
	if inc := full["incidents"].([]any); len(inc) != 1 || int64(inc[0].(float64)) != id {
		t.Errorf("incidents: %v", inc)
	}
	// The cursor moved: a second step writes nothing more.
	if err := e.api.Assist.SummarizeStep(ctx); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	if e.ai.Count() != 1 {
		t.Errorf("the same incident was summarized again: %d calls", e.ai.Count())
	}
}

// An answer that is JSON but has no "body" keeps the draft's body: accepting it must not empty the draft.
func TestRewriteWithoutABodyKeepsTheDraft(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	r := a.do("POST", "/knowledge", map[string]any{"type": "resolution", "title": "nas down", "status": "draft", "body": "The NIC hung twice.",
		"subjects": []string{"host:nas"}, "fields": map[string]string{"symptom": "no ping", "fix": "reboot nic"}})
	e.expect(r, 201, "")
	path := fmt.Sprintf("/knowledge/%v", r.body["id"])
	enableAI(t, e, a, "draft_rewrite")
	e.ai.Answer(`{"title": "NAS drops off the network", "content": "The NIC hangs after a firmware update."}`)
	p := a.do("POST", path+"/rewrite", nil, "If-Match", fmt.Sprint(r.body["version"]))
	e.expect(p, 200, "")
	if p.body["body"] != "The NIC hung twice." {
		t.Errorf("the proposal's body: %q", p.body["body"])
	}
}

// TestRewrite is spec 010's story 4, scenarios 3 to 5.
func TestRewrite(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	r := a.do("POST", "/knowledge", map[string]any{"type": "resolution", "title": "nas down", "status": "draft",
		"subjects": []string{"host:nas"}, "fields": map[string]string{"symptom": "no ping", "fix": "reboot nic"}})
	e.expect(r, 201, "")
	path := fmt.Sprintf("/knowledge/%v", r.body["id"])
	version := fmt.Sprint(r.body["version"])
	// No provider means no feature can be on.
	e.expect(a.do("POST", path+"/rewrite", nil, "If-Match", version), 409, "ai_feature_off")
	enableAI(t, e, a, "draft_rewrite")
	e.ai.Answer(`{"title": "NAS drops off the network", "body": "The NIC hangs after a firmware update.", "symptom": "no reply to ping", "fix": "reboot the NIC", "cause": "firmware"}`)
	p := a.do("POST", path+"/rewrite", nil, "If-Match", version)
	e.expect(p, 200, "")
	if p.body["title"] != "NAS drops off the network" || p.body["model"] != "fake-1" {
		t.Fatalf("proposal: %v", p.body)
	}
	if cur := a.do("GET", path, nil).body; cur["title"] != "nas down" {
		t.Error("asking for a rewrite changed the draft")
	}
	r = a.do("POST", path+"/rewrite/accept", map[string]any{"rewrite": p.body["rewrite"]}, "If-Match", version)
	e.expect(r, 200, "")
	f := r.body["fields"].(map[string]any)
	if r.body["status"] != "draft" || r.body["model"] != "fake-1" || r.body["title"] != "NAS drops off the network" || f["fix"] != "reboot the NIC" || f["cause"] != nil || // the draft has no cause: the model's is a guess, and is dropped

		len(r.body["subjects"].([]any)) != 1 {
		t.Errorf("accepted: %v", r.body)
	}
	e.expect(a.do("POST", path+"/rewrite/accept", map[string]any{"rewrite": p.body["rewrite"]}, "If-Match", fmt.Sprint(r.body["version"])), 409, "rewrite_expired")
	if au := a.do("GET", "/audit?action=knowledge.rewrite", nil); len(au.list) != 1 {
		t.Errorf("audit: %v", au.list)
	}
	e.expect(a.do("POST", path+"/confirm", map[string]any{"type": "resolution", "title": "NAS drops off the network",
		"subjects": []string{"host:nas"}, "fields": map[string]string{"symptom": "no reply to ping", "fix": "reboot the NIC"}},
		"If-Match", fmt.Sprint(r.body["version"])), 200, "")
	cur := a.do("GET", path, nil)
	e.expect(a.do("POST", path+"/rewrite", nil, "If-Match", fmt.Sprint(cur.body["version"])), 409, "not_a_draft")
}
