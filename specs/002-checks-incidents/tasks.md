---
description: "Tasks for spec 002, Checks and Incidents"
---

# Tasks: Checks and Incidents

**Input**: Design documents from `/specs/002-checks-incidents/`

**Prerequisites**: [plan.md](plan.md), [spec.md](spec.md), [research.md](research.md),
[data-model.md](data-model.md), [contracts/](contracts/), [quickstart.md](quickstart.md)

**Tests**: required. Acceptance scenarios and ADR-0005's confirmation items are written as tests
with the fake clock; each story's tests come first and must fail before its implementation.

## Format: `[ID] [P?] [Story] Description`

- **[P]**: can run in parallel (different files, no dependency on an unfinished task)
- **[Story]**: US1 to US7, as in spec.md

**Working rules for every task**: as spec 001 — build and test only on the lab machine; SPDX header
on every Go file; every user-facing message in both catalogs; reserved example names and addresses
only.

---

## Phase 1: Foundation

- [x] T001 Fix spec 001's read over rollups: `count_over_time` sums the `count` stat and `avg_over_time` divides summed `sum` by summed `count` (query rewrite in `internal/query`, stat selection in `internal/store/read.go`); tests compare both with raw over a range spanning two levels
- [x] T002 Migration `internal/db/migrations/0002_checks_incidents.sql`: tables of data-model.md; `targets.host_id`, `targets.confirm_s`; new settings columns; history tables added to `db.HistoryTables`; migration test from schema 1
- [x] T003 [P] Settings: new fields, ranges and validation (`timezone` must load), defaults; `time/tzdata` embedded; tests
- [x] T004 [P] `query.Engine.Vector(ctx, expr, ts)` returning typed samples (labels map, value), for thresholds and reports; test
- [x] T005 Contract test reads every `specs/*/contracts/rest-api.yaml`; spec 002 routes are expected as they are implemented
- [x] T006 [P] Locale codes for every new error and message, both languages, parity test passing

## Phase 2: User Story 1 — know within a minute when something is down (P1)

- [x] T007 [US1] `internal/inventory`: hosts (validation, labels, `depends_on`, host check), checks (per-type params validation, sealed secret, unique name per host), cycle detection naming the cycle, removal cascading to dependents with audit; property test: random edge sets never store a cycle
- [x] T008 [P] [US1] `internal/probe`: ping (unprivileged ICMP, clear reason when forbidden), TCP, DNS (types and server of research R4), HTTP(S) (method, headers, body, status ranges, contains/regex, redirects, auth, CA, skip-verify), TLS (expiry, alert and notice periods, invalid chains); tests against local listeners and a test certificate authority
- [x] T009 [US1] `internal/checks`: one loop per enabled check, offset spreading, retry every `check_retry_s` until success or confirmation, a first failure of a host's check triggers the host check at once, results to an observer, samples `epiak_check_up`, `epiak_check_latency_seconds`, `epiak_check_seconds{state,maintenance}` per scheduled run; reload on change; fake-clock tests (confirmation, short failures, retry cadence, written series)
- [x] T010 [US1] API: `/hosts`, `/checks` with state, last result, latency and reason; creating a host creates its ping check; audit entries; API tests
- [x] T011 [US1] Wire inventory and checks into `cmd/epiak`; e2e test: a host with an HTTP check against a test server — down for longer than confirmation opens an incident (engine stub until Phase 3), a shorter failure does not

## Phase 3: Incident engine (US2, US3, US4)

- [x] T012 [US2] `internal/incident` engine: objects and ancestors from inventory, `Observe`, open/join/wait/merge rules of research R6, resolution re-evaluating impacted objects, persistence of incidents, impacts and timeline in one transaction with queued deliveries; restart reload rules
- [x] T013 [US2] Engine tests (ADR-0005 confirmation): node with 7 dependents and 3 checks → one incident, 10 impacted, one opening; a dependent still failing after its root recovers opens its own; a check confirming before its host merges into the host's incident; restart neither re-notifies nor loses an incident; a removed object closes its incident
- [x] T014 [US3] Flapping (4 incident openings and closings in 30 min → the fourth notified as unstable; quiet 30 min → resolved with summary, or open when still down; switch off → every change notifies), micro-outages (15 short failures in 30 min → Medium incident on `check:<id>/blips`, closes after 30 quiet minutes; switch), reminders (30 min Critical, 2 h High, none for Medium and Info, stopped by acknowledgment, switch off), acknowledgment by user or Telegram name; fake-clock tests
- [x] T015 [US4] Maintenance: windows (switch, once, weekly in the configured zone across DST), "in maintenance" through ancestors, incidents recorded but not notified, notified once when maintenance ends with the problem present, resolution of a notified incident still notified; fake-clock tests including a DST change
- [x] T016 [US2] API: `/incidents`, `/incidents/{id}`, `/incidents/{id}/ack`, `/maintenance`; host and check `state` from the engine; audit entries; API tests

