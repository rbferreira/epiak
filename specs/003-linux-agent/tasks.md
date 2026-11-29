---
description: "Tasks for spec 003, Linux Agent"
---

# Tasks: Linux Agent

**Input**: Design documents from `/specs/003-linux-agent/`

**Prerequisites**: [plan.md](plan.md), [spec.md](spec.md), [research.md](research.md),
[data-model.md](data-model.md), [contracts/](contracts/), [quickstart.md](quickstart.md)

**Tests**: required. Each story's tests come first and must fail before its implementation. The
end-to-end test runs the server and an agent in one process over real TLS; ADR-0008's confirmation
items are tests.

## Format: `[ID] [P?] [Story] Description`

- **[P]**: can run in parallel (different files, no dependency on an unfinished task)
- **[Story]**: US1 to US7, as in spec.md

**Working rules for every task**: as specs 001 and 002 — build and test only on the lab machines;
SPDX header on every Go file; every user-facing message in both catalogs; reserved example names and
addresses only; agent measurements on a VM or a physical host, never in a container. Code may be
delegated to a coding model; review, tests and commits stay here.

---

## Phase 1: Foundation

- [x] T001 depguard: `node_exporter` allowed only in `internal/agent/collect`; `internal/agent/...` may not import `internal/store`, `internal/db`, `internal/api` or the TSDB; the server may not import `internal/agent/...`; a CI test that fails on a violation
- [x] T002 [P] `internal/agentproto`: wire types of agent-protocol.md (enroll, hello, requests, heartbeat, results), JSON round-trip tests, version compatibility rule (same or previous minor)
- [x] T003 Migration `0003_agent.sql`: tables of data-model.md; `checks` rebuilt to accept type `local`; history tables added to `db.HistoryTables`; credentials and tokens excluded from export; migration test from schema 2
- [x] T004 [P] Settings: `agent_auto_update`, default false; tests
- [x] T005 `internal/agentca`: CA created at first start (key sealed), CSR signing (90 days, CN = host), the `agents.epiak.invalid` server certificate and its renewal, serial registry in memory refreshed on change; tests for expiry, wrong CA, unknown serial, revoked serial

## Phase 2: User Story 1 — install with one command and see metrics (P1)

- [x] T006 [US1] Tests first: enrollment token single use (twice → refused), expiry after 1 hour (fake clock), concurrent use (only one wins), the same `enrollment_refused` answer for unknown, used and expired; e2e: enroll, hello, write, a series queryable with `host`, `job`, `instance` set from the certificate; a payload with another host's labels stored under its own host
- [x] T007 [US1] Enrollment tokens and `POST /hosts/{name}/agent/install` (admin), with the command format of research R5; `GET /hosts/{name}/agent`, `GET /agents`; audit
- [x] T008 [US1] `internal/agentsrv`: TLS config (`VerifyClientCertIfGiven`, `GetCertificate` by server name), `enroll`, `renew`, `stream` with hello, `heartbeat`, `write` (snappy protobuf into the appender, series limit, 429), routes refused without a valid serial
- [x] T009 [US1] `internal/agentdist`: `/install.sh` (static script, research R5), `/agent/v1/download/...` and `.sha256` from `<data>/agents/` (development mode: computed checksums); `agent_binaries_missing` answers
- [x] T010 [P] [US1] `internal/agent/collect`: Essential collectors through node_exporter's flag set (research R7), failed-units collector over D-Bus (R8); tests with fixture `/proc` and `/sys` trees from the lab VM
- [x] T011 [US1] `internal/agent/conn` and `cmd/epiak-agent`: config file, enrollment (host-generated key, CSR), mTLS with the agent CA, stream, heartbeat every 15 s, reconnect backoff, remote-write every collection; a test that the agent has no listening socket
- [x] T012 [US1] Quickstart section 1 on the lab VM (amd64) and the Raspberry Pi (arm64)

## Phase 3: User Story 2 — NAT and server outages (P1)

- [x] T013 [US2] Tests first: 70 minutes unreachable then complete replay, oldest first; bound by age and by size dropping oldest whole segments with the gap reported; disk full keeps live data flowing and reports `unavailable`
- [x] T014 [US2] `internal/agent/buffer`: segments, bounds, replay order, gap reports; server records gaps (`agent_gaps`) and `epiak_agent_dropped_samples_total`
- [x] T015 [US2] TSDB out-of-order window 2 h 10 min (research R10), with a store test for a sample two hours old while the head advances

