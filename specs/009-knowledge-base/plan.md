# Implementation Plan: Knowledge base

**Branch**: `009-knowledge-base` | **Date**: 2026-10-24 | **Spec**: [spec.md](spec.md)

**Input**: Feature specification from `/specs/009-knowledge-base/spec.md`

## Summary

What a team learns about its environment, kept next to the objects it is about. On the server, a new
package `internal/knowledge` stores typed entries in SQLite with an FTS5 index, writes drafts when
incidents resolve (a drafter beside the incident engine), retrieves the entries for an object or an
incident by the dependency graph and then by text, and builds the context bundle every later AI
feature will read. The API exposes all of it; notifications gain three optional lines. In the UI, a
knowledge screen with To review and All, a Knowledge section on the host, check and incident pages,
"Copy context", and the waiting-drafts count on the overview. No model is called. Choices are in
[research.md](research.md).

## Technical Context

**Language/Version**: Go 1.27, `CGO_ENABLED=0` (ADR-0002); TypeScript strict (ADR-0009)

**Primary Dependencies**: none new. FTS5 is compiled into `modernc.org/sqlite` v1.60.1 (ADR-0015);
`archive/tar` from the standard library; `go.yaml.in/yaml/v3`, already used by the configuration
export. UI: React, TanStack Query and the existing components.

**Storage**: migration `0005_knowledge.sql`: entries, subjects, incident links, the FTS5 index and
the drafter's cursor ([data-model.md](data-model.md)); one new setting.

**Testing**: `go test -race`: the FTS5 build test, the draft filter over every incident kind,
grouping and the person-edit rule, retrieval order and limits, the bundle's secrets and size rules,
token restrictions, export/import round trip and atomicity; API tests for roles, tokens and versions;
Vitest for the entry form rules and the reason wording; Playwright for the review flow at phone
width, "Copy context" and axe.

**Target Platform**: as spec 004.

**Project Type**: the same Go module and the same `web/app` project.

**Performance Goals**: search and the Knowledge section under 1 s with 10 000 entries (SC-003),
measured in the ADR-0011 benchmark (R11).

**Constraints**: only the public API (Principle III); no model call (FR-027); nothing secret in a
bundle (SC-005); first-load JavaScript budget unchanged (the knowledge screen is lazy; the section on
the pages is small).

**Scale/Scope**: up to 10 000 entries; a few drafts a day in a busy installation.

## Constitution Check

| Principle | Check | Result |
|---|---|---|
| I. Middle Way | Five fixed types and a queue, not a wiki; links out for long documents | Pass |
| II. Lightweight, Measured | No new dependency or service; FTS5 in the existing database; drafter is one indexed query every 10 s; 10 000 entries in the benchmark (R11) | Pass |
| III. API-First | Every action and the bundle are public, versioned routes the UI uses ([rest-api.yaml](contracts/rest-api.yaml)); export as plain Markdown | Pass |
| IV. Compatible | Runbooks link to existing wikis; the export opens in Obsidian, basic-memory or Git | Pass |
| V. Simple Outside | Works on day one with no setup and no AI: drafts write themselves, one screen turns one into knowledge | Pass |
| VI. Secure by Default | Bundle built from an allow-list (R5); tokens and models write drafts only; bodies shown as text, never rendered as HTML | Pass |
| VII. One Problem, One Notification | One draft per object while pending; the "last time" line rides on the existing message, never a message of its own | Pass |
| VIII. Written Before Coded | ADR-0015, this spec and plan precede code | Pass |
| IX. Global | Drafts, bundle words and message lines in both catalogs (R3, R5, R6) | Pass |

**Post-design re-check:** no violations.

## Project Structure

### Documentation (this feature)

```text
specs/009-knowledge-base/
├── spec.md
├── plan.md
├── research.md
├── data-model.md
├── quickstart.md
├── contracts/
│   └── rest-api.yaml
├── checklists/
│   └── requirements.md
└── tasks.md
```

### Source Code (new and changed)

```text
internal/
├── db/migrations/0005_knowledge.sql  # NEW tables, FTS5, triggers, cursor
├── knowledge/              # NEW
│   ├── entry.go            # types, fields, validation, subjects
│   ├── store.go            # create, get, list/search, update, confirm, archive, restore, discard
│   ├── search.go           # FTS5 query building (R2)
│   ├── drafter.go          # cursor loop, Qualifies, mechanical text, grouping (R3)
│   ├── retrieve.go         # ranks, reasons, "last time" (R4)
│   ├── bundle.go           # JSON bundle, Markdown, size rule (R5)
│   └── files.go            # export tar, import preview/apply (R8)
├── incident/engine.go      # + Graph(): a copy of the nodes, for retrieval
├── notify/                 # + optional knowledge hook: {last_fix}, {runbook}, {knowledge_link} (R6)
├── settings/               # + knowledge_draft_threshold_s
├── configio/               # + the setting in the configuration file
├── events/                 # + "knowledge" event type
└── api/knowledge.go        # NEW routes; token rules (R7)
cmd/epiak/main.go           # wire the store, drafter, retriever and renderer hook
locales/{en,pt-BR}.json     # server strings: draft text, bundle words, message lines, errors
web/app/src/
├── routes/Knowledge.tsx, KnowledgeEntry.tsx (+ .module.css)  # NEW lazy screens
├── components/KnowledgeSection.tsx (+ .module.css)           # NEW on host, check, incident pages
├── components/EntryForm.tsx                                 # NEW form per type
├── routes/{Host,Check,Incident,Overview}.tsx                # + section, copy context, count
├── api/knowledge.ts                                         # NEW queries and mutations
└── locales/{en,pt-BR}.json                                  # + knowledge.*
web/app/e2e/knowledge.spec.ts  # NEW
bench/                          # + 10 000 entries; search and retrieval timings
docs/guide/                     # + knowledge section (en, pt-BR)
specs/002-checks-incidents/contracts/templates.md  # + the three variables
```

**Structure Decision**: one package owns the knowledge, with no import of `api` or `notify`;
`notify` reaches it through a function hook set in `main.go`, and retrieval reads the graph through
the engine's new accessor, so the package is tested with an in-memory database and a fake graph.

## Delivery order

1. Migration, FTS5 build test, `entry.go` validation, `store.go` with versions and the audit log.
2. API for entries (create, read, list and search, update, confirm, archive, restore, discard) with
   the token rules; API tests. **Knowledge is writable and searchable through the API.**
3. Retrieval and `GET /knowledge/retrieve`; the engine's `Graph()`.
4. Drafter: cursor, filter, mechanical text, grouping; the setting. **Story 1 works through the API.**
5. Bundle and `/context` routes. **Story 4 through the API.**
6. Message variables and default templates. **Story 1 reaches Telegram.**
7. UI: Knowledge section on the pages, draft form on the incident, "Copy context", overview count.
   **Stories 1, 2 and 4 on screen.**
8. Knowledge screen: To review, All, search and filters, entry page. **Story 3.**
9. Export and import, API and screen. **Story 5.**
10. Playwright (phone and desktop, axe), benchmark with 10 000 entries, guide in both languages,
    `what-makes-epiak-different.md`.

## Complexity Tracking

No violations to justify.
