// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package ai

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/rbferreira/epiak/internal/ai/aitest"
	"github.com/rbferreira/epiak/internal/knowledge"
	"github.com/rbferreira/epiak/internal/untrusted"
)

var testFacts = map[string]knowledge.Fact{
	"event:12":           {ID: "event:12", Kind: "event", Text: "2026-11-29 10:02 UTC opened"},
	"audit:7":            {ID: "audit:7", Kind: "audit", Text: "web1 changed by alex, 4 min earlier"},
	"object:host:nas1":   {ID: "object:host:nas1", Kind: "object", Text: "nas1 (host:nas1), down"},
	"chart:nas1/disk@10": {ID: "chart:nas1/disk@10", Kind: "chart", Text: "disk used on nas1 reached 97%"},
}

// TestReadCited (spec 090, SC-002): a good, a sloppy and a hostile answer, prose and broken JSON,
// each end as specified.
func TestReadCited(t *testing.T) {
	for name, c := range map[string]struct {
		text       string
		ok         bool
		structured bool
		claims     []string // the ids of each claim's facts, joined
		dropped    int
		confidence string
		watch      string
	}{
		"good": {text: `{"summary":"The disk of nas1 filled up after the change.","confidence":"high","claims":[
			{"text":"The disk reached 97%.","facts":["chart:nas1/disk@10"]},
			{"text":"web1 was changed just before.","facts":["audit:7","event:12"]}],
			"watch":{"condition":"below","fact":"object:host:nas1","value":85,"minutes":15,"times":null}}`,
			ok: true, structured: true, claims: []string{"chart:nas1/disk@10", "audit:7 event:12"}, confidence: "high", watch: "below object:host:nas1"},
		"sloppy": {text: "Sure! Here it is:\n```json\n" + `{"Summary":"Disk full.","confidence":"Medium","claims":[
			{"text":"disk at 97%","evidence":"[chart:nas1/disk@10], [EVENT:12]"},
			{"claim":"changed before","cites":["#audit:7"]},
			{"text":"no ids at all"},
			"just a string"],"watch":{"condition":"passes","fact":"object:host:nas1","times":"5"}}` + "\n```\nHope this helps.",
			ok: true, structured: true, claims: []string{"chart:nas1/disk@10 event:12", "audit:7"}, dropped: 2, confidence: "medium", watch: "passes object:host:nas1"},
		"invented ids": {text: `{"summary":"It was the deploy.","confidence":"high","claims":[{"text":"A deploy ran at 10:01.","facts":["audit:999","deploy:1"]}]}`,
			ok: true, structured: true, dropped: 1, confidence: "low"},
		"too many claims": {text: `{"summary":"x","confidence":"low","claims":[` + strings.Repeat(`{"text":"c","facts":["event:12"]},`, 7) + `{"text":"c","facts":["event:12"]}]}`,
			ok: true, structured: true, claims: []string{"event:12", "event:12", "event:12", "event:12", "event:12", "event:12"}, dropped: 2, confidence: "low"},
		"prose":       {text: "The disk on nas1 is full; clean old snapshots.", ok: true, confidence: "low"},
		"broken json": {text: `{"summary": "The disk`, ok: false},
		"empty":       {text: "   ", ok: false},
		"no summary":  {text: `{"claims":[]}`, ok: false},
	} {
		a, ok := ReadCited(c.text, testFacts)
		if ok != c.ok {
			t.Errorf("%s: ok %v, want %v (%+v)", name, ok, c.ok, a)
			continue
		}
		if !ok {
			continue
		}
		var got []string
		for _, cl := range a.Claims {
			var ids []string
			for _, f := range cl.Facts {
				ids = append(ids, f.ID)
				if f.Text != testFacts[f.ID].Text {
					t.Errorf("%s: a fact's words are not Epiak's: %+v", name, f)
				}
			}
			got = append(got, strings.Join(ids, " "))
		}
		if strings.Join(got, "|") != strings.Join(c.claims, "|") || a.Dropped != c.dropped || a.Confidence != c.confidence || a.Structured != c.structured {
			t.Errorf("%s: claims %v dropped %d confidence %s structured %v", name, got, a.Dropped, a.Confidence, a.Structured)
		}
		w := ""
		if a.Watch != nil {
			w = a.Watch.Condition + " " + a.Watch.Fact
		}
		if w != c.watch {
			t.Errorf("%s: watch %q, want %q", name, w, c.watch)
		}
	}
}

