# Tasks: AI assistance

**Input**: design documents in `specs/010-ai-assistance/`

**Tests**: requested (spec SC-001 to SC-008, the user's request): `go test -race` per package, the
preview equal to the sent body, no request with AI off, the MCP tool/route/screen test, Vitest,
Playwright with axe, the benchmark storm. Written with the code they cover.

**Organization**: the plan's delivery order. Phase 2 (migration, the fake provider) serves every
story; each story phase is then complete through the API and on screen. Every new Go file starts with
the repository's header (`// Copyright The Epiak Authors`, `// SPDX-License-Identifier: Apache-2.0`);
every user-facing string goes into both catalogs (`locales/` for the server, `web/app/src/locales/`
for the UI); every screen follows `docs/design/DESIGN.md` and uses spec 006's form pieces.

## Phase 1: Setup

- [x] T001 Create the packages with their doc comments only: internal/ai/doc.go ("the one AI provider of ADR-0016, its client, queue and features"), internal/cause/doc.go ("an incident's probable cause found by rules, spec 010 research R5"), internal/mcp/doc.go ("the Model Context Protocol endpoint, calling the public API's own handlers")

## Phase 2: Foundational (blocking every story)

- [x] T002 Migration internal/db/migrations/0008_ai.sql with `ai_provider` (id = 1 check, kind `ollama`|`openai`, base_url, model, key_sealed BLOB NULL, version, updated_at, updated_by), `ai_features` (feature primary key `probable_cause`|`incident_summary`|`draft_rewrite`, enabled default 0, model default '', raw_metrics default 0, version, updated_at, updated_by; the three rows inserted), `ai_calls` (id, at, feature, model, trigger, incident_id NULL, entry_id NULL, tokens_in, tokens_out, duration_ms, outcome `done`|`failed`|`skipped`, reason; index on at), `incident_causes` (incident_id primary key referencing incidents ON DELETE CASCADE, found_at, candidates TEXT JSON, model_text NULL, model NULL, model_at NULL), `cause_ratings` (incident_id primary key ON DELETE CASCADE, verdict `up`|`down`, source, rated_by, rated_at), `ai_summary_cursor` (one row, last incident id) — data-model.md; the migration test in internal/db passes
- [x] T003 [P] Fake provider in internal/ai/aitest/aitest.go: an `httptest.Server` answering `POST /chat/completions` with a configurable text, delay, status code and usage, recording every request body; `Count()`, `Bodies()`, `InFlightMax()`; used by Go tests, the benchmark and the quickstart (a `cmd`-less `Serve(addr)` helper for the lab)
- [x] T004 Prune `ai_calls`, `incident_causes` and `cause_ratings` with the incidents' history in the existing history pruner (find it with `HistoryRetention`), and include the new tables in backups if backups list tables (check internal/backup), with a test in the pruner's test file

## Phase 3: User Story 1 - The probable cause, with no AI (P1) 🎯 MVP

**Goal**: candidates found at opening, stored, in the bundle, on the incident and in the opening message. **Independent test**: quickstart step 2.

- [x] T005 [US1] Candidate types and store in internal/cause/cause.go: `Candidate{Kind (dependency|nearby|change|metric), At, Params, Ref, Series, Value, Low, High}` with `Text(catalog, lang, reason)` rendering the sentence for a reader, `Cause{IncidentID, FoundAt, Candidates (≤5), ModelText (≤600), Model, ModelAt}`; `Store.Save` (insert once, never overwrite candidates), `Store.Get`, `Store.SetModelText`, `Store.Wait(ctx, id, until)` returning the row or nothing at `until` (polls the row or a notification channel set by Save)
- [x] T006 [US1] Rules in internal/cause/rules.go, `Finder.Find(ctx, snapshot) []Candidate` per research R5: (1) dependency — incidents open or opened in [opening−30m, opening] whose root is an ancestor of the root in `Graph()`, nearest first; (2) nearby — other incidents opened in [opening−10m, opening), ordered by undirected graph distance (unreachable last) then time; (3) change — audit entries in [opening−60m, opening] whose object is the root, a `check:<id>` of the same host, an ancestor, or whose action starts with `settings.`, `threshold.` or `package.` (no logins, no reads); (4) metric — see T007; cap 5 in rank order; sentences from the server catalog (`cause_dependency`, `cause_nearby`, `cause_change`, `cause_metric`) rendered per reader
- [x] T007 [US1] Metric candidates in internal/cause/metrics.go: the root's host (or the host the object runs on) and its package's charts (internal/packages), each series with `$window=15m`, range query at 15-minute steps over [opening−7d−1h, opening−1h] and over the last hour; a series counts when the last hour's max > seven-day max or min < seven-day min by more than 5% of the seven-day range; at most two, largest excess first; none for a host with less than a day of data; the whole metric part under a 1.8 s context
- [x] T008 [US1] Run the finder when an incident opens: an observer on the engine's events in cmd/epiak (the engine's `Observe` callback must not block: hand the snapshot to a buffered channel read by a goroutine that runs `Find` and `Save`); skip impacted, merged and blip incidents (nothing to explain); in cmd/epiak/main.go
- [x] T009 [P] [US1] Tests in internal/cause/rules_test.go and metrics_test.go: each kind with its window edges (29 and 31 minutes), ranking across kinds, the cap of 5, a change by login ignored, a host with half a day of data gives no metric, a series above its range by 3% does not count and by 10% does, candidates never overwritten by a second Save
- [x] T010 [US1] Bundle: `signals.probable_cause = {candidates, model_text?, model?}` when the incident has a cause, in internal/knowledge/bundle.go through a hook set from main.go (knowledge must not import cause), with a test that the other bundle sections are unchanged
- [x] T011 [US1] `GET /incidents/{id}` gains `probable_cause` (contracts/rest-api.yaml `ProbableCause`) and `cause_rating` (null until T024), in internal/api/monitoring.go, with an API test
- [x] T012 [US1] Renderer: `Cause func(ctx, lang, snapshot, wait bool) string` hook filling `{probable_cause}` (first candidate's text, or the model's text when present) in internal/notify/render.go; add `probable_cause` to `Variables`; for `opened` and `unstable` deliveries wait with `Store.Wait` until opening + 2 s; a line whose variable is empty is dropped as the knowledge lines are
- [x] T013 [US1] Default templates: one line with `{probable_cause}` in `opened` and `unstable` in locales/en.json and locales/pt-BR.json (find the default template keys), and the variable documented in specs/002-checks-incidents/contracts/templates.md
- [x] T014 [P] [US1] Notify tests in internal/notify/notify_test.go: the opening carries the cause when it is stored within 2 s; sent without it after 2 s when nothing is stored (fake clock); the line is absent when empty; a custom template without the variable is unchanged
- [x] T015 [US1] Incident page block in web/app/src/components/ProbableCause.tsx (+ .module.css), used by web/app/src/routes/Incident.tsx: "Probable cause" with the first candidate, then "Also" with the others, each with its time and a link (`incident:` to the incident, `audit:` to the audit screen filtered, `chart:` to the host's chart at that time); nothing when there is no cause; strings `cause.*` in both catalogs

## Phase 4: User Story 2 - Set up a provider and see what it will send (P1)

**Goal**: Settings › AI with provider, Test, features, preview and usage. **Independent test**: quickstart step 3.

- [x] T016 [US2] Provider and features store in internal/ai/provider.go: `Provider{Kind, BaseURL (http/https, ≤500), Model (≤200; required for openai), KeySet, Version}`, key sealed with `secrets.Sealer` (associated data `ai/provider`), "omitted key keeps, empty key removes"; `Feature{Feature, Enabled, Model (≤200, empty = default), RawMetrics, Version}`; enabling without a provider refused (`ai_no_provider`); deleting the provider switches every feature off; versions as spec 006 (`version_conflict`); field errors with catalog codes
- [x] T017 [US2] Client in internal/ai/client.go: `Complete(ctx, Provider, key, body []byte) (Answer{Text, Model, TokensIn, TokensOut, Duration}, error)` POSTing to `{base}/chat/completions` with `Authorization: Bearer` when a key exists; 60 s per attempt; one retry on network error, timeout, 429 or 5xx, none on other 4xx; errors carry a reason code (`timeout`, `http_401`, `http_429`, `http_5xx`, `network`, `bad_answer`); an empty answer is `bad_answer`; the key never in an error text or log
- [x] T018 [US2] Prompts and request bodies in internal/ai/prompts.go: fixed English instructions for `probable_cause` (plain text, at most 600 characters, the most likely cause first, say which evidence), `incident_summary` (one JSON object with `summary`, `impact`, `cause`, `fix`, `follow_ups`), `draft_rewrite` (one JSON object with `title`, `body` and the type's fields), and `test` (reply "ok"); each ends with "Answer in {language}."; `Body(feature, model, bundle, rawMetrics)` builds the exact JSON body (temperature 0.2), the one function used by both the runner and the preview (research R9, R11); `Parse` reads JSON leniently (first `{` to last `}`, fences removed) per R2
- [x] T019 [US2] Raw metrics for a request in internal/ai/rawmetrics.go per ADR-0016 (CPU, memory, swap, load, disk, network; one row a minute from an hour before the opening to the recovery or now, at most 6 hours), read with the query engine, as a compact table appended to the user message
- [x] T020 [US2] Runner in internal/ai/runner.go: queue of 50, two workers, person-asked calls first, oldest automatic call skipped when full (`queue_full`), provider removal drops the queue (`provider_removed`), a changed provider applies to calls not started; every call writes one `ai_calls` row (feature, model, trigger, incident or entry, tokens, duration, outcome, reason); `Do(ctx, call) (Answer, error)` for synchronous person calls, `Submit(call)` for automatic ones
- [x] T021 [P] [US2] Tests in internal/ai/client_test.go, runner_test.go, provider_test.go with aitest: retry rules per status, timeout, usage read, empty answer; two in flight with ten submitted; priority; skip when full; provider removed; key sealed in the table and absent from `Provider` JSON, logs (capture slog) and errors
- [x] T022 [US2] Routes in internal/api/ai.go per contracts/rest-api.yaml: `GET/PUT/DELETE /ai/provider`, `POST /ai/provider/test` (saved provider or an unsaved draft in the body, key optional), `GET /ai/features`, `PUT /ai/features/{feature}`, `GET /ai/features/{feature}/preview` (most recent incident the feature would have run on — for the cause the latest that matters at opening, for the summary the latest that qualifies, for rewriting the latest draft — else the templates' example incident, `example: true`), `GET /ai/usage` (month in the installation's time zone, last failure and failing since); administrators; audit `ai.provider.update`, `ai.provider.delete`, `ai.feature.update` without the key; errors `ai_no_provider`, `ai_feature_off`, `ai_provider_failed` with `reason` in both catalogs
- [x] T023 [P] [US2] API tests in internal/api/ai_test.go: a fresh installation has no provider and three features off and makes zero requests to aitest across an incident opened and resolved (SC-001); the key never in any response or audit detail; operators refused; preview body equals the body aitest receives when the feature runs for the same incident (SC-005); usage counts after calls
- [x] T024 [US2] Configuration export and import of the provider and features in internal/configio (the key as the placeholder spec 005 uses for Proxmox tokens; an import with the placeholder keeps the sealed key), with a round-trip test
- [x] T025 [US2] Settings › AI screen in web/app/src/routes/settings/Ai.tsx (+ .module.css), section added to web/app/src/routes/settings/sections.ts (administrators): provider form (kind first, then only its fields; key through `SecretField`), Test with model, time and tokens or the error in words; three feature rows (switch, model, "Include raw metrics" with its cost warning, "What would be sent" opening the request JSON in a panel, shown before the switch can be turned on); this month's usage table and the last failure; strings `ai.*` in both catalogs; writes added to web/app/src/api/screens.json

## Phase 5: User Story 3 - The model writes the cause (P2)

**Goal**: model cause as an edit of the opening message, ratings, hit rate. **Independent test**: quickstart step 4.

- [x] T026 [US3] Model cause in internal/ai/features.go: after the finder saves an incident's candidates, if `probable_cause` is on and the incident matters at opening (not maintenance, not impacted, not merged, not a blip, severity not Info), `Submit` a call with the incident's bundle (with candidates) and raw metrics if chosen; on answer, cut past 600 characters at a sentence end, `SetModelText`, and queue the `cause` delivery (T027); on failure nothing else changes
- [x] T027 [US3] Delivery event `cause` in internal/notify (queue.go, senders.go) and internal/incident (`EventCause`): enqueue outside the engine (own transaction); Telegram edits the opening message (`resolved_header` + opening when resolved, opening + `acknowledged_line` when acknowledged, opening with buttons otherwise); nothing when there is no opening message; webhook sends `{"event": "cause", ...}` with `probable_cause`; not a template event
- [x] T028 [P] [US3] Tests: in internal/notify/notify_test.go the edit in each of the three states and no message of its own; in internal/ai/features_test.go the call only for incidents that matter, the opening sent before a 20 s answer (fake clock), a failed call leaving the incident and its messages unchanged, the 600-character cut
- [x] T029 [US3] Ratings: `POST /incidents/{id}/cause/rating` (`verdict` up|down, operators; 409 `no_probable_cause`), stored in `cause_ratings` with source (`rules`, or the model's name when the model's text is shown) replacing an earlier one, and an incident event `cause_rated` (`verdict`, `source`, `by`) shown in the timeline; `cause_rating` on `GET /incidents/{id}`; in internal/api/monitoring.go and internal/cause; API test; timeline wording in web/app/src/routes/Timeline.tsx and both catalogs
- [x] T030 [US3] Insights `probable_cause` (`rules` and `model`, each `rated`, `right`, `unrated`, counted per incident over the period, incidents with a cause only) in internal/insights, with a test in internal/insights/insights_test.go
- [x] T031 [US3] UI: the model's text first in ProbableCause.tsx with "written by {model}", the candidates below as evidence, 👍 / 👎 for operators with the current rating; an Insights figure "Probable cause" with the hit rate per source and how many were rated, in web/app/src/routes/Insights.tsx; `POST /incidents/{id}/cause/rating` added to screens.json

## Phase 6: User Story 4 - The postmortem writes itself (P2)

**Goal**: summary drafts and rewrites. **Independent test**: quickstart step 5.

- [x] T032 [US4] `knowledge.Store.CreateByAI(ctx, model, in)` (draft, origin `ai`, author `Epiak AI`, the model named) and `AcceptRewrite(ctx, actor, id, version, title, body, fields, model)` (stays a draft, sets model and origin `ai`, bumps version) in internal/knowledge/store.go, with tests in store_test.go
- [x] T033 [US4] Summarizer in internal/ai/features.go: a loop beside the drafter with `ai_summary_cursor` (set to the newest resolved incident when the feature is first switched on), `knowledge.Qualifies` as the filter, a call with the incident's bundle, the answer parsed into the postmortem fields (`summary` required; unparseable: the whole answer as `summary`), `CreateByAI` with the root and impacted objects as subjects (≤20) and the incident linked; a failure writes nothing; audit `knowledge.draft` by `Epiak AI`
- [x] T034 [US4] Rewrite: `POST /knowledge/{id}/rewrite` (If-Match; draft only, else 409 `knowledge_not_draft`; feature off 409 `ai_feature_off`) calling the runner synchronously with the draft and the bundle of its first subject, keeping the proposal in memory for one hour (dropped on restart or when the entry's version changes); `POST /knowledge/{id}/rewrite/accept` with `rewrite` applies it through `AcceptRewrite` (409 `rewrite_expired` otherwise), audit `knowledge.rewrite` naming the person; in internal/api/knowledge.go and internal/ai/features.go
- [x] T035 [P] [US4] Tests: summarizer writes one postmortem per qualifying incident and none for one that does not, never touches the resolution draft, starts from the cursor (internal/ai/features_test.go); rewrite proposal, accept, expired after a change, refused on a confirmed entry (internal/api/knowledge_test.go)
- [x] T036 [US4] UI: "Rewrite with AI" on a draft (only when the feature is on) in web/app/src/routes/KnowledgeEntry.tsx: the proposal beside the current text, Accept and Discard, a waiting state while the model answers; the entry's "written by {model}" already shown by spec 009; `POST /knowledge/{id}/rewrite` added to screens.json

## Phase 7: User Story 5 - An assistant reads Epiak and acts with permission (P3)

**Goal**: the MCP endpoint. **Independent test**: quickstart step 6.

- [x] T037 [US5] Setting `mcp_enabled` (default false) in internal/settings/settings.go, in `PATCH /settings` and the configuration file, audited with the field name
- [x] T038 [US5] JSON-RPC and methods in internal/mcp/server.go per contracts/mcp.md: `initialize` (versions `2025-11-25`, `2025-06-18`, `2025-03-26`; the client's when supported, else the newest), `notifications/initialized` (202), `ping`, `tools/list`, `tools/call`, -32601 for others, -32600 for a batch; `GET` 405; bearer tokens only (`token_required`); `mcp_disabled` (403) when off
- [x] T039 [US5] Tools table and dispatch in internal/mcp/tools.go: the fifteen tools of contracts/mcp.md, each with name, English description, JSON input schema, the API route it calls and whether it writes; a call builds an in-process `http.Request` to the server's own handler with the client's `Authorization` header, returns the answer as one `text` content, an API error as `isError: true` with its message and code; `tools/list` hides writing tools from read tokens and from owners who may not operate (asks `GET /me`); `start_maintenance` builds a once window from now for `minutes` (1 to 10080); `end_maintenance` refuses a recurring window (`maintenance_recurring`)
- [x] T040 [US5] Route `POST /api/v1/mcp` and `GET` in internal/api/mcp.go, registered outside `handle`'s CSRF path (tokens only), wired in cmd/epiak/main.go
- [x] T041 [P] [US5] Tests in internal/mcp/server_test.go and internal/api/mcp_test.go: version negotiation; switched off refused; a read token lists 11 tools and gets `forbidden` on `acknowledge_incident`; an operator's read-write token acknowledges and the audit entry names the token; a tool's result equals the API's answer to the same request; every tool's route is a registered route and every writing tool's route is in screens.json; spec 006's `TestEveryWriteHasAScreen` lists `POST /mcp` as a protocol endpoint
- [x] T042 [US5] MCP switch in Settings › AI (web/app/src/routes/settings/Ai.tsx): on/off, the endpoint address, a client configuration example with a placeholder token, a link to the API tokens screen

## Phase 8: Polish & cross-cutting

- [x] T043 [P] Vitest for the pure rules of the new screens (feature row states: no provider, off, on; usage table totals; candidate link building) in web/app/src/routes/settings/Ai.test.ts and web/app/src/components/ProbableCause.test.ts
- [x] T044 Playwright in web/app/e2e/ai.spec.ts with aitest started by the test server: story 1 block on an incident, story 2 provider + Test + preview + switch, story 3 rating, story 4 rewrite accept, MCP switch; axe on Settings › AI, the incident block and the rewrite; desktop and phone projects
- [x] T045 Benchmark in bench/: aitest with a 10 s delay, every feature on, a storm of 50 incidents; assert at most two calls in flight, openings within 2 s of opening, ADR-0011 limits on the standard and small profiles; time the rules' metric part on the Pi profile; record the numbers in the PR
- [x] T046 [P] Guide in docs/guide/ai.md and docs/guide/pt-BR/ai.md (linked from the guide index): the probable cause without AI and how it is found; setting up Ollama and an OpenAI-compatible provider; what each feature sends and costs, with "What would be sent"; ratings and Insights; connecting an MCP client with a token, what read and read-write tokens can do
- [x] T047 [P] Backlog and docs: mark *AI provider in the UI*, *Rated probable cause*, *Incident summary* and *Native MCP server* as done by spec 010 in docs/backlog.md; the project status notes gains spec 010
- [x] T048 CI on the lab: `make check`, `make ui`, `make ui-e2e`, in that order
- [x] T049 (the AI gateway on six production incidents, twice; no local model was available) Lab run with real models (quickstart step 9, SC-006): the lab's incidents with the AI gateway (`qwen3-max`) and a local model; the maintainer rates; record counts, tokens and JSON validity in the PR
- [x] T050 (steps 1 to 8 by the Go, Vitest and browser tests and the benchmark; step 10 on 2026-10-29: production v0.0.4 with the AI gateway `qwen3-max`, all three features on, the MCP server off until a client needs it; a read-only pass over every production screen found nothing broken) Quickstart steps 1 to 8 on the lab; step 10 (production switch-on with the AI gateway) after merge, at the maintainer's request

## Dependencies

- Phase 2 before everything. US1 (Phase 3) needs nothing else. US2 (Phase 4) needs only Phase 2.
- US3 needs US1 (candidates, the renderer hook) and US2 (runner). US4 needs US2. US5 needs only
  Phase 2 and the existing API (its knowledge tool benefits from nothing in US4).
- UI tasks of a story follow that story's API tasks. Polish after the stories it covers.

## Parallel examples

- After T002: T003 and T005 to T007 (different packages).
- US1: T009 and T014 while T015 is built. US2: T021 and T023 beside T025.
- US4 and US5 can proceed side by side once US2's runner (T020) exists.

## Implementation strategy

- **MVP**: Phases 1 to 3: the probable cause by rules, on the page and in Telegram, with no AI. It
  can ship on its own.
- Then US2 (provider, preview), US3 (model cause and ratings), US4 (summary, rewrite), US5 (MCP), each
  verified through the API before its screen, and the polish phase before the pull request.
