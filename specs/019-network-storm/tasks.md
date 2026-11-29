# Tasks: Network Storm

**Input**: [spec.md](spec.md), [plan.md](plan.md), ADR-0005, issue #37

## Phase 1: Setting

- [x] T001 Migration `0014_vantage_hosts.sql`: `settings.vantage_hosts`, empty by default
- [x] T002 `internal/settings`: `VantageHosts` read, written and validated (up to 8 distinct host
  names); tests for the default, the round trip and each refused shape (FR-001, FR-006)
- [x] T003 `internal/api/settings.go`: `vantage_hosts` in `PATCH /settings`; test through the API
  (FR-006)
- [x] T004 `internal/configio`: exported and imported; a file without it leaves it unchanged;
  test (FR-006)

## Phase 2: Behavior

- [x] T005 `internal/inventory`: `Node.Probe`, `Node.Vantage`, `WithVantage`; test of what is and
  is not made to depend (FR-001)
- [x] T006 `internal/incident`: `awaitNetwork`, `lastAt`, `badAt`, settle on a path host's passing
  result (FR-002, FR-003, FR-005)
- [x] T007 Replay of the issue's timeline on a fake clock: notifications before and after;
  impacted recorded in the history; a probe failing before the path is seen; a probe still failing
  after the path returns; a lone failure; the wait bound; a slow-confirming check; an agent host
  (US1, US2, SC-001, SC-002, SC-003)
- [x] T008 `internal/checks`: `SetVantage`, `triggerVantage`; test (FR-004)
- [x] T009 `cmd/epiak`: `WithVantage` before the engine reloads; the scheduler reads the setting

## Phase 3: Screen, Telegram and docs

- [x] T010 Server screen: the field in the Alerts group, label and hint in both catalogs (US3)
- [x] T011 `internal/notify`: 15 s per Bot API call but the long poll; test with a server that
  never answers (FR-007)
- [x] T012 Incidents guide and UI guide, English and Brazilian Portuguese (FR-008)
- [x] T013 Backlog: the item done, the burst guard and the readers as follow-ups

## Phase 4: Verify

- [x] T014 Lab: `go build ./...`; tests of incident, inventory, checks, api, configio, notify,
  e2e; `-race -count=3` on incident and e2e; golangci-lint on the touched packages; UI lint,
  vitest, build and check; one full `go test -count=1 ./...`
- [ ] T015 Production: set `vantage_hosts` to `gateway` and `internet` in the homelab and watch the
  next blip (SC-001); not done by this branch
