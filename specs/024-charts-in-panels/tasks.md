# Tasks: Charts in Panels

**Input**: [spec.md](spec.md), [plan.md](plan.md), ADR-0009

## Phase 1: Server

- [x] T001 Migration `0017_panel_charts.sql` and a db test that old panels are `overview`
- [x] T002 `internal/charts`: `Check` shared; tests unchanged
- [x] T003 `internal/panels`: content, board store; tests (limit, validation, order, cascade)
- [x] T004 `internal/api/panels.go`: routes, audit, `GET /panel/charts`, content check on `/overview`
- [x] T005 `internal/promapi` hook and `panelMay`; event filter; tests that a panel cannot read
      anything else (FR-006, SC-003)
- [x] T006 Server catalogs (en, pt-BR) for new errors and audit lines if any

## Phase 2: Screens

- [x] T007 `ShowOnPanel` dialog, in `Pin`, in My charts; `screens.json`
- [x] T008 Charts page with tabs; Panels tab with content and board; nav and routes
- [x] T009 Panel mode board wall
- [x] T010 UI catalogs en and pt-BR; vitest for pure helpers

## Phase 3: Docs and verify

- [x] T011 Guide (en, pt-BR); e2e panel spec
- [x] T012 Server and UI checks on the lab; full `go test ./...` once (results in the report)
