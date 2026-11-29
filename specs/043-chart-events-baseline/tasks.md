# Tasks: Events and Baseline on Charts

**Input**: [spec.md](spec.md), [plan.md](plan.md)

## Phase 1: Server

- [x] T001 `Window.Runs(from, to, loc)`: the stretches of a window in a range; test per kind
- [x] T002 `internal/chartevents`: collect incidents, maintenance, action runs, agent updates, audit; tests
- [x] T003 `GET /chart-events` + contract + test (permissions, range limits, audit for admins only)

## Phase 2: UI

- [x] T004 `charts/baseline.ts`: hour-of-week band from min and max series; tests
- [x] T005 `charts/events.ts`: fetch, shape, label keys, placement; tests
- [x] T006 `Chart.tsx`: toggles, band under the lines, marks over them, hover label, off = unchanged
- [x] T007 Host and Check pages pass `events` and `baseline`
- [x] T008 Catalogs en and pt-BR

## Phase 3: Docs and verify

- [x] T009 Guide in both languages; backlog (Done, spec 043); DESIGN.md note
- [x] T010 Build, lint, tests on the lab
