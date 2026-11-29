# Implementation Plan: Verify After an Action, and Diagnose

**Branch**: `verify-diagnose` | **Date**: 2026-11-15 | **Spec**: [spec.md](spec.md)

## Summary

`checks.Scheduler.Recheck(host)` asks each failing loop of a host, through a channel the loop
serves in its own goroutine, to run once now and answer. A new `internal/verify` package turns
that into timeline events after `agentsrv` reports a finished action (`Config.AfterAction`).
Diagnostics are a catalog in `agentproto` (names, one parameter kind, the unit validator), run by
`internal/agent/diagnose` through fixed argvs; the agent lists them in its heartbeat. `agentsrv`
adds `RunDiagnostic`, reusing `action_runs` plus one column (`incident_id`, migration 0025), and
writes the `diagnostic` timeline event when the run ends. The incident page gets a Diagnose panel.

## Constitution Check

| Principle | How this plan meets it |
|---|---|
| III. API first | One route; the incident page uses it (`screens.json`) |
| VI. Explicit, audited changes | Read-only fixed commands; operate permission; `diagnostic.run` audited; nothing from the request reaches a shell |
| VIII. Written first | This spec, plan and tasks before the code |
| IX. Global | Texts in English and Brazilian Portuguese; guide in both |

## Decisions

- **No shell, no free text.** The wire carries a name and one validated unit; the argv is built on
  the agent from constants. The server validates too, so a bad request never leaves it.
- **Capability by heartbeat, not by version.** `diagnostics` in the heartbeat is exact and survives
  backports; an old agent never sends it, so the UI says it cannot diagnose and the server sends nothing.
- **Reuse `action_runs`.** Same states, polling, pruning, stale handling; only `incident_id` is new.
- **Recheck inside the loop's goroutine.** `failingSince` is owned by the loop; a request channel
  avoids sharing it.
- **Events written by SQL** where the event is not the engine's (as `cause_rated`): no new engine API.

## Files

`internal/agentproto`, `internal/agent/diagnose` (new), `internal/agent/conn`, `cmd/epiak-agent`,
`internal/agentsrv`, `internal/checks`, `internal/verify` (new), `internal/api/agents.go`,
`internal/knowledge/bundle.go`, `internal/mcp/fence.go`, `internal/db/migrations/0025_diagnostics.sql`,
`cmd/epiak/main.go`, `web/app/src/routes/Incident.tsx` (+ `DiagnosePanel.tsx`), locales,
`docs/guide/`, contract.
