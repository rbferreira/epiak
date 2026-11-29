# Tasks: Tuning Suggestions (057)

Ticked as each is finished. Order follows [plan.md](plan.md).

## Spec

- [x] T001 Write `spec.md`, `plan.md`, `tasks.md` and `contracts/rest-api.yaml`.

## Rules (`internal/tuning`)

- [x] T002 Load window incidents, checks, hosts and thresholds; parse roots (`check:`, `host:`, `threshold:`, `/blips`).
- [x] T003 R1 short incident and R2/R4 confirmation suggestion with R3 avoided count; table-driven tests.
- [x] T004 R5 to R7 threshold suggestions (duration, then value); tests for disabled and value-equal cases.
- [x] T005 R8 ordering, zero-avoided filter, top 10; tests for quiet objects and the empty list.
- [x] T006 Read-only: `Compute` only runs SELECTs (no write call in `internal/tuning`).

## API

- [x] T007 `GET /insights/tuning` handler, panel rejection, route registration.
- [x] T008 API test (auth, panel rejection, shape); contract `rest-api.yaml` passes `TestContract`.

## UI

- [x] T009 `TuningSuggestions` section at the foot of the Overview tab; links to checks and thresholds.
- [x] T010 Locale keys in `en` and `pt-BR`, parity test passes.
- [x] T011 Vitest for the pure helpers; `npm run lint`, `npm run build`, `npm run check`.

## Docs and close

- [x] T012 Guide section (`docs/guide/` and `pt-BR/`); `docs/backlog.md` moves #65 to Done (spec 057).
- [ ] T013 `go test -count=1 ./...` once; `git diff --stat main...HEAD` lists only this feature's files.
