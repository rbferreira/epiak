# Tasks: Verify After an Action, and Diagnose

**Input**: [spec.md](spec.md), [plan.md](plan.md)

## Phase 1: Protocol and agent

- [x] T001 `agentproto`: catalog, unit validator, `TypeDiagnose`, request fields, heartbeat field; tests
- [x] T002 `internal/agent/diagnose`: fixed argvs, limits, refusal; tests
- [x] T003 Agent: handle `diagnose`, send `diagnostics` with `services`

## Phase 2: Server

- [x] T004 Migration 0025 `incident_id`; `RunDiagnostic`, event on end, `diagnostics` on the agent view; tests
- [x] T005 `POST /hosts/{name}/diagnostics/{diagnostic}/run`, audit, contract; tests
- [x] T006 `Scheduler.Recheck`; test
- [x] T007 `internal/verify` and `AfterAction` wiring; tests
- [x] T008 Bundle and MCP fence for `output`; tests

## Phase 3: UI

- [x] T009 Diagnose panel on the incident page; timeline lines for `diagnostic` and `verification`
- [x] T010 Catalogs en and pt-BR (server and UI), `screens.json`

## Phase 4: Docs and verify

- [x] T011 Guide in both languages; backlog
- [x] T012 Build, lint, tests on the lab
