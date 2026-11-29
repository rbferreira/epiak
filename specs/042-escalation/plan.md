# Implementation Plan: Escalation

**Branch**: `escalation` | **Date**: 2026-11-15 | **Spec**: [spec.md](spec.md)

## Summary

Two settings columns (migration 0022). `incident.Settings` carries them; `openOwn` asks the
database how many incidents of the root opened inside the window and, when the count reaches the
setting, opens one level higher and writes an `escalated` event. The UI adds two fields to the
Alerting group and one timeline line.

## Constitution Check

| Principle | How this plan meets it |
|---|---|
| III. API first | Existing `/settings`; no new route |
| VII. Calm interface | Off by default; one line on the timeline, no new colour |
| VIII. Written first | This spec, plan and tasks before the code |
| IX. Global | Texts in `en` and `pt-BR`; guide in both |

## Decisions

- **Count from the database, not memory.** Incident history survives restarts and is the source
  of truth; the query uses the `incidents_root` index and runs only when escalation is on.
- **Raise at opening only.** An incident's severity never changes afterwards (see Out of scope).
- **The raised severity is the incident's severity** (stored in `incidents.severity`), so channels,
  panel, insights and reminders need no change; the reason it was raised lives in the timeline.

## Files

`internal/db/migrations/0022_escalation.sql`, `internal/settings/settings.go`,
`internal/api/settings.go`, `internal/configio/configio.go`, `cmd/epiak/monitoring.go`,
`internal/incident/engine.go` (+ test), `web/app/src/routes/settings/Server.tsx`,
`routes/Incident.tsx`, `locales/*.json`, `docs/guide/incidents.md` (+ pt-BR), `docs/backlog.md`.
