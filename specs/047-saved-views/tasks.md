# Tasks: Saved views

**Input**: [spec.md](spec.md), [plan.md](plan.md)

## Phase 1: Server

- [x] T001 Migration `0023_saved_views.sql` (needs 0022 to 0024 on main to load; see plan)
- [x] T002 `internal/views`: store, validation, limit 20, version; tests (ownership, limit, name taken, rename, delete, stale version)
- [x] T003 `internal/api/views.go`: four routes, read-scope refusal; `api.go` registration; `cmd/epiak/main.go` wiring; tests; `locales/*.json` messages; `screens.json`
- [x] T004 Contract check: `TestContract`, `TestEveryWriteHasAScreen`

## Phase 2: UI

- [x] T005 `components/saved-views.ts` and tests (name rule, `applies`, alphabetical order)
- [x] T006 `components/SavedViews.tsx`: menu, save, apply, rename, delete; hidden with no filter and no view
- [x] T007 Mount on `routes/Hosts.tsx` and `routes/Insights.tsx`; UI catalog en and pt-BR (parity test)

## Phase 3: Docs and verify

- [x] T008 Guide en and pt-BR; `docs/backlog.md` (Done, "spec 047", 2026-11-15)
- [x] T009 Lab: build, targeted tests, golangci-lint on touched packages, UI lint, vitest, build, check
