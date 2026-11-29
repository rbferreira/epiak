# Tasks: Epiak from the Inside

**Input**: [spec.md](spec.md), [plan.md](plan.md), ADR-0011

- [x] T001 `internal/selfmon`: budgets per profile, the measures and `Report`; tests (FR-001..003)
- [x] T002 Instruments: scheduler lag (`checks`), query duration (`query`), agents connected
  (`agentsrv`); wired in `cmd/epiak`; tests with a fake clock (FR-004)
- [x] T003 `GET /status/inside` and its contract; test of values, over budget, roles, panel (FR-001)
- [x] T004 Screen under Settings: meters, history charts, range picker; UI test of the over-budget
  state (US1, US2)
- [x] T005 Catalogs en and pt-BR; guide en and pt-BR; backlog (FR-005)
- [ ] T006 Verify: build, tests, lint, UI lint/tests/check, full `go test ./...` on the lab
