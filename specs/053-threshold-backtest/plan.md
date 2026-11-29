# Plan: Threshold Backtest (spec 053)

## Server

- `internal/thresholds/backtest.go` (new):
  - `Ranger` interface (`Matrix`, as `query.Engine`), `Evaluator.Range` field (optional; nil means
    no estimate).
  - `Evaluator.Backtest(ctx, t Threshold) (Backtest, error)`: one `Matrix` call over the last 30
    days at a 5-minute step; host filtering and overrides mirror `Evaluator.Once`; each series is
    walked by `countRuns`, which reproduces the evaluator's pending/firing state machine (margin
    and `for_s`), with missing points ending a run.
  - `Store.countIncidents`: incidents rooted at `threshold:<id>/`, opened in the window, not merged.
  - Constants: window 30 days, step 5 minutes, 300 series.
- `internal/api/thresholds.go`: `GET /thresholds/{id}/backtest` (PermRead). Parses `value`,
  `for_s`, optional `margin`; builds the candidate threshold; calls the backtester; writes the view.
  `API.Backtest` is an interface with one method, set in `cmd/epiak/main.go` to the evaluator.
- `cmd/epiak/main.go`: `Range: engine` on the evaluator; `Backtest: evaluator` on the API.
- `specs/053-threshold-backtest/contracts/rest-api.yaml`: the route.

## UI

- `web/app/src/routes/settings/Thresholds.tsx`: in `ThresholdRow`, a `useQuery` on
  `/thresholds/{id}/backtest` keyed by the debounced value and duration (`useDebounced` from
  `Templates.tsx` pattern, 300 ms; the hook lives in a shared place if reuse is simple, otherwise it
  is imported as it is), enabled only while the form is open. A line under the form shows both
  counts and the estimate note.
- `web/app/src/locales/en.json`, `pt-BR.json`: new keys under `thresholds.backtest.*`, with parity.

## Tests

- `internal/thresholds/backtest_test.go`: table test for `countRuns` (for-duration, margin
  hysteresis, `<` operator, gaps, margin 0); `Backtest` over a fake `Ranger` with two series, one of
  a disabled host and one of another package, checking counts and truncation; the real count from a
  seeded incident row.
- `internal/api`: the contract test already covers registration; add a handler test for 400 on bad
  values if the neighbours do.
- UI: `npm run lint`, `npx vitest run` on the touched files, `npm run build`, `npm run check`.

## Docs

- `docs/guide/packages.md` (Thresholds section) and `docs/guide/pt-BR/packages.md`: one paragraph
  on the estimate line.
- `docs/backlog.md`: move issue 114's item to Done (spec 053, 2026-11-15).

## Not in this change

- The host override form (spec 005) shows no estimate.
- Simulating the evaluator's 30-second tick or its incident engine (merging, maintenance muting).
- Any setting for the window, the step or the series limit.
