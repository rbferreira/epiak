---
description: "Tasks for spec 001, Foundation and Storage"
---

# Tasks: Foundation and Storage

**Input**: Design documents from `/specs/001-foundation-storage/`

**Prerequisites**: [plan.md](plan.md), [spec.md](spec.md), [research.md](research.md),
[data-model.md](data-model.md), [contracts/](contracts/), [quickstart.md](quickstart.md)

**Tests**: required. The spec's acceptance scenarios and the ADRs' confirmation sections are
written as tests; each story's tests are written first and must fail before its implementation.

**Organization**: by user story, after a shared setup and foundation.

## Format: `[ID] [P?] [Story] Description`

- **[P]**: can run in parallel (different files, no dependency on an unfinished task)
- **[Story]**: US1 to US5, as in spec.md
- Paths are relative to the repository root (plan.md, Project Structure)

**Working rules for every task**: build and test only on the lab machine; every Go file starts with
the SPDX header (ADR-0006); every user-facing message gets a code in `locales/en.json` and
`locales/pt-BR.json`; no data, name or address from the maintainer's environment.

---

## Phase 1: Setup (shared infrastructure)

**Purpose**: an empty but fully gated repository.

- [x] T001 Create the Go module `github.com/rbferreira/epiak` (Go 1.27) and the directory layout of plan.md, with `cmd/epiak/main.go` printing the version
- [x] T002 [P] Add `Makefile` targets: `build` (static linux/amd64 and linux/arm64, `CGO_ENABLED=0`, `-trimpath -ldflags="-s -w"`), `lint`, `test`, `vuln`, `licenses`, `size`, `headers`
- [x] T003 [P] Add `.golangci.yml` with gofmt, govet, staticcheck, errcheck and depguard rules for the import boundaries in plan.md (Prometheus, SQLite, age)
- [x] T004 [P] Add `tools/checkheaders` (fails on any `.go` file without the SPDX header) with its test
- [x] T005 [P] Add `tools/checksize` (fails when a binary exceeds 40 MB) with its test
- [x] T006 [P] Add the license allow list and `make licenses` using `go-licenses` (Apache-2.0, MIT, BSD-2-Clause, BSD-3-Clause, ISC; MPL-2.0 for test-only modules)
- [x] T007 Add `.github/workflows/ci.yml` running headers, lint, `go test -race ./...`, govulncheck, licenses, build for both architectures and size, on every pull request and push to main
- [x] T008 [P] Add `.github/workflows/vuln.yml`, a weekly govulncheck run on main

**Checkpoint**: CI passes on an empty program; a file without a header, a forbidden import or an oversized binary makes it fail.

---

## Phase 2: Foundational (blocks every story)

- [x] T009 [P] `internal/clock`: `Clock` interface, real clock, manual fake clock, with tests
- [x] T010 [P] `internal/i18n`: catalog loading from embedded `locales/*.json`, message translation with params, language negotiation (user setting, `Accept-Language`, fallback `en`); a test fails when the catalogs' keys differ
- [x] T011 `internal/db`: open SQLite with the pragmas of research R8, one writer connection and a read pool, migration runner over embedded `migrations/*.sql`, refusal to start on a newer `schema_version`; tests for migration order, idempotent start and newer-schema refusal
- [x] T012 `internal/db/migrations/0001_init.sql`: tables `users`, `sessions`, `api_tokens`, `login_failures`, `targets`, `settings`, `audit_log`, `backup_jobs`, `schema_version` per data-model.md
- [x] T013 [P] `internal/secrets`: create or load `secret.key` (0600), seal and open with XChaCha20-Poly1305 and associated data; tests including a wrong key and tampered ciphertext
- [x] T014 [P] `internal/audit`: writer with actor, action code, object, detail without secret values, source; daily retention job driven by the clock; tests
- [x] T015 `internal/db` crash test: a child process writes transactions and is killed; the reopened database is intact with every committed row present (ADR-0007)
- [x] T016 `internal/server`: HTTP server skeleton, JSON error helper with codes and translated messages, request logging with `log/slog` and secret redaction, graceful shutdown recording a clean-stop marker
- [x] T017 `cmd/epiak`: flags and environment (`--data-dir`, `--listen`, `--admin-password`, `--insecure-http`, `EPIAK_*`), data directory checks (refuse to start when not writable), wiring of the packages above
- [x] T018 [P] `internal/selfmon`: Epiak's own metrics registry (build info, HTTP requests, DB timings) exposed internally for the built-in target

