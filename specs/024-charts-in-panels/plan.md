# Implementation Plan: Charts in Panels

**Branch**: `024-charts-panels` | **Date**: 2026-11-13 | **Spec**: [spec.md](spec.md)

## Summary

`panels` gains a `content` column and a `panel_charts` table. Chart validation is shared with
pinned charts. A panel session gets one new read route and a narrow key to the query API: the
expressions of its own board. The UI gets a `ShowOnPanel` control, a dialog, tabs on the Charts
screen and a board in panel mode.

## Technical Context

- **Database**: migration `0017_panel_charts.sql`: `ALTER TABLE panels ADD COLUMN content TEXT NOT
  NULL DEFAULT 'overview' CHECK (content IN ('overview','charts','charts_alerts'))`; table
  `panel_charts` shaped as `pinned_charts` (title, kind, host, chart, expr, unit, period,
  position, created_at) keyed by `panel_id REFERENCES panels(id) ON DELETE CASCADE`. SQLite
  cannot add a column with a CHECK that way on every version, so the check is in Go and the
  column has none.
- **`internal/charts`**: `Check(c, validate)` extracted from `Store.check`, so panels validate the
  same way.
- **`internal/panels`**: `Content` field, `SetContent`, `Charts`, `AddCharts`, `RemoveChart`;
  `Create` takes the content.
- **`internal/api/panels.go`**: `PATCH /panels/{id}` (content), `GET|POST /panels/{id}/charts`,
  `DELETE /panels/{id}/charts/{chart}`; `POST /panels` takes `content` and `charts`.
  `GET /panel/charts` (panel-allowed) resolves the board with `hostCharts`. `/overview` refuses a
  panel whose content has no overview. `panelMay(ctx, panelID, expr)` backs the query API.
- **`internal/promapi`**: `PanelMay` hook; a panel principal passes only on `query` and
  `query_range` when the hook says yes. Nil hook keeps refusing (today's behaviour).
- **Events**: a `charts` panel's stream drops every event but the end of the session.
- **UI**: `charts/ShowOnPanel.tsx` (dialog), small additive line in `charts/Pin.tsx`;
  `routes/Charts.tsx` (tabs), `MyCharts.tsx` gets a "Show on a panel" button; `Panels.tsx` gets
  content and board; `Panel.tsx` gets the board wall (`PanelBoard.tsx`, `.module.css`).

## Constitution Check

| Principle | How this plan meets it |
|---|---|
| II. Light | One column, one table, no new process; the wall reuses the chart component |
| III. API first | Every action is an API route and has a screen (`screens.json`) |
| V. Simple outside | Default `overview`: nobody sees a change until they choose charts |
| VI. Secure | The panel's reach grows by its own expressions only; tests for each refusal |
| VIII. Written first | This spec, plan and tasks before the code |
| IX. Global | Both catalogs; guide in both |

## Decisions

- **Resolve host charts at read time** (FR-005): the stored row is the id, so the wall follows
  package updates, and the allow-list of expressions is computed from the same resolution the
  wall uses, so the two cannot disagree.
- **Allow-list by exact expression** with `$window` as `\d+s`: no parsing of PromQL, no way to
  widen a query by editing it.
- **Do not edit `Chart.tsx`**: the wall shows the large values with its own instant query and the
  existing chart below.
