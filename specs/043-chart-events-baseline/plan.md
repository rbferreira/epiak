# Implementation Plan: Events and Baseline on Charts

**Branch**: `chart-events-baseline` | **Date**: 2026-11-15 | **Spec**: [spec.md](spec.md)

## Summary

One new read route, `GET /chart-events`, gathers an object's events from tables that exist
(`incidents`, `maintenance`, `action_runs`, `agent_updates`, `audit_log`). The shared `Chart`
component gets two optional props, `events` (the object key) and `baseline`, and two toggles in
its title row; with neither prop or with both toggles off it is drawn as before. The baseline needs
no server code: PromQL over the rollups (ADR-0003) and a pure function.

## Constitution Check

| Principle | How this plan meets it |
|---|---|
| III. API first | The marks come from a public route; the UI uses nothing else |
| VII. Calm interface | Marks are thin and gray except incident open (red) and resolved (green); off by default |
| VIII. Written first | This spec, plan and tasks before the code |
| IX. Global | Labels in English and Brazilian Portuguese; guide in both |

## Decisions

- **Server composes data, UI composes words** (as the incident timeline does).
- **One request per page, not per chart**: every chart asks with the same key (object, minute-rounded
  range), so TanStack Query shares it.
- **Baseline in the client**: 2 queries per series, cached 10 minutes, keyed by the expression and
  the day, not by the minute.
- **No migration**, no ADR: nothing new is stored.

## Files

Server: `internal/chartevents/` (collect + tests), `internal/inventory/maintenance.go` (`Runs`),
`internal/api/chartevents.go` (+ test), `specs/043-chart-events-baseline/contracts/rest-api.yaml`.
UI: `charts/baseline.ts`, `charts/events.ts`, `charts/Chart.tsx` + css, `routes/Host.tsx`,
`routes/Check.tsx`, `locales/*`, tests. Docs: `docs/guide/` (+ `pt-BR/`), `docs/backlog.md`.
