# Feature Specification: A demo that shows what makes Epiak different

**Feature Branch**: `demo-showcase`

**Created**: 2026-11-29

**Status**: In progress

**Input**: An agent took the README's screenshots from `epiak demo` and found the generated
homelab could not show most of what sets Epiak apart: guests under a Proxmox node, Coolify
applications, a Found list with something to adopt, a probable cause, "last time, this fixed it",
a draft waiting for review, a forecast, a silent agent, a published status page, the speed of the
internet link against its plan.

**Decisions this spec builds on**: spec 041 (the demo), spec 005 and spec 012 (the readers), spec
065 to 068 and 077 (discovery, the Found list and the map), spec 009 and ADR-0015 (knowledge),
spec 010 (probable cause), spec 056 (forecast), spec 055 (status pages), spec 075 (speed check),
spec 076 (health score), spec 043 (events on charts). No ADR, no migration, no new dependency.

## The rule of this spec

**The demo seeds data; the product produces the screens.** Inventory goes through the stores the
real readers use (`SyncProxmox`, `SyncCoolify`, discovery's `Upsert`), series through the
packages' own series builders, and every derived thing (the probable cause, the forecast, the
health score, the drafts, "last time") is produced by the real engine over generated data, not
written by hand. No product screen learns about the demo, and no screen is faked. Where the
engine needs a condition (a metric out of its seven-day range before an incident opens), the
scenario produces that condition.

## What a visitor sees in the first five minutes

Each story names the route and what must be on it. "At start" means within a minute of the
"Log in" line, with `--months 1`.

### US1: A cluster with guests (P1)

- `/hosts`: the list is grouped by where things run: a cluster of two Proxmox nodes with their
  guests under each, a Coolify instance with its server and three applications, and the hosts
  that run on their own (the NAS, the gateway, the offsite VPS, the Windows machine, a sensor).
- A guest's page shows "runs on" its node, the hypervisor charts (CPU, memory, disk, state) next
  to the host charts, and "Host temperature: <node> · N °C" taken from the node.
- A Coolify application's page shows its state and the server it runs on.
- All of them show a state at start, never "no data yet" (US9).

### US2: Discovery with something to do (P1)

- `/discovery` (Found): the gateway and the monitored machines, marked as hosts, and devices not
  monitored yet: two access points, a printer, a phone and two unidentified devices, one of them
  new. Each unmonitored device shows its type guess and the suggestion (monitor it, with the
  check proposed from its open ports); the new one is highlighted.
- `/network-map`: every shape of the legend is drawn (router and access points as diamonds,
  machines as squares, guests and applications as circles, the printer as a triangle, unknown
  devices as hexagons, unmonitored ones dashed); the open incident is the only coloured node.

### US3: Incidents with a cause and a memory (P1)

- The incident open at start (`git1/http`) shows a **probable cause** found by the rules, with at
  least a change made shortly before and a metric out of its seven-day range on the same host.
- It shows **"last time, this fixed it"**: earlier resolved incidents on the same check, and the
  resolution that was written for them.
- A resolved incident from the past has a probable cause too.
- An incident the hypervisor's outage caused is **one incident** with its impacted guests and
  their checks listed under it: one outage, one message.
- One incident is **unstable** (flapping), with the changes counted.

### US4: Knowledge with a queue to review (P1)

- `/knowledge`: confirmed entries of every type (post-mortem, runbook, known issue, resolution)
  and a **To review** queue with at least one draft written by the drafter from a resolved
  incident, grouped on its object.

### US5: Charts that say what happened (P1)

- A host's CPU and memory charts have marks drawn on them: incidents opening and resolving, the
  maintenance window, a configuration change.
- A disk is filling: `/forecasts` (and the panel) lists "disk full in about N days" for one host,
  with its fit, produced by the forecast over the generated series.

### US6: Maintenance, health, agents (P1)

- `/maintenance` has a window running now, one planned and several ended.
- `/health` (health score) is below 100 for the network and shows the arithmetic: a host with an
  open incident, a host slower than its usual, a host running hot.
- `/settings/agents` lists an agent that is behind and silent, first, with its reasons.

### US7: Published views (P2)

- `/settings/status-pages` has a published page, open at `/status`, with the services a customer
  would care about and their state.
- `/settings/panels` has a claimed panel with charts and alerts.