**Checkpoint**: `epiak` starts, creates its data directory and database, and stops cleanly.

---

## Phase 3: User Story 1 — Start Epiak securely (P1) 🎯 MVP part 1

**Goal**: HTTPS from the first start, forced or unattended admin password, users, roles, tokens.

**Independent Test**: quickstart.md section 1.

### Tests for US1 (write first, must fail)

- [x] T019 [P] [US1] `internal/tlscert` tests: self-signed generation with the right SANs, fingerprint and pin output, reload of a new pair, keeping the last valid pair when the new one is invalid
- [x] T020 [P] [US1] `internal/auth` tests: Argon2id hash and verify, 12-character minimum, session idle and absolute expiry with the fake clock, token scope bounded by role, token expiry, throttling after 5 failures
- [x] T021 [US1] `internal/api` integration test for Story 1 acceptance scenarios 1 to 7: no anonymous access, forced password change limits the session, unattended password disables `admin`/`admin`, roles and token scopes, token value shown once, CSRF required on cookie-authenticated changes
- [x] T022 [P] [US1] Contract test: every route registered by the server appears in `contracts/rest-api.yaml`, and every path in the contract that belongs to US1 is registered

### Implementation for US1

- [x] T023 [P] [US1] `internal/tlscert`: generation, storage in `<data>/tls/`, `GetCertificate` with reload, fingerprint and SPKI pin, logging at start
- [x] T024 [P] [US1] `internal/auth`: passwords, sessions (hashed ids, CSRF tokens), API tokens (`epk_` prefix, SHA-256), roles, login throttling, first-start default admin or unattended password
- [x] T025 [US1] `internal/server` middleware: authentication (cookie or bearer), `must_change_password` gate, CSRF check, role check, audit of logins and changes
- [x] T026 [US1] `internal/api`: `/auth/login`, `/auth/logout`, `/auth/password`, `/me`, `/users`, `/users/{id}`, `/tokens`, `/tokens/{id}`, `/tls` with `If-Match` on edits
- [x] T027 [US1] `/settings` and `/settings/backup-password` handlers with range validation (data-model.md), the backup password generated at first start and returned once by `/auth/password`
- [x] T028 [P] [US1] `web/setup`: minimal embedded page for login, forced password change (showing the backup password once with a warning) and the restore choice, calling only the public API
- [x] T029 [US1] Translations for every US1 message code in `locales/en.json`, and `locales/pt-BR.json` through a language model in small blocks

**Checkpoint**: quickstart.md section 1 passes.

---

## Phase 4: User Story 2 — Collect and query (P1) 🎯 MVP part 2

**Goal**: exporter targets with filters, raw TSDB, Prometheus-compatible API.

**Independent Test**: quickstart.md section 2.

### Tests for US2 (write first, must fail)

- [x] T030 [P] [US2] `internal/collect` tests: text, OpenMetrics and protobuf parsing through a fake exporter, keep and drop lists with wildcards, series limit, staleness markers, auth and TLS options, status counters (offered, kept)
- [x] T031 [P] [US2] `internal/store` tests for the raw instance: append and read back, block ranges up to one UTC day, out-of-order window, WAL replay after a kill
- [x] T032 [P] [US2] `internal/promapi` compatibility tests: a fixed set of queries returns the same envelope, values and labels as a recorded Prometheus v3 response over the same samples; unsupported paths answer `not_supported`
- [x] T033 [US2] Limits tests: timeout, max samples and concurrency queue each fail with the documented `errorType`, while a parallel cheap query succeeds
- [x] T034 [US2] Integration test for Story 2 acceptance scenarios 1 to 6

