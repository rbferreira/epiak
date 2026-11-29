# Implementation Plan: Foundation and Storage

**Branch**: `001-foundation-storage` | **Date**: 2026-10-14 | **Spec**: [spec.md](spec.md)

**Input**: Feature specification from `/specs/001-foundation-storage/spec.md`

## Summary

Build the Epiak server's foundation: one static binary that starts securely (HTTPS, forced or
unattended admin password, users, roles, API tokens), collects from existing Prometheus-format
exporters with per-target keep/drop filters, stores samples in the embedded Prometheus TSDB with
the nine-level rollup ladder, answers PromQL through a Prometheus-compatible API that reads rollups
correctly, keeps configuration and history in SQLite with encrypted automatic and manual backups,
and exports and imports configuration as YAML. The repository's quality gates (lint, import
boundaries, licenses, vulnerability scan, binary size, benchmark) are set up here because every
later spec depends on them. Implementation choices are in [research.md](research.md).

## Technical Context

**Language/Version**: Go 1.27, `CGO_ENABLED=0` (ADR-0002)

**Primary Dependencies**: `github.com/prometheus/prometheus` v0.315.0 (`tsdb`, `promql`,
`model/textparse`; ADR-0004, ADR-0010), `prometheus/client_golang` (own metrics),
`modernc.org/sqlite` (ADR-0007), `filippo.io/age` (backups), `golang.org/x/crypto` (Argon2id,
XChaCha20-Poly1305), `go.yaml.in/yaml/v3` (export)

**Storage**: raw TSDB + rollup block archive on local disk; SQLite `epiak.db` for configuration
and history ([data-model.md](data-model.md))

**Testing**: `go test -race`; property tests with `pgregory.net/rapid`; fake clock
(`internal/clock`); crash tests that kill a child process; Prometheus compatibility tests; Grafana
smoke test in the lab

**Target Platform**: Linux amd64 and arm64 servers, VMs and containers

**Project Type**: single Go module producing one server binary, with an embedded minimal web page
for first start and login (the full UI is spec 004)

**Performance Goals**: ADR-0011 standard profile: 500 hosts × ~217 series at 60 s (≈1,800
samples/s ingest), host page 24 h p95 ≤ 500 ms, 30 d p95 ≤ 2 s, overview p95 ≤ 300 ms

**Constraints**: ADR-0011 limits (RSS ≤ 1.5 GiB standard / 384 MiB small; five-year disk ≤ 30 GB /
6 GB; CPU ≤ 25% of one vCPU for ingestion); binary ≤ 40 MB; no external service

**Scale/Scope**: up to 500 targets' worth of series (~110 k active series), five years of history,
a handful of concurrent users

## Constitution Check

*GATE: Must pass before Phase 0 research. Re-checked after Phase 1 design.*

| Principle | Check | Result |
|---|---|---|
| I. Middle Way | Scope is collection, storage, query, backup; no long-tail features | Pass |
| II. Lightweight, Measured | One binary, no external service; ADR-0011 benchmark wired into CI on release tags | Pass |
| III. API-First | Every operation is in [rest-api.yaml](contracts/rest-api.yaml); a test fails if a registered route is missing from the contract; the minimal first-start page calls only the public API | Pass |
| IV. Compatible | Collects Prometheus/OpenMetrics; PromQL and Prometheus HTTP API for reads; age for backups; YAML for export | Pass |
| V. Simple Outside | Starts with no configuration; two retention numbers; filters are name lists, not relabeling | Pass |
| VI. Secure by Default | HTTPS from first start, forced or unattended admin password, secrets sealed at rest and write-only in the API, audit log, login throttling | Pass (constitution 1.0.1) |
| VII. One Problem, One Notification | Not in scope (spec 002) | N/A |
| VIII. Written Before Coded | Spec, clarifications, ADRs and this plan precede code; tasks trace to FRs | Pass |
| IX. Global From Day One | Error codes plus translated messages, en and pt-BR catalogs with a parity test | Pass |

**Note on Principle VI.** Two secrets are returned once, at creation, to the person who created
them: an API token's value and the generated automatic-backup password. Constitution 1.0.1 states
this exception explicitly.

