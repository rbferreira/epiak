# Implementation Plan: Demo Mode

**Branch**: `demo-mode` | **Date**: 2026-11-14 | **Spec**: [spec.md](spec.md)

## Summary

A package `internal/demo` builds the scenario, seeds the database and the store, answers probes and
writes live samples; `cmd/epiak/demo.go` is the subcommand, which seeds and then calls the normal
`run` with a `demo` field in its config. Three small seams in `run`: the prober, the agent
download, the live writer; plus `Health.Demo` for the status.

## Constitution Check

| Principle | How this plan meets it |
|---|---|
| I. Robust and light | No demo branches in the core beyond three seams in `run` |
| V. Light | No migration, no dependency |
| VI. Secure by default | Reserved addresses only; no network calls; generated password |
| VII. Calm interface | One muted line, no colour (DESIGN.md) |
| IX. Global | The banner in en and pt-BR; guide in both languages |

## Decisions

- **The store stays the only Prometheus importer.** `store.LabelSet` (an alias of the type
  `store.Labels` returns) lets the generator keep label sets between appends without importing the
  library (depguard rule of ADR-0004).
- **`store.Settle`** compacts the head synchronously before `RollupOnce` (spec Assumptions).
- **Banner from the status query**, cached for the session, in `Layout`.

## Files

- `internal/demo/` (new: `scenario.go`, `seed.go`, `metrics.go`, `live.go`, `demo_test.go`)
- `cmd/epiak/demo.go` (new), `cmd/epiak/main.go`
- `internal/store/store.go` (`LabelSet`, `Settle`), `internal/api/status.go` (`demo`)
- `web/app/src/components/Layout.tsx`, `Layout.module.css`, UI catalogs
- `README.md`, `docs/guide/demo.md`, `docs/guide/pt-BR/demo.md`, `docs/backlog.md`
