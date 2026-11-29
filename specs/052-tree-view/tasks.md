# Tasks: Dependency Tree View of the Overview

**Input**: [spec.md](spec.md), [plan.md](plan.md)

## Phase 1: Shape (US1, US2)

- [x] T001 `overview-tree.ts`: parents of hosts and checks, forest, pruning by the filter; tests
- [x] T002 `ObjectTree` component (+ css): nested list, state badge, collapse per occurrence

## Phase 2: Screen (US1, US3)

- [x] T003 `Hosts.tsx`: List / Tree toggle, the stored choice, `/checks` query in Tree only
- [x] T004 Catalogs en and pt-BR (parity)

## Phase 3: Docs and verify

- [x] T005 Guide in both languages; backlog: #87 to Done
- [x] T006 Lab: UI lint, vitest (47 files, 287 tests), build, check; Playwright not run (orchestrator)
