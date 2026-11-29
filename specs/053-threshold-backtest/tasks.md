# Tasks: Threshold Backtest (spec 053)

- [x] T001 Spec, plan and tasks (this folder).
- [x] T002 `internal/thresholds/backtest.go`: `Ranger`, `Evaluator.Range`, `countRuns`, `Evaluator.Backtest`, `Store.countIncidents`.
- [x] T003 `internal/thresholds/backtest_test.go`: table test for `countRuns`; `Backtest` with a fake ranger, filtering and truncation; real count.
- [x] T004 `internal/api/thresholds.go`: `GET /thresholds/{id}/backtest`, `API.Backtest` interface, parsing and 400s.
- [x] T005 `cmd/epiak/main.go`: wire `Range` and `Backtest`.
- [x] T006 `specs/053-threshold-backtest/contracts/rest-api.yaml`.
- [x] T007 `web/app/src/routes/settings/Thresholds.tsx`: debounced estimate line in the form.
- [x] T008 Locales `en.json` and `pt-BR.json`: `thresholds.backtest.*`, parity.
- [ ] T009 UI test for the pure text helper: not added (the line is inline JSX; covered by the build and the catalog check).
- [x] T010 Docs: `docs/guide/packages.md`, `docs/guide/pt-BR/packages.md`; `docs/backlog.md` moved to Done.
- [x] T011 Lab: `go build ./...`, targeted tests, `golangci-lint` on touched packages, UI lint/vitest/build/check.
- [x] T012 `go test -count=1 ./...` once at the end.
