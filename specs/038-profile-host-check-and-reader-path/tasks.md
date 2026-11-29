# Tasks: Profile, Host Check and Reader Path

**Input**: [spec.md](spec.md), [plan.md](plan.md)

## Phase 1: Profile (US1)

- [x] T001 Migration 0018; `Settings.SelfProfile`, validation, read and write; test
- [x] T002 `PATCH /settings`; configio export and import; tests
- [x] T003 `GET /status/inside` follows the setting; test that the budgets switch
- [x] T004 Server screen select and Inside note; catalogs en and pt-BR

## Phase 2: Host check (US2)

- [x] T005 `has_host_check` on overview host rows; test; contract
- [x] T006 Availability report skips hosts without a host check

## Phase 3: Readers (US3)

- [x] T007 Reader nodes are `Probe`; `WithVantage` after them
- [x] T008 Storm-model tests: held under the path, own incident without it, alone still alerts

## Phase 4: Docs and verify

- [x] T009 Guides en and pt-BR; backlog Done table
