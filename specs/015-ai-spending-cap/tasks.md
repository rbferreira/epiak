# Tasks: AI Spending Cap

**Input**: [spec.md](spec.md), [plan.md](plan.md), ADR-0016

## Phase 1: Server

- [x] T001 Migration `0011_ai_cap.sql`: `ai_cap`, `incident_causes.model_skipped`
- [x] T002 `internal/ai/cap.go`: month bounds, status, set, crossing; tests with the fake clock:
  states, month in a time zone, validation and versions (FR-001, FR-002)
- [x] T003 Runner: skip automatic calls past the cap, announce 80% and 100% once; tests: under, at
  80%, at 100% mid-month, a manual call past the cap, the month rolling over, the cap raised,
  lowered and removed while over (FR-003, FR-007)
- [x] T004 Probable cause: `model_skipped` stored and served (FR-004)
- [x] T005 API `GET`/`PUT /ai/cap`, contract, screens.json, audit; API test (FR-005)
- [x] T006 `configio`: `ai.monthly_token_cap` export and import; test (FR-008)

## Phase 2: Screen and docs

- [x] T007 Settings › AI `Cap` section, the cause panel sentence, both catalogs, Vitest (FR-006)
- [x] T008 Guide `ai.md` in English and Brazilian Portuguese (FR-009)
- [x] T009 Backlog item marked done

## Phase 3: Verify

- [x] T010 Targeted tests, lint, UI checks, one full `go test ./...` on the lab
