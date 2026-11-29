# Implementation Plan: Epiak from the Inside

**Branch**: `018-epiak-inside` | **Date**: 2026-11-13 | **Spec**: [spec.md](spec.md)

## Summary

`internal/selfmon` gains the budget table and a report builder; three cheap instruments go into
the registry; one read-only route; one Settings screen using the existing `Chart`, `RangePicker`
and a plain meter.

## Constitution Check

| Principle | How |
|---|---|
| II. Light | Two histograms and one gauge function; no new process, table or dependency |
| III. API first | The screen reads only `GET /status/inside` and the stored series |
| VIII. Written first | This spec, plan and tasks |
| IX. Global | Both catalogs, both guides |

## Decisions

- **Current value = the stored series.** The report runs one instant query per measure on the
  engine (`$window` becomes `5m`), so the number and the chart agree. Storage size is the
  exception (`store.Overview`, as `GET /status`).
- **The history expression travels in the response**, so the screen holds no metric name.
- **Over** is computed in Go (`value > budget`); the UI only paints it.
- **Instruments**: the lag is observed in the check loop when a scheduled run starts (now minus
  its due time), through a hook set at start-up; the query histogram wraps `Engine.exec`;
  `epiak_agents_connected` is a `GaugeFunc` counting open streams.

## Project Structure

```text
internal/selfmon/budget.go, inside.go (+ tests)   # budgets, instruments, report
internal/checks/checks.go (+ test)                # lag hook
internal/query/query.go                           # duration hook
internal/agentsrv/                                # connected gauge
internal/api/inside.go, inside_test.go            # route
specs/018-epiak-inside/contracts/rest-api.yaml
web/app/src/routes/settings/Inside.tsx, inside.ts, inside.test.ts
web/app/src/{App.tsx, routes/settings/sections.ts, locales/*.json}
docs/guide/ui.md and pt-BR, docs/backlog.md
```
