// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/events"
	"github.com/rbferreira/epiak/internal/knowledge"
	"github.com/rbferreira/epiak/internal/server"
)

// registerKnowledge adds the knowledge base routes (spec 009, contracts/rest-api.yaml).
func (a *API) registerKnowledge() {
	a.handle("GET", "/knowledge", access{perm: auth.PermRead}, a.listKnowledge)
	a.handle("POST", "/knowledge", access{perm: auth.PermOperate}, a.createKnowledge)
	a.handle("GET", "/knowledge/summary", access{perm: auth.PermRead}, a.knowledgeSummary)
	a.handle("POST", "/knowledge/discard", access{perm: auth.PermOperate}, a.discardManyKnowledge) // spec 084
	a.handle("GET", "/knowledge/export", access{perm: auth.PermOperate}, a.exportKnowledge)
	a.handle("POST", "/knowledge/import/preview", access{perm: auth.PermAdmin, maxBody: maxKnowledgeFile}, a.previewKnowledgeImport)
	a.handle("POST", "/knowledge/import/apply", access{perm: auth.PermAdmin, maxBody: maxKnowledgeFile}, a.applyKnowledgeImport)
	a.handle("GET", "/knowledge/retrieve", access{perm: auth.PermRead}, a.retrieveKnowledge)
	a.handle("GET", "/knowledge/{id}", access{perm: auth.PermRead}, a.getKnowledge)
	a.handle("PUT", "/knowledge/{id}", access{perm: auth.PermOperate}, a.updateKnowledge)
	a.handle("DELETE", "/knowledge/{id}", access{perm: auth.PermOperate}, a.discardKnowledge)
	a.handle("POST", "/knowledge/{id}/confirm", access{perm: auth.PermOperate}, a.confirmKnowledge)
	a.handle("POST", "/knowledge/{id}/archive", access{perm: auth.PermOperate}, a.archiveKnowledge)
	a.handle("POST", "/knowledge/{id}/restore", access{perm: auth.PermOperate}, a.restoreKnowledge)
	if a.Bundles != nil {
		a.handle("GET", "/context/incidents/{id}", access{perm: auth.PermRead}, a.incidentContext)
		a.handle("GET", "/context/objects/{key...}", access{perm: auth.PermRead}, a.objectContext)
	}
}

// writeBundle answers with a bundle as JSON, or as Markdown with format=markdown.
func (a *API) writeBundle(w http.ResponseWriter, r *http.Request, b knowledge.Bundle) error {
	switch r.URL.Query().Get("format") {
	case "", "json":
		server.WriteJSON(w, http.StatusOK, b)
	case "markdown":
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = io.WriteString(w, a.Bundles.Markdown(b))
	default:
		return server.Errorf(http.StatusBadRequest, "invalid_input", nil)
	}
	return nil
}

// incidentContext is the context bundle of an incident (ADR-0015).
func (a *API) incidentContext(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	b, err := a.Bundles.ForIncident(r.Context(), id, server.LanguageFrom(r.Context()))
	if err != nil {
		return err
	}
	return a.writeBundle(w, r, b)
}

// objectContext is the context bundle of an object, by its key.
func (a *API) objectContext(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	key := r.PathValue("key")
	if !knowledge.ValidSubject(key) || strings.HasPrefix(key, "label:") || key == knowledge.Any {
		return server.Errorf(http.StatusBadRequest, "invalid_subject", map[string]any{"subject": key})
	}
	b, err := a.Bundles.ForObject(r.Context(), key, server.LanguageFrom(r.Context()))
	if err != nil {
		return err
	}
	return a.writeBundle(w, r, b)
}

// maxKnowledgeFile bounds an import (research R8).
const maxKnowledgeFile = 64 << 20

func (a *API) exportKnowledge(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	q := r.URL.Query()
	drafts, archived := q.Get("drafts") == "true", q.Get("archived") == "true"
	var buf bytes.Buffer
	if err := a.Knowledge.Export(r.Context(), &buf, drafts, archived); err != nil {
		return err
	}
	a.record(r.Context(), r, p, "knowledge.export", "knowledge", map[string]any{"drafts": drafts, "archived": archived})
	w.Header().Set("Content-Type", "application/x-tar")
	w.Header().Set("Content-Disposition", `attachment; filename="epiak-knowledge.tar"`)
	_, _ = w.Write(buf.Bytes())
	return nil
}

