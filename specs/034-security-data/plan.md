# Implementation Plan: Security of Stored and Reported Data

**Branch**: `sec-data` | **Date**: 2026-11-14 | **Spec**: [spec.md](spec.md)

## Summary

A small package, `internal/untrusted`, fences host-sourced text; the bundle's Markdown form, the
model prompts' fixed instructions and the MCP server (instructions and JSON results) use it. The
daily history job also prunes the agent tables, and removing a host deletes its agent rows in the
same transaction. The three URL-bearing views redact credentials, carry a flag, the edit screens
warn, and startup logs one warning per object.

## Constitution Check

| Principle | How this plan meets it |
|---|---|
| III. API first | The flag is a field of the existing reads; no new route |
| VI. Secrets never shown | Credentials leave every read and the export; logs name the object only |
| VIII. Written first | This spec, plan and tasks before the code |
| IX. Global | Warnings in English and Brazilian Portuguese; guides in both |

## Decisions

- **Fence the text, keep the data.** The JSON shapes stay; only the Markdown form and the MCP
  output text carry fences, so no client of the REST API changes.
- **Break markers, do not escape.** `<<<host-data` becomes `<<‹host-data` and `host-data>>>`
  becomes `host-data›>>`: readable, and no sequence of characters can close the fence.
- **Reuse the daily job.** `agentsrv.PruneHistory` is called where `incident.Prune` is, with the
  same retention; no new goroutine.
- **Flag, never clear.** A migration that stripped the credentials would silently break a working
  notification; the administrator is told and decides.

## Files

`internal/untrusted/`, `internal/knowledge/bundle.go`, `internal/ai/prompts.go`,
`internal/mcp/{server,fence}.go`, `internal/agentsrv/prune.go`, `internal/inventory/inventory.go`,
`internal/secrets/redact.go`, `internal/api/{notifications,proxmox,coolify}.go`,
`internal/configio/`, `cmd/epiak/{main,credentials}.go`, `web/app/src/routes/settings/`
(`Channel`, `Clusters`, `Coolify`), `web/app/src/locales/`, the three `contracts/rest-api.yaml`
that define the objects, `docs/guide/` and `docs/guide/pt-BR/`.
