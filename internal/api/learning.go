// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/rbferreira/epiak/internal/actions"
	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/notebook"
	"github.com/rbferreira/epiak/internal/plans"
	"github.com/rbferreira/epiak/internal/server"
	"github.com/rbferreira/epiak/internal/study"
)

// Spec 115, ADR-0024: what Epibot learned by itself, the nights it studied and the settings of the
// learning mode. People in a session only, never a token or a panel: everybody reads, operators
// correct, administrators set the mode and study now.

// StudyEvent is the type of the live stream's event that a study started or ended.
const StudyEvent = "study"

// shownNights and shownProposals are how many the lists give.
const (
	shownNights    = 60
	shownProposals = 30
)

func (a *API) registerLearning() {
	read := access{perm: auth.PermRead, sessionOnly: true}
	operate := access{perm: auth.PermOperate, sessionOnly: true}
	admin := access{perm: auth.PermAdmin, sessionOnly: true}
	a.handle("GET", "/agent/notes", read, a.listAgentNotes)
	a.handle("POST", "/agent/notes", operate, a.createAgentNote)
	a.handle("PATCH", "/agent/notes/{id}", operate, a.updateAgentNote)
	a.handle("DELETE", "/agent/notes/{id}", operate, a.deleteAgentNote)
	a.handle("POST", "/agent/notes/{id}/confirm", operate, a.confirmAgentNote)
	a.handle("GET", "/agent/nights", read, a.listAgentNights)
	a.handle("POST", "/agent/nights", admin, a.studyNow)
	a.handle("GET", "/agent/nights/preview", admin, a.previewStudy)
	a.handle("POST", "/agent/nights/{id}/undo", operate, a.undoAgentNight)
	a.handle("GET", "/agent/proposals", operate, a.listProposals)
	a.handle("GET", "/settings/agent-learning", admin, a.getLearning)
	a.handle("PUT", "/settings/agent-learning", admin, a.putLearning)
}

// agentNote is a note with what its subject and its sources are called now.
type agentNote struct {
	notebook.Note
	SubjectName string       `json:"subject_name"`
	Sources     []noteSource `json:"sources"`
}

type noteSource struct {
	notebook.Source
	Name string `json:"name"`
}

func (a *API) writeNotes(r *http.Request, notes ...notebook.Note) ([]agentNote, error) {
	names, err := a.Study.Notebook.Names(r.Context())
	if err != nil {
		return nil, err
	}
	out := make([]agentNote, len(notes))
	for i, n := range notes {
		out[i] = agentNote{Note: n, SubjectName: names[n.Subject], Sources: make([]noteSource, len(n.Sources))}
		for j, s := range n.Sources {
			out[i].Sources[j] = noteSource{Source: s, Name: names[s.Kind+":"+s.Ref]}
		}
	}
	return out, nil
}

func (a *API) writeNote(w http.ResponseWriter, r *http.Request, status int, n notebook.Note) error {
	out, err := a.writeNotes(r, n)
	if err != nil {
		return err
	}
	w.Header().Set("ETag", strconv.FormatInt(n.Version, 10))
	server.WriteJSON(w, status, out[0])
	return nil
}

func (a *API) listAgentNotes(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	state, subject := r.URL.Query().Get("state"), r.URL.Query().Get("subject")
	switch state {
	case "", notebook.Tentative, notebook.Settled, notebook.Archived:
	default:
		return fieldError("state", "invalid_choice", map[string]any{"allowed": "tentative, settled, archived"})
	}
	all, err := a.Study.Notebook.List(r.Context(), notebook.Filter{})
	if err != nil {
		return err
	}
	counts := map[string]int{notebook.Tentative: 0, notebook.Settled: 0, notebook.Archived: 0}
	var notes []notebook.Note
	for _, n := range all {
		counts[n.State]++
		if (state == n.State || state == "" && n.State != notebook.Archived) && (subject == "" || subject == n.Subject) {
			notes = append(notes, n)
		}
	}
	out, err := a.writeNotes(r, notes...)
	if err != nil {
		return err
	}
	server.WriteJSONGzip(w, r, http.StatusOK, map[string]any{"notes": out, "counts": counts})
	return nil
}

