// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"net/http"
	"strconv"

	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/hostrename"
	"github.com/rbferreira/epiak/internal/server"
)

func (a *API) renamer() *hostrename.Store {
	return &hostrename.Store{DB: a.DB, Inventory: a.Inventory}
}

// renamePreview says what renaming a host would carry (spec 036, FR-002).
func (a *API) renamePreview(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	pv, err := a.renamer().Preview(r.Context(), r.PathValue("name"))
	if err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusOK, pv)
	return nil
}

// renamedHost is the answer to a rename: the host under its new name, and what moved.
type renamedHost struct {
	hostView
	Renamed hostrename.Result `json:"renamed"`
}

// renameHost renames a host, in one transaction, and then tells the parts that hold it in memory
// (spec 036, FR-001): the incident engine, the agent service, the maintenance windows, the alias map
// of the query layer, and the scheduler and collection through the configuration apply.
func (a *API) renameHost(w http.ResponseWriter, r *http.Request, p auth.Principal, from, to string, version int64) error {
	ctx := r.Context()
	res, err := a.applyRename(r, p, from, to, version, false)
	if err != nil {
		return err
	}
	h, err := a.Inventory.GetHost(ctx, to)
	if err != nil {
		return err
	}
	w.Header().Set("ETag", strconv.FormatInt(h.Version, 10))
	server.WriteJSON(w, http.StatusOK, renamedHost{hostView: a.hostView(h), Renamed: res})
	return nil
}

// applyRename renames a host and tells the running parts, recording it in the audit log; the
// answer is the caller's. joined: the host was just joined with a plugin's object and takes its name.
func (a *API) applyRename(r *http.Request, p auth.Principal, from, to string, version int64, joined bool) (hostrename.Result, error) {
	ctx := r.Context()
	rename := a.renamer().Rename
	if joined {
		rename = a.renamer().RenameJoined
	}
	bg := context.WithoutCancel(ctx) // the change is committed: the rest follows even if the client leaves
	// No apply reads the inventory between the commit and the engine's rekeying: it would close the
	// host's incidents as removed and open them again (#493).
	if a.Applying != nil {
		a.Applying.Lock()
	}
	res, err := rename(ctx, from, to, version)
	if err == nil {
		a.Engine.HostRenamed(bg, from, to)
	}
	if a.Applying != nil {
		a.Applying.Unlock()
	}
	if err != nil {
		return res, err
	}
	if a.Agents != nil {
		if err := a.Agents.HostRenamed(bg, from, to); err != nil {
			a.Log.ErrorContext(ctx, "the agent service did not follow a rename", "from", from, "to", to, "err", err)
		}
	}
	if err := a.Windows.Load(bg); err != nil {
		a.Log.ErrorContext(ctx, "reloading maintenance windows failed", "err", err)
	}
	if a.Aliases != nil {
		if as, err := a.Inventory.HostAliases(bg); err != nil {
			a.Log.ErrorContext(ctx, "reading the host aliases failed", "err", err)
		} else {
			a.Aliases.Replace(as)
		}
	}
	a.record(ctx, r, p, "host.renamed", "host:"+to, map[string]any{"from": from, "to": to})
	for _, h := range res.DependentHosts {
		a.record(ctx, r, p, "host.update", "host:"+h, map[string]any{"fields": []string{"depends_on"}, "renamed": from, "to": to})
	}
	for _, id := range res.DependentChecks {
		a.record(ctx, r, p, "check.update", "check:"+strconv.FormatInt(id, 10), map[string]any{"fields": []string{"depends_on"}, "renamed": from, "to": to})
	}
	a.changed(ctx)
	return res, nil
}
