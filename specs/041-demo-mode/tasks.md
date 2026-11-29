# Tasks: Demo Mode

**Input**: [spec.md](spec.md), [plan.md](plan.md)

## Phase 1: The scenario and its history (#111, US2)

- [x] T001 Scenario: hosts, checks, dependencies, labels, windows, outages, on reserved names (FR-002)
- [x] T002 Seed the database: inventory, incidents consistent with the outages, a panel, knowledge
- [x] T003 Seed the store at the spacing of each age, settle, roll up (FR-003)
- [x] T004 Deterministic generation (FR-004)
- [x] T005 Tests: determinism; the query layer and availability read the seeded data; three weeks
  keep their oldest days in the rollups with no hole (`internal/demo/demo_test.go`)

## Phase 2: Running it (US1, US3)

- [x] T006 `epiak demo` flags, temporary directory, generated password (FR-001, FR-008)
- [x] T007 Prober from the scenario, agent download skipped, live samples (FR-005, FR-006)
- [x] T008 `demo` in `GET /status`; the banner on every screen (FR-007)
- [x] T009 Run on the lab: 3 months in 1m34s, 233 MB, server up

## Phase 3: Docs

- [x] T010 README line, guide page (en, pt-BR), backlog Done row