## Phase 4: Notifications (US2, US3)

- [x] T017 [US2] `internal/notify` channels store (sealed secrets, webhook secret always generated and shown once, regeneration), templates (variables, validation, defaults from catalogs, per-channel overrides), renderer with the first-line rule; tests including SC-005 (40-character name, both languages)
- [x] T018 [US2] Delivery queue: persistent, per-channel ordered sender, retry schedule of research R8, resume after restart, channel-failing signal; fake-clock tests
- [x] T019 [P] [US2] Webhook sender: payload of contracts/webhook.md, delivery id, HMAC signature; test verifying the signature with the secret
- [x] T020 [P] [US2] Telegram sender: send with buttons, reply, edit on resolution, acknowledgment and merge, rate limits and `retry_after`; `getUpdates` poller accepting "I'm on it" only from configured chats; fake Bot API server tests (SC-002: one opening, one reply, one edit)
- [x] T021 [US2] API: `/channels` CRUD, `/channels/{id}/test`, `/channels/{id}/preview`, `/templates`, `/deliveries`; tests
- [x] T022 [US2] Wire engine, notify and the Telegram poller into `cmd/epiak`; e2e: Stories 2–4 end to end with fake Telegram and webhook servers

## Phase 5: User Story 5 — thresholds (P2), collection failures, User Story 7 (P3)

- [x] T023 [US5] `internal/thresholds`: definitions store (`Define` for packages, adjust, disable, restore default), evaluator every 30 s, pending/firing/recovery with margin, "no data", host dependency from the series' target; fake-clock tests with synthetic series (90% → 89% open → 87.9% closed; 80 °C → 78.3 °C closed)
- [x] T024 [US5] API: `/thresholds`, `/thresholds/{id}`; no creation route; tests
- [x] T025 [US1] Collection failures: result callback in `internal/collect`; targets attachable to a host (`host`, `confirm_s` in the targets API and export); High incidents after confirmation; tests
- [x] T026 [US7] Lifecycle messages (started, restarted unexpectedly, stopping with a bounded wait) and the self-watch (`epiak:backup`, `epiak:rollups`, failing channels); tests including a channel failing while another delivers

## Phase 6: User Story 6 — availability (P3)

- [x] T027 [US6] `internal/sla` and `/availability`: up, down, maintenance and no-data seconds, percentage with maintenance left out by default or counted on request, incidents in the period; exactness test over raw and two rollup levels (SC-006)

## Phase 7: Polish and cross-cutting

- [x] T028 Export and import of hosts, checks (secrets as placeholders), threshold overrides, maintenance windows and channels; round-trip and preview tests
- [x] T029 [P] Guides in `docs/guide/` (checks, incidents and notifications, maintenance, availability) in English and Brazilian Portuguese
- [x] T030 Benchmark: load generator endpoints for checks, standard profile with 2,500 checks and the incident storm (research R16); run both profiles in the lab and record the results against ADR-0011
- [x] T033 [US4] Monthly maintenance windows (day of month, Nth weekday) and cron windows as the advanced option (clarification); tests across month ends and DST
- [x] T031 Run quickstart.md on the lab machine with the real binary and a real or fake Telegram; record results in the pull request
- [x] T032 Update the project status notes and the knowledge graph

## Dependencies

- T001 is independent and goes first. T002 precedes everything that touches the database.
- Phase 2 precedes Phase 3; T012 precedes T013–T016; T017–T018 precede T019–T022.
- T023–T027 need the engine (T012) and, for notifications, T018.
- T028 needs every configuration table; T030–T031 come last.