func (a *API) createAgentNote(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	var in struct {
		Subject string `json:"subject"`
		Kind    string `json:"kind"`
		Text    string `json:"text" i18n:"external"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	n, err := a.Study.Notebook.Write(r.Context(), p.User.Username, notebook.Note{Subject: in.Subject, Kind: in.Kind, Text: in.Text})
	if err != nil {
		return err
	}
	a.recordNote(r, p, "create", n)
	return a.writeNote(w, r, http.StatusCreated, n)
}

// recordNote says in the audit log what a person did to a note and what it is about, never its text.
func (a *API) recordNote(r *http.Request, p auth.Principal, did string, n notebook.Note) {
	a.record(r.Context(), r, p, "agent_note."+did, "agent_note:"+strconv.FormatInt(n.ID, 10), map[string]any{"subject": n.Subject})
}

// updateAgentNote edits the text, which is the person's from then on, or pins it: one of the two.
func (a *API) updateAgentNote(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	version, err := ifMatch(r)
	if err != nil {
		return err
	}
	var in struct {
		Text   *string `json:"text" i18n:"external"`
		Pinned *bool   `json:"pinned"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if (in.Text == nil) == (in.Pinned == nil) {
		return server.Errorf(http.StatusBadRequest, "invalid_input", nil)
	}
	var n notebook.Note
	if in.Text != nil {
		n, err = a.Study.Notebook.Edit(r.Context(), p.User.Username, id, version, *in.Text)
	} else {
		n, err = a.Study.Notebook.Pin(r.Context(), id, version, *in.Pinned)
	}
	if err != nil {
		return err
	}
	a.recordNote(r, p, "update", n)
	return a.writeNote(w, r, http.StatusOK, n)
}

func (a *API) confirmAgentNote(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	version, err := ifMatch(r)
	if err != nil {
		return err
	}
	n, err := a.Study.Notebook.Confirm(r.Context(), p.User.Username, id, version)
	if err != nil {
		return err
	}
	a.recordNote(r, p, "confirm", n)
	return a.writeNote(w, r, http.StatusOK, n)
}

func (a *API) deleteAgentNote(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	n, err := a.Study.Notebook.Get(r.Context(), id)
	if err != nil {
		return err
	}
	if err := a.Study.Notebook.Delete(r.Context(), id); err != nil {
		return err
	}
	a.recordNote(r, p, "delete", n)
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (a *API) listAgentNights(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	// Read before the list: a study that ends in between is then still running in the answer, and
	// the screen asks again, instead of ended with its night missing.
	studying := a.Study.Studying()
	nights, err := a.Study.Notebook.Nights(r.Context(), shownNights)
	if err != nil {
		return err
	}
	at, err := a.Study.Next(r.Context())
	if err != nil {
		return err
	}
	var next *time.Time
	if !at.IsZero() {
		at = at.UTC()
		next = &at
	}
	why := a.Study.Cannot(r.Context())
	out := map[string]any{"nights": nights, "studying": studying, "next": next, "can_study": why == "", "why_not": nil}
	if why != "" {
		out["why_not"] = why
	}
	server.WriteJSON(w, http.StatusOK, out)
	return nil
}

func (a *API) studyNow(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	if a.Study.Cannot(r.Context()) != "" {
		return server.Errorf(http.StatusConflict, "study_unavailable", nil)
	}
	if !a.Study.StudyNow() {
		return server.Errorf(http.StatusConflict, "study_running", nil)
	}
	a.record(r.Context(), r, p, "agent_night.run", "agent_night", nil)
	w.WriteHeader(http.StatusAccepted)
	return nil
}

// previewStudy is what would leave for the model now, before anything does (ADR-0024).
func (a *API) previewStudy(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	material, groups, err := a.Study.Preview(r.Context())
	if err != nil {
		return err
	}
	server.WriteJSONGzip(w, r, http.StatusOK, map[string]any{"material": string(material), "bytes": len(material), "groups": groups})
	return nil
}

func (a *API) undoAgentNight(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	if err := a.Study.Notebook.Undo(r.Context(), id, p.User.Username); err != nil {
		return err
	}
	a.record(r.Context(), r, p, "agent_night.undo", "agent_night:"+strconv.FormatInt(id, 10), nil)
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// listProposals are the cards of the weekly study: what waits first, then the latest decided.
func (a *API) listProposals(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	list := []plans.Proposed{}
	if a.Plans != nil {
		var err error
		if list, err = a.Plans.Proposals(r.Context(), planPerson(p.User), shownProposals); err != nil {
			return err
		}
	}
	waiting := 0
	for i := range list {
		list[i].Says = actions.Sentence(list[i].Action, a.language(r))
		if list[i].State == plans.Waiting {
			waiting++
		}
	}
	server.WriteJSON(w, http.StatusOK, map[string]any{"proposals": list, "waiting": waiting})
	return nil
}

func (a *API) getLearning(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	l, err := a.Study.Learning(r.Context())
	if err != nil {
		return err
	}
	w.Header().Set("ETag", strconv.FormatInt(l.Version, 10))
	server.WriteJSON(w, http.StatusOK, l)
	return nil
}

func (a *API) putLearning(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	version, err := ifMatch(r)
	if err != nil {
		return err
	}
	var in study.Learning
	if err := decode(r, &in); err != nil {
		return err
	}
	in.Version = version
	cur, err := a.Study.Learning(r.Context())
	if err != nil {
		return err
	}
	if in.Enabled && !cur.Enabled && a.Study.Cannot(r.Context()) != "" {
		return server.Errorf(http.StatusConflict, "study_unavailable", nil)
	}
	saved, err := a.Learnings.Put(r.Context(), in, p.User.Username)
	if err != nil {
		return err
	}
	a.Study.Look()
	a.record(r.Context(), r, p, "settings.agent_learning", "settings", map[string]any{
		"enabled": saved.Enabled, "hour": saved.Hour, "weekday": saved.Weekday, "max_tokens": saved.MaxTokens})
	w.Header().Set("ETag", strconv.FormatInt(saved.Version, 10))
	server.WriteJSON(w, http.StatusOK, saved)
	return nil
}

// notebookError maps the errors of the notebook to answers.
func notebookError(err error) (error, bool) {
	var code notebook.Code
	switch {
	case errors.Is(err, notebook.ErrNotFound):
		return server.Errorf(http.StatusNotFound, "not_found", nil), true
	case errors.Is(err, notebook.ErrVersionConflict):
		return server.Errorf(http.StatusConflict, "version_conflict", nil), true
	case errors.Is(err, notebook.ErrNotLast):
		return server.Errorf(http.StatusConflict, "night_not_last", nil), true
	case !errors.As(err, &code):
		return nil, false
	}
	switch code {
	case "text_instructs":
		return fieldError("text", "note_instructs", nil), true
	case "unknown_subject":
		return fieldError("subject", "note_subject_unknown", nil), true
	case "subject_full":
		return server.Errorf(http.StatusConflict, "note_subject_full", map[string]any{"max": notebook.MaxPerSubject}), true
	case "notebook_full":
		return server.Errorf(http.StatusConflict, "notebook_full", map[string]any{"max": notebook.MaxNotes}), true
	case "note_archived":
		return server.Errorf(http.StatusConflict, "note_archived", nil), true
	case "bad_kind", "bad_period":
		return fieldError("kind", "invalid_input", nil), true
	}
	return fieldError("text", "invalid_input", nil), true // empty, too long or of several lines
}
