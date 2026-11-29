# Implementation Plan: Linux Agent

**Branch**: `003-linux-agent` | **Date**: 2026-10-15 | **Spec**: [spec.md](spec.md)

**Input**: Feature specification from `/specs/003-linux-agent/spec.md`

## Summary

Add `epiak-agent`, a static Linux binary for amd64 and arm64 that collects the Essential host
metrics with the embedded node_exporter collectors, sends them by remote-write over one
outbound mutual-TLS connection to the server's own port, buffers up to 2 hours on disk, runs local
checks and actions defined in root-owned files on the host, and updates itself with a trial run
that cannot leave the host without an agent. On the server: Epiak's agent CA, single-use
enrollment, the agent endpoints, agent registry and liveness in the incident engine, local checks
as checks of type `local`, actions by name with their history, updates in waves, binaries fetched
from the release and verified. Implementation choices are in [research.md](research.md).

## Technical Context

**Language/Version**: Go 1.27, `CGO_ENABLED=0` (ADR-0002)

**Primary Dependencies**: as spec 002, plus `github.com/prometheus/node_exporter/collector`
(agent only, pinned, Apache-2.0), the D-Bus library its tree brings (failed units), the
remote-write protobuf types (`prompb`) and snappy, already in the module's graph through the
Prometheus storage. HTTP/2 from the standard library.

**Storage**: SQLite gains agent CA, enrollment tokens, agents, agent actions, action runs, gaps and
updates, and the `checks` table accepts type `local` ([data-model.md](data-model.md)). The TSDB
out-of-order window grows to 2 h 10 min (research R10).

**Testing**: `go test -race`; an end-to-end test that runs the server and an agent in one process
over real TLS (enrollment, stream, write, buffer replay, actions, refusals, update trial with a
broken binary); enrollment token races; permission rules on a temporary directory tree; a test that
the agent opens no listening socket; collector output on the lab VM, not in a container (ADR-0008).

**Target Platform**: Linux amd64 and arm64, systemd.

**Project Type**: the same Go module; a second command, `cmd/epiak-agent`.

**Performance Goals**: the agent no larger and no heavier than the stock node_exporter (ADR-0011);
500 agents within the server's standard budget (research R15).

**Constraints**: no listening socket on the host; outbound HTTPS only; root in v1 (ADR-0008); the
server binary under 40 MB (ADR-0004), so agent binaries are not embedded (clarified).

**Scale/Scope**: 500 agents per server; a few local checks and actions per host.

## Constitution Check

| Principle | Check | Result |
|---|---|---|
| I. Middle Way | One Linux agent with a fixed collector set; Windows, macOS, arguments and automatic remediation stay on the backlog | Pass |
| II. Lightweight, Measured | Agent measured against the stock node_exporter; 500 simulated agents in the ADR-0011 benchmark; no new service | Pass |
| III. API-First | Every operation in [rest-api.yaml](contracts/rest-api.yaml); the agent's own protocol documented in [agent-protocol.md](contracts/agent-protocol.md) | Pass |
| IV. Compatible | Metrics in remote-write, stored with the same labels a node_exporter scrape would have; agentless monitoring still works | Pass |
| V. Simple Outside | One pasted command; repair by asking for a new command; one documented uninstall line | Pass |
| VI. Secure by Default | No open port; host-generated keys; single-use hashed tokens; serial-checked short certificates; name-only actions checked on the host; root-only files; audit of every run and refusal | Pass |
| VII. One Problem, One Notification | Agent liveness and local checks are children of the host in the existing engine | Pass |
| VIII. Written Before Coded | Spec, clarifications and this plan precede code; the out-of-order change of spec 001's research is recorded here (R10) | Pass |
| IX. Global From Day One | Messages, reasons and the guide in both languages | Pass |

**Post-design re-check:** no violations.

## Project Structure

### Documentation (this feature)

```text
specs/003-linux-agent/
├── plan.md
├── research.md
├── data-model.md
├── quickstart.md
├── contracts/
│   ├── rest-api.yaml
│   └── agent-protocol.md
└── tasks.md
```

### Source Code (new and changed)

```text
cmd/epiak-agent/           # NEW the agent: config, wiring, trial mode
cmd/epiak/                 # + agent CA, agent endpoints, registry, binaries, waves
internal/
├── agentproto/            # NEW wire types shared by both sides (no heavy imports)
├── agent/                 # NEW everything that runs on the host
│   ├── collect/           #   the only importer of node_exporter; Essential set; failed units
│   ├── conn/              #   mTLS client, stream, heartbeat, backoff
│   ├── buffer/            #   on-disk segments, bounds, gap reporting
│   ├── localfiles/        #   actions.d loading, permission rule, inotify
│   ├── runner/            #   local checks and actions: process groups, timeouts, output caps
│   └── update/            #   download, verify, trial run, swap
├── agentca/               # NEW CA, certificates, CSR signing, serial registry
├── agentsrv/              # NEW server side of the protocol: enroll, stream, write, results, liveness
├── agentdist/             # NEW release download, embedded checksums, install script
├── inventory/             # + local checks, agent actions
├── store/                 # + out-of-order window; remote-write ingestion through the appender
├── db/                    # + migration 0003, history tables
├── settings/              # + agent_auto_update
└── api/                   # + routes of the spec 003 contract
bench/agentsim/            # NEW simulated agents
docs/guide/                # + agent.md, actions-and-local-checks.md (en, pt-BR)
```

**Structure Decision**: the server never imports `internal/agent/...`, and the agent never imports
the TSDB, the database or the API: both meet only in `internal/agentproto`. depguard enforces it,
with node_exporter allowed only in `internal/agent/collect`.

## Delivery order

1. `agentproto`, `agentca` (CA, CSR signing, serials), migration 0003, enrollment tokens and the
   install command route.
2. Server endpoints: enroll, stream with hello, heartbeat, write into the TSDB with identity from
   the certificate. Agent: config, enrollment, connection, Essential collectors, remote-write.
   **First usable increment: Story 1** (with binaries placed by hand).
3. Disk buffer and gap reporting; the larger out-of-order window. **Story 2.**
4. Liveness node in the engine. **Story 3.**
5. Local files, permission rule, local checks end to end. **Story 4.**
6. Actions by name, runs, audit. **Story 5.**
7. Binaries from the release, checksums, updates with trial, waves. **Story 6.**
8. Revocation on removal, uninstall line. **Story 7.**
9. `bench/agentsim` and the `standard-agents` profile, the agent against node_exporter, guides in
   both languages, quickstart on the lab VM and the Raspberry Pi.

Code is written and reviewed here, built and tested only on the lab machines.

## Complexity Tracking

No constitution violations to justify.
