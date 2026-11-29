---
description: "Tasks for spec 005, Monitoring Packages"
---

# Tasks: Monitoring Packages

**Input**: Design documents from `/specs/005-monitoring-packages/`

**Prerequisites**: [plan.md](plan.md), [spec.md](spec.md), [research.md](research.md),
[data-model.md](data-model.md), [contracts/](contracts/), [quickstart.md](quickstart.md)

**Tests**: required. Each story's tests come first and must fail before its implementation: Go
tests for the server and the agent, Vitest for UI logic, Playwright for the host page and the
cluster form, and the lab for what only real systems show (a migration, a week without false
alarms).

## Format: `[ID] [P?] [Story] Description`

- **[P]**: can run in parallel (different files, no dependency on an unfinished task)
- **[Story]**: US1 to US4, as in spec.md

**Working rules for every task**: as specs 001 to 004. Build and test only on the lab machines.
SPDX header on every file. Every visible text in both catalogs, translated through a language model. Reserved
example names and addresses only; the recorded Proxmox answers are scrubbed of the lab's names and
addresses before they are committed. The Proxmox token is read-only, and nothing in this spec
writes to a cluster.

---

## Phase 1: Foundation

- [x] T001 Measure on the lab cluster, read-only, with a `PVEAuditor` token: the time and size of `/cluster/resources`, of the backup listings and of the guest address requests, and record the answers (scrubbed) in `internal/proxmox/testdata/` (research R9)
- [x] T002 [P] `internal/packages`: the format of [package-format.md](contracts/package-format.md), `Load` from embedded files, validation (rules compile, PromQL parses with the query engine's parser, chart ids unique); tests with broken files
- [x] T003 [P] Record the lab VM's full series as `internal/packages/testdata/lab-vm.prom` (scrubbed)
- [x] T004 Migration `0006_packages.sql` (was 0005; the knowledge base merged first) ([data-model.md](data-model.md)); migration test from schema 4
- [x] T005 `agentproto`: the `package` request, the `package` result and `services` in the heartbeat ([agent-protocol.md](contracts/agent-protocol.md)); compatibility test with an agent that does not know them

## Phase 2: User Story 1 — a Linux host monitored with no tuning (P1)

- [x] T006 [US1] Tests first: `linux.yaml` loads, and its keep rules leave 85 to 100 of the lab VM's series (92 measured), with no virtual interface, partition or pseudo filesystem among them
- [x] T007 [US1] `defs/linux.yaml`: collectors, keep rules, the six charts of spec 004, the thresholds of research R7
- [x] T008 [US1] Agent tests first, then the keep filter and the collector swap in `internal/agent/collect`: a new package applies without a restart, series no longer kept stop, a bad rule leaves the old package in place; the last package stored in the state directory and applied at start; the fixed Essential set before the first one; the known services in the heartbeat
- [x] T009 [US1] `agentsrv`: send the host's package after the hello and on every change; read `services`; record `applied`
- [x] T010 [US1] `packages/assign.go` and `inventory`: automatic choice (agent or node_exporter series mean `linux`), never over an administrator's; `package` and `package_chosen_by` on the host; tests for a new agent, a removed target, an override and "auto"
- [x] T011 [US1] `collect`: a target of a `linux` host gets the package's keep rules at scrape, its own filter still applied (research R5)
- [x] T012 [US1] Thresholds tests first, then evaluation by package: only the series of hosts whose sources carry the threshold's package, the incident named by the threshold's `labels`
- [x] T013 [US1] Charts from the package: `GET /hosts/{name}` returns `charts`; the host page draws them, titles from the catalogs; `host.ts`'s fixed list removed; Playwright test of the host page
- [x] T014 [US1] On the lab: a new VM monitored within 2 minutes, about 90 series; a full filesystem and a failed unit open the two incidents of quickstart step 2 (SC-001). Seen in production, 2026-10-25/26: 20 agents on the package, 92 series on a host like the lab VM; incident #80 (a filesystem at 94%) and smartd failing on grid-node-04.

## Phase 3: User Story 2 — the hypervisor, its guests and its storage (P1)

- [x] T015 [US2] Tests first against the recorded answers: the client (token header, pinned fingerprint, refused token, a token that can write refused as `token_not_read_only`), the reader's series under the community exporter's names with the `host` label
- [x] T016 [US2] `internal/proxmox`: client, reader and store (research R9); the backup ages and the guest addresses every 15 minutes; `proxmox:<cluster>` reported to the incident engine
- [x] T017 [US2] Tests first, then the inventory side of the reader (research R10): nodes and guests as hosts, adoption by name or address, `proxmox_parent` replaced on a migration and an administrator's parents kept, removal of created hosts only, nothing changed while the API is down, ping checks for guests with an address and cluster state for the rest
- [x] T018 [US2] `defs/proxmox.yaml`: guest and node charts, storage charts on a node, the thresholds of research R7
- [x] T019 [US2] API: `/proxmox/clusters` and `/test` ([rest-api.yaml](contracts/rest-api.yaml)), the fingerprint confirmation, audit records; the secret sealed and never returned
- [x] T020 [US2] UI: "Add a Proxmox VE cluster" (address, token, fingerprint to confirm, what will be added and adopted), reachable from the Hosts screen and from the suggestion on a Proxmox node's page; Playwright test with a fake cluster
- [x] T043 [US2] (found by T021; after it, no opening when the node came back) Release times for what a node's return leaves stale (research R10): `ReleaseS` = 2 × the cluster's `interval_s` on hosts whose state comes from the cluster, in cmd/epiak/monitoring.go; `ReleaseS` = the threshold's `for_s` on thresholds held by a host, in internal/thresholds/thresholds.go; tests in both packages
- [x] T021 [US2] (2026-10-26: the migration, node-down, stale backup and full pool done on a simulated cluster, `bench/pvesim -control`, with a throwaway server on the lab, as the maintainer asked: never a real Proxmox or homelab host. Migration followed in 35 s; node down gave one incident, its guest impacted, one message; backup and pool each one medium incident. It found T043. Earlier, in production at the maintainer's request: the cluster added, 18 hosts adopted with
  `pve1` to `pve3` and `coolify` among them, 9 added, the same 35 `pve_up` series as the exporter's, the
  pve-exporter bridge stopped; the migration, node-down, stale backup and full pool still to do) On the lab, with the maintainer's token: the cluster added, its hosts adopted (`pve1` to `pve3`, `coolify` and the others added on 2026-10-17); a migration followed within a minute; the node-down test of 2026-10-17 repeated; a stale backup and a full pool (SC-003, SC-004)

## Phase 4: User Story 3 — adjust a package for one host or for all (P2)

- [x] T022 [US3] Tests first, then `threshold_overrides` and `/thresholds/{id}/hosts/{name}`; the evaluator uses a host's values; disabling for a host or for the package resolves its open incidents; a package update keeps the overrides (FR-004, FR-005)
- [x] T023 [US3] `configio`: export and import of package choices, overrides and clusters without their token (research R13)

## Phase 5: User Story 4 — the cost of a larger package (P3)

- [x] T024 [US4] Tests first, then `GET /hosts/{name}/package-preview` (research R11)
- [x] T025 [US4] UI: the package choice on the host page, with the preview and a confirmation when the count grows

## Phase 6: Proof

- [x] T026 Benchmark (research R12): the agent simulator sends the Linux package's series; the standard profile adds a simulated cluster of 10 nodes and 200 guests; Pi small profile and VM 109 standard profile inside ADR-0011 (FR-012, SC-005)
- [x] T027 Guide: packages, a host's package and its cost, per-host values through the API, adding a Proxmox VE cluster (the token's role and how to make it); Portuguese through a language model
- [ ] T028 A week on the lab with the packages: incidents reviewed with the maintainer for false alarms (SC-002)
- [x] T029 `make check`, `make ui-check`, browser tests, CI green; the project status notes, the roadmap page and the knowledge graph after the merge

