# Implementation Plan: Predictive Alerts, Only When Imminent (spec 056)

Decisions referenced, not repeated: ADR-0005 (predictive: panel only, never notified), spec 002
(thresholds), spec 005 (packages ship `filesystem_used`), spec 031 (host metrics).

## Shape

- `internal/forecast/` (new package, no dependency on `incident` or `notify`):
  - `fit.go`: least-squares fit and crossing time; pure functions, table-tested with synthetic
    series. Rules 1 to 6 of the spec live here.
  - `forecast.go`: `Forecaster` with injected `Querier` (the query engine's `Matrix`), a threshold
    lister, a clock, a host filter (disabled hosts, aliases, packages), and a mutex-guarded snapshot.
    `Run(ctx)` ticks every 15 minutes; `Once(ctx)` computes; `Current(host)` reads.
- `internal/api/forecasts.go`: `GET /forecasts` (read, panel), registered in `api.go` through a
  `Forecasts` field on `API`, like the other optional readers.
- `cmd/epiak/main.go`: construct and `go forecaster.Run(ctx)` next to the threshold evaluator.
- `web/app/src/routes/Host*.tsx` (one header fact), `Overview.tsx` (a small `Forecasts` component
  like `ToReview`), locales `en.json` and `pt-BR.json`.
- Docs: `docs/guide/` and `pt-BR/` twin, one paragraph on the panel line.

## Query

For each watched threshold (`linux`/`windows` `filesystem_used`), `Matrix(t.Expr, now-24h, now,
15m)`. Series labels give host and mountpoint/volume (`Describe` names them). Series of other
packages' hosts, of disabled hosts, or of old names are dropped before fitting.

## Tests (synthetic series, fake clock)

- steady rise: crossing time within a tolerance; sawtooth and flat: nothing; falling: nothing;
  stale last sample: nothing; too few samples or short span: nothing; already over: nothing;
  crossing beyond 7 days: nothing; disabled host and aliased name: nothing.
- the package imports: a test with `go/parser` asserts no import of `internal/incident` or
  `internal/notify`.
- API: 200 with the list, filter by host, empty list without data; contract test passes.
- UI: vitest for the formatting helper; `npm run lint`, `npm run build`, `npm run check`.

## Risks

- Query cost: one range query per watched threshold every 15 minutes; a host count in the hundreds
  still means a handful of queries. Bounded by the engine's limits.
- Windows volume labels differ; covered by the same `Describe` path (`volume`).
