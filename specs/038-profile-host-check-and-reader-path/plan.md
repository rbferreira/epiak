# Implementation Plan: Profile, Host Check and Reader Path

**Branch**: `small-settings` | **Date**: 2026-11-14 | **Spec**: [spec.md](spec.md)

## Summary

One setting column, one boolean on overview host rows, and two lines of wiring. Nothing new in the
engine.

## Technical Context

- **Migration** `0018_self_profile.sql`: `settings.self_profile TEXT NOT NULL DEFAULT 'standard'`.
- **Settings** (`internal/settings`): `SelfProfile string`, validated `standard|small` (`ChoiceError`),
  read and written with the row. **API** `PATCH /settings` accepts `self_profile`; no new route, so
  `screens.json` and the contracts do not change except the overview shape and the note of spec 018.
- **configio**: `FileSettings.SelfProfile`, exported and imported as the other strings.
- **Inside** (`internal/api/inside.go`): reads the setting and passes `selfmon.Profile(...)`.
- **UI**: Server screen gets a `profile` select in a new "Epiak itself" group; the Inside page says
  where to change it. Catalogs en and pt-BR.
- **Overview** (`internal/api/live.go`): `overviewRow.HasHostCheck *bool`, set in `shape()` from
  `h.HostCheck != nil`; the shape is cached and dropped on configuration changes, so no N+1.
  `Availability.tsx` skips hosts where it is false.
- **Readers** (`cmd/epiak/monitoring.go`): `Probe: true` on the cluster and instance nodes;
  `WithVantage` moved to the end of `nodes()`.

## Constitution Check

| Principle | How this plan meets it |
|---|---|
| II. Light | One column, one boolean; no query added |
| III. API first | Setting through the API, the screen and the file |
| V. Simple outside | Defaults reproduce today's behavior |
| VIII. Written first | This spec, plan and tasks |
| IX. Global | Both catalogs and both guides |

## Project Structure

```text
internal/db/migrations/0018_self_profile.sql
internal/settings/settings.go (+ test), internal/api/settings.go, internal/configio/configio.go (+ test)
internal/api/inside.go (+ test), internal/api/live.go (+ test)
internal/incident/network_test.go                  # readers in the storm model
cmd/epiak/monitoring.go
web/app/src/routes/settings/{Server,Inside}.tsx, routes/{Availability.tsx,overview-data.ts}
web/app/src/locales/{en,pt-BR}.json
docs/guide/{ui,incidents}.md and pt-BR, docs/backlog.md
```