### US8: The internet link against its plan (P2)

- A standalone **Internet speed** check: download and upload against a 500/100 Mbit/s plan, a
  chart with weeks of measurements, most near the plan, one evening below it ("below plan"), the
  current one passing.

### US9: A start that does not look broken (P1)

- Every host and check has a state within about 40 seconds of the "Log in" line (measured: all
  but the speed check in 35 s; the 150 s a visitor once saw did not reproduce): each check runs
  for the first time at an offset inside its own interval. The speed check is the exception by its
  own spec (075, story 4.1): it runs within five minutes, and until then shows its history and
  "no data yet".
- Startup time and memory are not worse than before this spec, measured on the lab with
  `epiak demo --months 1` and `--months 3`.

## Requirements

- **FR-001** The scenario is a homelab of 18 hosts: a two-node Proxmox cluster (`homelab`) with six
  guests, one of which (`docker1`) is also the server of a Coolify instance (`apps`) with three
  applications; a NAS; a gateway; an offsite VPS; a Windows machine; a sensor. Addresses are
  192.0.2.0/24, 198.51.100.0/24 or 203.0.113.0/24, names `example.test` or `example.com`.
- **FR-002** Same moment and span give the same history (the existing determinism test stays and
  covers the new parts).
- **FR-003** The Proxmox cluster and the Coolify instance are stored as the settings screens store
  them (enabled, with a placeholder token, at a documentation address). Their members enter the
  inventory through `SyncProxmox` and `SyncCoolify`, the series are made by `Snapshot.Series`, and
  while the demo runs the same sync functions the real readers call keep them in step
  (`Demo.RunReaders`, wired in `cmd/epiak/main.go`). The readers' HTTP clients are never started in a
  demo: nothing contacts an address. Their settings screens therefore show a reader that has not read.
- **FR-004** Discovery: one registered range with a last scan, its devices stored by `Upsert`,
  edited like a person would only where the product lets a person edit (name, type); no vendor is
  invented, because the registry is not part of the binary.
- **FR-005** The probable causes of the seeded incidents are found by `cause.Finder` over the
  generated database and series and stored by `cause.Store`; the drafts by the running server's
  `knowledge.Drafter`, whose cursor the seed places before the last resolved incidents.
- **FR-006** The forecast host's disk is filled so that the forecast engine, not the scenario,
  yields a crossing of its threshold within the horizon.
- **FR-007** Live samples of the new hosts (the hypervisor's, Coolify's, the Windows machine's)
  keep arriving like the existing ones, and the seeded flapping keeps flapping while the demo runs.
- **FR-008** `docs/guide/demo.md` and `docs/guide/demo.pt-BR.md` have a "What to look at" tour.

## Success criteria

- **SC-001** Each differentiator of the stories is asserted in `internal/demo` tests: guests under
  a node, a found device, an incident with a probable cause, an entry with "last time", a draft, an
  event on a chart, a maintenance window, a forecast, a silent agent, a status page, a speed check
  series.
- **SC-002** Screenshots of each story, taken on the lab from the running demo, show what the
  story promises.
- **SC-003** `--months 1` and `--months 3`: time to the "Log in" line and peak memory no worse than
  before (within measurement noise of the shared lab).
- **SC-004** The binary is within the Makefile's size limit.

## Out of scope

- Running the real readers against a fake Proxmox or Coolify HTTP server: it would need TLS, a
  pinned fingerprint and half a hundred endpoints for no screen that the sync does not already
  produce.
- A vendor registry in the binary (discovery identifies by name and ports only).
- Notifications, the AI features, plugins and remote write: they need a channel, a key or a
  module, and a demo has none.

## Tasks

- [x] T001 This spec.
- [x] T002 Scenario: hosts, Proxmox and Coolify members, the Windows machine, forecast host,
  maintenance now, flapping now, speed check, earlier incidents on the open check.
- [x] T003 Seed: clusters and sync, discovery, causes, "last time", drafts' cursor, status page,
  agent, audit entries; readers' feed while running.
- [x] T004 Generators: the hypervisor's, Coolify's and Windows series; speed series; events.
- [x] T005 Tests in `internal/demo`.
- [x] T006 Docs: the tour, in English and Portuguese.
- [ ] T007 Lab: tests, vet, lint, headers; measurements; screenshots per story.