## Found running the homelab on Epiak (2026-10-25)

Changes made while the maintainer's homelab moved to Epiak, each with its test, recorded here so the
code stays traceable to this spec:

- [x] T030 A restart keeps open threshold incidents: the incident engine keeps self-appearing objects
  (`incident.SelfAppearing`) of open incidents across `Reload`, and the evaluator resumes their series as
  firing (`Evaluator.Resume`). Before, every restart closed them as removed and opened them again a minute
  later.
- [x] T031 Space thresholds leave network filesystems (NFS, SMB, 9p, Ceph, Gluster) to the machine that serves
  them: one full volume mounted by three hosts was three incidents.
- [x] T032 The Linux package (version 2) turns on node_exporter's `hwmon` and `textfile` collectors and keeps
  temperatures, the SMART series a host script writes (`node_disk_temperature_celsius`, `_rpm`,
  `_reallocated_sectors`, `_crc_errors_total`) and `nic_watchdog_*`; the agent reads
  `/var/lib/node_exporter/textfile_collector`.
- [x] T033 A TLS check writes its certificate's expiry as `epiak_check_tls_expiry_timestamp_seconds`, so
  dashboards can count the days left as with Blackbox (touches spec 002's series, research R5).
- [x] T034 Insights shows package thresholds' coded names as words.

## Found adding the Proxmox VE reader (2026-10-26)

- [x] T035 A threshold "> 0" without a margin recovered only below 0, so a 1-or-0 condition never closed
  while its series stayed at 0 (the Linux package's `filesystem_error`). No margin now means no hysteresis.
- [x] T036 The UI's `ApiError` read an error's values from `fields`, but the server sends `params`; the
  fingerprint to confirm needs them.
- [x] T037 A guest stopped on purpose with an address in its configuration is not pinged: it would be down
  from its first minute. The configured address still serves adoption; the ping comes when it runs.
- [x] T038 A host carries its own package and its cluster's (research R1): `Evaluator.PackageOf` gives a
  host's packages, and a host page shows the charts of both, a Proxmox chart marked `for: node` or
  `for: guest`.
- [x] T039 The agent sends its services after every accepted stream, not only when it starts and hourly: the
  server keeps them in memory, so a restarted server knew none for up to an hour and a node's page lost its
  suggestion.
- [x] T040 A guest stopped on purpose (stopped, not set to start at boot) is in maintenance, as research R10
  says, and so is whatever depends on it; it showed up. The reader hands each read's stopped guests to the
  incident engine beside the maintenance windows; they leave maintenance at the next read that finds them
  running, or 30 minutes after a cluster's last read.
- [x] T041 A guest that ran and stopped opens an incident, even if it does not start at boot, so a shutdown
  by mistake is heard (maintainer, 2026-10-26). Only a guest already stopped when the reader met it, that has
  not run since and does not start at boot, stays in maintenance. `hosts.proxmox_ran` (migration 0007)
  remembers across restarts; on purpose, a person acknowledges the incident or puts the host in maintenance.
- [x] T042 A press of "I'm on it" in Telegram is logged with the time its acknowledgement took. The maintainer
  saw about a minute between a press and its answer on 2026-10-26, with no warning in the log; the press
  carries no time of its own, so this line is what tells a slow Telegram from a slow Epiak next time.
