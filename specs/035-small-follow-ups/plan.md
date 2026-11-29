# Implementation Plan: Small Follow-ups

**Branch**: `ui-followups` | **Date**: 2026-11-14 | **Spec**: [spec.md](spec.md)

## Summary

Two small changes. The server refuses the single removal of a Proxmox-owned host with the same
reason the bulk removal uses (`host_proxmox_owned`, 409, before any write). The UI gets a shared
`TimeZoneNote` at the foot of the host and incident pages, and the chart's buttons follow the
touch-size token under `(pointer: coarse)`.

## Constitution Check

| Principle | How this plan meets it |
|---|---|
| III. API first | The existing `DELETE /hosts/{name}`; its refusal is an error code, no new route |
| VII. Calm interface | The footer is muted meta text; no colour |
| VIII. Written first | This spec, plan and tasks before the code |
| IX. Global | en and pt-BR in `locales/` and the UI catalog; guide in both languages |

## Decisions

- **Refuse in the handler, before the transaction.** `deleteHost` reads the host with
  `GetHost` and returns the refusal when `Proxmox` is set. The bulk path decides in the same
  transaction (`bulkDecide`); a single read before the delete is enough here because the single
  removal writes nothing before it.
- **One time-zone component.** `TimeZoneNote` reads `useTimeZone` and `zoneName` (both exist) and
  renders `Trans` with a `<change>` link, so the sentence stays one translatable string.
- **Touch rules by token.** `min-height: var(--control-h)` inside `(pointer: coarse)` only, as in
  `MaintenanceControl.module.css` and `Segmented.module.css`.

## Files

- `internal/api/monitoring.go` (refusal in `deleteHost`), `internal/api/hostremove_test.go` (new)
- `locales/en.json`, `locales/pt-BR.json` (`host_proxmox_owned`)
- `web/app/src/components/TimeZoneNote.tsx` (+ `.module.css`) (new)
- `web/app/src/routes/Host.tsx`, `web/app/src/routes/Incident.tsx` (footer)
- `web/app/src/charts/Chart.module.css` (Pin, reset), `web/app/src/charts/ShowOnPanel.module.css`
- `web/app/src/locales/en.json`, `pt-BR.json` (`times.line`)
- `docs/guide/ui.md`, `docs/guide/pt-BR/ui.md`, `docs/backlog.md`
