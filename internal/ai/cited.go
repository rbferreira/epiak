// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package ai

import (
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/rbferreira/epiak/internal/knowledge"
	"github.com/rbferreira/epiak/internal/untrusted"
)

// Limits of a cited answer (spec 090, FR-008).
const (
	MaxClaims     = 6
	maxClaim      = 300
	maxSummary    = 600
	maxCheckFirst = 240
	maxRetryEcho  = 2000
)

// Confidence levels a model may give.
var confidences = []string{"high", "medium", "low"}

// Claim is one sentence of the model's answer with the facts it cites, in Epiak's own words.
type Claim struct {
	Text  string           `json:"text" i18n:"external"`
	Facts []knowledge.Fact `json:"facts"`
}

// WatchIdea is the condition a model proposes to tell that a fix held, as it wrote it: package
// watch checks it against the incident's context before anyone sees it (FR-019).
type WatchIdea struct {
	Condition string   `json:"condition"` // below, above or passes
	Fact      string   `json:"fact"`
	Value     *float64 `json:"value"`
	Minutes   *int     `json:"minutes"`
	Times     *int     `json:"times"`
}

// CitedAnswer is the model's cause as it is stored and shown (spec 090): cleaned, with every claim
// resting on facts of the document the model was given.
type CitedAnswer struct {
	Summary string `json:"summary" i18n:"external"`
	// CheckFirst is the one thing to look at first, in a sentence (spec 105); an answer from before
	// it has none.
	CheckFirst string    `json:"check_first,omitempty" i18n:"external"`
	Confidence string    `json:"confidence"`
	Claims     []Claim   `json:"claims"`
	Dropped    int       `json:"dropped"`
	Structured bool      `json:"structured"` // false: the model answered prose, so nothing is cited
	Model      string    `json:"model"`
	At         time.Time `json:"at"`
	// Watch is the model's proposal before validation; it is not part of what people see.
	Watch *WatchIdea `json:"-"`
}

// ErrUnreadable means an answer holds no object to read.
var ErrUnreadable = errors.New("ai: the answer is not one JSON object")

// claimSchema is a claim in the structured output schema.
var claimSchema = map[string]any{
	"type": "object", "additionalProperties": false, "required": []string{"text", "facts"},
	"properties": map[string]any{
		"text":  map[string]any{"type": "string"},
		"facts": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
	},
}

// schemas are the structured output schemas of the features that cite (FR-006), strict: every
// property required, none other allowed.
var schemas = map[string]map[string]any{
	ProbableCause: {
		"type": "object", "additionalProperties": false, "required": []string{"summary", "check_first", "confidence", "claims", "watch"},
		"properties": map[string]any{
			"summary":     map[string]any{"type": "string"},
			"check_first": map[string]any{"type": "string"},
			"confidence":  map[string]any{"type": "string", "enum": confidences},
			"claims":      map[string]any{"type": "array", "items": claimSchema},
			"watch": map[string]any{
				"type": "object", "additionalProperties": false, "required": []string{"condition", "fact", "value", "minutes", "times"},
				"properties": map[string]any{
					"condition": map[string]any{"type": "string", "enum": []string{"none", "below", "above", "passes"}},
					"fact":      map[string]any{"type": "string"},
					"value":     map[string]any{"type": []string{"number", "null"}},
					"minutes":   map[string]any{"type": []string{"integer", "null"}},
					"times":     map[string]any{"type": []string{"integer", "null"}},
				},
			},
		},
	},
	IncidentSummary: {
		"type": "object", "additionalProperties": false,
		"required": []string{"summary", "impact", "cause", "fix", "follow_ups", "claims"},
		"properties": map[string]any{
			"summary": map[string]any{"type": "string"}, "impact": map[string]any{"type": "string"},
			"cause": map[string]any{"type": "string"}, "fix": map[string]any{"type": "string"},
			"follow_ups": map[string]any{"type": "string"}, "claims": map[string]any{"type": "array", "items": claimSchema},
		},
	},
}

// Schema is the structured output schema of a feature, nil for those that answer free text.
func Schema(feature string) map[string]any { return schemas[feature] }

// rawAnswer is what the tolerant parser read, before any check.
type rawAnswer struct {
	fields map[string]any
}

