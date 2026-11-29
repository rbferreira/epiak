---
description: "Tasks for spec 004, Web UI"
---

# Tasks: Web UI

**Input**: Design documents from `/specs/004-web-ui/`

**Prerequisites**: [plan.md](plan.md), [spec.md](spec.md), [research.md](research.md),
[data-model.md](data-model.md), [contracts/](contracts/), [quickstart.md](quickstart.md)

**Tests**: required. Each story's tests come first and must fail before its implementation. Server
routes get Go tests; UI logic gets Vitest tests; each story's flow gets a Playwright test against
the real binary. ADR-0009's confirmation items are tests.

## Format: `[ID] [P?] [Story] Description`

- **[P]**: can run in parallel (different files, no dependency on an unfinished task)
- **[Story]**: US1 to US7, as in spec.md

**Working rules for every task**: as specs 001 to 003 — build and test only on the lab machines;
SPDX header on every Go, TypeScript and CSS file; every visible text in both catalogs, translated
through a language model in small blocks; reserved example names and addresses only; no inline script or
style that the CSP would block. Code may be delegated to a coding model; review, tests and commits stay here.

---

## Phase 1: Foundation

- [x] T001 `web/app/`: Vite, React, TypeScript strict, ESLint (with the rule against JSX text outside `t()`), Vitest; `.nvmrc` with Node.js 22; SPDX header check extended to `.ts`, `.tsx` and `.css`
- [x] T002 [P] `internal/webui`: embed `dist/`, the not-built page in both languages when `index.html` is missing, `/assets/*` immutable, the client-route fallback with `no-store`, security headers (research R1, R2); tests for the fallback, the excluded prefixes and the headers
- [x] T003 [P] `make ui` and `make ui-check` (`scripts/budget.mjs`, `scripts/licenses.mjs`, catalog key parity, research R12, R13); the CI job builds the UI before the Go build, and `make check` runs `ui-check` when Node.js is present
- [x] T004 UI shell: router with lazy routes, i18next with `en.json` and `pt-BR.json`, theme tokens (light, dark, system, manual switch), layout with the advanced menu, time display with the UTC switch, severity badge (name and color)
- [x] T005 API client: typed calls, CSRF header, `If-Match` from `version`, error codes shown with the server's message, 401 → `/login?next=` (same-origin path only), 403 explained
- [x] T006 Tests first, then: `GET /me` gains `csrf_token` and `kind`; login, password change (a `must_change_password` user held there), the automatic backup's password shown once with copy, restore from a backup at the first start, logout; remove `web/setup` and its route
- [x] T007 Migration `0004_ui.sql`: `users.utc`, `pinned_charts`, `panels`; panels excluded from export; migration test from schema 3; `PATCH /users/{id}` accepts `utc` from the user themself

## Phase 2: User Story 2 — the overview at a glance (P1)

- [x] T008 [US2] Tests first: the event hub (publish, bounded buffers, a slow subscriber closed with `bye slow`, the 64-stream limit, `bye` on session end); `/events` framing and the 15 s comment; `GET /overview` at 500 hosts and 2,500 checks (one query per table, response under the latency limit in the Go benchmark)
- [x] T009 [US2] `internal/events` and `GET /events`; the incident engine publishes `state` and `incident` changes; the API publishes `config` changes
- [x] T010 [US2] `GET /overview` (research R5)
- [x] T011 [US2] Overview screen: all-is-well banner, incidents by severity, the object list (problems first, windowed), search by name, filter by label; live through events, refetch on reconnect, not-live banner and 30 s polling (FR-008); Vitest for sorting and filters; Playwright: a state change on screen within 5 s

## Phase 3: User Story 1 — an incident from a phone (P1)

- [x] T012 [US1] Playwright first, on a 390×844 viewport and by keyboard: open `/incidents/{id}` with no session → login → the incident page; "I'm on it"; maintenance for 30 minutes; the viewer sees no actions; resolution shown without reload
- [x] T013 [US1] Incident page: failed object, severity, state, start, impacted objects, timeline; "I'm on it" (`POST /incidents/{id}/ack`); maintenance from the incident with durations (`POST /maintenance`), with the confirmation of FR-014 for an object with dependents; resolved and removed-object states
- [x] T014 [US1] Incidents list (open and recent) and the phone layout of the incident flow (one-handed, no zoom)

