# Feature Specification: Demo Mode

**Feature Branch**: `demo-mode`

**Created**: 2026-11-14

**Status**: Implemented

**Input**: GitHub issue #111. A person who wants to see Epiak before installing it, or the README
that needs screenshots, has only an empty server with nothing to show for days.

**Decisions this spec builds on**: ADR-0003 (resolution by age), ADR-0004 and ADR-0010 (only the
store and the query layer touch the Prometheus library; rollups), spec 002 (checks, incidents,
the state series availability reads), spec 018 (status). No new ADR, no migration: a demo is a fresh
data directory with the normal schema.

## User Stories

### User Story 1 - One command (P1)

`epiak demo [--data-dir DIR] [--listen ADDR] [--months N]` generates a homelab and its history,
prints the address and a generated administrator password once, and runs the ordinary server on it.
Without `--data-dir` the data lives in a temporary directory removed on exit.

### User Story 2 - A history that looks real (P1)

About a dozen hosts (a Proxmox VE node with guests modelled as hosts, a NAS, a router, services)
with HTTP, TCP, ping, DNS and certificate checks, dependencies, colored labels, a panel, knowledge
entries, past maintenance windows, and incidents (short flaps, a long outage, one open now). Metrics
with daily and weekly seasons, a disk that fills, network and temperature, and the state series
consistent with the incidents, so availability matches what the timeline shows.

### User Story 3 - It is a demo, and says so (P1)

No address of the scenario is ever contacted; samples keep arriving so charts move; every screen
carries one line saying the data is generated.

## Requirements

- **FR-001** `epiak demo` is a subcommand; normal startup is unchanged.
- **FR-002** Only reserved names and addresses (`example.com`, `.test`, 192.0.2.0/24,
  198.51.100.0/24, 203.0.113.0/24).
- **FR-003** History written at the spacing data has at each age (a sample a minute for the last
  three days, every five minutes before), then rolled up by the store's own rollups.
- **FR-004** Deterministic: a fixed seed gives the same data for the same moment.
- **FR-005** The scheduler's prober answers from the scenario; the agent download is skipped.
- **FR-006** Live samples keep being written while the demo runs.
- **FR-007** `GET /status` says `demo: true`; the UI shows a line on every screen (en, pt-BR).
- **FR-008** `--months` from 1 to 12, default 3; plain HTTP, meant for a loopback address.

## Assumptions

- **Generated in the store, not through a fake scraper.** Writing months through the scrape path
  would take as long as the months; the generator appends to the store directly and the store rolls
  up as it does for real data.
- **The history is settled before the rollups.** The store gets `Settle` (a synchronous head
  compaction): left to the background compactor, a fresh long history raced the first rollup, some
  windows were built empty and their raw blocks then deleted as covered. A running server never
  meets this: it rolls up data two weeks old, long compacted.
- **No forced password change** in a demo; the password is generated and printed once.
- **Three months by default**: about a minute and a half and 230 MB on the lab machine.