// readObject finds the JSON object in a model's text: code fences and text around it are ignored
// (FR-005).
func readObject(text string) (rawAnswer, error) {
	i, j := strings.Index(text, "{"), strings.LastIndex(text, "}")
	if i < 0 || j <= i {
		return rawAnswer{}, ErrUnreadable
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(text[i:j+1]), &m); err != nil {
		return rawAnswer{}, ErrUnreadable
	}
	lower := make(map[string]any, len(m))
	for k, v := range m {
		lower[strings.ToLower(strings.TrimSpace(k))] = v
	}
	return rawAnswer{fields: lower}, nil
}

func (r rawAnswer) str(keys ...string) string {
	for _, k := range keys {
		if v, ok := r.fields[k]; ok {
			if s := flatten(v); s != "" {
				return s
			}
		}
	}
	return ""
}

// CheckCited says why a model's text cannot be read as a cited answer, nil when it can: the one
// test the runner asks again for (FR-007).
func CheckCited(text string) error {
	r, err := readObject(text)
	if err != nil {
		return err
	}
	if r.str("summary", "cause") == "" {
		return errors.New(`ai: the answer has no "summary"`)
	}
	return nil
}

// ReadCited reads and checks a model's answer against the facts of the document it was given
// (FR-005, FR-008, FR-009). A text with no object becomes an unstructured summary, nothing cited;
// ok is false when nothing at all can be used.
func ReadCited(text string, facts map[string]knowledge.Fact) (CitedAnswer, bool) {
	r, err := readObject(text)
	if err != nil {
		prose := Clean(text, maxSummary)
		if prose == "" || strings.ContainsAny(strings.TrimSpace(text)[:1], "{[") {
			return CitedAnswer{}, false // JSON-shaped and broken, or empty: nothing a person should read
		}
		return CitedAnswer{Summary: prose, Confidence: "low", Claims: []Claim{}}, true
	}
	a := CitedAnswer{Structured: true, Claims: []Claim{}}
	a.Summary = Clean(r.str("summary", "cause"), maxSummary)
	if a.Summary == "" {
		return CitedAnswer{}, false
	}
	a.Confidence = strings.ToLower(strings.TrimSpace(r.str("confidence")))
	if !contains(confidences, a.Confidence) {
		a.Confidence = "low"
	}
	a.CheckFirst = Clean(r.str("check_first"), maxCheckFirst)
	a.Claims, a.Dropped = readClaims(r.fields["claims"], facts)
	if len(a.Claims) == 0 {
		a.Confidence = "low" // a cause with nothing in the data behind it is a guess
	}
	a.Watch = readWatch(r.fields["watch"])
	return a, true
}

// readClaims keeps the claims that cite at least one fact of the document, at most MaxClaims, and
// counts the others.
func readClaims(v any, facts map[string]knowledge.Fact) ([]Claim, int) {
	list, _ := v.([]any)
	out := []Claim{}
	dropped := 0
	for _, item := range list {
		m, ok := item.(map[string]any)
		if !ok {
			dropped++
			continue
		}
		lower := map[string]any{}
		for k, v := range m {
			lower[strings.ToLower(k)] = v
		}
		text := Clean(flatten(firstOf(lower, "text", "claim")), maxClaim)
		var cited []knowledge.Fact
		seen := map[string]bool{}
		for _, id := range factIDs(firstOf(lower, "facts", "evidence", "cites", "ids")) {
			if f, ok := facts[id]; ok && !seen[id] {
				seen[id] = true
				cited = append(cited, f)
			}
		}
		if text == "" || len(cited) == 0 || len(out) == MaxClaims {
			dropped++
			continue
		}
		out = append(out, Claim{Text: text, Facts: cited})
	}
	return out, dropped
}

func firstOf(m map[string]any, keys ...string) any {
	for _, k := range keys {
		if v, ok := m[k]; ok {
			return v
		}
	}
	return nil
}

// idSplit separates ids written in one string: "event:3, audit:7" or "[event:3] [audit:7]".
var idSplit = regexp.MustCompile(`[\s,;]+`)

