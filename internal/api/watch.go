// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/server"
	"github.com/rbferreira/epiak/internal/watch"
)

// Spec 090: the watch that tells whether a fix held (contracts/rest-api.yaml).
func (a *API) registerWatch() {
	a.handle("PUT", "/incidents/{id}/watch", access{perm: auth.PermOperate}, a.putWatch)
	a.handle("DELETE", "/incidents/{id}/watch", access{perm: auth.PermOperate}, a.deleteWatch)
	a.handle("POST", "/incidents/{id}/watch/accept", access{perm: auth.PermOperate}, a.acceptWatch)
}

// watchError turns the watch's refusals into API errors.
func watchError(err error) error {
	var fe *watch.FieldError
	switch {
	case errors.As(err, &fe):
		switch fe.Field + ":" + fe.Reason {
		case "minutes:out_of_range":
			return server.Errorf(http.StatusBadRequest, "out_of_range", map[string]any{"field": "minutes", "min": watch.MinMinutes, "max": watch.MaxMinutes})
		case "times:out_of_range":
			return fieldError("times", "watch_times_out_of_range", map[string]any{"min": watch.MinTimes, "max": watch.MaxTimes, "minutes": watch.MinMinutes})
		case "note:too_long":
			return fieldError("note", "watch_note_too_long", map[string]any{"max": watch.MaxNote})
		case "value:past_the_threshold":
			return fieldError("value", "watch_value_past_threshold", nil)
		}
		return fieldError(fe.Field, "invalid_input", nil)
	case errors.Is(err, watch.ErrUnknownTarget):
		return fieldError("target", "watch_target_unknown", nil)
	case errors.Is(err, watch.ErrNotAllowed):
		return server.Errorf(http.StatusConflict, "watch_not_allowed", nil)
	case errors.Is(err, watch.ErrNone):
		return server.Errorf(http.StatusNotFound, "watch_none", nil)
	}
	return err
}

func (a *API) putWatch(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var in watch.Input
	if err := decode(r, &in); err != nil {
		return err
	}
	if a.Watch == nil {
		return server.Errorf(http.StatusConflict, "watch_not_allowed", nil)
	}
	wt, err := a.Watch.Start(r.Context(), id, in, p.User.Username)
	if err != nil {
		return watchError(err)
	}
	a.record(r.Context(), r, p, "incident.watch_start", "incident:"+strconv.FormatInt(id, 10), map[string]any{"kind": wt.Kind, "target": wt.Target,
		"value": wt.Value, "minutes": wt.Minutes, "times": wt.Times, "source": wt.Source})
	wt.Text = a.Watch.Words(a.language(r), wt)
	server.WriteJSON(w, http.StatusOK, wt)
	return nil
}

func (a *API) deleteWatch(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	if a.Watch == nil {
		return server.Errorf(http.StatusNotFound, "watch_none", nil)
	}
	if err := a.Watch.Stop(r.Context(), id, p.User.Username); err != nil {
		return watchError(err)
	}
	a.record(r.Context(), r, p, "incident.watch_stop", "incident:"+strconv.FormatInt(id, 10), nil)
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (a *API) acceptWatch(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var in struct {
		Note string `json:"note"`
	}
	if r.ContentLength != 0 {
		if err := decode(r, &in); err != nil {
			return err
		}
	}
	if a.Watch == nil {
		return server.Errorf(http.StatusNotFound, "watch_none", nil)
	}
	wt, err := a.Watch.Accept(r.Context(), id, in.Note, p.User.Username)
	if err != nil {
		return watchError(err)
	}
	a.record(r.Context(), r, p, "incident.watch_accept", "incident:"+strconv.FormatInt(id, 10), map[string]any{"kind": wt.Kind, "target": wt.Target,
		"model": wt.Model})
	wt.Text = a.Watch.Words(a.language(r), wt)
	server.WriteJSON(w, http.StatusOK, wt)
	return nil
}
