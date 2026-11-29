# Tasks: Maintenance From the Host

**Input**: [spec.md](spec.md), [plan.md](plan.md)

## Phase 1: Server

- [x] T001 `{"active": false}` ends a `once` window now; test, including "not started" (FR-001)
- [x] T002 Test: the overview lists no incident for an object in maintenance and counts it as maintenance, not down

## Phase 2: No incident exists in maintenance (US1)

- [x] T003 Engine: defer confirmed failures in maintenance, open them on the tick when it ends,
  parents first; close legacy rows opened in maintenance
- [x] T004 Tests: window and On-demand mute (incl. a dependent), opening at the end, recovery
  inside, pre-existing incident kept, legacy row closed; existing tests moved to the new rule
- [x] T005 UI catalog `resolution.maintenance`; contract enum

## Phase 3: From the host (US2, US3)

- [x] T006 `maintenance-data.ts`: durations, running windows, why an object is in maintenance; tests
- [x] T007 `MaintenanceControl`; the host's header and the check's page
- [x] T008 Selection bar: "End maintenance"

## Phase 4: Timeline tick (US4)

- [x] T009 The tick leaves the marker's centre and touches the card, both sides and phone

## Phase 5: Docs and verify

- [x] T010 Catalogs en and pt-BR; guide in both languages; backlog note
- [ ] T011 Lab: Go targeted tests and lint, UI lint, vitest, build, check; Playwright; screenshots