func (a *API) previewKnowledgeImport(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	raw, err := readBody(r)
	if err != nil {
		return err
	}
	d, err := a.Knowledge.Preview(r.Context(), raw)
	if err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusOK, d)
	return nil
}

func (a *API) applyKnowledgeImport(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	raw, err := readBody(r)
	if err != nil {
		return err
	}
	d, err := a.Knowledge.Apply(r.Context(), raw, r.URL.Query().Get("diff_hash"), p.User.Username)
	if err != nil {
		return err
	}
	a.record(r.Context(), r, p, "knowledge.import", "knowledge", map[string]any{"added": len(d.Added), "changed": len(d.Changed)})
	a.knowledgeChanged(0)
	server.WriteJSON(w, http.StatusOK, d)
	return nil
}

// actor is who writes: tokens write drafts only (ADR-0015).
func actor(p auth.Principal) knowledge.Actor {
	return knowledge.Actor{Name: p.User.Username, Token: p.TokenID != 0}
}

// knowledgeChanged tells open screens to refetch the queue and the knowledge sections.
func (a *API) knowledgeChanged(id int64) {
	a.publish(events.Knowledge, map[string]int64{"id": id})
}

func (a *API) listKnowledge(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	q := r.URL.Query()
	f := knowledge.Filter{Query: q.Get("q"), Type: q.Get("type"), Status: q.Get("status"), Subject: q.Get("subject")}
	switch q.Get("words") {
	case "", "all":
	case "any":
		f.AnyWord = true
	default:
		return server.Errorf(http.StatusBadRequest, "invalid_choice", map[string]any{"field": "words", "allowed": "all, any"})
	}
	if len(f.Query) > 200 {
		return server.Errorf(http.StatusBadRequest, "invalid_input", nil)
	}
	if f.Type != "" && !slices.Contains(knowledge.Types, f.Type) {
		return server.Errorf(http.StatusBadRequest, "invalid_input", nil)
	}
	if f.Status != "" && !slices.Contains([]string{knowledge.Draft, knowledge.Confirmed, knowledge.Archived, knowledge.All}, f.Status) {
		return server.Errorf(http.StatusBadRequest, "invalid_input", nil)
	}
	// Read by name, in plain sight: the action catalogue's generator finds a query argument by q.Get("name").
	for _, p := range []struct {
		v   string
		dst *int
	}{{q.Get("limit"), &f.Limit}, {q.Get("offset"), &f.Offset}} {
		if p.v != "" {
			n, err := strconv.Atoi(p.v)
			if err != nil || n < 0 {
				return server.Errorf(http.StatusBadRequest, "invalid_input", nil)
			}
			*p.dst = n
		}
	}
	page, err := a.Knowledge.Search(r.Context(), f)
	if err != nil {
		return err
	}
	out := map[string]any{"entries": page.Entries, "total": page.Total}
	if page.Capped {
		out["total_capped"] = true // total is a lower bound (spec 073)
	}
	server.WriteJSON(w, http.StatusOK, out)
	return nil
}

func (a *API) knowledgeSummary(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	n, err := a.Knowledge.Counts(r.Context())
	if err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusOK, n)
	return nil
}

