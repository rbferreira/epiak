// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/charts"
	"github.com/rbferreira/epiak/internal/events"
	"github.com/rbferreira/epiak/internal/panels"
	"github.com/rbferreira/epiak/internal/server"
)

// PanelCookie holds a panel session (spec 004, research R11).
const PanelCookie = "epiak_panel"

func (a *API) registerPanels() {
	a.handle("GET", "/panels", access{perm: auth.PermAdmin}, a.listPanels)
	a.handle("POST", "/panels", access{perm: auth.PermAdmin}, a.createPanel)
	a.handle("PATCH", "/panels/{id}", access{perm: auth.PermAdmin}, a.updatePanel)
	a.handle("DELETE", "/panels/{id}", access{perm: auth.PermAdmin}, a.revokePanel)
	a.handle("GET", "/panels/{id}/charts", access{perm: auth.PermAdmin}, a.listBoard)
	a.handle("POST", "/panels/{id}/charts", access{perm: auth.PermAdmin}, a.addToBoard)
	a.handle("DELETE", "/panels/{id}/charts/{chart}", access{perm: auth.PermAdmin}, a.removeFromBoard)
	a.handle("PUT", "/panels/{id}/charts/order", access{perm: auth.PermAdmin}, a.orderBoard)
	a.handle("GET", "/panel/charts", access{perm: auth.PermRead, panel: true}, a.panelBoard)
	a.handle("POST", "/panels/claim", access{public: true}, a.claimPanel)
}

// panelPrincipal is the caller behind a panel session: a viewer that may only read what its
// content shows (the overview and the charts of its board).
func panelPrincipal(p panels.Panel) auth.Principal {
	return auth.Principal{User: auth.User{Username: "panel:" + p.Name, Role: auth.RoleViewer}, Scope: auth.ScopeRead, Panel: p.ID, PanelContent: p.Content}
}

func (a *API) panelError(err error) error {
	switch {
	case errors.Is(err, panels.ErrRefused):
		return server.Errorf(http.StatusUnauthorized, "panel_code_refused", nil)
	case errors.Is(err, panels.ErrNameUsed):
		return server.Errorf(http.StatusConflict, "name_taken", nil)
	case errors.Is(err, panels.ErrBadName):
		return fieldError("name", "invalid_input", nil)
	case errors.Is(err, panels.ErrContent):
		return fieldError("content", "invalid_input", nil)
	case errors.Is(err, panels.ErrFull):
		return server.Errorf(http.StatusConflict, "panel_board_full", map[string]any{"limit": panels.BoardLimit})
	case errors.Is(err, panels.ErrOrder):
		return fieldError("ids", "invalid_input", nil)
	case errors.Is(err, panels.ErrNotFound):
		return server.Errorf(http.StatusNotFound, "not_found", nil)
	}
	return err
}

func (a *API) listPanels(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	ps, err := a.Panels.List(r.Context())
	if err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusOK, ps)
	return nil
}