## Phase 4: User Story 3 — a host's page and its charts (P1)

- [x] T015 [US3] Tests first: a target attached to a host stores `host="<name>"`, overwriting the exporter's; targets with no host unchanged (research R6)
- [x] T016 [US3] `internal/collect`: the `host` label on a host's targets
- [x] T017 [P] [US3] `Chart` component around uPlot: step from width (research R8), resolution caption, approximation warning, drag to zoom and back, periods and custom range; Vitest for the step and the caption
- [x] T018 [US3] Host page: state, checks, dependencies, labels, agent, recent incidents, the six charts of research R7 (empty ones left out; none → how to get metrics); host actions for operators with confirmation and run status; install command for administrators
- [x] T019 [US3] Check page: state, recent results, response-time chart, incidents
- [x] T020 [US3] Playwright: the host page across 1 h to 5 y with each chart naming its resolution; a five-year series of mixed raw data and rollups stays interactive on the phone viewport (SC-007)

## Phase 5: User Story 4 — first start and the first host (P2)

- [x] T021 [US4] Playwright first: fresh server → password → first steps → add a host with ping → add a host and copy the agent command → add a Telegram channel → send a test (against a fake Telegram API)
- [x] T022 [US4] Empty-overview first steps (FR-017); add-host screen (ping, agent install command, exporter target); add-Telegram-channel screen with "send test"; the secret field rule of FR-016

## Phase 6: User Story 5 — panel mode (P2)

- [x] T023 [US5] Tests first: code single use (twice → refused), expiry at 10 minutes (fake clock), concurrent claims (only one wins); a panel session allowed only its four routes (every other → 403 `panel_read_only`); revocation refuses the next request and closes the panel's streams with `bye revoked`; `last_seen_at` throttled to once a minute; audit entries
- [x] T024 [US5] `internal/panels`, the panel principal in `internal/auth`, the routes of the contract; the panel's event stream filtered as data-model.md says
- [x] T025 [US5] `/panel` (claim from the fragment, full-screen overview readable from a distance, the not-live and revoked states with the time of the last update) and `/panels` (create with the link shown once and a copy button, list, revoke with confirmation); Playwright: claim, a second claim refused, revoke → revoked within 1 minute

## Phase 7: User Story 6 — availability report (P3)

- [x] T026 [US6] Report screen over `GET /availability`: period, objects, outages, maintenance excluded; CSV built in the browser from the same response; Vitest: CSV matches the response

## Phase 8: User Story 7 — My charts and Explore (P3)

- [x] T027 [US7] Tests first: pinned charts per user (another user's id → 404), the 50 limit, kind and fields agreeing, PromQL parsed on save, reorder in one transaction, a removed host's chart kept
- [x] T028 [US7] `internal/charts` and the `/me/charts` routes
- [x] T029 [US7] "pin" on every chart; "My charts" grid with drag to reorder (keyboard reorder too); Explore in the advanced menu with suggestions from `/labels`, `/label/{name}/values` and `/series`, the limit errors, pin; Playwright: pin three, reorder, a second browser sees the same order

## Phase 9: Polish and cross-cutting

- [x] T030 [P] axe on every screen in Playwright (no serious violation); the keyboard walk of the incident flow; contrast of both themes at WCAG 2.2 AA
- [x] T031 [P] "My settings": password, language, UTC switch, this device's theme
- [x] T032 Translate the catalogs (pt-BR) through a language model; `make ui-check` green
- [x] T033 Browsing load in `bench/run/run.sh` (research R15): three users, three event streams, p95 checks of the overview (300 ms), the 24 h host page (500 ms) and the 30-day host page (2 s); run both standard profiles on the lab CT and on the Raspberry Pi
- [x] T034 [P] Guide `docs/guide/ui.md` (screens, phone flow, panel mode) in English and Brazilian Portuguese; README links
- [ ] T035 Run quickstart.md end to end on the lab, the incident flow on the maintainer's phone; record results in the pull request
- [x] T036 Update the project status notes, the roadmap page and the knowledge graph

## Dependencies

- T001–T007 come first; T005 precedes every screen; T007 precedes T023–T029.
- T008–T010 precede T011, T013 and T025 (events and the overview).
- T015–T016 precede T018; T017 precedes T018–T020, T029.
- Phases 5 to 8 can proceed in parallel once Phase 4's `Chart` exists.
- T033–T036 come last.
