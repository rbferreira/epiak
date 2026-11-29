# Feature Specification: The demo shows the screens added since spec 086

**Feature Branch**: `demo-new`

**Created**: 2026-11-29

**Status**: In progress

**Input**: The repository goes public next. `epiak demo` is the first thing a visitor runs, and it
cannot fill the screens built since spec 086: its Containers screen is an empty line, a host's
"Ports and firewall" block has nothing to list, the health list has two rows, a check never shows
more than one vantage.

**Decisions this spec builds on**: spec 086 (the rule: the demo seeds data, the product produces
the screens; stores, not tables), spec 081 (containers), spec 087 (health list, ports and
firewall), spec 092 (checks from several vantages), spec 090 (cited answers, watching the fix).
No ADR, no migration, no new dependency, no change to a screen.

## What a visitor sees

### US1: Containers, with a story (P1)

- `/containers`: 14 containers on two hosts (`docker1`, 12; `git1`, 2): a reverse proxy, two
  databases, the three Coolify applications (linked to their hosts), a Compose project, workers.
  Each view has rows: *Need attention* (an unhealthy container, an expected one that vanished),
  *Running*, *Stopped*, *All*.
- Charts per container (CPU, memory, network) with weeks of history; the host page has a
  Containers section.
- The story: a worker restarted three times last week; another was killed for memory four days
  ago (a mark on the charts, and in the probable cause of that incident, resolved); one exited
  on purpose; one is unhealthy since an hour ago; one expected container vanished, and its
  incident is open.

### US2: Ports and firewall (P1)

- On four hosts a baseline of listening ports; the firewall recognised as active on two
  (`docker1`: ufw, `offsite1`: nftables), a ufw that is installed and off on `web1`.
- On `docker1`, a port that opened hours ago, published by a container, reachable from the
  server and not accepted: *new and reachable*, with its "Port exposed" incident open; one port
  accepted by `admin`; one bound to loopback only.

### US3: A health list with something in it (P1)

- Every host with an agent reports what the agent would: updates pending (some security), reboot
  required on one, swap, boot, clock. `docker1` shows several rows and an item needing attention.

### US4: A check from two vantages (P2)

- `web1/http` runs from the server and from the agent of `offsite1`; the agent's vantage failed
  for nine minutes one night and the server's did not, so nothing opened. `offsite1` shows what
  its vantage file allows.

### US5: A cited answer on a resolved incident (P3, not built)

The demo has no canned answer mechanism, no provider, and none is faked: not built.

### US6: Agents that keep reporting (P1)

- An agent-backed host keeps reporting while the demo runs: no "silent agent" incident opens on a
  host whose data keeps coming. Spec 086's one deliberately silent agent (which the server reports a minute after it starts, by that spec's design: the engine resolves an incident seeded for it at once, so none is seeded) moves from `docker1` to `nas1`.

## Requirements

- **FR-001** Containers enter through `agentsrv.Service.SaveContainers` and `containers.Store.Sync`
  at back-dated instants (a fake clock per report), the first report being the baseline, so rows,
  restarts, events and the expected switch are what the product would have produced. Their series
  (FR-010 of spec 081) are written by the generator, for the last 14 days, and carry on live.
- **FR-002** Listeners and firewall go through `portwatch.Store.SaveListeners` / `SaveFirewall` and
  `SetAccepted`; the events they raise through `agentsrv.Service.RecordEvents`. The watcher's
  connect is answered by the demo (`Demo.Dial`), so nothing leaves the machine.
- **FR-003** The agents are enrolled as spec 086's was; the facts they report are the series of
  spec 087 FR-003 and FR-007, generated, with no rule's window crossed (nothing opens by itself).
- **FR-004** The package thresholds are defined at seed (the same loop the server runs at start)
  so the open incidents the engine would open for the story (Port exposed, an unhealthy container, a vanished one) are
  stored with the keys the engine uses and it carries them on: nothing new opens a few minutes in.
- **FR-005** `web1/http` has vantages `server` and `agent:offsite1`; the per-vantage series are
  written for the history; while running, the demo answers the agent vantage from the scenario.
- **FR-006** Deterministic: same moment and span, same result; tests in `internal/demo`.
- **FR-008** Every check has a state from the first seconds: the scheduler takes a start offset
  (`SetStartOffset`) and the demo gives each check one of a few seconds, instead of one spread over
  its interval. Only the checks the scenario fails (`git1/http`, the flapping `sensor1`) are down.
- **FR-007** Start time no worse than a few seconds over before (measured on the lab).

## Success criteria

- **SC-001** Tests: containers per view; the open incident exists with the engine's key; a series
  exists for a container; the OOM mark and the cause; the ports block has its new port; the health
  facts; the vantage series with a failure only on the agent's side.
- **SC-002** Screenshots of Containers and a host page taken from the running demo.

## Out of scope

A fake Docker or Podman socket; the AI provider (the cited answer and the watch are not built:
the demo has no provider and no canned answers); changes to any screen.

## Tasks

- [x] T001 This spec.
- [x] T002 agentsrv: `SaveContainers`, `Hold` (connected agent) exported; main wires the demo's dial and probe sender.
- [x] T003 Scenario and generators: containers, facts, vantages.
- [x] T004 Seed: agents, containers, ports, firewall, thresholds and their open incidents, causes.
- [x] T005 Live: heartbeat of the demo's agents, container series, answers.
- [x] T006 Tests.
- [x] T007 Docs (both languages) and CHANGELOG.
- [ ] T008 Lab: gate commands, start time before and after, run and look.
- [ ] T009 Screenshots, README and the images table.
