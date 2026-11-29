# Implementation Plan: Windows Package

**Branch**: `022-windows` | **Date**: 2026-11-13 | **Spec**: [spec.md](spec.md)

## Summary

A package file, a third argument to the automatic choice, a relaxed chart-id check, the overview's
queries extended with `or`, a wording change on the host page, and guides. No migration, no new
route (the package list and `PATCH /hosts` take any shipped host package already).

## Technical Context

- **Package**: `internal/packages/defs/windows.yaml`, embedded with the others. Metric names from
  windows_exporter's collector documentation (cpu, memory, logical_disk, net, service, system, os), default port 9182.
- **Automatic choice**: `packages.Auto(hasAgent, hasNodeSeries, hasWindowsSeries)`;
  `assignPackages` in `cmd/epiak/packages.go` runs a second `count by (host)` over
  `windows_system_boot_time_timestamp`. That series is in the keep rules, or the choice
  would flip once the filter applied.
- **Chart ids**: `packages.load` rejected an id used by two packages because a host page shows
  several packages' charts. Two host packages never meet on one host, so the check skips that pair.
- **Overview**: `web/app/src/routes/host-metrics.ts` and `host-temperature.ts` were hard-coded to
  node_exporter; each query gains an `or` over the Windows names, with the same output labels
  (`host`, `mountpoint` from `volume`). Unit-tested for the names.
- **Wording**: `host-package.ts` (`noPackageKind`), used by `Host.tsx` and `PackageChoice.tsx`.
- **Docs**: `docs/guide/windows.md` and `pt-BR/windows.md`; `docs/guide/packages.md` lists the
  package; backlog.

## Constitution Check

| Principle | How this plan meets it |
|---|---|
| II. Light | About 80 series for a Windows server instead of about 4,000 (ADR-0011) |
| III. API first | No new route; the existing host and package APIs carry it |
| V. Simple outside | The package is chosen by itself from the exporter's series |
| VIII. Written first | This spec, plan and tasks before the code |
| IX. Global | New strings in both catalogs; guide in both languages |

## Verification

Go tests over a scrape body (`testdata/windows-exporter.prom`, invented values): the keep rules,
the charts' PromQL through the query engine, thresholds firing and quiet. Vitest for the queries'
names and the wording. Names checked against a real scrape of windows_exporter 0.32.1.
