# Tasks: Knowledge base

**Input**: [plan.md](plan.md), [spec.md](spec.md), [research.md](research.md),
[data-model.md](data-model.md), [contracts/rest-api.yaml](contracts/rest-api.yaml),
[quickstart.md](quickstart.md)

Tests are part of the work: ADR-0015, *Confirmation*, lists them, and the constitution asks for
verifiable criteria.

## Phase 1: Setup

- [x] T001 Migration `internal/db/migrations/0005_knowledge.sql` exactly as data-model.md, with the three FTS5 triggers and the cursor row set to the upgrade time and the highest incident id
- [x] T002 [P] FTS5 build test in `internal/knowledge/fts_test.go`: an in-memory table with `unicode61 remove_diacritics 2` is created, and "manutencao" matches "manutenção"

## Phase 2: Foundational

- [x] T003 `internal/knowledge/entry.go`: `Entry`, `Input`, the five types and their fields; validation per data-model.md (title 1–200, body ≤ 20 000, field ≤ 4 000, url ≤ 2 000 and http/https, until `YYYY-MM-DD`, 1–20 subjects with the subject syntax, ≤ 100 incidents, unknown field refused, `fix` required only to confirm a resolution); `FieldError{Field, Code, Params}`; `fieldsText`
- [x] T004 `internal/knowledge/store.go`: `Store{DB, Clock, Audit}`; `Create`, `Get`, `Update`, `Confirm`, `Archive`, `Restore`, `Discard` with versions (`ErrVersionConflict`, `ErrNotFound`, `ErrState`), subjects and incident rows, audit entries `knowledge.*`; `Actor{Name string; Token bool}` enforcing the token rules (`ErrPeopleOnly`)
- [x] T005 `internal/knowledge/search.go` and `Store.List(filter)`: words → FTS5 query (research R2), type/status/subject filters, drafts oldest first, `bm25` order with `q`, total count; `Summary()` (drafts waiting)
- [x] T006 [P] Tests `internal/knowledge/store_test.go`: validation table, version conflict, state transitions, token rules, audit rows, search with accents and FTS syntax characters

## Phase 3: User Story 2 — What do we know about this? (P1, retrieval first: Story 1 reads it)

- [x] T007 [US2] `incident.Engine.Graph()` returning a copy of its nodes in `internal/incident/engine.go`
- [x] T008 [US2] `internal/knowledge/retrieve.go`: `Retriever{Store, Graph, Inventory}`; `ForObject(key)`, `ForIncident(id)`: ranks 1–4 with reasons and `via`, host family as rank 1, labels of the host, parents/children/impacted as neighbours, FTS fill, confirmed and not expired only, at most 10, known issues first then most recently confirmed; `LastTime` ids (research R4)
- [x] T009 [P] [US2] Tests `internal/knowledge/retrieve_test.go`: an entry at each rank in order with reasons; drafts, archived and expired never returned; stop at 10; removed objects keep their entries
- [x] T010 [US2] `internal/api/knowledge.go`: every `/knowledge` route of the contract except export/import; `mapError` cases; `knowledge` event published after each change; registered in `api.go`
- [x] T011 [P] [US2] Tests `internal/api/knowledge_test.go`: roles (viewer reads only), tokens (draft only, `knowledge_people_only`), versions, panel refusal, retrieve parameters

## Phase 4: User Story 1 — Last time, this fixed it (P1)

- [x] T012 [US1] Setting `knowledge_draft_threshold_s` (default 300, 0–86 400) in `internal/settings`, the settings API, and `internal/configio` export/import
- [x] T013 [US1] `internal/knowledge/drafter.go`: `Qualifies(incident, threshold, actionRan)`; the cursor loop (10 s and on a resolved-incident nudge); mechanical text from the timeline, impacts and `action_runs` in the oldest administrator's language; proposed fix from an action done within 10 min before recovery; grouping by `root` with the person-edit rule; cursor moved in the same transaction (research R3)
- [x] T014 [P] [US1] Tests `internal/knowledge/drafter_test.go`: filter over every incident kind (micro-outage, maintenance not notified, merged, removed, no_data, short unattended, short but taken, short with an action, threshold 0); grouping; person-edit rule; idempotence after a repeated cursor; no AI needed
- [x] T015 [US1] Notification hook in `internal/notify`: `{last_fix}`, `{runbook}`, `{knowledge_link}` (research R6), allowed in templates, 200-character cut; default templates `opened`, `reminder`, `resolved` updated in `locales/en.json` and `locales/pt-BR.json`; `specs/002-checks-incidents/contracts/templates.md` updated
- [x] T016 [P] [US1] Tests in `internal/notify`: lines present with knowledge, absent without, absent in an edited template without the variables; `knowledge_link` only when `Qualifies` and a public address is set
- [x] T017 [US1] Wiring in `cmd/epiak/main.go`: store, drafter goroutine with the engine's observer nudge, retriever, renderer hook

