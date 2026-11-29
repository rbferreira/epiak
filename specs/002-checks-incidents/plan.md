# Implementation Plan: Checks and Incidents

**Branch**: `002-checks-incidents` | **Date**: 2026-10-14 | **Spec**: [spec.md](spec.md)

**Input**: Feature specification from `/specs/002-checks-incidents/spec.md`

## Summary

Add hosts and server-side checks (ping, TCP, DNS, HTTP(S), TLS expiry) whose results are stored as
series; a single incident engine that applies ADR-0005 (dependencies, flapping, reminders,
acknowledgment, maintenance); threshold evaluation over collected metrics; a persistent
notification queue with Telegram and webhook senders and editable templates; Epiak's own lifecycle
messages and self-incidents; and availability reports computed exactly from the stored check data.
Implementation choices are in [research.md](research.md).

## Technical Context

**Language/Version**: Go 1.27, `CGO_ENABLED=0` (ADR-0002)

**Primary Dependencies**: as spec 001, plus `golang.org/x/net/icmp` (unprivileged ping) and the
standard library's `time/tzdata`. No Telegram library: the Bot API is plain HTTPS.

**Storage**: SQLite gains configuration tables (hosts, checks, thresholds, maintenance, channels)
and history tables (incidents, impacts, events, deliveries) — [data-model.md](data-model.md). The
time-series storage gains the `epiak_check_*` series (research R5).

**Testing**: `go test -race`; the engine driven by the fake clock with table-driven scenarios
(every Confirmation item of ADR-0005); fake Telegram and webhook servers over `httptest`; property
test for dependency cycles; probe tests against local listeners; availability exactness over
rolled-up data.

**Target Platform**: Linux amd64 and arm64.

**Project Type**: the same single Go module and server binary.

**Performance Goals**: ADR-0011 standard profile with 2,500 checks at 30 s (≈83 checks/s,
≈250 samples/s) and the incident storm, within the same limits.

**Constraints**: no new external service; outbound-only to Telegram; ping without root; binary
under 40 MB.

**Scale/Scope**: 500 hosts, 5 checks each, a few channels, a few thousand incidents per year.

## Constitution Check

| Principle | Check | Result |
|---|---|---|
| I. Middle Way | Checks, incidents and two channels; routing, escalation and on-call stay on the backlog | Pass |
| II. Lightweight, Measured | No new service; the ADR-0011 benchmark gains checks and the incident storm (research R16) | Pass |
| III. API-First | Every operation in [rest-api.yaml](contracts/rest-api.yaml); the contract test covers both specs' contracts; every new configuration exports and imports | Pass |
| IV. Compatible | Check data is ordinary series, queryable with PromQL; webhook is plain signed JSON; works with no agent | Pass |
| V. Simple Outside | A host gets a ping check by itself; defaults everywhere; templates optional | Pass |
| VI. Secure by Default | Bot tokens, webhook and HTTP-check secrets sealed and write-only; a generated webhook secret shown once; ping without root; acknowledgments and maintenance audited. Telegram acknowledgment by anyone in a configured chat is a clarified choice, recorded with the Telegram name | Pass |
| VII. One Problem, One Notification | Dependencies, merge, flapping and maintenance in one engine; one Telegram thread per incident | Pass |
| VIII. Written Before Coded | Spec, clarifications and this plan precede code; the spec 001 read defect is fixed under spec 001's own requirement | Pass |
| IX. Global From Day One | Messages, default templates and Telegram button texts in both catalogs; parity test | Pass |

**Post-design re-check:** no violations.

## Project Structure

### Documentation (this feature)

```text
specs/002-checks-incidents/
├── plan.md
├── research.md
├── data-model.md
├── quickstart.md
├── contracts/
│   ├── rest-api.yaml
│   ├── webhook.md
│   └── templates.md
└── tasks.md
```

### Source Code (new and changed)

```text
cmd/epiak/                 # wiring: inventory, checks, engine, thresholds, notify, watcher, lifecycle messages
internal/
├── inventory/             # NEW hosts, checks, dependencies (graph, cycles), maintenance windows
├── probe/                 # NEW ping, tcp, dns, http, tls
├── checks/                # NEW scheduler, retries, series writing
├── incident/              # NEW engine, persistence, maintenance evaluation, self-watch
├── thresholds/            # NEW definitions and evaluator
├── notify/                # NEW channels, templates, renderer, queue, telegram, webhook
├── sla/                   # NEW availability
├── query/                 # + Vector(); count/avg_over_time rewrite over rollups
├── store/                 # + count/sum stat reads for the rewrite
├── collect/               # + result callback, host attachment
├── targets/               # + host_id, confirm_s
├── settings/              # + new settings
├── configio/              # + hosts, checks, threshold overrides, maintenance, channels
├── db/                    # + migration 0002, history tables
└── api/                   # + routes of the spec 002 contract
locales/                   # + messages, default templates, Telegram texts
bench/                     # + check endpoints and incident storm
docs/guide/                # + checks, incidents, notifications, maintenance, availability (en, pt-BR)
```

**Structure Decision**: the engine (`internal/incident`) depends on nothing that does I/O except
the database: probes, collection and thresholds call `Observe`; notify consumes the deliveries it
queues. This is what lets every ADR-0005 confirmation item run as a fast fake-clock test.

## Delivery order

1. Spec 001 defect: exact `count_over_time` and `avg_over_time` over rollups.
2. Migration, settings, inventory (hosts, checks, dependencies, maintenance) and their API.
3. Probes and the check scheduler, with series. **First usable increment: Story 1** (without
   notifications).
4. Incident engine with dependencies, merge, flapping, reminders, maintenance, restart.
5. Notifications: queue, renderer, templates, webhook, Telegram (send, edit, reply, buttons).
   **Second increment: Stories 2–4.**
6. Collection failures, thresholds (Story 5), Epiak's own problems and lifecycle (Story 7).
7. Availability reports (Story 6).
8. Export and import of the new configuration, docs in both languages, benchmark run.

Code is written and reviewed here, built and tested only on the lab machine.

## Complexity Tracking

No constitution violations to justify.