**Post-design re-check (after Phase 1):** no new violations. The `/prometheus` prefix (research R3)
and the extra `epiak` response field keep standard clients working, so Principle IV holds.

## Project Structure

### Documentation (this feature)

```text
specs/001-foundation-storage/
├── plan.md              # this file
├── research.md          # Phase 0
├── data-model.md        # Phase 1
├── quickstart.md        # Phase 1
├── contracts/
│   ├── rest-api.yaml        # Epiak REST API, spec 001 scope
│   └── prometheus-api.md    # Prometheus-compatible query API
└── tasks.md             # Phase 2 (/speckit-tasks)
```

### Source Code (repository root)

```text
cmd/
└── epiak/                 # main: flags, env, signal handling, wiring
internal/
├── clock/                 # real and fake clocks
├── server/                # HTTP server, TLS, routing, middleware (auth, CSRF, i18n, audit)
├── tlscert/               # self-signed generation, reload, fingerprint and pin
├── api/                   # REST handlers per resource (users, tokens, targets, settings, ...)
├── promapi/               # Prometheus-compatible handlers and response envelope
├── query/                 # PromQL engine setup, rollup-aware Queryable, limits
├── store/                 # raw TSDB, rollup archive, ladder math, rollup job, deletion rule
├── collect/               # scrape loops, parsing, filters, series limits, staleness
├── db/                    # SQLite open, migrations (embedded .sql), repositories
├── auth/                  # passwords, sessions, tokens, roles, throttling
├── secrets/               # sealing with secret.key
├── audit/                 # audit writer and retention
├── backup/                # automatic and manual backups, restore, manifest, age
├── configio/              # YAML export, diff, import
├── selfmon/               # Epiak's own metrics registry and built-in target
└── i18n/                  # catalogs and message translation
locales/
├── en.json
└── pt-BR.json
web/
└── setup/                 # minimal embedded first-start and login page (plain HTML + JS)
bench/
├── loadgen/               # synthetic exporters (Essential-shaped series)
└── run/                   # profile runner: container limits, report against ADR-0011
tools/
├── checkheaders/          # SPDX header check
└── checksize/             # binary size limit
.github/workflows/         # ci.yml (PR gates), vuln.yml (weekly), release-bench.yml
.golangci.yml              # linters and depguard import boundaries
Makefile                   # build, lint, test, vuln, licenses, size, bench-small, bench-standard
```

Tests live next to the code (`*_test.go`); cross-package scenarios live in
`internal/<pkg>/integration_test.go` behind the `integration` build tag, and crash tests in
`internal/store/crash_test.go` and `internal/db/crash_test.go`.

**Structure Decision**: one Go module, `internal/` packages split by responsibility, so that the
import boundaries of ADR-0004, ADR-0007 and ADR-0010 are enforceable by `depguard`:

| Import | Allowed only in |
|---|---|
| `github.com/prometheus/prometheus/...` | `internal/store`, `internal/query`, `internal/collect` (`model/textparse`, `model/labels` only) |
| `modernc.org/sqlite` | `internal/db` |
| `filippo.io/age` | `internal/backup` |

`internal/collect` needs the exposition parser; allowing only `model/textparse` and `model/labels`
there keeps the heavy packages inside `store` and `query`. This extends the ADR-0004 rule the same
way ADR-0010 did. Approved by the maintainer on 2026-10-14 over the alternative of parsing inside
`internal/store`.

**Defaults that are not settings**: listen address `:8443`; data directory `/var/lib/epiak`
(`--data-dir` or `EPIAK_DATA_DIR`); log format JSON to stdout.

## Delivery order

1. Repository skeleton and quality gates (CI, lint, boundaries, headers, licenses, size).
2. Clock, SQLite, migrations, secrets, audit.
3. TLS, HTTP server, auth (first start, users, sessions, tokens, throttling), i18n.
4. Raw TSDB, collection, Prometheus-compatible API. **First usable increment: Stories 1 and 2.**
5. Rollup archive, rollup job, deletion rule, rollup-aware reads (Story 3).
6. Backups and restore (Story 4).
7. Export and import (Story 5).
8. Benchmark harness and the ADR-0011 run.

Implementation is delegated to a coding model task by task; each task is reviewed here before merge, built
and tested only on the lab machine.

## Complexity Tracking

No constitution violations to justify.