## Phase 5: User Story 4 — Everything Epiak knows, in one document (P2, server side before the screens)

- [x] T018 [US4] `internal/knowledge/bundle.go`: `Builder` for incidents and objects from the allow-list (research R5): subject, dependencies with states, timeline, history (5 within 90 days, with linked resolutions), knowledge, empty signals; Markdown rendering; the 32 000-character rule with `omitted`; caller's language
- [x] T019 [P] [US4] Tests `internal/knowledge/bundle_test.go`: no part of an HTTP check's `Authorization` value in either form; schema id; drop order at the limit; same content in both forms
- [x] T020 [US4] Routes `/context/incidents/{id}` and `/context/objects/{key...}` in `internal/api/knowledge.go` with `format=markdown` (`text/markdown; charset=utf-8`)

## Phase 6: Screens for Stories 1, 2 and 4

- [x] T021 [US2] `web/app/src/api/knowledge.ts`: types, queries (list, summary, retrieve, entry, context) and mutations; refetch on the `knowledge` event
- [x] T022 [US2] `web/app/src/components/EntryForm.tsx`: type picker, the type's fields with their rules, subjects proposed from the object (itself, its labels, its checks, its host), body; field errors from the API
- [x] T023 [US2] `web/app/src/components/KnowledgeSection.tsx` (+ CSS): retrieved entries with reasons in words, "Last time" first, runbook link, Add (operators and administrators), "Copy context" with the fallback dialog; on Host, Check and Incident pages
- [x] T024 [US1] Draft form on the incident page: the waiting draft for it with cause and fix, Confirm, Change type, Discard
- [x] T025 [US1] Overview: "N to review" neutral link for operators and administrators
- [x] T026 [P] Strings `knowledge.*` in `web/app/src/locales/en.json` and `pt-BR.json`; navigation entry and icon

## Phase 7: User Story 3 — The knowledge screen (P2)

- [x] T027 [US3] `web/app/src/routes/Knowledge.tsx` (+ CSS), lazy: To review (oldest first, origin and model shown) and All (search, type, subject, status filters), link in the URL
- [x] T028 [US3] `web/app/src/routes/KnowledgeEntry.tsx`: read, edit with version conflict message keeping the text, confirm, archive, restore, expired and gone markers
- [x] T029 [P] [US3] Vitest for the entry form rules and the reason wording

## Phase 8: User Story 5 — Take the knowledge out, bring it back (P3)

- [x] T030 [US5] `internal/knowledge/files.go`: export tar with YAML front matter and slugs; import parse with file-named errors, preview diff and hash, apply in one transaction, ids kept when free, statuses kept; limits 64 MB and 20 000 entries
- [x] T031 [P] [US5] Tests `internal/knowledge/files_test.go`: round trip without differences; failure halfway changes nothing; imported draft stays draft; unknown key refused
- [x] T032 [US5] Routes export, import preview and apply; export and import on the knowledge screen with the preview

## Phase 9: Polish

- [x] T033 [P] Playwright `web/app/e2e/knowledge.spec.ts`: draft from a real incident confirmed at phone width, "Last time" on the next incident, Copy context, search, axe
- [x] T034 [P] Benchmark: 10 000 entries seeded in `bench/run/`, timed search and host retrieval under 1 s p95
- [x] T035 [P] Guide: knowledge section in `docs/guide/ui.md` and `docs/guide/pt-BR/ui.md`; `docs/what-makes-epiak-different.md`
- [ ] T036 `make check` green, Go tests, Vitest, Playwright, graph rebuilt, quickstart walked through — here: headers, go vet (linux), go test (same Windows-only failures as main), Vitest, ESLint, tsc, catalog parity and the whole Playwright suite are green; golangci-lint, govulncheck, go-licenses and -race run in CI or on the lab machines

## Dependencies

- T001 → T003–T006 → everything else.
- Retrieval (T007–T009) before the drafter's message lines (T015) and the bundle (T018).
- API (T010) before every screen task.
- Server parts of a story before its screens; Stories 1, 2 and 4 share the Phase 6 screens.

## Parallel opportunities

- Test tasks marked [P] run beside the next implementation task of the same phase.
- T026 (strings) beside T021–T025; T033–T035 together.

## Implementation strategy

MVP: Phases 1–4 and the incident page parts of Phase 6 (T021, T023, T024): drafts write themselves
and "last time" reaches the incident and Telegram. Then the bundle, the knowledge screen, files.
