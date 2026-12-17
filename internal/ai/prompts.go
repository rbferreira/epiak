// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package ai

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/rbferreira/epiak/internal/untrusted"
)

// The fixed instructions of each feature (research R11). They are part of what the preview shows;
// changing them changes what every installation sends, so they change only with the spec.
var instructions = map[string]string{
	ProbableCause:   `You are helping an on-call engineer during an outage. Below is everything Epiak, a monitoring system, knows about one incident: the failing object, its dependencies, its timeline, past incidents, what the team wrote down, and the probable cause candidates its rules found. Each fact starts with its id in square brackets, such as [event:12]; a line without an id is not a fact. Reply with one JSON object and nothing else, with these fields: "summary" (at most three short sentences, about 60 words in all: what most likely caused this incident; if a candidate looks unrelated, say so; when the facts are not enough, say that), "check_first" (one short sentence: the first thing a person should look at or do, or "" when the summary already is that), "confidence" ("high", "medium" or "low"), "claims" (at most five objects, each with "text", one sentence, and "facts", the ids of the facts it rests on, copied exactly; a claim without a fact id is discarded), and "watch" (how to tell that a fix held: {"condition": "below" or "above", "fact": the id of the incident's own object when it is a metric, "value": a number, "minutes": at least 5, "times": null} or {"condition": "passes", "fact": the id of a check, "value": null, "minutes": null, "times": at least 3}, or {"condition": "none", "fact": "", "value": null, "minutes": null, "times": null}). Never write commands, links or Markdown: plain text inside the fields.`,
	IncidentSummary: `The incident below is over. From these facts only, and inventing nothing, write a short postmortem for the team's knowledge base. Each fact starts with its id in square brackets, such as [event:12]; a line without an id is not a fact. Reply with one JSON object and nothing else, with these string fields: "summary" (two or three sentences: what failed and for how long), "impact" (what was affected), "cause" (what caused it), "fix" (what fixed it), "follow_ups" (what would keep it from happening again), and "claims" (at most five objects, each with "text", one sentence the postmortem rests on, and "facts", the ids of the facts that show it, copied exactly). Leave a field "" when the facts do not say: never write "unknown" or guess. Plain text inside the fields: no Markdown, no links, no commands.`,
	DraftRewrite:    `Below is a draft entry of a team's knowledge base about their infrastructure, followed by what Epiak knows about its subject. Rewrite the draft so it is clear and useful to someone on call at 3 a.m.: keep every fact, correct obvious mistakes using the context, remove repetition, invent nothing. A field that is empty in the draft is something nobody wrote down yet: leave it "", and do not guess it in the title or the body. Reply with one JSON object and nothing else, with "title", "body" and each field listed under "Fields" as string fields. Plain text: no Markdown headings.`,
	HealthSummary:   `Below are the figures of a health report that Epiak, a monitoring system, built for a team that runs the infrastructure: the incidents of a period, what is still open, what failed again after a fix, availability, and what is about to become a problem. Write a summary of at most four sentences for the person who reads it first thing in the morning: what mattered, what is still open, and what to look at first. Use only these figures: invent nothing and do not repeat every number. Plain text only: no Markdown, no lists, no links.`,
	PromQLAssist:    `Below is a question from an engineer who runs Epiak, a monitoring system, and then the metric names and label names that exist in Epiak's database over the last seven days. Write one PromQL query that answers the question, using only those names and standard PromQL functions and operators. Reply with one JSON object and nothing else, with one string field "promql" that holds the query. Plain text inside the field: no Markdown, no code fence, no comments.`,
	Test:            `Reply with the single word: ok`,
}

// languageNames name the installation's languages for a model, in English.
var languageNames = map[string]string{"en": "English", "pt-BR": "Brazilian Portuguese"}

// LanguageName is how instructions name lang.
func LanguageName(lang string) string {
	if n, ok := languageNames[lang]; ok {
		return n
	}
	return lang
}

// Instructions is a feature's system message for lang.
func Instructions(feature, lang string) string {
	text := instructions[feature]
	if feature == Test {
		return text
	}
	return text + " " + untrusted.Rule + " Answer in " + LanguageName(lang) + "."
}

