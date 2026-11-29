// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package knowledge is the knowledge base of ADR-0015 (spec 009): typed entries tied to the objects
// Epiak monitors, the To review queue of drafts written when incidents resolve, retrieval by the
// dependency graph and then by text, and the context bundle every AI feature reads.
package knowledge

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// Entry types (ADR-0015, Entries). A new one needs an amendment to the ADR.
const (
	Resolution = "resolution"
	Runbook    = "runbook"
	KnownIssue = "known_issue"
	Postmortem = "postmortem"
	Note       = "note"
)

// Types lists the entry types in the order screens show them.
var Types = []string{Resolution, Runbook, KnownIssue, Postmortem, Note}

// Statuses.
const (
	Draft     = "draft"
	Confirmed = "confirmed"
	Archived  = "archived"
)

// Origins: who wrote an entry.
const (
	ByPerson     = "person"
	ByMechanical = "mechanical" // the drafter, from the timeline
	ByAI         = "ai"
)

// Limits of data-model.md.
const (
	maxTitle     = 200
	maxBody      = 20000
	maxField     = 4000
	maxURL       = 2000
	maxSubjects  = 20
	maxIncidents = 100
	maxModel     = 200
)

// fieldsOf are each type's own fields, in the order they are shown and indexed; required lists
// those that must not be empty.
var fieldsOf = map[string][]string{
	Resolution: {"symptom", "cause", "fix"},
	Runbook:    {"when", "steps", "url"},
	KnownIssue: {"symptom", "workaround", "until"},
	Postmortem: {"summary", "impact", "cause", "fix", "follow_ups"},
	Note:       {},
}

var required = map[string][]string{
	Resolution: {"symptom"},
	Runbook:    {"when"},
	KnownIssue: {"symptom"},
	Postmortem: {"summary"},
}

// Entry is one piece of knowledge as the API returns it.
type Entry struct {
	ID          int64             `json:"id"`
	Type        string            `json:"type"`
	Title       string            `json:"title"`
	Body        string            `json:"body"`
	Fields      map[string]string `json:"fields"`
	Subjects    []string          `json:"subjects"`
	Incidents   []int64           `json:"incidents"`
	Status      string            `json:"status"`
	Origin      string            `json:"origin"`
	Model       string            `json:"model,omitempty"`
	CreatedBy   string            `json:"created_by"`
	CreatedAt   time.Time         `json:"created_at"`
	ConfirmedBy *string           `json:"confirmed_by"`
	ConfirmedAt *time.Time        `json:"confirmed_at"`
	UpdatedBy   *string           `json:"updated_by"`
	UpdatedAt   time.Time         `json:"updated_at"`
	Version     int64             `json:"version"`
	Expired     bool              `json:"expired"`

	// Filled by the API from the inventory and the history: what the entry points at that is gone.
	SubjectsGone  []string `json:"subjects_gone,omitempty"`
	IncidentsGone []int64  `json:"incidents_gone,omitempty"`

	root string // the object a queue draft groups on
}

// Input is what a person, a token or the drafter writes.
type Input struct {
	Type      string            `json:"type"`
	Title     string            `json:"title"`
	Body      string            `json:"body"`
	Fields    map[string]string `json:"fields"`
	Subjects  []string          `json:"subjects"`
	Incidents []int64           `json:"incidents"`
	Status    string            `json:"status,omitempty"` // create only: draft or confirmed
	Model     string            `json:"model,omitempty"`  // tokens only
	Version   int64             `json:"-"`                // from If-Match
}

// FieldError is a value refused, with the field and a catalog code.
type FieldError struct {
	Field  string
	Code   string
	Params map[string]any
}

func (e *FieldError) Error() string { return fmt.Sprintf("knowledge: %s: %s", e.Field, e.Code) }

func fieldErr(field, code string, params map[string]any) error {
	return &FieldError{Field: field, Code: code, Params: params}
}

// Errors of the store.
var (
	ErrNotFound        = errors.New("knowledge: not found")
	ErrVersionConflict = errors.New("knowledge: changed since it was read")
	ErrPeopleOnly      = errors.New("knowledge: only a person can do this")
	ErrNotDraft        = errors.New("knowledge: not a draft")
	ErrNotConfirmed    = errors.New("knowledge: not confirmed")
	ErrNotArchived     = errors.New("knowledge: not archived")
)

var (
	labelSubject = regexp.MustCompile(`^label:[a-zA-Z_][a-zA-Z0-9_]*=.+$`)
	dateOnly     = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
	objectKinds  = []string{"host", "check", "target", "agent", "threshold", "epiak"}
)

// Any is the subject of knowledge about the whole installation.
const Any = "epiak:any"

