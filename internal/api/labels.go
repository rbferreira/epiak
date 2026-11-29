// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"

	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/server"
)

func (a *API) registerLabels() {
	a.handle("GET", "/labels", access{perm: auth.PermRead}, a.listLabels)
	a.handle("PUT", "/label-colors", access{perm: auth.PermAdmin}, a.putLabelColor)
}

// listLabels is every key=value in use on a host or a check with its colour (spec 021): what the
// label fields offer, the tags draw and Settings → Labels edits.
func (a *API) listLabels(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	pairs, err := a.Inventory.LabelPairs(r.Context())
	if err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusOK, map[string]any{"palette": inventory.LabelColorNames, "labels": pairs})
	return nil
}

// putLabelColor sets the colour of one pair; an empty colour clears it.
func (a *API) putLabelColor(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	var in inventory.LabelColor
	if err := decode(r, &in); err != nil {
		return err
	}
	if err := a.Inventory.SetLabelColor(r.Context(), in); err != nil {
		return err
	}
	a.record(r.Context(), r, p, "label_color.set", "label:"+in.Key+"="+in.Value, map[string]any{"color": in.Color})
	server.WriteJSON(w, http.StatusOK, in)
	return nil
}