type message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type request struct {
	Model          string          `json:"model"`
	Messages       []message       `json:"messages"`
	Temperature    float64         `json:"temperature"`
	Stream         bool            `json:"stream"`
	ResponseFormat *responseFormat `json:"response_format,omitempty"`
}

// responseFormat asks for structured output (spec 090, FR-006), as OpenAI and Ollama's
// OpenAI-compatible endpoint take it.
type responseFormat struct {
	Type       string         `json:"type"`
	JSONSchema map[string]any `json:"json_schema"`
}

// Body is the exact request a feature sends: the one function the runner and the preview share,
// so what the screen shows is what leaves (research R9). A feature with a schema asks for
// structured output.
func Body(feature, model, lang, user string) []byte {
	return BodyFor(feature, model, lang, user, Schema(feature) != nil)
}

// BodyFor is Body with structured output asked for or not: the runner leaves it out for a
// provider that refused it (FR-006).
func BodyFor(feature, model, lang, user string, structured bool) []byte {
	return BodyWith(feature, model, lang, "", user, Schema(feature), structured)
}

// BodyWith is BodyFor for a call that brings its own instructions and schema, as an agent plugin's
// ask_model does (spec 109). A system given replaces the feature's instructions; Epiak's sentence
// about fenced text follows it, and the language is the plugin's to keep. Without one it is BodyFor.
func BodyWith(feature, model, lang, system, user string, schema map[string]any, structured bool) []byte {
	sys := Instructions(feature, lang)
	if system != "" {
		sys = system + " " + untrusted.Rule
	}
	r := request{Model: model, Temperature: 0.2, Messages: []message{
		{Role: "system", Content: sys},
		{Role: "user", Content: user},
	}}
	if structured && schema != nil {
		r.ResponseFormat = &responseFormat{Type: "json_schema", JSONSchema: map[string]any{"name": feature, "strict": true, "schema": schema}}
	}
	b, _ := json.Marshal(r)
	return b
}

// RetryBody is the second attempt after an answer that could not be read (FR-007): the same
// request, then the model's answer and one line saying what was wrong, so nothing is sent twice
// but what the model needs to answer again.
func RetryBody(first []byte, answer, problem string) []byte {
	var r request
	if err := json.Unmarshal(first, &r); err != nil {
		return first
	}
	if a := []rune(answer); len(a) > maxRetryEcho {
		answer = string(a[:maxRetryEcho])
	}
	r.Messages = append(r.Messages, message{Role: "assistant", Content: answer},
		message{Role: "user", Content: "Your answer could not be read (" + problem + "). Reply again with only the JSON object described above, and nothing else."})
	b, _ := json.Marshal(r)
	return b
}

// TestUser is the user message of the Test button.
const TestUser = "ok?"

// DraftText is a draft entry as the rewrite sends it, before the context bundle.
func DraftText(typ, title, body string, fields map[string]string, names []string) string {
	var w strings.Builder
	fmt.Fprintf(&w, "# Draft (%s)\n\nTitle: %s\n\nFields:\n", typ, title)
	for _, k := range names {
		fmt.Fprintf(&w, "- %s: %s\n", k, fields[k])
	}
	fmt.Fprintf(&w, "\nBody:\n%s\n\n# Context\n\n", body)
	return w.String()
}

// ParseObject reads the JSON object a model was asked for, leniently: code fences and text around
// the object are ignored, and a list becomes lines (research R2). ok is false when there is no
// object to read.
func ParseObject(text string) (map[string]string, bool) {
	i, j := strings.Index(text, "{"), strings.LastIndex(text, "}")
	if i < 0 || j <= i {
		return nil, false
	}
	var raw map[string]any
	if err := json.Unmarshal([]byte(text[i:j+1]), &raw); err != nil {
		return nil, false
	}
	out := make(map[string]string, len(raw))
	keys := make([]string, 0, len(raw))
	for k := range raw {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		out[k] = flatten(raw[k])
	}
	return out, true
}

func flatten(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(x)
	case []any:
		var lines []string
		for _, e := range x {
			if s := flatten(e); s != "" {
				lines = append(lines, "- "+s)
			}
		}
		return strings.Join(lines, "\n")
	case map[string]any:
		b, _ := json.Marshal(x)
		return string(b)
	}
	return strings.TrimSpace(fmt.Sprint(v))
}
