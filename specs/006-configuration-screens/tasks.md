# Tasks: Configuration Screens

**Input**: design documents in `specs/006-configuration-screens/`

**Tests**: requested by the spec (FR-001's coverage test, SC-003's accessibility check) and the
quickstart; written with the code they cover.

**Organization**: the plan's delivery order. Phase 2 (router, form pieces, coverage test) serves
every story; each story phase then adds its screens. Every new file starts with the repository's
header (`// Copyright The Epiak Authors`, `// SPDX-License-Identifier: Apache-2.0`); every string
goes into both `web/app/src/locales/en.json` and `pt-BR.json`; every screen follows
`docs/design/DESIGN.md` §4 *Settings and forms* (title and a sentence on the left, controls in a
panel on the right, a choice is a row) and uses tokens only.

## Phase 1: Setup

- [x] T001 Move the app to a data router: `createBrowserRouter(createRoutesFromElements(...))` with the same route tree and `RouterProvider`, no route renamed; every existing Vitest and Playwright test passes unchanged, in web/app/src/App.tsx (research R4)
- [x] T002 Add the Settings area skeleton: a lazy route `/settings` with an index of sections (in the order of the spec's stories, admin-only sections hidden from operators and viewers), `/settings/me` kept as the first section, and the rail's settings entry pointing to `/settings`, in web/app/src/routes/settings/Index.tsx, web/app/src/App.tsx, web/app/src/components/places.ts (R13)

## Phase 2: Foundational (blocking every story)

- [x] T003 `useForm<T>(loaded)` in web/app/src/forms/useForm.ts: keeps `loaded` (with `version`), `draft`, `dirty` (draft ≠ loaded), `errors` (field → message); `submit(fn)` maps an `ApiError` whose `fields.field` names a field to that field (with the API's translated message) and any other to a form-level error; a 409 `version_conflict` sets `conflict` to the current object read again (data-model.md *Form draft*, R3, R5)
- [x] T004 [P] Vitest for useForm in web/app/src/forms/useForm.test.ts: dirty tracking, a field error placed under its field and the draft kept, a form-level error, a 409 `version_conflict` producing `conflict` and the changed-field list
- [x] T005 [P] `useUnsaved(dirty)` in web/app/src/forms/useUnsaved.tsx: `useBlocker` with the design system's confirmation dialog ("Leave without saving?"), plus `beforeunload` while dirty (R4)
- [x] T006 [P] `Conflict` panel in web/app/src/forms/Conflict.tsx: lists the fields where current ≠ loaded, with their two values, and two actions: "Reload theirs" and "Save mine over theirs" (sends with the current version) (R5)
- [x] T007 [P] Field components in web/app/src/forms/fields.tsx, extending components/Field.tsx: `TextField`, `NumberField` (with unit and range from the API), `Select`, `Toggle`, `DurationField` (seconds shown as `1m 30s`), `LabelsField` (key=value rows, add and remove), each with its hint, an example, and its error under it; widths per DESIGN.md (at most 320 px)
- [x] T008 [P] `SecretField` in web/app/src/forms/SecretField.tsx: shows "set" or "not set" from `has_secret`; "Replace" opens an input sent only when typed; "Remove" sends an empty value; never shows a value (R6, FR-005)
- [x] T009 [P] `Confirm` dialog (removals and other consequences) in web/app/src/forms/Confirm.tsx: names the object and lists what goes with it and what is kept (spec 004 FR-014), the remove button in `--crit` text only
- [x] T010 `screens.json` in web/app/src/api/screens.json: one entry per write route the UI already sends today (R1's list: `POST /hosts` → `routes/NewHost.tsx`, `POST /proxmox/clusters` → `routes/NewCluster.tsx`, …), keys as `"METHOD /path"` without the `/api/v1` prefix (data-model.md *Screen coverage map*)
- [x] T011 `TestEveryWriteHasAScreen` in internal/api/screens_test.go: build the API as other tests do, keep the POST, PUT, PATCH and DELETE routes of `Routes()` with the prefix removed, read `web/app/src/api/screens.json`; fail listing every write without an entry, every entry that is not a registered route, and every entry whose file does not exist or does not contain the route's static path (the part before the first `{`). Expected to fail until Phase 9 lists everything; mark it `t.Skip` with the count of missing writes until T058, so `make check` stays green (R2)

## Phase 3: User Story 1 - Change what is checked (P1) 🎯 MVP

**Goal**: hosts and checks edited, added and removed from their pages. **Independent test**: quickstart steps 2 and 3.

- [x] T012 [US1] Host edit on the host page (`?edit=1`, Edit button for admins) in web/app/src/routes/HostForm.tsx, used by web/app/src/routes/Host.tsx: address, labels (`LabelsField`), host check, dependencies (a picker of hosts, the host itself excluded), package (reusing PackageChoice), sent as `PATCH /hosts/{name}` with `If-Match`; `NewHost.tsx` stays the add screen (its ping, agent or exporter choice is a first-five-minutes flow, not an edit)
- [x] T013 [US1] Remove a host from its page with `Confirm` ("its checks and agent go; its history is kept"), `DELETE /hosts/{name}`, then back to `/hosts`, in web/app/src/routes/Host.tsx
- [x] T014 [US1] Check form in web/app/src/routes/CheckForm.tsx: type chosen first (ping, TCP, DNS, HTTP(S), TLS), then only that type's fields with the API's defaults filled in; HTTP: method, URL, headers (key=value rows), body, expected status, expected text, follow redirects; secret via `SecretField`; "More": interval, timeout, confirmation, severity, flapping, micro-outages, reminders, dependencies, enabled. Create (`POST /checks` from "Add check" on a host) and edit (`PATCH /checks/{id}` from the check page)
- [x] T015 [US1] Remove a check from its page with `Confirm` (`DELETE /checks/{id}`), in web/app/src/routes/Check.tsx
- [x] T016 [US1] Per-host threshold values on the host page: each package threshold with the package's value and the host's, set (`PUT /thresholds/{id}/hosts/{name}`) or back to the package's (`DELETE`), in web/app/src/routes/HostThresholds.tsx
- [x] T017 [P] [US1] Vitest for the check form's type switch and defaults in web/app/src/routes/CheckForm.test.ts
- [x] T018 [US1] Add the writes of this phase to web/app/src/api/screens.json

## Phase 4: User Story 2 - Who is told, and how (P1)

**Goal**: channels and package thresholds. **Independent test**: quickstart step 4.

- [x] T019 [US2] Channels section in web/app/src/routes/settings/Channels.tsx: list (kind, language, enabled, last delivery from `GET /deliveries`), "Add" opening NewChannel (Telegram or webhook; a webhook's generated secret shown once with `CopyText`)
- [x] T020 [US2] Channel page in web/app/src/routes/settings/Channel.tsx: name, language, chat or URL, bot token via `SecretField`, enabled; send a test (`POST /channels/{id}/test`, the delivery's outcome shown); remove with `Confirm`
- [x] T021 [US2] Template editor on the channel page in web/app/src/routes/settings/Templates.tsx: one tab per event from `GET /templates`, the variables listed beside it, preview via `POST /channels/{id}/preview` 300 ms after typing stops, in the channel's language; a template error shows the API's message naming what is wrong; only Telegram channels have messages (a webhook sends JSON, and the API refuses templates on it); "Back to the default" clears the event's template (R8, FR-006)
- [x] T022 [US2] Package thresholds section in web/app/src/routes/settings/Thresholds.tsx: by package, each threshold with value and unit, duration, margin, severity, enabled, sent as `PATCH /thresholds/{id}`; a host's own values stay on its page (the API lists overrides per host, not per threshold)
- [x] T023 [P] [US2] Vitest for the preview debounce and the template error placement in web/app/src/routes/settings/Templates.test.ts
- [x] T024 [US2] Add the writes of this phase to web/app/src/api/screens.json

## Phase 5: User Story 3 - Planned work (P2) and bulk changes (FR-008)

**Goal**: the maintenance screen and bulk labels and maintenance. **Independent test**: quickstart step 5.

- [x] T025 [US3] `POST /maintenance/preview` in internal/api/monitoring.go: decode `maintenanceInput`, require `object` and `kind` as create does, build the `inventory.Window` with `in.apply`, validate it with the same function `Windows.Create` uses (extract it if it is inside Create), answer `{"runs": [...]}` with up to five `{starts_at, ends_at}` from now in `Windows.Location()` (next start, then the next after its end), `access{perm: auth.PermOperate}`, as the maintenance writes; stores and records nothing; also every run of the next 31 days, for the calendar (contracts/rest-api.yaml)
- [x] T026 [P] [US3] API tests in internal/api/monitoring_test.go: weekly Sunday 02:00 for 2 h gives five Sundays; cron `0 3 1 * *` gives five firsts of month; an invalid cron gives the create's field error; an operator is refused; nothing is stored
- [x] T027 [US3] Maintenance section in web/app/src/routes/settings/Maintenance.tsx: list (object, kind, next start, active now with "End now"), create and edit form (object picker, once / weekly / monthly / cron, start, duration, note) showing the preview's runs as they change, a 30-day calendar strip of every window's runs; "End now" (a switch, or a one-off window running) sends `PATCH /maintenance/{id}` with `active: false` or `ends_at` now; a recurring window is ended by removing or editing it; remove with `Confirm`
- [x] T028 [US3] `runBulk(objects, fn)` in web/app/src/forms/bulk.ts: at most four calls at once, per-object done or failed with the API's message (data-model.md *Bulk run*, R7)
- [x] T029 [P] [US3] Vitest for runBulk in web/app/src/forms/bulk.test.ts: concurrency never above four, a failure does not stop the rest, results in the input order
- [x] T030 [US3] Selection and `BulkBar` on the hosts list in web/app/src/routes/Hosts.tsx and web/app/src/forms/BulkBar.tsx: a checkbox column, "Add label", "Remove label" (`PATCH /hosts/{name}` with the merged labels and the host's version), "Maintenance…" (one `POST /maintenance` per host); progress, then the failures with their reasons; a bottom sheet under 760 px
- [x] T031 [US3] Selection and "Maintenance…" on a host's checks list (checks have no labels) in web/app/src/routes/Host.tsx
- [x] T032 [US3] Add the writes of this phase to web/app/src/api/screens.json

## Phase 6: User Story 4 - People, access and the server itself (P2)

**Goal**: users, tokens, settings, TLS. **Independent test**: quickstart step 6.

- [x] T033 [US4] `POST /tls/check` in internal/api/settings.go: the same body and validation as `PUT /tls` without installing (add a `Check` beside `Certs.Install` in internal/tlscert if the validation is not separable), answering what `GET /tls` would describe; `access{perm: auth.PermAdmin}`; nothing recorded (R10)
- [x] T034 [P] [US4] API tests in internal/api/settings_test.go: a matching pair answers its names and expiry and the served certificate is unchanged; a mismatched pair gives the same error as `PUT /tls`
- [x] T035 [US4] Users section in web/app/src/routes/settings/Users.tsx: list, add (username, role, password, language), change role, disable, remove; the API's refusal to remove or demote the last enabled administrator shown as its message
- [x] T036 [US4] API tokens section in web/app/src/routes/settings/Tokens.tsx: list (name, role, created, last used), create (value shown once with `CopyText` and the sentence that it will not be shown again), revoke with `Confirm`
- [x] T037 [US4] Server settings section in web/app/src/routes/settings/Server.tsx: every field of `GET /settings` with its range and unit; public URL; time zone; retentions; the backup password (BackupPassword component); a shorter retention compares with `GET /status` storage `raw_oldest` and each level's `oldest` and says what will be deleted, with dates, before saving (R11)
- [x] T038 [P] [US4] Vitest for the retention consequence in web/app/src/routes/settings/retention.test.ts: longer says nothing; shorter than the oldest data names the date; history retention null means kept forever
- [x] T039 [US4] TLS in web/app/src/routes/settings/Tls.tsx: the current certificate (names, issuer, expiry, fingerprint); upload a certificate and key (files or pasted), `POST /tls/check` shows the new one and says current sessions end; "Install" sends `PUT /tls`, then the login
- [x] T040 [US4] Add the writes of this phase to web/app/src/api/screens.json

## Phase 7: User Story 5 - Backups, moving and configuration files (P2)

**Goal**: backups, restore, export and import. **Independent test**: quickstart step 7.

- [x] T041 [US5] Backups section in web/app/src/routes/settings/Backups.tsx: list (kind, parts, size, when, download link to `GET /backups/{id}/download`); "Back up now" with the parts, the estimate (`POST /backups/estimate`) and the password required; progress read from `GET /backups/{id}` until done; the automatic backup's schedule and parts through `PATCH /settings`
- [x] T042 [US5] Restore from the backups section (a backup on the server or an uploaded file; the first-start Restore.tsx stays as it is), in web/app/src/routes/settings/Backups.tsx: says everything is replaced, that a backup is taken first and that sessions end; sends `confirm=true`; then the login. Not driven in the browser tests: it restarts the server under test; the API's restore tests cover it
- [x] T043 [US5] Configuration file section in web/app/src/routes/settings/ConfigFile.tsx: "Export" (link to `GET /config/export`); import: choose a file, `POST /config/import/preview` lists what is added, changed and removed per kind; "Apply" sends `POST /config/import/apply` with the preview's hash; nothing changes before Apply
- [x] T044 [US5] Add the writes of this phase to web/app/src/api/screens.json

## Phase 8: User Story 6 - Agents and the audit log (P3)

**Goal**: agent updates and the audit log. **Independent test**: quickstart step 8.

- [x] T045 [US6] Agents section in web/app/src/routes/settings/Agents.tsx: agents from `GET /agents` with version against the server's, the older ones first with "Update" (`POST /hosts/{name}/agent/update`) and "Update all" (`POST /agents/update`); while any update runs, read `GET /agent-updates` every 3 s and on each `config` event, showing wave, progress and outcome (R12)
- [x] T046 [US6] Audit log section in web/app/src/routes/settings/Audit.tsx: filters by user, action and period (the existing RangePicker), rows with when, who, action, object and details, paged as the API pages
- [x] T047 [US6] Proxmox VE clusters section in web/app/src/routes/settings/Clusters.tsx: list with status; "Add" opens NewCluster; a cluster page to change URL, token (`SecretField`), fingerprint and interval, test (`POST /proxmox/clusters/{name}/test`), remove with `Confirm` (its hosts unlinked, kept)
- [x] T048 [US6] Collection targets section in web/app/src/routes/settings/Targets.tsx: list, create, edit (URL, host, labels, interval, auth via `SecretField`, kept series), remove
- [x] T061 [US6] Rename a pinned chart (`PATCH /me/charts/{id}`, the one write of spec 004 without a screen) in web/app/src/routes/MyCharts.tsx
- [x] T049 [US6] Add the writes of this phase to web/app/src/api/screens.json

## Phase 9: Polish

- [x] T050 [P] Playwright story 1 in web/app/e2e/settings.spec.ts: edit a host's label, add an HTTP check with a header and expected text, an invalid URL kept with its message, remove a check; two pages and a 409 `version_conflict` showing the conflict
- [x] T051 [P] Playwright stories 2 and 3 in web/app/e2e/settings.spec.ts: a webhook channel created (secret shown once), template preview follows typing; a weekly window with its five runs before saving; bulk maintenance on three hosts
- [x] T052 [P] (the TLS refusal tested with an invalid pair; the agents' live waves need an agent older than the server, checked in the quickstart) Playwright stories 4 to 6 in web/app/e2e/settings.spec.ts: a token shown once, a shorter retention warning, a mismatched TLS pair refused, a configuration import preview, the audit log filtered
- [x] T053 Leaving a dirty form asks first, in-app and on reload, in web/app/e2e/settings.spec.ts
- [x] T054 axe on every new screen at 1280 and 390 px wide, no serious or critical violation (SC-003), in web/app/e2e/settings.spec.ts
- [x] T055 [P] The guide: a "Configuration" section in docs/guide/ui.md and docs/guide/pt-BR/ui.md (where each thing is set, bulk changes, the template editor, files for export and import)
- [x] T056 [P] Both catalogs complete (the existing parity test passes) in web/app/src/locales/en.json and web/app/src/locales/pt-BR.json; pt-BR written with each phase
- [x] T057 First-load JavaScript within spec 004's budget (`make size`); every section a lazy chunk
- [x] T058 Remove the `t.Skip` of T011: `TestEveryWriteHasAScreen` passes with every write listed (SC-001), in internal/api/screens_test.go
- [x] T059 (steps 1 to 7 and 9 done by the browser and API tests on the lab, 2026-10-26; step 8 done on production's 20 agents with releases v0.0.2 and v0.0.3, which found PR #29; a read-only pass over every screen and edit form with production's data found PR #28) Quickstart run on the lab, steps 1 to 9; step 10 (someone new, under 2 minutes each, SC-002) with the maintainer; step 10 done by the maintainer on production, 2026-10-28: the check and the window each in under 2 minutes, without the guide
- [x] T060 the project status notes: spec 006 implemented

## Dependencies

- Phase 1 → Phase 2 → stories. Stories 1 to 6 depend only on Phase 2 and can go in any order; the
  plan's order is 1, 2, 3, 4, 5, 6.
- T025 before T027; T028 before T030 and T031; T033 before T039; T003 to T009 before any form.
- T058 last among code tasks: it needs every phase's `screens.json` entries.

## Parallel examples

- Phase 2: T004 to T009 together after T003 (different files).
- Story 3: T026 and T029 while T027 and T030 are written.
- Polish: T050, T051, T052, T055, T056.

## Implementation strategy

MVP is Phases 1 to 3: hosts and checks edited from their pages, the most frequent configuration.
Each later phase is one pull-request-sized increment that adds its writes to `screens.json`, so the
coverage test's skip count falls with every merge until T058 turns it on.