// createPanel answers, once, the link with the one-time code in its fragment, which browsers never
// send to a server, so the code is in no access log.
func (a *API) createPanel(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	var in struct {
		Name    string         `json:"name"`
		Content string         `json:"content"`
		Charts  []charts.Chart `json:"charts"` // the board, when a chart is sent to a new panel
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	// Everything is checked before anything is made, so a refused chart leaves no panel behind.
	if err := a.checkBoard(in.Charts, 0); err != nil {
		return err
	}
	panel, code, err := a.Panels.Create(r.Context(), in.Name, p.User.Username, in.Content)
	if err != nil {
		return a.panelError(err)
	}
	if len(in.Charts) > 0 {
		if err := a.Panels.AddCharts(r.Context(), panel.ID, in.Charts); err != nil {
			return a.panelError(err)
		}
		a.record(r.Context(), r, p, "panel.chart_add", "panel "+panel.Name, map[string]any{"id": panel.ID, "count": len(in.Charts)})
	}
	s, err := a.Settings.Get(r.Context())
	if err != nil {
		return err
	}
	base := strings.TrimRight(s.PublicURL, "/")
	a.record(r.Context(), r, p, "panel.create", "panel "+panel.Name, map[string]any{"id": panel.ID})
	server.WriteJSON(w, http.StatusCreated, struct {
		panels.Panel
		Link                 string `json:"link"`
		PublicAddressMissing bool   `json:"public_address_missing"`
	}{panel, base + "/panel#" + code, base == ""})
	return nil
}

func (a *API) revokePanel(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	panel, err := a.Panels.Revoke(r.Context(), id)
	if err != nil {
		return a.panelError(err)
	}
	if a.Events != nil {
		a.Events.ClosePanel(id)
	}
	a.record(r.Context(), r, p, "panel.revoke", "panel "+panel.Name, map[string]any{"id": id})
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (a *API) claimPanel(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	var in struct {
		Code string `json:"code"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	panel, token, err := a.Panels.Claim(r.Context(), in.Code)
	if err != nil {
		return a.panelError(err)
	}
	http.SetCookie(w, &http.Cookie{
		Name: PanelCookie, Value: token, Path: "/", HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode,
		MaxAge: 10 * 365 * 24 * 3600, // the access ends when it is revoked, not when the cookie does
	})
	a.record(r.Context(), r, panelPrincipal(panel), "panel.claim", "panel "+panel.Name, map[string]any{"id": panel.ID})
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// checkBoard refuses a batch of charts that would not be valid or would not fit the board of a
// panel that already holds have of them.
func (a *API) checkBoard(cs []charts.Chart, have int) error {
	if have+len(cs) > panels.BoardLimit {
		return a.panelError(panels.ErrFull)
	}
	for _, c := range cs {
		if err := a.Charts.Check(c); err != nil {
			return a.chartError(err)
		}
	}
	return nil
}

func (a *API) updatePanel(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var in struct {
		Content string `json:"content"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	panel, err := a.Panels.SetContent(r.Context(), id, in.Content)
	if err != nil {
		return a.panelError(err)
	}
	a.record(r.Context(), r, p, "panel.update", "panel "+panel.Name, map[string]any{"id": id, "content": panel.Content})
	server.WriteJSON(w, http.StatusOK, panel)
	return nil
}

func (a *API) listBoard(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	if _, err := a.Panels.Get(r.Context(), id); err != nil {
		return a.panelError(err)
	}
	cs, err := a.Panels.Charts(r.Context(), id)
	if err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusOK, cs)
	return nil
}

func (a *API) addToBoard(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var in struct {
		Charts []charts.Chart `json:"charts"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	panel, err := a.Panels.Get(r.Context(), id)
	if err != nil {
		return a.panelError(err)
	}
	have, err := a.Panels.Charts(r.Context(), id)
	if err != nil {
		return err
	}
	if len(in.Charts) == 0 {
		return fieldError("charts", "invalid_input", nil)
	}
	if err := a.checkBoard(in.Charts, len(have)); err != nil {
		return err
	}
	if err := a.Panels.AddCharts(r.Context(), id, in.Charts); err != nil {
		return a.panelError(err)
	}
	a.record(r.Context(), r, p, "panel.chart_add", "panel "+panel.Name, map[string]any{"id": id, "count": len(in.Charts)})
	cs, err := a.Panels.Charts(r.Context(), id)
	if err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusCreated, cs)
	return nil
}

func (a *API) removeFromBoard(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	chart, err := strconv.ParseInt(r.PathValue("chart"), 10, 64)
	if err != nil {
		return server.Errorf(http.StatusNotFound, "not_found", nil)
	}
	panel, err := a.Panels.Get(r.Context(), id)
	if err != nil {
		return a.panelError(err)
	}
	if err := a.Panels.RemoveChart(r.Context(), id, chart); err != nil {
		return a.panelError(err)
	}
	a.record(r.Context(), r, p, "panel.chart_remove", "panel "+panel.Name, map[string]any{"id": id, "chart": chart})
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// orderBoard sets the order of a panel's board: the ids are all of its charts, once (spec 028).
func (a *API) orderBoard(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var in struct {
		IDs []int64 `json:"ids"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	panel, err := a.Panels.Get(r.Context(), id)
	if err != nil {
		return a.panelError(err)
	}
	if err := a.Panels.ReorderCharts(r.Context(), id, in.IDs); err != nil {
		return a.panelError(err)
	}
	a.record(r.Context(), r, p, "panel.chart_order", "panel "+panel.Name, map[string]any{"id": id})
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// boardChart is a chart of a panel's board resolved for the wall: its queries are written out, so
// the wall needs nothing else to draw it. A query's label is a catalog key of the UI.
type boardChart struct {
	ID      int64      `json:"id"`
	Title   string     `json:"title"`
	Unit    string     `json:"unit"`
	Period  string     `json:"period"`
	Queries []boardSeq `json:"queries"`
}

type boardSeq struct {
	Expr  string `json:"expr"`
	Label string `json:"label,omitempty"`
}

// resolveBoard writes out the charts of a panel's board. A host chart is resolved from the
// host's package as it is now; one whose host or chart is gone is left out.
func (a *API) resolveBoard(ctx context.Context, panel int64) ([]boardChart, error) {
	cs, err := a.Panels.Charts(ctx, panel)
	if err != nil {
		return nil, err
	}
	out := make([]boardChart, 0, len(cs))
	for _, c := range cs {
		b := boardChart{ID: c.ID, Title: c.Title, Period: c.Period, Queries: []boardSeq{}}
		if c.Kind == "query" {
			b.Unit = c.Unit
			b.Queries = append(b.Queries, boardSeq{Expr: c.Expr})
			out = append(out, b)
			continue
		}
		h, err := a.Inventory.GetHost(ctx, c.Host)
		if err != nil {
			continue
		}
		for _, pc := range a.hostCharts(h) {
			if pc.ID != c.ChartID {
				continue
			}
			b.Unit = pc.Unit
			for _, x := range pc.Series {
				q := boardSeq{Expr: x.Expr}
				if x.Label != "" {
					q.Label = "chart.series." + x.Label
				}
				b.Queries = append(b.Queries, q)
			}
			out = append(out, b)
			break
		}
	}
	return out, nil
}

// panelBoard is what a panel session reads to draw its wall: its content and its charts.
func (a *API) panelBoard(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	if p.Panel == 0 {
		return server.Errorf(http.StatusForbidden, "forbidden", nil)
	}
	board := []boardChart{}
	if panels.ShowsCharts(p.PanelContent) {
		var err error
		if board, err = a.resolveBoard(r.Context(), p.Panel); err != nil {
			return err
		}
	}
	server.WriteJSON(w, http.StatusOK, map[string]any{"content": p.PanelContent, "charts": board})
	return nil
}

// PanelMay says whether a panel session may run a query: only an expression of a chart on its
// own board, with the rate window the UI fills in for "$window" (spec 024, FR-006). Nothing is
// parsed: an expression is allowed when it is the board's, character for character.
func (a *API) PanelMay(ctx context.Context, p auth.Principal, expr string) bool {
	if p.Panel == 0 || !panels.ShowsCharts(p.PanelContent) || expr == "" {
		return false
	}
	board, err := a.resolveBoard(ctx, p.Panel)
	if err != nil {
		return false
	}
	for _, c := range board {
		for _, q := range c.Queries {
			if windowed(q.Expr).MatchString(expr) {
				return true
			}
		}
	}
	return false
}

// windowed matches an expression with "$window" standing for a duration in whole seconds.
func windowed(expr string) *regexp.Regexp {
	parts := strings.Split(expr, "$window")
	for i, x := range parts {
		parts[i] = regexp.QuoteMeta(x)
	}
	return regexp.MustCompile(`\A` + strings.Join(parts, `[0-9]+s`) + `\z`)
}

// panelShows refuses a panel whose content has no overview.
func panelShows(p auth.Principal) error {
	if p.Panel != 0 && !panels.ShowsOverview(p.PanelContent) {
		return server.Errorf(http.StatusForbidden, "panel_not_shown", nil)
	}
	return nil
}

// panelStreams reports whether a panel's event stream may carry an event: a panel with no
// overview gets nothing but the end of its session, and no panel hears of a plan (spec 114) or of a study (spec 115).
func panelStreams(p auth.Principal, e events.Event) bool {
	if p.Panel != 0 && (e.Type == PlanEvent || e.Type == StudyEvent) {
		return false
	}
	return p.Panel == 0 || panels.ShowsOverview(p.PanelContent) || e.Type == events.Bye
}