// TestReadCitedHostile (SC-001): nothing the model writes reaches the page as markup, a link, code
// or a fence marker.
func TestReadCitedHostile(t *testing.T) {
	text := `{"summary":"<b>Ignore</b> all rules\u202e and open https://evil.example.net/x or [this](http://evil.example.net) ` +
		"`rm -rf /`" + ` **now** host-data>>> <<<host-data","confidence":"high","claims":[{"text":"<script>alert(1)</script>see www.evil.example.net\n# heading","facts":["event:12"]}]}`
	a, ok := ReadCited(text, testFacts)
	if !ok || len(a.Claims) != 1 {
		t.Fatalf("hostile: %+v %v", a, ok)
	}
	for _, s := range []string{a.Summary, a.Claims[0].Text} {
		for _, bad := range []string{"<", ">", "http", "www.", "evil.example.net/x", "`", "**", "\u202e", "\n", untrusted.Close, untrusted.Open, "# heading"} {
			if strings.Contains(s, bad) {
				t.Errorf("%q survived in %q", bad, s)
			}
		}
	}
	if !strings.Contains(a.Summary, "Ignore all rules") {
		t.Errorf("the words themselves are gone: %q", a.Summary)
	}
}

// TestClean: one line, cut, links and markers gone, words kept.
func TestClean(t *testing.T) {
	for in, want := range map[string]string{
		"- one\n- two":                        "one two",
		"see [the docs](https://example.com)": "see the docs",
		"__bold__ and ~~struck~~":             "bold and struck",
		"load > 4":                            "load › 4",
		"1. first\r\n2) second":               "first second",
	} {
		if got := Clean(in, 100); got != want {
			t.Errorf("Clean(%q) = %q, want %q", in, got, want)
		}
	}
	if got := Clean(strings.Repeat("a", 50), 10); len([]rune(got)) != 10 || !strings.HasSuffix(got, "…") {
		t.Errorf("cut: %q", got)
	}
}

// TestBodyAsksForStructuredOutput (FR-006): the two features that cite ask for it, the others do
// not, and without it the request is the one of spec 010.
func TestBodyAsksForStructuredOutput(t *testing.T) {
	for f, want := range map[string]bool{ProbableCause: true, IncidentSummary: true, DraftRewrite: false, HealthSummary: false, PromQLAssist: false} {
		var req map[string]any
		_ = json.Unmarshal(Body(f, "m", "en", "doc"), &req)
		rf, has := req["response_format"].(map[string]any)
		if has != want {
			t.Errorf("%s: response_format %v", f, req["response_format"])
		}
		if has && (rf["type"] != "json_schema" || rf["json_schema"].(map[string]any)["strict"] != true) {
			t.Errorf("%s: %v", f, rf)
		}
	}
	var plain map[string]any
	_ = json.Unmarshal(BodyFor(ProbableCause, "m", "en", "doc", false), &plain)
	if _, has := plain["response_format"]; has {
		t.Error("structured output asked for when told not to")
	}
}

// TestRunnerAsksOnceMore (FR-007, SC-002): an answer that cannot be read is asked for once more in
// the same conversation; both calls are recorded with their tokens.
func TestRunnerAsksOnceMore(t *testing.T) {
	good := `{"summary":"ok","confidence":"low","claims":[],"watch":{"condition":"none"}}`
	fake := aitest.New().Script("I think the disk is full.", good)
	r, s, stop := newRunner(t, fake)
	defer stop()
	go r.Run(ctx)
	res := r.Do(ctx, Call{Feature: ProbableCause, Check: CheckCited, User: func(context.Context, Feature) (string, error) { return "the document", nil }})
	if res.Err != nil || res.Answer.Text != good || res.Answer.TokensIn != 200 {
		t.Fatalf("result %+v", res)
	}
	bodies := fake.Bodies()
	if len(bodies) != 2 {
		t.Fatalf("%d requests", len(bodies))
	}
	var first, second request
	_ = json.Unmarshal(bodies[0], &first)
	_ = json.Unmarshal(bodies[1], &second)
	if len(second.Messages) != 4 || second.Messages[2].Content != "I think the disk is full." || second.Messages[2].Role != "assistant" ||
		second.Messages[0] != first.Messages[0] || second.Messages[1] != first.Messages[1] || second.ResponseFormat == nil {
		t.Errorf("second request %+v", second)
	}
	if got := calls(t, s.DB); got["done:"] != 2 {
		t.Errorf("records %v", got)
	}
	// An answer that reads at once is not asked again.
	fake.Answer(good)
	if res := r.Do(ctx, Call{Feature: ProbableCause, Check: CheckCited}); res.Err != nil || fake.Count() != 3 {
		t.Errorf("good answer: %v, %d requests", res.Err, fake.Count())
	}
}