## Phase 4: User Story 3 — agent stopped versus host down (P2)

- [x] T016 [US3] Tests first: no contact for 60 s with the host up → one incident; host down → only the host's incident, the agent impacted; reconnect → resolved
- [x] T017 [US3] Agent registry: last contact, liveness node `agent:<host>` (parent the host) reported to the engine; clock skew recorded (research R16), samples more than 10 minutes in the future refused

## Phase 5: User Story 4 — local checks (P2)

- [x] T018 [US4] Tests first: permission rule on a temporary tree (file, directory and parents, group/other write, symbolic link, non-root owner), syntax errors and unknown keys ignoring a whole file, duplicate names; a changed file reloaded; e2e: failing command → incident with the first output line as reason, numeric output → series
- [x] T019 [US4] `internal/agent/localfiles` (loading, permission rule, inotify, 5-minute re-read) and `internal/agent/runner` (process groups, timeouts, 4 KiB output cap)
- [x] T020 [US4] Server: local checks as `checks` rows of type `local` from the agent's file report (create, update, delete closing incidents as removed); results into the engine and the `epiak_check_*` and `epiak_local_check_value` series; PATCH limited to server-side settings (`field_read_only`)

## Phase 6: User Story 5 — actions by name (P2)

- [x] T021 [US5] Tests first: run by name returns exit code and output and is audited with the user; timeout kills the process group; unknown name refused on the server and on the agent and recorded; extra fields in a request never change what runs; viewer 403; agent offline → `agent_offline`
- [x] T022 [US5] Server: `agent_actions` from the file report, `POST /hosts/{name}/actions/{action}/run`, `GET /action-runs`, `GET /action-runs/{id}`, `action_runs` history and audit; agent: `run_action` handling

## Phase 7: User Story 6 — updates (P3)

- [x] T023 [US6] Tests first: trial run succeeds and swaps (`.prev` kept); a binary that exits at once or never connects → `failed`, previous binary still running, `.new` removed; checksum mismatch refused before any trial; waves: second wave only after the first is healthy; previous-minor agent accepted, older refused in the hello
- [x] T024 [US6] `internal/agent/update` (download, verify, trial child with a pipe, swap, exit for systemd) and server side (`update` requests, `agent_updates`, `POST /hosts/{name}/agent/update`, `POST /agents/update`, `GET /agent-updates`, automatic waves after a server update)
- [x] T025 [US6] Release binaries: `internal/agentdist` downloads the agent of its version from the project's release into `<data>/agents/`, keeps only files matching the embedded checksums, accepts files placed by hand under the same check; the release workflow builds both agents and writes `checksums.txt` before building the server

## Phase 8: User Story 7 — removal (P3)

- [x] T026 [US7] Tests first: removing a host revokes at once (next request and next handshake refused); a new install command for an existing host replaces the credential and keeps the history
- [x] T027 [US7] Revocation through the serial registry; the uninstall line in the guide (research R18)

## Phase 9: Polish and cross-cutting

- [x] T028 [P] Guides in `docs/guide/` (agent: install, repair, remove, LXC notes; actions and local checks: file format, permission rule, examples) in English and Brazilian Portuguese
- [x] T029 `bench/agentsim` and the `standard-agents` profile of `bench/run/run.sh` (research R15); run it on the lab machine and on the Raspberry Pi; record the out-of-order window's memory cost
- [x] T030 Measure the agent against the stock node_exporter of the pinned version on the lab VM (binary size, RSS after 10 minutes); release benchmark check that fails if the agent is larger or heavier
- [x] T031 Run quickstart.md end to end on the lab VM and the Raspberry Pi; record results in the pull request
- [x] T032 Update the project status notes, the roadmap page and the knowledge graph

## Dependencies

- T001–T005 come first; T005 precedes everything that uses certificates.
- Phase 2 is the base of every later phase; T008 and T011 precede T013–T027.
- T020 needs T019; T022 needs T019 (runner); T024 needs T025's file layout.
- T029–T031 come last.