// factIDs reads the ids a claim cites, whether a list or one string, each normalized.
func factIDs(v any) []string {
	var raw []string
	switch x := v.(type) {
	case string:
		raw = idSplit.Split(x, -1)
	case []any:
		for _, e := range x {
			if s, ok := e.(string); ok {
				raw = append(raw, idSplit.Split(s, -1)...)
			}
		}
	}
	var out []string
	for _, s := range raw {
		if id := NormalizeFact(s); id != "" {
			out = append(out, id)
		}
	}
	return out
}

// NormalizeFact reads one id as a model may write it: brackets, quotes and "#" around it are
// dropped, and the kind is lower case. The rest is kept as written: an id is found exactly or not
// at all.
func NormalizeFact(s string) string {
	s = strings.Trim(strings.TrimSpace(s), "[]()<>{}\"'`#.")
	kind, rest, ok := strings.Cut(s, ":")
	if !ok || kind == "" || rest == "" {
		return ""
	}
	return strings.ToLower(kind) + ":" + rest
}

// readWatch reads the model's proposal, nil for "none" or anything unusable.
func readWatch(v any) *WatchIdea {
	m, ok := v.(map[string]any)
	if !ok {
		return nil
	}
	w := &WatchIdea{Condition: strings.ToLower(strings.TrimSpace(flatten(m["condition"]))), Fact: NormalizeFact(flatten(m["fact"]))}
	if w.Condition != "below" && w.Condition != "above" && w.Condition != "passes" || w.Fact == "" {
		return nil
	}
	if f, ok := number(m["value"]); ok {
		w.Value = &f
	}
	if f, ok := number(m["minutes"]); ok {
		n := int(f)
		w.Minutes = &n
	}
	if f, ok := number(m["times"]); ok {
		n := int(f)
		w.Times = &n
	}
	return w
}

func number(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(x), "%")), 64)
		return f, err == nil
	}
	return 0, false
}

func contains(list []string, s string) bool {
	for _, e := range list {
		if e == s {
			return true
		}
	}
	return false
}

// ReadClaims checks the claims of a summary as ReadCited does, for the postmortem draft.
func ReadClaims(text string, facts map[string]knowledge.Fact) ([]Claim, int) {
	r, err := readObject(text)
	if err != nil {
		return []Claim{}, 0
	}
	return readClaims(r.fields["claims"], facts)
}

var (
	links    = regexp.MustCompile(`(?i)\b(?:https?|ftp)://\S+|\bwww\.\S+`)
	tags     = regexp.MustCompile(`</?[a-zA-Z][^<>]*>`)
	mdLink   = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
	mdStart  = regexp.MustCompile(`^(#{1,6}|>|[-*+]|\d+[.)])\s+`)
	mdMarks  = regexp.MustCompile(`[*]{2}|__|~~|` + "`+")
	spaces   = regexp.MustCompile(`\s+`)
	hiddenRe = regexp.MustCompile(`[\x{00ad}\x{200b}-\x{200f}\x{202a}-\x{202e}\x{2060}-\x{206f}\x{feff}\x{061c}]`)
)

// Clean makes what a model wrote safe to show and to send (FR-009): one line of plain text, cut to
// n characters, with no control, bidirectional or invisible character, no HTML tag, no Markdown
// marker or code, no link, and no fence marker that could close a fence.
func Clean(s string, n int) string {
	s = hiddenRe.ReplaceAllString(s, "")
	s = mdLink.ReplaceAllString(s, "$1")
	s = links.ReplaceAllString(s, "")
	s = tags.ReplaceAllString(s, "")
	s = strings.NewReplacer("<", "‹", ">", "›").Replace(s)
	var lines []string
	for _, l := range strings.FieldsFunc(s, func(r rune) bool { return r == '\n' || r == '\r' }) {
		l = mdStart.ReplaceAllString(strings.TrimSpace(l), "")
		lines = append(lines, mdMarks.ReplaceAllString(l, ""))
	}
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' { // the line and paragraph separators too
			return ' '
		}
		return r
	}, strings.Join(lines, " "))
	s = untrusted.Neutralise(s)
	s = strings.TrimSpace(spaces.ReplaceAllString(s, " "))
	if utf8.RuneCountInString(s) > n {
		s = strings.TrimSpace(string([]rune(s)[:n-1])) + "…"
	}
	return s
}