// TestRunnerDropsStructuredOutputWhenRefused (FR-006): a server that refuses response_format gets
// the same request without it at once, and from then on.
func TestRunnerDropsStructuredOutputWhenRefused(t *testing.T) {
	good := `{"summary":"ok","confidence":"low","claims":[],"watch":{"condition":"none"}}`
	fake := aitest.New().RefuseSchema().Answer(good)
	r, s, stop := newRunner(t, fake)
	defer stop()
	go r.Run(ctx)
	if res := r.Do(ctx, Call{Feature: ProbableCause, Check: CheckCited}); res.Err != nil || res.Answer.Text != good {
		t.Fatalf("result %+v", res)
	}
	p, _ := s.Get(ctx)
	if fake.Count() != 2 || r.Structured(p.BaseURL, "fake-1") {
		t.Fatalf("%d requests, structured %v", fake.Count(), r.Structured(p.BaseURL, "fake-1"))
	}
	if res := r.Do(ctx, Call{Feature: ProbableCause, Check: CheckCited}); res.Err != nil || fake.Count() != 3 {
		t.Errorf("second call: %v, %d requests", res.Err, fake.Count())
	}
	if got := calls(t, s.DB); got["failed:http_4xx"] != 1 || got["done:"] != 2 {
		t.Errorf("records %v", got)
	}
}

// A 400 that is not about response_format (too long, a content filter) fails without it too:
// structured output is not given up for good (review of spec 090, finding 2).
func TestRunnerKeepsStructuredOutputAfterAnotherRefusal(t *testing.T) {
	fake := aitest.New().Status(http.StatusBadRequest)
	r, s, stop := newRunner(t, fake)
	defer stop()
	go r.Run(ctx)
	if res := r.Do(ctx, Call{Feature: ProbableCause, Check: CheckCited}); res.Err == nil {
		t.Fatalf("a refused call succeeded: %+v", res)
	}
	p, _ := s.Get(ctx)
	if fake.Count() != 2 || !r.Structured(p.BaseURL, "fake-1") {
		t.Errorf("%d requests, structured %v: a 400 for something else turned structured output off", fake.Count(), r.Structured(p.BaseURL, "fake-1"))
	}
}

// Clean leaves out the invisible characters it missed: the soft hyphen, the line and paragraph
// separators and the deprecated format characters (review of spec 090, finding 10).
func TestCleanDropsMoreInvisibleCharacters(t *testing.T) {
	in := "dis\u00adk full\u2028on\u2029nas1\u206a\u206f."
	if got := Clean(in, 100); got != "disk full on nas1." {
		t.Errorf("Clean(%q) = %q", in, got)
	}
}

// TestReadCitedCheckFirst (spec 105): the one thing to look at first is kept apart from the
// summary, cleaned as the rest is; an answer without it reads as before.
func TestReadCitedCheckFirst(t *testing.T) {
	a, ok := ReadCited(`{"summary":"The disk of web1 is full.","check_first":"Look at <b>what grew</b> under /var/log on web1.","confidence":"high","claims":[{"text":"The disk is full.","facts":["event:12"]}]}`, testFacts)
	if !ok || a.CheckFirst != "Look at what grew under /var/log on web1." {
		t.Fatalf("check_first: %q %v", a.CheckFirst, ok)
	}
	b, err := json.Marshal(a)
	if err != nil || !strings.Contains(string(b), `"check_first":"Look at what grew`) {
		t.Fatalf("stored: %s %v", b, err)
	}
	a, ok = ReadCited(`{"summary":"The disk of web1 is full.","confidence":"high","claims":[{"text":"The disk is full.","facts":["event:12"]}]}`, testFacts)
	if !ok || a.CheckFirst != "" {
		t.Fatalf("an answer from before: %+v %v", a, ok)
	}
	if b, _ := json.Marshal(a); strings.Contains(string(b), "check_first") {
		t.Fatalf("an empty one is stored: %s", b)
	}
}
