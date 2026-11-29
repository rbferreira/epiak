# Implementation Plan: Disable a Host

**Branch**: `020-host-disable` | **Date**: 2026-11-13 | **Spec**: [spec.md](spec.md)

## Summary

Two columns on `hosts`, one place that decides what is monitored (the engine), and the screens that
set them. The engine learns that a node can be *disabled* and that a node belongs to a host;
everything else (scheduler, readers, bulk, file, UI) feeds it or reads it.

## Technical Context

- **Storage** (ADR-0007): migration `0015_host_disable.sql` adds `hosts.disabled` and
  `hosts.stopped_normal`, `INTEGER NOT NULL DEFAULT 0`. `Host` carries both; `UpdateHostTx` writes
  them (PATCH loads the host first, so an unrelated change keeps them); the readers' own `UPDATE`s
  never touch them.
- **Engine** (`internal/incident`): `inventory.Node` gains `Host` (the host an object belongs to)
  and `Disabled` (set on the host's own node). `Reload` derives the disabled hosts from the nodes;
  a node is disabled when it is the host's node or `Host` names a disabled host. A disabled node
  ignores reports, has no state and shows as `disabled`; at `Reload` its open incident closes as
  `disabled` and what it was impacted by is released. Threshold series (added with `Ensure`) carry
  `Host` too, so they follow without the evaluator knowing. `DisabledBy(host, by)` hands the engine
  the name for the timeline line; the API calls it just before the change is applied.
  A `Muter` (optional, like `Maintenance`) turns a failing report into a passing one, for the
  object and its descendants: it serves `stopped_normal`.
- **Scheduler**: `Store.Enabled` skips the checks of a disabled host.
- **Producers of nodes** (`cmd/epiak/monitoring.go`, `agentsrv`): targets with a host, agent
  liveness and threshold series set `Host`.
- **Readers**: `ProxmoxChanges`/`CoolifyChanges` carry `StoppedOK` by member; `cmd/epiak` reports
  passing for a `stopped_normal` host, and puts the stopped guests of such hosts in `pveStopped`
  (maintenance for display) and its mute set.
- **API**: `PATCH /hosts/{name}` gains `disabled` and `stopped_normal`; audit detail; `bulk`
  disable/enable on a host sets the flag; overview counts `disabled`. No new route, so
  `screens.json` does not change.
- **Configuration file**: `FileHost.disabled`, `FileHost.stopped_normal`.
- **UI**: header action and toggle on the host page, `disabled` in `StateBadge`, the Hosts counter,
  the overview, the removal dialog for reader hosts, the bulk dialog's text.

## Constitution Check

| Principle | How this plan meets it |
|---|---|
| II. Light | Two integer columns; no new loop, request or dependency |
| III. API first | One field on the host API; the screen uses it; the file carries it |
| V. Simple outside | Off by default; one button where people look for it |
| VI. Secure | Same permission as editing a host; audited with the actor |
| VII. Calm alerts | A disabled or stopped-on-purpose host raises nothing |
| VIII. Written first | This spec, plan and tasks before the code |
| IX. Global | Texts in English and Brazilian Portuguese; guide in both |

## Decisions

- **The engine decides, not each producer.** Hosts, checks, agents, targets, thresholds and
  readers all end in `Engine.Report`; one rule there cannot be forgotten by the next producer.
- **A disabled host keeps its node** so dependents keep their parents and the graph is unchanged.
- **Bulk sets the flag, not the checks**: one meaning for "disable a host". Checks a person
  disabled one by one stay disabled; Enable on the host does not touch them.
- **`stopped_normal` is a mute, not a state**: failures from a stopped guest are read as passing.
  Maintenance alone would open silent incidents on every stop.

## Project Structure

```text
internal/db/migrations/0015_host_disable.sql
internal/inventory/{inventory,nodes,checks,proxmox,coolify}.go   # flags, nodes, scheduler filter, readers
internal/incident/engine.go                                      # disabled nodes, mute, DisabledBy
internal/agentsrv/liveness.go                                    # Host on the agent node
cmd/epiak/{monitoring,proxmox,coolify,main}.go                   # nodes, reader reports, mute
internal/api/{monitoring,bulk,live}.go                           # PATCH, bulk, counts
internal/configio/monitoring.go                                  # file
web/app/src/routes/{Host,HostForm,Hosts,Overview}.tsx, hosts-data.ts, overview-data.ts
web/app/src/components/Status.tsx, forms/BulkBar.tsx, locales/{en,pt-BR}.json
docs/guide/{ui,incidents,checks}.md and pt-BR, docs/backlog.md
```