// ValidSubject reports whether s is an object key, a label subject or the installation (ADR-0015).
// The object need not exist: a removed object's knowledge is kept.
func ValidSubject(s string) bool {
	if n := utf8.RuneCountInString(s); n < 3 || n > 300 || strings.ContainsAny(s, "\n\r\t") {
		return false
	}
	if strings.HasPrefix(s, "label:") {
		return labelSubject.MatchString(s)
	}
	kind, rest, ok := strings.Cut(s, ":")
	return ok && rest != "" && slices.Contains(objectKinds, kind)
}

// clean trims the input and checks it against its type. Fields not of the type are refused, so a
// typo is reported, not dropped. confirming adds the rules that apply only to confirmed entries.
func (in *Input) clean(confirming bool) error {
	if _, ok := fieldsOf[in.Type]; !ok {
		return fieldErr("type", "invalid_choice", map[string]any{"field": "type", "allowed": strings.Join(Types, ", ")})
	}
	in.Title = strings.TrimSpace(in.Title)
	if in.Title == "" {
		return fieldErr("title", "knowledge_required", map[string]any{"field": "title"})
	}
	if utf8.RuneCountInString(in.Title) > maxTitle {
		return fieldErr("title", "knowledge_too_long", map[string]any{"field": "title", "max": maxTitle})
	}
	in.Body = strings.TrimSpace(in.Body)
	if utf8.RuneCountInString(in.Body) > maxBody {
		return fieldErr("body", "knowledge_too_long", map[string]any{"field": "body", "max": maxBody})
	}
	fields := map[string]string{}
	for k, v := range in.Fields {
		if !slices.Contains(fieldsOf[in.Type], k) {
			return fieldErr("fields", "knowledge_unknown_field", map[string]any{"name": k})
		}
		if v = strings.TrimSpace(v); v != "" {
			fields[k] = v
		}
	}
	in.Fields = fields
	for _, k := range fieldsOf[in.Type] {
		v, limit := fields[k], maxField
		if k == "url" {
			limit = maxURL
		}
		if utf8.RuneCountInString(v) > limit {
			return fieldErr(k, "knowledge_too_long", map[string]any{"field": k, "max": limit})
		}
	}
	for _, k := range required[in.Type] {
		if fields[k] == "" {
			return fieldErr(k, "knowledge_required", map[string]any{"field": k})
		}
	}
	switch in.Type {
	case Runbook:
		if fields["steps"] == "" && fields["url"] == "" {
			return fieldErr("steps", "knowledge_steps_or_url", nil)
		}
		if u := fields["url"]; u != "" {
			p, err := url.Parse(u)
			if err != nil || (p.Scheme != "http" && p.Scheme != "https") || p.Host == "" {
				return fieldErr("url", "invalid_url", nil)
			}
		}
	case KnownIssue:
		if d := fields["until"]; d != "" {
			if _, err := time.Parse(time.DateOnly, d); err != nil || !dateOnly.MatchString(d) {
				return fieldErr("until", "invalid_date", nil)
			}
		}
	case Resolution:
		if confirming && fields["fix"] == "" {
			return fieldErr("fix", "knowledge_required", map[string]any{"field": "fix"})
		}
	}
	var subjects []string
	for _, s := range in.Subjects {
		s = strings.TrimSpace(s)
		if !ValidSubject(s) {
			return fieldErr("subjects", "invalid_subject", map[string]any{"subject": s})
		}
		if !slices.Contains(subjects, s) {
			subjects = append(subjects, s)
		}
	}
	if len(subjects) == 0 {
		return fieldErr("subjects", "knowledge_required", map[string]any{"field": "subjects"})
	}
	if len(subjects) > maxSubjects {
		return fieldErr("subjects", "knowledge_too_many", map[string]any{"field": "subjects", "max": maxSubjects})
	}
	in.Subjects = subjects
	var incidents []int64
	for _, id := range in.Incidents {
		if id > 0 && !slices.Contains(incidents, id) {
			incidents = append(incidents, id)
		}
	}
	if len(incidents) > maxIncidents {
		return fieldErr("incidents", "knowledge_too_many", map[string]any{"field": "incidents", "max": maxIncidents})
	}
	in.Incidents = incidents
	in.Model = strings.TrimSpace(in.Model)
	if utf8.RuneCountInString(in.Model) > maxModel {
		return fieldErr("model", "knowledge_too_long", map[string]any{"field": "model", "max": maxModel})
	}
	return nil
}

// fieldsText joins the type's text fields for the full-text index, in their order.
func fieldsText(typ string, fields map[string]string) string {
	var parts []string
	for _, k := range fieldsOf[typ] {
		if v := fields[k]; v != "" && k != "url" && k != "until" {
			parts = append(parts, v)
		}
	}
	return strings.Join(parts, "\n")
}

// expired reports whether a known issue is past its end date; today is YYYY-MM-DD in Epiak's zone.
func expired(typ string, fields map[string]string, today string) bool {
	d := fields["until"]
	return typ == KnownIssue && d != "" && d < today
}
