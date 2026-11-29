# Implementation Plan: Monitoring Packages

**Branch**: `005-monitoring-packages` | **Date**: 2026-10-17 | **Spec**: [spec.md](spec.md)

**Input**: Feature specification from `/specs/005-monitoring-packages/spec.md`

## Summary

Replace the fixed sets of specs 002 to 004 with packages: YAML files embedded in the server that
name the collectors an agent runs, the series kept, the charts of a host and the thresholds with
their defaults. Two ship: `linux`, for a host's own agent or node_exporter, chosen automatically
with an administrator's override; and `proxmox`, brought by a Proxmox VE cluster that Epiak reads
itself with a read-only token, turning nodes and guests into hosts whose dependencies follow
migrations. Thresholds become adjustable per host. The agent applies its package from the server
without a restart and drops what the package does not keep. The benchmark measures the packages'
real series. Implementation choices are in [research.md](research.md).

## Technical Context

**Language/Version**: Go 1.27, `CGO_ENABLED=0` (ADR-0002); TypeScript as spec 004.

**Primary Dependencies**: no new Go dependency: YAML is already read by `configio`
(`go.yaml.in/yaml/v3`); the Proxmox reader uses `net/http`. UI as spec 004.

**Storage**: SQLite migration `0005_packages.sql`: host package columns, `threshold_overrides`,
`proxmox_clusters` ([data-model.md](data-model.md)). The TSDB gains the `pve_*` series.

**Testing**: `go test -race`: package files (rules compile, PromQL parses, the lab VM's recorded
series give about 90), the agent's keep filter and package swap, per-host threshold evaluation,
the Proxmox reader against a recorded fake of the lab's API (resources, migration, removal, API
down), adoption of existing hosts. Playwright: the host page's charts from the package, adding a
cluster. On the lab: the real cluster read-only, a migration, the Pi benchmark.

**Target Platform**: as before; Proxmox VE 8 and 9.

**Project Type**: the same Go module and `web/app/`.

**Performance Goals**: ADR-0011 unchanged with the packages' real series (FR-012); a migration
moves its dependency within one read (60 s, SC-004); a host fully monitored within 2 minutes of the
install (SC-001).

**Constraints**: the agent stays under node_exporter's memory and binary size (ADR-0008); the
Proxmox token is read-only and checked as such when added; no exporter or extra service to run.

**Scale/Scope**: 500 hosts at the standard profile; one simulated cluster of 10 nodes and 200
guests in the benchmark; the lab's real cluster (3 nodes, 24 guests, 7 pools).

## Constitution Check

| Principle | Check | Result |
|---|---|---|
| I. Middle Way | Ready packages that work on install; no rule language for users; free PromQL thresholds stay on the backlog | Pass |
| II. Lightweight, Measured | About 90 series per Linux host instead of 349 (research R3); one API request a minute per cluster; the benchmark measures the real packages (R12) | Pass |
| III. API-First, Everything in the UI | Every change in [rest-api.yaml](contracts/rest-api.yaml). The UI gets the host's package and charts, the package choice with its cost, and adding a cluster. **Per-host threshold values have no screen yet**: spec 006 (its User Story 2) builds the threshold screens; see Complexity Tracking | Justified |
| IV. Compatible | node_exporter's names kept; Proxmox series under the community exporter's names, so existing dashboards work; agent package changes keep remote-write | Pass |
| V. Simple Outside | No choice needed for a Linux host; a cluster is one form with a token; Epiak suggests adding the cluster when it sees a Proxmox node | Pass |
| VI. Secure by Default | Read-only token, refused if it can write (R9's test); sealed; pinned TLS fingerprint; the agent still runs no command it is sent; packages ship in the binary, not from the network | Pass |
| VII. One Problem, One Notification | Guests depend on their node, and the dependency follows migrations; a dead API is one incident on the reader, not one per guest | Pass |

Re-checked after the design: no change.

## Project Structure

### Documentation (this feature)

```text
specs/005-monitoring-packages/
├── plan.md
├── research.md
├── data-model.md
├── quickstart.md
├── contracts/
│   ├── rest-api.yaml
│   ├── package-format.md
│   └── agent-protocol.md
└── tasks.md
```

### Source Code

```text
internal/packages/            # new: load, validate and serve the packages
├── defs/linux.yaml
├── defs/proxmox.yaml
├── packages.go               # Package, Keep, Chart; Load from the embedded files
├── assign.go                 # automatic choice from a host's sources (R6)
└── testdata/lab-vm.prom      # the lab VM's full series, for the count test
internal/proxmox/             # new: one reader per cluster (R9, R10)
├── client.go                 # API token, pinned TLS, the three requests
├── reader.go                 # every interval: series to the TSDB, hosts to the inventory
├── store.go                  # proxmox_clusters
└── testdata/                 # the lab cluster's answers, recorded and scrubbed
internal/thresholds/          # per-host overrides; evaluation by package (R7)
internal/inventory/           # host package columns, adoption, proxmox_parent
internal/agentsrv/            # sends `package`, reads `services` (agent-protocol.md)
internal/agent/collect/       # keep filter, collector set swap (R4)
internal/agentproto/          # the new request and fields
internal/collect/             # a target's filter gains its host's package rules (R5)
internal/api/                 # /packages, package-preview, overrides, /proxmox/clusters
internal/configio/            # export and import (R13)
internal/db/migrations/0005_packages.sql
web/app/src/routes/Host.tsx   # charts from the package; package and who chose it; the choice
web/app/src/routes/NewCluster.tsx  # add a Proxmox VE cluster
bench/agentsim/, bench/internal/synth/  # the Linux package's series; a simulated cluster (R12)
```

**Structure Decision**: two new server packages (`packages`, `proxmox`), the rest as changes to
the packages of specs 002 to 004; no new npm dependency.

## Complexity Tracking

| Violation | Why Needed | Simpler Alternative Rejected Because |
|---|---|---|
| Per-host threshold values are API-only in this spec | Spec 006 builds every configuration screen with one set of form components, threshold editing included (its User Story 2) | A one-off threshold screen here would be replaced by 006's, and would be the only form not built on them |
