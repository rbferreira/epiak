# Implementation Plan: Rename a Host

**Branch**: `rename-host` | **Date**: 2026-11-14 | **Spec**: [spec.md](spec.md)

## Summary

A rename is spec 002's `PATCH /hosts/{name}` with only `name` in the body. One transaction moves
every row that names the host (FR-004) and adds the old name to `host_aliases`; afterwards the
parts that hold the host in memory are told. History is never rewritten: the query layer widens a
`host` equality to every name the host had and reports the series under its current name. The host
page gets **Rename**, a dialog fed by `GET /hosts/{name}/rename-preview`.

## Constitution Check

| Principle | How this plan meets it |
|---|---|
| III. API first | The existing `PATCH /hosts/{name}`; one read-only route for the preview |
| V. Light | One small table; the TSDB is not touched; the alias map lives in memory |
| VII. Calm interface | The shared `Confirm` dialog; no colour, no confirmation phrase |
| VIII. Written first | This spec, plan and tasks; the contract in `contracts/rest-api.yaml` |
| IX. Global | en and pt-BR in both catalogs; the guide in both languages |

## Decisions

- **Alias over rewriting** (spec, Assumptions). `internal/hostalias` keeps the map (old name to
  current, current to all names); `internal/query/aliased.go` wraps the storage: a selector with a
  `host` equality is widened to a regexp of all names, series are relabelled to the current name and
  the ones of two names chained into one. A selector with no host matcher is passed through.
- **One transaction, then memory.** `internal/hostrename` reads what would move (preview) and
  writes it (rename) in one SQL transaction; `inventory/rename.go` holds the row updates. After the
  commit `api/hostrename.go` tells the incident engine (`HostRenamed`), the agent service (CA
  registry re-read, contact and stream moved), the maintenance windows, the alias map, and applies
  the configuration for the scheduler.
- **The certificate keeps its common name** (FR-006). The agent CA still binds a certificate to a
  host by its serial; the common name may now be the host's name or one of its own old names, read
  from `host_aliases` of enrolled hosts. Old names are reserved, so no other host can claim one.
- **Threshold incidents by first name.** The evaluator hashes the host's first name into the
  object key so open threshold incidents continue across a rename.
- **Reader-owned hosts refused** with 409 `host_owned` (`inventory.OwnedError`): their name follows
  the source.

## Files

- `internal/db/migrations/0019_host_aliases.sql` (new)
- `internal/hostalias/` (new), `internal/hostrename/` (new), `internal/inventory/rename.go` (new)
- `internal/inventory/inventory.go`, `proxmox.go`, `coolify.go` (old names reserved, `OwnedError`)
- `internal/query/aliased.go` (new), `cmd/epiak/main.go` (wiring)
- `internal/agentca/agentca.go`, `internal/agentsrv/agentsrv.go`, `internal/incident/engine.go`,
  `internal/thresholds/thresholds.go`
- `internal/api/hostrename.go` (new), `internal/api/api.go`, `internal/api/monitoring.go`
- `locales/*.json` (`host_owned`), `web/app/src/locales/*.json` (`hostrename.*`, `audit.action.host.renamed`)
- `web/app/src/routes/HostRename.tsx` (new), `web/app/src/routes/Host.tsx`
- `docs/guide/ui.md`, `docs/guide/pt-BR/ui.md`
