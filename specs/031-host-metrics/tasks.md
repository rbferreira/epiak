# Tasks: Host Metrics in View

**Input**: [spec.md](spec.md), [plan.md](plan.md)

## Phase 1: Server and packages

- [x] T001 `packages.Chart.Group`, `Groups`, validation, `HostCharts` (FR-001)
- [x] T002 Linux, Windows and Proxmox VE charts (FR-002, FR-003)
- [x] T003 Tests: expressions read kept metrics, titles exist, groups valid (FR-004, FR-007)

## Phase 2: UI

- [x] T004 `groupCharts` and sections on the host page, vitest (FR-001)
- [x] T005 All-metrics view: pure logic with vitest, component, Explore links (FR-005, FR-006)
- [x] T006 Both catalogs (FR-007)

## Phase 3: Docs and verify

- [x] T007 `docs/guide/packages.md` and the pt-BR twin; backlog note
- [x] T008 Lab: go test, UI lint, vitest, build, check
- [x] T009 Look at the host page at 1920 and 390 with the mock