### Implementation for US2

- [x] T035 [US2] `internal/store` raw part: `tsdb.Open` with research R6 options, appender interface used by collection, querier interface used by query, `BlocksToDelete` hook placeholder that deletes nothing yet
- [x] T036 [US2] `internal/collect`: one scrape loop per enabled target, HTTP client per target (auth, CA, skip-verify), parsing with `model/textparse`, filters, limits, staleness, status in memory, built-in `epiak` target
- [x] T037 [US2] `internal/api`: `/targets` and `/targets/{name}` with status, validation of names, labels, URLs and intervals; sealing of auth secrets
- [x] T038 [US2] `internal/query`: PromQL engine with limits and a concurrency semaphore over the raw queryable
- [x] T039 [US2] `internal/promapi`: the seven endpoints of `contracts/prometheus-api.md` under `/prometheus`, response envelope, error mapping, bearer and cookie auth
- [x] T040 [US2] Grafana smoke test on the lab machine (data source "Save & test" and one panel), recorded in the PR description
- [x] T041 [US2] Translations for every US2 message code

**Checkpoint**: Stories 1 and 2 together are the first usable increment.

---

## Phase 5: User Story 3 — Years of history (P2)

**Goal**: rollup ladder, archive, deletion rule, rollup-aware reads.

**Independent Test**: quickstart.md section 3.

### Tests for US3 (write first, must fail)

- [x] T042 [P] [US3] Ladder math tests: boundaries `b(k)` for `D` = 15 match ADR-0003's table to the day; window alignment in UTC
- [x] T043 [P] [US3] Property tests (rapid): rolling up level by level equals rolling up raw directly for min, max, sum, count, increase (with counter resets) and check counts
- [x] T044 [P] [US3] Rollup idempotency test: running a window twice leaves identical blocks
- [x] T045 [US3] Deletion-rule tests: nothing deleted while the next level is missing (job stopped, clock advanced); level 8 deleted past `R`; lowering `D` rolls up before deleting
- [x] T046 [US3] Crash test: kill during a rollup block write; after restart no partial block exists and the job rebuilds it
- [x] T047 [US3] Rollup-aware read tests: `max_over_time`, `min_over_time`, `sum_over_time`, `count_over_time`, `avg_over_time`, `increase` over rollups equal the values over raw; approximate functions add the warning; `epiak.resolutions` lists what answered

### Implementation for US3

- [x] T048 [US3] `internal/store/ladder`: resolutions, boundaries, window sizes (research R7), metric kind detection (data-model.md)
- [x] T049 [US3] `internal/store/rollup`: job reading raw or level `k-1` per window, writing with `tsdb.NewBlockWriter`, sidecar `epiak.json`, replace-on-rebuild
- [x] T050 [US3] `internal/store` deletion rule for both parts (raw through `BlocksToDelete`, archive by directory removal), driven by the clock
- [x] T051 [US3] `internal/query`: rollup-aware `Queryable` using `SelectHints` per research R4, resolution collection, warnings
- [x] T052 [US3] `/settings` retention fields wired to the store; `/status` with disk used, data age per resolution, rollup backlog and last success
- [x] T053 [US3] Translations for every US3 message code

**Checkpoint**: quickstart.md section 3 passes.

---

## Phase 6: User Story 4 — Backup, restore, migrate (P2)

**Goal**: encrypted automatic and manual backups, restore, pre-migration copies.

**Independent Test**: quickstart.md section 4.

### Tests for US4 (write first, must fail)

