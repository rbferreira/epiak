# Tasks: Health Report and Weekly Check-up

**Input**: [spec.md](spec.md), [plan.md](plan.md)

## Phase 1: Storage and schedule

- [x] T001 Migration 0026; `healthreport.Store` (settings with version, kept pages, prune)
- [x] T002 Slots: daily, weekly, monthly, check-up Mondays; time zone and DST; tests with the fake clock

## Phase 2: Content

- [x] T003 Report builder: incidents, open now, intermittence, availability, exclusions; tests
- [x] T004 Check-up builder: six items, each only with data; tests
- [x] T005 `Text(lang)` for both; tests

## Phase 3: Delivery

- [x] T006 `notify.Service.EnqueueText` and the senders; tests per kind
- [x] T007 AI feature `health_summary` (migration, instructions, preview); report waits for the call, falls back without it
- [x] T008 The loop and its wiring in `cmd/epiak`

## Phase 4: API, configuration, screens

- [x] T009 API routes, audit, contract, `screens.json`; tests
- [x] T010 configio export and import; tests
- [x] T011 Settings › Health report; `/reports`, `/reports/{id}`; catalogs en and pt-BR; Vitest

## Phase 5: Docs and verify

- [x] T012 Guide (en, pt-BR); backlog Done rows for #109 and #121
- [ ] T013 Lab: Go targeted tests and lint, UI lint, vitest, build, check; `go test ./...` once
