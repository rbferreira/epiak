# Implementation Plan: Network Discovery, Part 1

**Branch**: `discovery-1` | **Date**: 2026-11-15 | **Spec**: [spec.md](spec.md)

## Summary

A new package `internal/discovery` holds the ranges, the settings, the found devices (migration
`0033_discovery.sql`), the scanner (a pacer, a `Network` interface with the real implementation and
a fake one for tests) and the `Manager` (queue, schedule, expiry). The API exposes it under
`/discovery`, configio carries ranges and settings, and two screens use it.

## Constitution Check

| Principle | How this plan meets it |
|---|---|
| III. API first | Routes under `/discovery` and `/settings/discovery`, contract in `contracts/`, a screen for every write |
| V. Light | Standard library only; goroutines are bounded; the pace is the limit |
| VI. Secure by default | Opt-in, administrators only, audited, rate-limited, no privilege |
| VIII. Written first | This spec, plan and tasks |
| IX. Global | Texts in en and pt-BR |

## Decisions

- **Pacer** (`pacer.go`): one shared reservation clock; `reserve(now)` returns the wait for the next
  slot, slots are `1/rate` apart, so any `rate+1` consecutive probes span at least a second no matter how
  many workers. Tested against a fake network and a fake clock.
- **`Network` interface** (`ping`, `connect`, `names`, `neighbors`): the real one uses
  `probe.New` (ping), `net.Dialer`, `net.Resolver` and `/proc/net/arp` (Linux build tag; empty elsewhere).
- **Manager**: `Enqueue` / `Tick(now)` (schedule) / `RunNext(ctx)` are synchronous so tests drive them;
  `Run(ctx)` is the loop for `cmd/epiak`. State in memory; last result per range in the table.
- **Hosts from devices** call `inventory.Store.CreateHostTx` and `CreateCheckTx` in one transaction per device;
  `discovery_devices.host_id` references `hosts(id)` with `ON DELETE SET NULL`.
- **Settings** are their own one-row table with a version (ETag), not the `settings` package.
- **configio**: `discovery:` with `pace`, `ports`, `extra_ports` and `ranges` keyed by name.

## Files

- `internal/db/migrations/0033_discovery.sql`
- `internal/discovery/` (new: `ranges.go`, `ports.go`, `pacer.go`, `scan.go`, `network.go`, `arp_linux.go`,
  `arp_other.go`, `store.go`, `manager.go`, `adopt.go`, tests)
- `internal/api/discovery.go` (new), `api.go`, `internal/configio/discovery.go` (new), `configio.go`
- `cmd/epiak/main.go` (wiring and loop)
- `locales/*.json`; `web/app/src/routes/settings/Discovery.tsx`, `routes/Found.tsx`, `discovery-data.ts` (new);
  `App.tsx`, `sections.ts`, `screens.json`, UI catalogs
- `docs/guide/discovery.md` and `pt-BR/`, `docs/backlog.md`