- [x] T054 [P] [US4] Backup format tests: manifest, checksums, `age` passphrase encryption; the file opens with the standard `age` tool in CI
- [x] T055 [P] [US4] Automatic backup tests with the fake clock: frequency, kept copies, failure (unwritable directory) visible in `/status`
- [x] T056 [US4] Restore tests: wrong password, damaged file and newer version refused before any change; restore on a fresh instance reproduces configuration, history and metrics; restore on an existing instance takes a pre-restore backup first
- [x] T057 [US4] Pre-migration copy test: a new migration triggers a copy before applying

### Implementation for US4

- [x] T058 [US4] `internal/backup`: SQLite copy with `VACUUM INTO`, TSDB snapshot, rollup copy, tar stream, `age` encryption, manifest, jobs in `backup_jobs`
- [x] T059 [US4] Automatic schedule, retention of copies, failure reporting; pre-migration hook in `internal/db`
- [x] T060 [US4] Restore: staging directory, verification, swap, restart; first-start restore path for the default admin session
- [x] T061 [US4] `internal/api`: `/backups`, `/backups/estimate`, `/backups/{id}`, `/backups/{id}/download`, `/restore`, all audited
- [x] T062 [US4] Translations for every US4 message code

**Checkpoint**: quickstart.md section 4 passes.

---

## Phase 7: User Story 5 — Configuration as a file (P3)

**Goal**: YAML export, previewed import, all or nothing.

**Independent Test**: quickstart.md section 5.

### Tests for US5 (write first, must fail)

- [x] T063 [P] [US5] Export tests: targets and settings present; users, history, built-in target and secret values absent; placeholders present
- [x] T064 [US5] Import tests: unchanged round trip shows no difference; edits show exactly the edits; objects absent from the file kept unless `remove_missing`; a stale `diff_hash` is refused; a failure midway changes nothing

### Implementation for US5

- [x] T065 [US5] `internal/configio`: export, parse, diff, hash, transactional apply, secret placeholders
- [x] T066 [US5] `internal/api`: `/config/export`, `/config/import/preview`, `/config/import/apply`, audited
- [x] T067 [US5] Translations for every US5 message code

**Checkpoint**: quickstart.md section 5 passes.

---

## Phase 8: Polish and cross-cutting

- [x] T068 [P] `bench/loadgen`: synthetic exporters with Essential-shaped series (about 217 per host), no real data
- [x] T069 `bench/run`: container-limited runs for the small and standard profiles, report against ADR-0011, `make bench-small` and `make bench-standard`
- [x] T070 `.github/workflows/release-bench.yml`: benchmark on release tags and on demand
- [x] T071 [P] Operator docs in `docs/`: install, first start, certificates, backups, restore, Grafana; English, with pt-BR through a language model
- [x] T072 Run quickstart.md end to end on the lab VM and record the results in the final PR
- [x] T073 Update the knowledge graph (graphify) after the merge

---

## Dependencies and execution order

- Phase 1 → Phase 2 → stories.
- US1 (Phase 3) before US2 (Phase 4): the API and auth are needed to manage targets and query.
- US3 depends on US2 (raw storage and query). US4 depends on US1 and, for metrics backups, on US3's
  archive layout. US5 depends on US1 and US2 (targets and settings are what it exports).
- Phase 8 benchmark needs US2 and US3; it can start once they are merged.

## Parallel examples

- Phase 1: T002, T003, T004, T005, T006 together after T001.
- Phase 2: T009, T010, T013, T014, T018 together; T011 then T012 then T015.
- US1: T019, T020, T022 together; then T023 and T024 together; then T025 to T027.
- US3: T042, T043, T044 together.

## Implementation strategy

- **MVP**: Phases 1 to 4 (Stories 1 and 2). Epiak is then usable as a secure, lightweight collector
  with a PromQL API.
- Then Story 3, Story 4, Story 5, polish, each merged to main after review and tests on the lab
  machine.
- Each task is implemented by a coding model from its description plus the referenced documents, reviewed
  here against the spec, the ADRs and the Karpathy guidelines, and merged only with green tests.
