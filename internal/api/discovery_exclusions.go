// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"
	"strconv"

	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/discovery"
	"github.com/rbferreira/epiak/internal/server"
)

// The addresses discovery never scans (spec 106): an address, a range of addresses or a network, with
// a note. Administrators only. An entry takes the devices already found inside it out of the list at
// once; the hosts made from them are not touched.

func (a *API) listDiscoveryExclusions(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	es, err := a.discoveryStore().ListExclusions(r.Context())
	if err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusOK, map[string]any{"exclusions": es, "max": discovery.MaxExclusions})
	return nil
}

type discoveryExclusionInput struct {
	Entry *string `json:"entry"`
	Note  *string `json:"note"`
}

func (a *API) createDiscoveryExclusion(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	var in discoveryExclusionInput
	if err := decode(r, &in); err != nil {
		return err
	}
	if in.Entry == nil {
		return server.Errorf(http.StatusBadRequest, "invalid_input", nil)
	}
	e := discovery.Exclusion{Entry: *in.Entry}
	if in.Note != nil {
		e.Note = *in.Note
	}
	created, err := a.discoveryStore().CreateExclusion(r.Context(), e, p.User.Username)
	if err != nil {
		return err
	}
	a.record(r.Context(), r, p, "discovery.exclusion_create", "discovery_exclusion:"+created.Entry, map[string]any{"kind": created.Kind, "addresses": created.Addresses, "covers": created.Covers})
	w.Header().Set("ETag", strconv.FormatInt(created.Version, 10))
	server.WriteJSON(w, http.StatusCreated, created)
	return nil
}

func (a *API) updateDiscoveryExclusion(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	version, err := ifMatch(r)
	if err != nil {
		return err
	}
	var in discoveryExclusionInput
	if err := decode(r, &in); err != nil {
		return err
	}
	cur, err := a.discoveryStore().GetExclusion(r.Context(), id)
	if err != nil {
		return err
	}
	next := cur
	next.Version = version
	var fields []string
	if in.Entry != nil && *in.Entry != cur.Entry {
		next.Entry = *in.Entry
		fields = append(fields, "entry")
	}
	if in.Note != nil && *in.Note != cur.Note {
		next.Note = *in.Note
		fields = append(fields, "note")
	}
	if len(fields) == 0 { // nothing changed: the entry as it is, its version untouched, nothing purged or recorded
		w.Header().Set("ETag", strconv.FormatInt(cur.Version, 10))
		server.WriteJSON(w, http.StatusOK, cur)
		return nil
	}
	saved, err := a.discoveryStore().UpdateExclusion(r.Context(), next)
	if err != nil {
		return err
	}
	a.record(r.Context(), r, p, "discovery.exclusion_update", "discovery_exclusion:"+saved.Entry, map[string]any{"fields": fields, "from": cur.Entry})
	w.Header().Set("ETag", strconv.FormatInt(saved.Version, 10))
	server.WriteJSON(w, http.StatusOK, saved)
	return nil
}

func (a *API) deleteDiscoveryExclusion(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	version, err := ifMatch(r)
	if err != nil {
		return err
	}
	cur, err := a.discoveryStore().GetExclusion(r.Context(), id)
	if err != nil {
		return err
	}
	if err := a.discoveryStore().DeleteExclusion(r.Context(), id, version); err != nil {
		return err
	}
	a.record(r.Context(), r, p, "discovery.exclusion_delete", "discovery_exclusion:"+cur.Entry, map[string]any{"kind": cur.Kind})
	w.WriteHeader(http.StatusNoContent)
	return nil
}
