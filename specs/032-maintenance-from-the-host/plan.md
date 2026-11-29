# Implementation Plan: Maintenance From the Host

**Branch**: `maint-ondemand` | **Date**: 2026-11-14 | **Spec**: [spec.md](spec.md)

## Summary

The engine opens no incident while an object is in maintenance (a window, or the reader's On-demand
mute): `confirm` keeps the failure as `deferred`, and `Tick` opens it, parents first, when the
maintenance is over and it is still failing. An incident open before the maintenance is untouched;
one an older version opened in maintenance is closed (resolution `maintenance`). On the UI side a
shared component, `MaintenanceControl`, is the header's "Put in maintenance" / "In maintenance until
... End" for a host and a check, its pure logic in `maintenance-data.ts`; `{"active": false}` ends a
one-off window as it ends a switch.

## Constitution Check

| Principle | How this plan meets it |
|---|---|
| III. API first | The same `POST`/`PATCH /maintenance` the Maintenance screen uses; no new route |
| VII. Calm interface | Incidents in maintenance are gray and still; only what needs a person is colour |
| VIII. Written first | This spec, plan and tasks before the code |
| IX. Global | Texts in English and Brazilian Portuguese; guide in both |

## Decisions

- **Defer in the engine, not hide in the UI.** The availability report reads the state series and
  its `maintenance` label, not incidents, so not opening them loses nothing; the maintainer asked
  for them not to exist.
- **Why a host is in maintenance** is derived on the page from `state`, the host's windows and
  `stopped_normal`: no extra request or field.
- **Timeline tick** is drawn by the row, from the marker's centre (axis) to the card's edge, so its
  height is the marker's and cannot drift from it; the card no longer draws it.

## Files

`internal/incident/engine.go`, `internal/api/monitoring.go` (+ tests), `routes/IncidentTimeline.tsx` (+ css),
`components/MaintenanceControl.tsx` (+ css), `routes/maintenance-data.ts`, `HostHeader`'s users
(`Host.tsx`, `Check.tsx`), `forms/BulkBar.tsx`, `locales/*.json`, `docs/guide/`.
