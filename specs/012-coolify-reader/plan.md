# Implementation Plan: Coolify Reader

**Branch**: `012-coolify-reader` | **Date**: 2026-11-13 | **Spec**: [spec.md](spec.md)

## Summary

Mirror spec 005's Proxmox VE reader, seam for seam, for Coolify: a client that only GETs, a
snapshot, series, a store with a sealed token, a manager of one reader per instance, an inventory
sync that adopts servers and creates resources, a package, a simulator, API, screen, export and
guide.

## Technical Context

- **Go, SQLite (ADR-0007)**. Migration `0013_coolify.sql`: `coolify_instances` (as
  `proxmox_clusters`) and the `hosts` columns `coolify_instance_id`, `coolify_id`,
  `coolify_created`, `coolify_parent`, `coolify_ran`, with a unique index on
  (`coolify_instance_id`, `coolify_id`).
- **Mirror map**

  | Proxmox | Coolify |
  |---|---|
  | `internal/proxmox` (client, read, series, store, reader) | `internal/coolify` (same files) |
  | `inventory/proxmox.go` `SyncProxmox`, `PreviewProxmox`, `ProxmoxHosts` | `inventory/coolify.go` |
  | `api/proxmox.go`, `/proxmox/clusters` | `api/coolify.go`, `/coolify/instances` |
  | `configio/clusters.go`, `proxmox_clusters:` | `configio/coolify.go`, `coolify_instances:` |
  | `cmd/epiak/proxmox.go` (`proxmoxSync`, hosts map) | `cmd/epiak/coolify.go` |
  | `packages/defs/proxmox.yaml`, source `proxmox` | `defs/coolify.yaml`, source `coolify` |
  | `bench/pvesim` | `bench/coolifysim` (`sim` library + command) |
  | Settings > Clusters, `NewCluster.tsx` | Settings > Coolify, `NewCoolify.tsx` |

- **Endpoints read** (all GET, `Authorization: Bearer <token>`): `/api/v1/version` (plain text),
  `/api/v1/servers`, `/api/v1/resources`. Real shapes were captured read-only from Coolify 4.7.5:
  resources carry `type` (`application`, `service`, `standalone-<engine>`), `uuid`, `name`,
  `status`, `last_online_at`; applications and databases carry the server under
  `destination.server`, services under `server`; a server has `uuid`, `name`, `ip`,
  `is_coolify_host`, `unreachable_count`, `settings.is_reachable`, `settings.is_usable`,
  `settings.force_disabled` (the OpenAPI also has them at the top level; both are read).
- **Streaming decode** of the two list endpoints, entry by entry, into small structs with flexible
  types; unknown fields are skipped by the decoder, never copied.

## Data model: series

All carry `coolify=<instance>`; members also `host=<host>` when known and `id`.

| Series | Value | Labels besides |
|---|---|---|
| `coolify_up` | 1 up, 0 down | `id` (server or resource) |
| `coolify_server_info` | 1 | `id`, `name`, `ip` |
| `coolify_resource_info` | 1 | `id`, `name`, `type`, `server`, `state`, `health` |
| `coolify_server_resources` | resources on the server | `id` |
| `coolify_resources` | resources in a state | `type`, `state` |
| `coolify_version_info` | 1 | `version` |

## Constitution Check

| Principle | How this plan meets it |
|---|---|
| II. Light | Three requests per read; entries decoded as a stream |
| III. API first | Every write has a screen (`screens.json`), and the file round-trips |
| IV. Open | Series named `coolify_*`, plain labels |
| VI. Secure | Read-only token, GET only and tested, sealed secret, secret fields never decoded |
| VIII. Written first | This spec, plan and tasks before the code |
| IX. Global | Both catalogs and both guides |

## Decisions

- **Hosts for resources.** The incident engine, dependencies, charts and thresholds all work on
  hosts; a resource that is a host gets all of them for free, as a guest does (spec 005, R10).
- **Servers adopt, resources never.** A resource named like a machine Epiak monitors (an `n8n`
  application on the `n8n` host) is not that machine.
- **`ran` persists** in `hosts.coolify_ran`, as `proxmox_ran` does, so a restart of Epiak does
  not forget what it has seen running.
- **No maintenance set** (Proxmox's `pveStopped`): a resource never seen running reports healthy,
  and nothing depends on a resource.

## Project Structure

```text
internal/coolify/        client.go read.go series.go store.go reader.go + tests
internal/inventory/coolify.go
internal/api/coolify.go
internal/configio/coolify.go
internal/db/migrations/0013_coolify.sql
internal/packages/defs/coolify.yaml
cmd/epiak/coolify.go
bench/coolifysim/        main.go, sim/sim.go
specs/012-coolify-reader/contracts/rest-api.yaml
web/app/src/routes/settings/Coolify.tsx, NewCoolify.tsx
docs/guide/coolify.md, docs/guide/pt-BR/coolify.md
```