// discardManyKnowledge discards the drafts listed in one transaction (spec 084): anything that is
// not a draft is skipped and kept, and every discarded draft gets its own audit entry.
func (a *API) discardManyKnowledge(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	var in struct {
		IDs []int64 `json:"ids"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if len(in.IDs) == 0 {
		return server.Errorf(http.StatusBadRequest, "bulk_empty", nil)
	}
	if len(in.IDs) > knowledge.DiscardMax {
		return server.Errorf(http.StatusBadRequest, "bulk_too_many", map[string]any{"max": knowledge.DiscardMax})
	}
	gone, skipped, err := a.Knowledge.DiscardMany(r.Context(), actor(p), in.IDs)
	if err != nil {
		return err
	}
	discarded := make([]int64, 0, len(gone))
	for _, e := range gone {
		discarded = append(discarded, e.ID)
		a.record(r.Context(), r, p, "knowledge.discard", entryObject(e.ID), map[string]any{"type": e.Type, "bulk": true})
	}
	if len(gone) > 0 {
		a.knowledgeChanged(0)
	}
	if skipped == nil {
		skipped = []knowledge.Skipped{}
	}
	server.WriteJSON(w, http.StatusOK, map[string]any{"discarded": discarded, "skipped": skipped})
	return nil
}

// retrieveKnowledge is the Knowledge section of an object or incident page; for an incident it
// also carries the draft waiting for it.
func (a *API) retrieveKnowledge(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	object, incident := r.URL.Query().Get("object"), r.URL.Query().Get("incident")
	if (object == "") == (incident == "") {
		return server.Errorf(http.StatusBadRequest, "invalid_input", nil)
	}
	out := struct {
		knowledge.Result
		Draft *knowledge.Entry `json:"draft,omitempty"`
	}{}
	var err error
	if object != "" {
		if !knowledge.ValidSubject(object) {
			return server.Errorf(http.StatusBadRequest, "invalid_subject", map[string]any{"subject": object})
		}
		out.Result, err = a.Retriever.ForObject(r.Context(), object)
	} else {
		id, perr := strconv.ParseInt(incident, 10, 64)
		if perr != nil {
			return server.Errorf(http.StatusBadRequest, "invalid_input", nil)
		}
		if out.Result, err = a.Retriever.ForIncident(r.Context(), id); err == nil {
			out.Draft, err = a.Knowledge.DraftFor(r.Context(), id)
		}
	}
	if err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusOK, out)
	return nil
}

func (a *API) getKnowledge(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	e, err := a.Knowledge.Get(r.Context(), id)
	if err != nil {
		return err
	}
	if err := a.Knowledge.MarkGone(r.Context(), &e); err != nil {
		return err
	}
	writeEntry(w, http.StatusOK, e)
	return nil
}

func writeEntry(w http.ResponseWriter, status int, e knowledge.Entry) {
	w.Header().Set("ETag", strconv.FormatInt(e.Version, 10))
	server.WriteJSON(w, status, e)
}

func (a *API) createKnowledge(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	var in knowledge.Input
	if err := decode(r, &in); err != nil {
		return err
	}
	e, err := a.Knowledge.Create(r.Context(), actor(p), in)
	if err != nil {
		return err
	}
	a.record(r.Context(), r, p, "knowledge.create", entryObject(e.ID), map[string]any{"type": e.Type, "status": e.Status, "origin": e.Origin})
	a.knowledgeChanged(e.ID)
	writeEntry(w, http.StatusCreated, e)
	return nil
}

func entryObject(id int64) string { return "knowledge:" + strconv.FormatInt(id, 10) }

// write runs a change that takes the entry's version from If-Match, records it and answers with
// the entry.
func (a *API) writeKnowledge(w http.ResponseWriter, r *http.Request, p auth.Principal, action string, body bool,
	fn func(id int64, in knowledge.Input) (knowledge.Entry, error)) error {
	version, err := ifMatch(r)
	if err != nil {
		return err
	}
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var in knowledge.Input
	if body {
		if err := decode(r, &in); err != nil {
			return err
		}
	}
	in.Version = version
	e, err := fn(id, in)
	if err != nil {
		return err
	}
	a.record(r.Context(), r, p, action, entryObject(id), map[string]any{"type": e.Type})
	a.knowledgeChanged(id)
	if r.Method == http.MethodDelete {
		w.WriteHeader(http.StatusNoContent)
		return nil
	}
	writeEntry(w, http.StatusOK, e)
	return nil
}

func (a *API) updateKnowledge(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	return a.writeKnowledge(w, r, p, "knowledge.update", true, func(id int64, in knowledge.Input) (knowledge.Entry, error) {
		return a.Knowledge.Update(r.Context(), actor(p), id, in)
	})
}

func (a *API) confirmKnowledge(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	return a.writeKnowledge(w, r, p, "knowledge.confirm", true, func(id int64, in knowledge.Input) (knowledge.Entry, error) {
		return a.Knowledge.Confirm(r.Context(), actor(p), id, in)
	})
}

func (a *API) archiveKnowledge(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	return a.writeKnowledge(w, r, p, "knowledge.archive", false, func(id int64, in knowledge.Input) (knowledge.Entry, error) {
		return a.Knowledge.Archive(r.Context(), actor(p), id, in.Version)
	})
}

func (a *API) restoreKnowledge(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	return a.writeKnowledge(w, r, p, "knowledge.restore", false, func(id int64, in knowledge.Input) (knowledge.Entry, error) {
		return a.Knowledge.Restore(r.Context(), actor(p), id, in.Version)
	})
}

func (a *API) discardKnowledge(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	return a.writeKnowledge(w, r, p, "knowledge.discard", false, func(id int64, in knowledge.Input) (knowledge.Entry, error) {
		return a.Knowledge.Discard(r.Context(), actor(p), id, in.Version)
	})
}
