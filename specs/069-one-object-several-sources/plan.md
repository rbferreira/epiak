# Implementation Plan: One Object From Several Sources

**Branch**: `matching` | **Date**: 2026-11-16 | **Spec**: [spec.md](spec.md)

## Summary

Identifiers are stored per host and source (`host_identifiers`); `internal/inventory/match.go`
compares a plugin-made host with every other host, links by itself on name and address, suggests
otherwise, and joins or splits on request. Decisions live in `host_matches`. The agent adds an
`identity` to its heartbeat; the plugin sync feeds the object's identifiers.

## Constitution Check

| Principle | How this plan meets it |
|---|---|
| III. API first | Four routes in `contracts/rest-api.yaml`; the screen uses them |
| VI. Nothing without a person | Only equal name and address act alone; the rest waits, audited |
| VII. Calm interface | A panel appears only when something needs a decision |
| VIII. Written first | This spec, plan and tasks before the code |
| IX. Global | Texts in English and Brazilian Portuguese; guide in both |

## Decisions

- **Join = move the plugin link, drop the duplicate host.** A host already has one slot per source;
  the plugin sync, which sees the object linked to the kept host, treats it as it treats an adopted
  one (and moves the dependencies at its next run).
- **Undo from a snapshot** of the absorbed host kept in `host_matches`, so it works without waiting
  for a sync.
- **Suggestions are computed, not stored**; only decisions are rows.
- Migration **0036**; protocol field `identity` in its own file `agentproto/identity.go`.

## Files

`internal/db/migrations/0036_matching.sql`, `internal/inventory/match.go` (+ test), `plugin.go`,
`internal/agentproto/identity.go`, `internal/agent/identity/`, `internal/agent/conn`,
`internal/agentsrv`, `internal/api/matches.go` (+ test), `cmd/epiak`, `web/app/src/routes/`
(`Hosts.tsx`, `Host.tsx`, `HostMatches.tsx`), `locales/`, `docs/guide/`.
