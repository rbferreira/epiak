// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/server"
	"github.com/rbferreira/epiak/internal/statuspages"
)

// Public status pages (spec 055, contracts/rest-api.yaml). The admin routes are for
// administrators; the two public routes need no login and set no cookie.
func (a *API) registerStatusPages() {
	admin := access{perm: auth.PermAdmin}
	a.handle("GET", "/status-pages", admin, a.listStatusPages)
	a.handle("POST", "/status-pages", admin, a.createStatusPage)
	a.handle("PATCH", "/status-pages/{id}", admin, a.updateStatusPage)
	a.handle("DELETE", "/status-pages/{id}", admin, a.revokeStatusPage)
	a.handle("GET", "/public/status/{slug}", access{public: true}, a.publicStatus)
	a.handle("GET", "/public/status", access{public: true}, a.publicStatus)
}

func statusPageError(err error) error {
	var ee *statuspages.EntryError
	switch {
	case errors.As(err, &ee):
		field := "entries"
		if ee.Index >= 0 {
			field = fmt.Sprintf("entries.%d.%s", ee.Index, ee.Field)
		}
		return fieldError(field, "invalid_input", nil)
	case errors.Is(err, statuspages.ErrBadName):
		return fieldError("name", "invalid_input", nil)
	case errors.Is(err, statuspages.ErrNameUsed):
		return server.Errorf(http.StatusConflict, "name_taken", nil)
	case errors.Is(err, statuspages.ErrOpenUsed):
		return server.Errorf(http.StatusConflict, "status_page_open_taken", nil)
	case errors.Is(err, statuspages.ErrFull):
		return server.Errorf(http.StatusConflict, "status_page_full", map[string]any{"limit": statuspages.MaxPages})
	case errors.Is(err, statuspages.ErrNotFound):
		return server.Errorf(http.StatusNotFound, "not_found", nil)
	}
	return err
}

func (a *API) listStatusPages(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	ps, err := a.StatusPages.List(r.Context())
	if err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusOK, ps)
	return nil
}

type statusPageIn struct {
	Name    string              `json:"name"`
	Open    bool                `json:"open"`
	Entries []statuspages.Entry `json:"entries"`
	Rotate  bool                `json:"rotate"`
}

// statusPageLink is a page with its link, when one was just issued.
type statusPageLink struct {
	statuspages.Page
	Link                 string `json:"link,omitempty"`
	PublicAddressMissing bool   `json:"public_address_missing,omitempty"`
}

func (a *API) withLink(r *http.Request, p statuspages.Page, secret string) (statusPageLink, error) {
	out := statusPageLink{Page: p}
	if secret == "" {
		return out, nil
	}
	s, err := a.Settings.Get(r.Context())
	if err != nil {
		return out, err
	}
	base := strings.TrimRight(s.PublicURL, "/")
	out.Link, out.PublicAddressMissing = base+"/status/"+secret, base == ""
	return out, nil
}

func (a *API) createStatusPage(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	var in statusPageIn
	if err := decode(r, &in); err != nil {
		return err
	}
	page, secret, err := a.StatusPages.Create(r.Context(), statuspages.Input{Name: in.Name, Open: in.Open, Entries: in.Entries}, p.User.Username, true)
	if err != nil {
		return statusPageError(err)
	}
	a.record(r.Context(), r, p, "status_page.create", "status page "+page.Name, map[string]any{"id": page.ID, "open": page.Open, "entries": len(page.Entries)})
	out, err := a.withLink(r, page, secret)
	if err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusCreated, out)
	return nil
}

func (a *API) updateStatusPage(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var in statusPageIn
	if err := decode(r, &in); err != nil {
		return err
	}
	before, err := a.StatusPages.Get(r.Context(), id)
	if err != nil {
		return statusPageError(err)
	}
	page, err := a.StatusPages.Update(r.Context(), id, statuspages.Input{Name: in.Name, Open: in.Open, Entries: in.Entries})
	if err != nil {
		return statusPageError(err)
	}
	a.record(r.Context(), r, p, "status_page.update", "status page "+page.Name, map[string]any{"id": id, "open": page.Open, "was_open": before.Open, "entries": len(page.Entries)})
	var secret string
	if in.Rotate {
		if page, secret, err = a.StatusPages.Rotate(r.Context(), id); err != nil {
			return statusPageError(err)
		}
		a.record(r.Context(), r, p, "status_page.rotate", "status page "+page.Name, map[string]any{"id": id})
	}
	out, err := a.withLink(r, page, secret)
	if err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusOK, out)
	return nil
}

func (a *API) revokeStatusPage(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	page, err := a.StatusPages.Revoke(r.Context(), id)
	if err != nil {
		return statusPageError(err)
	}
	a.record(r.Context(), r, p, "status_page.revoke", "status page "+page.Name, map[string]any{"id": id})
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// publicStatus answers a page by its secret, or the open one when there is no secret in the path.
// An unknown, malformed or revoked secret is a plain 404; the answer is never cached, carries no
// cookie, and does not depend on who asks.
func (a *API) publicStatus(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("X-Robots-Tag", "noindex")
	if ok, wait := a.StatusLimit.Allow(a.source(r)); !ok {
		secs := int(wait.Seconds() + 0.999)
		h.Set("Retry-After", strconv.Itoa(secs))
		return server.Errorf(http.StatusTooManyRequests, "status_page_rate_limited", map[string]any{"seconds": secs})
	}
	var page statuspages.Page
	var err error
	if slug := r.PathValue("slug"); slug != "" {
		page, err = a.StatusPages.BySecret(r.Context(), slug)
	} else {
		page, err = a.StatusPages.Open(r.Context())
	}
	if err != nil {
		return statusPageError(err)
	}
	pub, err := a.StatusBuilder.Build(r.Context(), page)
	if err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusOK, pub)
	return nil
}
