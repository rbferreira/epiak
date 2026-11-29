# Implementation Plan: Temperature

**Branch**: `013-temperature` | **Date**: 2026-11-13 | **Spec**: [spec.md](spec.md)

## Summary

The data already arrives. This adds the container rule at the agent, a chart and two thresholds in
the Linux package, the parent chain on the host API, and the number on the host page.

## Design

- **Agent** (`internal/agent/collect`): `Collector.sealed` is set from `inContainer` at start;
  `Gather` drops families named `node_hwmon_*` when set. No protocol or package-format change.
- **Package** (`internal/packages/defs/linux.yaml`, version 3): chart `temperature` (unit
  `celsius`, added to `packages.Units`; the UI's `format` and `cause`'s `formatValue` know it) and
  thresholds `temperature_high` and `temperature_critical` on
  `max by (host) (node_hwmon_temp_celsius > 0 < 150)`. The chart joins the same filter to
  `node_hwmon_chip_names` for the chip's name. A test evaluates them over real series with the
  query engine (garbage, no sensors, several chips).
- **Chain** (`internal/inventory/hosting.go`): `Store.HostedOn` loads `name, proxmox_parent` and
  `hostingChain` walks it. `GET /hosts/{name}` adds `hosted_on`; the list does not.
- **UI** (`web/app/src/routes/host-temperature.ts`, `Host.tsx`): one instant query over
  `[host, ...hosted_on]`; `pickReading` takes the first machine with a valid reading and, in it,
  the CPU chip's else the hottest. A fact row renders it, absent when none.
- **Notifications and names**: both thresholds in `locales/` and the UI catalogs.

## Constitution Check

| Principle | How this plan meets it |
|---|---|
| II. Light | Fewer series (containers send none); one instant query per host page |
| III. API first | `hosted_on` on the host; sensors through the public query API |
| VI. Secure | Read-only; no new route, write or screen |
| VIII. Written first | This spec, plan and tasks before the code |
| IX. Global | Both catalogs and both guides |

No migration; `screens.json` unchanged.
