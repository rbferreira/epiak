# Implementation Plan: Health Report and Weekly Check-up

**Branch**: `health-report` | **Date**: 2026-11-15 | **Spec**: [spec.md](spec.md)

## Summary

A new package `internal/healthreport` holds the settings (one row), the slots of the schedule, the
builders of the report and of the check-up, the kept pages (table `health_reports`) and the loop
that runs them. The message goes out through the notification service, which learns one new thing:
a delivery to one channel that carries a ready text in each language. The model's summary is a
fourth AI feature. The API, the configuration file and two screens (settings, pages) complete it.

## Constitution Check

| Principle | How this plan meets it |
|---|---|
| III. API first | Five routes, contract in `contracts/rest-api.yaml`; the screens use them |
| V. Light | No new dependency; the loop is one ticker of a minute |
| VI. Secure by default | Nothing secret; the model call is opt-in, previewed, capped, and host names are fenced |
| VIII. Written first | This spec, plan and tasks |
| IX. Global | Server and UI texts in en and pt-BR; guide in both languages |

## Decisions

- **Migration 0026** `health_report`: `health_report_settings` (one row, `id = 1`, with the last slot
  handled of each kind) and `health_reports` (kind, period, created, structured JSON, the model's
  summary, how it was sent), and the new AI feature row (the CHECK of `ai_features` is rebuilt).
- **Slots, not timers.** `slot.Latest(now, schedule)` returns the latest scheduled instant at or
  before now. The loop ticks every minute and builds a slot once; the last one handled is stored,
  so a restart does not repeat it and a long outage builds only the latest.
- **Content is data, text is derived.** The page renders the stored JSON (UI catalog); the
  message is rendered from the same value by `Text(lang)` with the server catalog.
- **Sources**: `insights.Compute` for the per-object rows (then the exclusions), `incident.List` for
  open and taken, `sla.Compute` for hosts' availability, PromQL through `sla.Querier` for
  certificates, disks and backups, the database for disabled checks and maintenance, the agents
  service for versions. Each source failing leaves its section out and is logged.
- **Notify**: `Service.EnqueueText(ctx, channelID, event, texts)` queues one delivery for one
  channel; the senders pick the text of the channel's language (`payload.Texts`).
- **AI**: `ai.HealthSummary` with its instructions; `Assist` is not changed, the report submits the
  call to the `Runner` itself and sends when the call ends.

## Files

- `internal/db/migrations/0026_health_report.sql`
- `internal/healthreport/` (new: `settings.go`, `slot.go`, `build.go`, `checkup.go`, `text.go`, `store.go`, `run.go`, tests)
- `internal/notify/` (`queue.go`, `senders.go`, `senders_more.go`: the text delivery)
- `internal/ai/` (`provider.go`, `prompts.go`, `features.go` preview, `usage.go` unaffected)
- `internal/api/healthreport.go` (new), `api.go`, `internal/configio/healthreport.go` (new), `configio.go`
- `cmd/epiak/main.go`
- `locales/*.json`; `web/app/src/routes/settings/HealthReport.tsx`, `healthreport.ts`,
  `web/app/src/routes/Reports.tsx`, `Report.tsx`, `reports.ts`, `App.tsx`, `sections.ts`,
  `api/screens.json`, `api/ai.ts`, `routes/settings/ai.ts`, UI catalogs
- `docs/guide/health-report.md` and its `pt-BR` twin, `docs/backlog.md`
