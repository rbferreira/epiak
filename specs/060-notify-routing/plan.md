# Implementation Plan: Notification routing and on-call schedules

**Branch**: `notify-routing` | **Date**: 2026-11-15 | **Spec**: [spec.md](spec.md)

## Summary

Migration 0031 adds `routing_rules`, `oncall_schedules` and `incident_routes`. `internal/notify`
gets `routing.go` (types, validation, store, rule evaluation) and `oncall.go` (who is on call at
an instant). `Service.enqueue` asks for the recipients of an incident instead of selecting every
enabled channel. The API adds `GET/PUT /routing`; configio gets `routing` and `schedules` keys;
Settings gets a Routing screen.

## Constitution Check

| Principle | How this plan meets it |
|---|---|
| III. API first, everything in the UI | `/routing` and a Settings > Routing screen |
| VII. One problem, one notification | Routing only narrows who is told; nothing is sent twice |
| VIII. Written first | This spec, plan and tasks before the code |
| IX. Global | Texts in `en` and `pt-BR`; time zone per schedule |

## Decisions

- **Evaluate once, at the first notification.** `incident_routes` keeps the channels so every
  later event of the incident agrees with the opening, even if the schedule has moved on.
- **Names outside, ids inside.** The API and the file say channel and schedule names; the tables
  hold ids so a rename costs nothing.
- **Fallback is everyone, logged.** Any empty outcome becomes "every enabled channel".
- **Shift arithmetic in calendar days.** The latest hand-over at or before `now` is found with
  `time.Date` in the schedule's zone (DST-safe); the member is the number of whole weeks from the
  first hand-over, modulo the members.

## Files

`internal/db/migrations/0031_notify_routing.sql`, `internal/notify/routing.go`,
`internal/notify/oncall.go`, `internal/notify/queue.go` (enqueue), tests, `internal/api/routing.go`,
`internal/api/api.go` (register, error mapping if needed), `internal/configio/*`,
`web/app/src/routes/settings/Routing.tsx`, `sections.ts`, `App.tsx`, `api/screens.json`,
`locales/*.json`, `web/app/src/locales/*.json`, `docs/guide/` (+ pt-BR), `docs/backlog.md`.
