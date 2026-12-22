# Tasks: Insights

**Input**: design documents in `specs/008-insights-screen/`

**Tests**: requested by the spec (SC-001, the hand count) and the quickstart; written with the code
they cover.

**Organization**: the plan's delivery order. The computation (Phase 2) serves every story; each story
phase then adds its server figures, if any, and its part of the screen.

## Phase 1: Setup

- [x] T001 Create package `internal/insights` with the file header of the repository (`// Copyright The Epiak Authors`, `// SPDX-License-Identifier: Apache-2.0`) and a package doc comment pointing to specs/008-insights-screen/research.md, in internal/insights/insights.go

## Phase 2: Foundational (the report, blocking every story)

- [x] T002 Define the report types exactly as data-model.md (Report, Range, Figure `{value, previous}` with JSON nulls, Duration `{mean_s, median_s, p90_s, count, previous_mean_s}`, ObjectRow, LabelRow, overview, reliability, by_label) and `Params{From, To time.Time; UTC bool; Search, Label, LabelKey string}` in internal/insights/report.go
- [x] T003 Load rows in internal/insights/load.go: incidents opened before `to` and not resolved before previous_from (so one that spans the period counts), or `state != 'resolved'`, plus, for re-opening, incidents opened up to 24 h after `to`; per-incident impact counts from `incident_impacts`; sent deliveries (`state = 'sent'`, `incident_id` not null, `event != 'test'`) with `sent_at` in [previous_from, to); the oldest `opened_at` kept, for "no comparison" (R6). Read through `db.DB.Read()`
- [x] T004 Objects and labels in internal/insights/objects.go: from `inventory.Store.Nodes` and `ListHosts`, map a root key to its host (base key before `/notice` or `/blips`, then the parent of kind `host`) and the host's labels; mark keys not in the inventory as removed (R7); match the search (case-insensitive substring of the display name) and the label filter `key=value` (R7)
- [x] T005 Time helpers in internal/insights/buckets.go: zone (`settings.Location()` or UTC, R4), granularity hour when `to - from` ≤ 48 h else day, every bucket key of the period (`YYYY-MM-DD` or `YYYY-MM-DDTHH:00`), hour of day and weekday (0 is Monday) of an instant (R8); previous period and clamping to the retention limit (R6)
- [x] T006 Statistics in internal/insights/stats.go: nearest-rank percentile (rank ⌈p·n⌉), Duration from samples in seconds (nulls when empty), ratio with null on a zero denominator (R5)
- [x] T007 Counting rules in internal/insights/rules.go, as research.md R2: counted = `resolution != 'merged'`; recovery samples only `resolution = 'recovered'`; take samples only `notified = 1` with `acknowledged_at`; between-failure gaps per root inside the period; "fix did not hold" = another counted incident of the same root opened in (resolved_at, resolved_at + 24 h]; time down = overlap with the period, open incidents up to now
- [x] T008 `Compute(ctx, d *db.DB, inv *inventory.Store, loc *time.Location, retention time.Duration, p Params) (Report, error)` assembling Range and calling the section builders, in internal/insights/insights.go
- [x] T009 Hand-count test `TestComputeHandCount` in internal/insights/insights_test.go: the fixed 60-day history of quickstart.md section 1 written into a test database (`db.Open` on a temp dir, inventory with two hosts and labels), every figure asserted with its arithmetic in a comment
- [x] T010 [P] Rule tests in internal/insights/rules_test.go: merged counted once; removed and no_data out of recovery, between and fix figures; open incident not in recovery; re-open at 24 h exactly counts and at 24 h + 1 s does not; same-instant resolve and re-open
- [x] T011 [P] Bucket and zone tests in internal/insights/buckets_test.go: 48 h hourly and 49 h daily; empty days present; a DST change in `America/Sao_Paulo`-like zone (use a fixed-offset change built with `time.FixedZone` pairs) keeps one bucket per local day; UTC vs local shifts hours
- [x] T012 `GET /insights` in internal/api/insights.go: register with `access{perm: auth.PermRead}`, parse `from`, `to` (RFC 3339, `to` after `from`, else `400 invalid_period`), `tz` (`local`|`utc`, else `400 invalid_input`), `label` (must contain `=`, else `400 invalid_input`), `search`, `label_key`; call `insights.Compute`; write JSON. Register in the API's route setup next to `registerAvailability`
- [x] T013 Panel sessions refused on `/insights` with `403 panel_read_only` (the panel allow list of spec 004 already refuses routes not listed; add a test that proves it) in internal/api/insights_test.go
- [x] T014 [P] API tests in internal/api/insights_test.go: parameter errors, viewer allowed, token allowed, `filtered` true with a label, `by_label` present only with `label_key`

**Checkpoint**: the figures are usable through the API.

## Phase 3: User Story 1 - How did this month go? (P1) 🎯 MVP

**Goal**: counts, change from the previous period, when incidents happen, what produces them.
**Independent test**: quickstart section 3, steps 1 and 7.

