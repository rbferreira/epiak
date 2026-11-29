# Implementation Plan: Host Metrics in View

**Branch**: `host-metrics` | **Date**: 2026-11-14 | **Spec**: [spec.md](spec.md)

## Summary

Charts are data in `internal/packages/defs/*.yaml`; adding them is YAML plus titles. One field
(`group`) lets the host page section them. A second, independent piece, the all-metrics view, is
UI only on top of the existing query API.

## Technical Context

- **Server**: `packages.Chart` gains `Group` (`yaml:"group"`, `json:"group,omitempty"`), validated
  against `packages.Groups`; `HostCharts` copies it. No API route changes; `GET /hosts/{name}`
  already sends `charts`.
- **Packages**: the YAML files list the new charts. Expressions read only kept names; `$window` for
  rates; `clamp(...)` for ratios; `and on (host) (x > 0)` hides swap on a host without it.
- **Tests**: `internal/packages/charts_test.go` parses every expression with the PromQL parser,
  collects the metric names and checks each against the package's keep rules (host packages) or
  the Proxmox reader's names; every chart has titles in the UI catalog; every group has one.
- **UI**: `charts/host.ts` gains `groupCharts` (order, empty sections dropped); `Host.tsx` draws a
  section per group; `routes/host-all-metrics.ts` (pure: family, counting, sorting) and
  `HostMetricsAll.tsx` (query + rows + sparkline). Titles in `en.json` and `pt-BR.json`.
- **Limits**: one `series` request with `match[]={host="x"}`; the answer is counted per name.
  Current value and sparkline come from one instant and one range query per shown row, only for
  metrics with at most 4 series, only for rows in an opened family (lazy).

## Constitution Check

| Principle | How this plan meets it |
|---|---|
| II. Light | No new series, collector or table; the view reads on demand |
| III. API first | Only existing query API routes |
| VIII. Written first | This spec, plan and tasks before the code |
| IX. Global | Both catalogs and both guides |

## Decisions

- Group is a chart field, not a UI table, so a package author places a chart without touching UI.
- Families are the name's prefix up to the second underscore (`node_disk`, `node_network`,
  `windows_logical`), except `epiak_` which is one family.
