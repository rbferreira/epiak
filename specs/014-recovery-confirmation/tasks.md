# Tasks: Recovery Confirmation

**Input**: [spec.md](spec.md), [plan.md](plan.md), ADR-0005

## Phase 1: Server

- [x] T001 Migration `0010_recover_s.sql`
- [x] T002 `internal/inventory`: `Check.RecoverS`, range 0..3600, SQL, `Node.RecoverS`; test (FR-001)
- [x] T003 `internal/incident`: the window in `Report`, `Tick`, `releaseImpacts`, unstable wait;
  fake-clock tests: off is unchanged, window closes once with one notification, a failure
  resets, flapping, maintenance, parent release, restart, impacted child, tick-only close
  (FR-002..FR-004, FR-006)
- [x] T004 `internal/api`: `recover_s` in check input; test (FR-005)
- [x] T005 `internal/configio`: export (omitted when 0) and import; test (FR-005, FR-006)

## Phase 2: Screen and docs

- [x] T006 `CheckForm`: "Up for" field beside "Down for"; timeline line; both catalogs (FR-003, FR-005)
- [x] T007 Guide, English and pt-BR; backlog item marked done

## Phase 3: Verify

- [x] T008 Build, tests of touched packages, lint, UI lint/tests/check
- [x] T009 One full `go test -count=1 ./...` on the lab