- [x] T015 [US1] Overview section builder in internal/insights/overview.go: opened, resolved (Figures with previous), open_now, series per bucket {opened, resolved}, by_hour[24], by_weekday[7], by_severity, top_objects (≤10), top_labels (≤10, `key=value`)
- [x] T016 [P] [US1] Typed client call and types for `/insights` in web/app/src/api/client.ts (or the module where other report calls live)
- [x] T017 [P] [US1] URL state, period presets (24 h, 7 d, 30 d default, 90 d, 12 months, custom; FR-001), change words ("+12% vs previous 30 days", "no comparison"), duration formatting in web/app/src/routes/insights-data.ts, with tests in web/app/src/routes/insights-data.test.ts
- [x] T018 [US1] Screen skeleton in web/app/src/routes/Insights.tsx and Insights.module.css: title, period picker (RangePicker), tabs (Segmented: Overview, Reliability, By object, By label) bound to the URL, loading and error states, "no incidents in this period" in words
- [x] T019 [US1] Overview tab: three counts with change in `--muted` text; opened/resolved chart (Chart, series colors); hour-of-day and weekday bars (uPlot bar paths); severity counts as words and numbers; top objects (links) and top labels; open-now count in its severity color only when non-zero (FR-017), in web/app/src/routes/Insights.tsx
- [x] T020 [US1] Lazy route `/insights` in web/app/src/App.tsx and navigation entry between Incidents and Availability in web/app/src/components/Layout.tsx
- [x] T021 [P] [US1] Strings `insights.*` (labels, tabs, periods, change words, definitions of opened, resolved, open now) in web/app/src/locales/en.json and web/app/src/locales/pt-BR.json

## Phase 4: User Story 4 - What did Epiak spare us? (P2, shares the Overview tab)

**Goal**: noise avoided beside messages sent. **Independent test**: quickstart section 1 (noise figures) and section 3 step 1.

- [x] T022 [US4] Noise builder in internal/insights/noise.go per research.md R3: impacts_joined, unstable_changes and unstable_incidents (`changes > 0`), short_failures (first number of reason `@blips|N|W`, roots ending `/blips`) and micro_outage_incidents, maintenance_silenced (`notified = 0`, `severity != 'info'`, counted, not open now in maintenance), messages_sent; each with previous
- [x] T023 [US4] Engine-pinning test in internal/insights/noise_test.go: drive `internal/incident` (test helpers of engine_test.go) through an incident opened and resolved in maintenance (counted as silenced) and one that outlives its window (not counted)
- [x] T024 [US4] Noise block on the Overview tab with one definition sentence per figure ("at least N" for short failures) in web/app/src/routes/Insights.tsx and both catalogs

## Phase 5: User Story 2 - How fast do we react and recover? (P1)

**Goal**: recovery and response times, between failures, fix did not hold, share taken. **Independent test**: quickstart section 1 (reliability figures) and section 3 step 2.

- [x] T025 [US2] Reliability builder in internal/insights/reliability.go: recover and take Durations with previous mean, take_by_severity with taken_share, between_failures, fix_did_not_hold {failed, resolved}, taken_share {taken, notified}, per_day, trend per bucket with nulls on empty buckets
- [x] T026 [US2] Reliability tab: KPI blocks (mean big, median and p90 beside), trend chart with breaks on nulls, per-severity table, "How these are measured" definitions, in web/app/src/routes/Insights.tsx and both catalogs

## Phase 6: User Story 3 - What keeps failing? (P2)

**Goal**: by object and by label tables with CSV. **Independent test**: quickstart section 3 steps 3 and 4.

- [x] T027 [US3] By object rows in internal/insights/objects.go (or byobject.go): ObjectRow per root of an incident in the period, `removed` for keys not in the inventory
- [x] T028 [US3] By label in internal/insights/bylabel.go: `label_keys` always; when `label_key` is set, LabelRow per value plus the null row, carrying_share, series of the top 5 values
- [x] T029 [US3] By object tab (sortable columns, name filter, proportional bar behind the count, row links unless removed) and By label tab (key picker from `label_keys`, table, series chart), CSV download of both built in the browser like Availability.tsx, in web/app/src/routes/Insights.tsx; CSV builders tested in insights-data.test.ts

## Phase 7: User Story 5 - Narrow it to part of the environment (P3)

**Goal**: search and label filter for every figure, carried in the link. **Independent test**: quickstart section 3 step 5.

- [x] T030 [US5] Search and label inputs as on the overview (label choices from `label_keys` × values seen), sent as `search` and `label`, kept in the URL, "filter on" note when `range.filtered`, in web/app/src/routes/Insights.tsx
- [x] T031 [US5] Filter test in internal/insights/insights_test.go: with `label=role=db`, every section counts only matching roots, noise and messages included

## Phase 8: Polish

- [x] T032 [P] Playwright web/app/e2e/insights.spec.ts: seeded incidents through the test server helper, desktop and 390 px phone (no horizontal scroll), URL round trip, CSV download, axe
- [x] T033 [P] Benchmark: seed five years of synthetic incidents (about 20 a day) before the run and add Insights requests (30 days, 12 months, five years) to the browsing load with a p95 check under 2 s, in bench/run/run.sh and bench/run/browse.py
- [x] T034 [P] Guide: an Insights section in docs/guide (English and Brazilian Portuguese), where the UI screens are described
- [ ] T035 `make check` green (headers, lint, test, vuln, licenses, size, ui-check), `npx graphify hook-rebuild`, quickstart walked through

## Dependencies

- Phase 2 blocks everything. T012 needs T008. T009 needs T002 to T008 and the section builders it asserts (extend it as each story lands).
- US1 (Phase 3) is the MVP. US4 builds on the Overview tab of US1. US2, US3 and US5 depend only on Phase 2 and the screen skeleton (T018).

## Parallel examples

- Phase 2: T010 and T011 alongside T007 and T008 once T005 and T006 exist.
- US1: T016, T017 and T021 in parallel, then T018 to T020.
- Polish: T032, T033 and T034 in parallel.

## Implementation strategy

MVP is Phases 1 to 3: the API and the Overview tab. Then US4 (same tab), US2, US3, US5, polish. Each
phase ends with its tests green and a commit.
