// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/guide"
	"github.com/rbferreira/epiak/internal/server"
)

// registerGuide adds the two routes that read Epiak's own guide (spec 112). The guide is public
// and says nothing about the installation, so any reader may call them; a panel may not, as it
// shows only the overview.
func (a *API) registerGuide() {
	a.handle("GET", "/guide/search", access{perm: auth.PermRead}, a.searchGuide)
	a.handle("GET", "/guide/sections/{id}", access{perm: auth.PermRead}, a.readGuide)
}

// guideLanguage is the language asked for, else the reader's, else the one the client's header names.
func guideLanguage(r *http.Request) string {
	q := r.URL.Query().Get("lang")
	if q == "" {
		q = server.LanguageFrom(r.Context())
	}
	if q == "" {
		q = r.Header.Get("Accept-Language")
	}
	return guide.Lang(q)
}

func (a *API) searchGuide(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	q := r.URL.Query()
	limit := 0
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return fieldError("limit", "invalid_input", nil)
		}
		limit = n
	}
	if len(q.Get("q")) > 500 {
		return fieldError("q", "ai_too_long", map[string]any{"max": 500})
	}
	res, err := guide.Default().Search(q.Get("q"), guideLanguage(r), limit)
	if errors.Is(err, guide.ErrQuery) {
		return fieldError("q", "guide_query_too_short", nil)
	}
	if err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusOK, res)
	return nil
}

func (a *API) readGuide(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	h, ok := guide.Default().Read(r.PathValue("id"))
	if !ok {
		return server.Errorf(http.StatusNotFound, "not_found", nil)
	}
	server.WriteJSON(w, http.StatusOK, h)
	return nil
}
