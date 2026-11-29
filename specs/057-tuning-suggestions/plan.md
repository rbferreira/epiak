# Implementation Plan: Tuning Suggestions (057)

**Spec**: [spec.md](spec.md). **Decisions it relies on**: spec 002 (incident roots, flapping,
micro-outages), spec 008 (Insights, `internal/insights`), ADR-0016 (AI opt-in; not used here),
ADR-0014 and `docs/design/DESIGN.md`.

## Shape

- **`internal/tuning`** (new package). `Compute(ctx, db, Params{Now, Loc?}) (Report, error)`: reads
  `incidents`, `checks`, `hosts` (for `host_check_id`) and `thresholds` in the window; applies R1 to
  R8 from the spec as pure functions over loaded rows, so the rules are unit-tested without a
  database. Writes nothing.
- **`internal/api/tuning.go`** (new). `GET /insights/tuning`, `auth.PermRead`, rejected for panel
  sessions as `/insights` is. Registered next to `registerInsights`.
- **`specs/057-tuning-suggestions/contracts/rest-api.yaml`**: the one route.
- **`web/app/src/routes/`**: a `TuningSuggestions` component rendered at the foot of the Overview tab
  in `Insights.tsx`; its data types and the pure formatting helpers in `insights-data.ts` (or a new
  `tuning-data.ts` if the file grows past its neighbours' size). Text in `web/app/src/locales/`
  (`en`, `pt-BR`), with parity.
- **Docs**: `docs/guide/` and `pt-BR/` (Insights section), `docs/backlog.md` (move the item to Done).

## Data access

- Incidents: one query, `WHERE opened_at >= window_start`, columns id, root, severity, opened_at,
  resolved_at, resolution, changes, reason, maintenance. Merged rows are skipped, as in
  `internal/insights/load.go`.
- Checks: `id, name, interval_s, confirm_s, enabled` joined to hosts for the display name.
- Hosts: `name, host_check_id` for R4.
- Thresholds: `id, package, name, op, value, for_s, enabled`.

Root parsing: `check:<id>` and `check:<id>/blips`; `host:<name>` and `host:<name>/blips`;
`threshold:<id>/<hash>`. Anything else is ignored.

## Order of work (one commit each)

1. Spec, plan, tasks and contract (this commit).
2. `internal/tuning` rules and their table-driven tests (R1 to R8, edge cases of the spec).
3. The API route, its registration, the panel rule, and an API test; contract test passes.
4. The UI section, its locale keys with parity, and the Vitest tests for the pure helpers.
5. Guide (en and pt-BR), backlog move, final `git diff --stat main...HEAD` check.

## Verification

- `go build ./...`, `go test -count=1 ./internal/tuning/... ./internal/api/...` on the lab.
- `golangci-lint run ./internal/tuning/... ./internal/api/...`.
- UI: `npm run lint`, `npx vitest run` on the new tests, `npm run build`, `npm run check`.
- Not run here: Playwright e2e (the orchestrator runs them). No visible text is removed, so the
  existing e2e tests do not change.
