# Implementation Plan: AI assistance

**Branch**: `010-ai-assistance` | **Date**: 2026-10-28 | **Spec**: [spec.md](spec.md)

**Input**: Feature specification from `/specs/010-ai-assistance/spec.md`

## Summary

Epiak learns to say why something failed, and lets a model help where an administrator allows it. A
new package `internal/cause` finds an incident's probable cause by rules when it opens (dependencies
that failed first, incidents nearby, configuration changes, metrics out of their seven-day range),
stores it with the incident, puts it in the opening message and in the context bundle; no provider is
needed. A new package `internal/ai` holds the one provider of ADR-0016, a small OpenAI-compatible
client, a bounded queue with two workers and the record of every call; on top of it the model writes
the cause (an edit of the opening message), a postmortem draft when an incident that matters closes,
and rewrites of drafts on demand. A new package `internal/mcp` serves the Model Context Protocol by
calling the API's own handlers, so tokens, limits and audit are the API's. Screens: Settings › AI, the
probable cause on the incident page with 👍 / 👎, "Rewrite with AI" on drafts, the hit rate in
Insights. Choices are in [research.md](research.md).

## Technical Context

**Language/Version**: Go 1.27, `CGO_ENABLED=0` (ADR-0002); TypeScript strict (ADR-0009)

**Primary Dependencies**: none new. `net/http` and `encoding/json` for the provider and for MCP
(R1, R10); the existing PromQL engine for metric ranges (R5); `secrets.Sealer` for the key. UI: React,
TanStack Query, spec 006's form pieces.

**Storage**: migration `0008_ai.sql` ([data-model.md](data-model.md)); one new setting,
`mcp_enabled`.

**Testing**: `go test -race`: the client against a fake provider (retry rules, timeouts, usage, bad
answers), the queue (two in flight, priority, skip when full, provider removed), the rules (each kind,
ranking, windows, the five-candidate cap, no recompute), the renderer's 2-second wait and the `cause`
edit, the summarizer's cursor and filter, rewrite proposals, ratings and Insights, the preview equal to
the sent body (SC-005), no outgoing request with AI off (SC-001), the key never in responses, logs,
exports or audit; MCP: initialize and version negotiation, tool lists per token, results equal to the
API's, refusals, audit under the token, the tools' routes and screens. Vitest for the screens' pure
rules; Playwright with axe for Settings › AI, the incident block and the rewrite, desktop and phone.

**Target Platform**: as spec 004.

**Project Type**: the same Go module and the same `web/app` project.

**Performance Goals**: the opening message never later than 2 s for the cause (SC-003); the rules'
metric part within 1.8 s on the Pi profile; at most two model calls in flight in a storm (SC-008).

**Constraints**: AI off means zero requests to any model (SC-001); only the bundle (and raw metrics
when chosen) leaves (FR-011); the key never leaves the sealer except into the provider's
`Authorization` header; first-load JavaScript budget unchanged (Settings › AI is lazy; the incident
block is small).

**Scale/Scope**: a handful of model calls a day in a homelab, a few hundred in a busy mid-size
installation; up to fifty queued in a storm.

## Constitution Check

| Principle | Check | Result |
|---|---|---|
| I. Middle Way | A probable cause and a written summary serve every homelab; no chat, no agents acting on hosts, no embeddings | Pass |
| II. Lightweight, Measured | No new dependency or process; rules are a few indexed queries and one range query per chart; two workers and a bounded queue; storm in the ADR-0011 benchmark (R13) | Pass |
| III. API-First | Every setting and action is a public route the UI uses ([rest-api.yaml](contracts/rest-api.yaml)); MCP calls the same routes; the provider is in the configuration export | Pass |
| IV. Compatible | OpenAI-compatible protocol and the standard Model Context Protocol, both open; Ollama first-class | Pass |
| V. Simple Outside | The cause works on day one with nothing to set up; AI is one screen, off by default, each feature explained by showing what it sends | Pass |
| VI. Secure by Default | Nothing leaves before an administrator chooses; key sealed and write-only; model text shown as plain text; MCP acts only with read-write tokens of operators, audited; drafts only | Pass |
| VII. One Problem, One Notification | The cause rides on the opening message and its edit; never a message of its own | Pass |
| VIII. Written Before Coded | ADR-0015, ADR-0016, this spec and plan precede code | Pass |
| IX. Global | Cause texts, screens and errors in both catalogs; models asked for the installation's language (R11) | Pass |

The constitution lists anomaly detection under "maybe later". The metric candidates compare a series
with its own seven-day range as one fact among others for an incident that already opened; they never
open, suppress or rank incidents, so they are not anomaly detection (spec, Assumptions).

**Post-design re-check:** no violations.

## Project Structure

### Documentation (this feature)

```text
specs/010-ai-assistance/
├── spec.md
├── plan.md
├── research.md
├── data-model.md
├── quickstart.md
├── contracts/
│   ├── rest-api.yaml
│   └── mcp.md
├── checklists/
│   └── requirements.md
└── tasks.md
```

### Source Code (new and changed)

```text
internal/
├── db/migrations/0008_ai.sql  # NEW tables (data-model.md)
├── ai/                        # NEW
│   ├── provider.go            # provider and features: store, validation, sealed key, versions
│   ├── client.go              # chat-completions request/answer, retry rules (R1)
│   ├── prompts.go             # fixed instructions per feature, request body builder shared with the preview (R9, R11)
│   ├── runner.go              # queue, two workers, priority, skip, call records (R4)
│   ├── usage.go               # month usage, last failure
│   ├── features.go            # cause, summary (cursor), rewrite proposals (R7)
│   └── aitest/                # fake provider for tests, benchmark and quickstart
├── cause/                     # NEW rules: candidates, ranking, store (R5)
├── mcp/                       # NEW JSON-RPC, tools table, in-process dispatch (R10)
├── knowledge/                 # + CreateByAI, AcceptRewrite; bundle signals.probable_cause
├── notify/                    # + Cause hook, {probable_cause}, "cause" edit event (R6)
├── incident/                  # + EventCause kind; ratings event in the timeline
├── insights/                  # + probable_cause hit rate (R8)
├── settings/                  # + mcp_enabled
├── configio/                  # + provider and features, key as placeholder
└── api/ai.go, api/mcp.go      # NEW routes; incidents and knowledge routes extended
cmd/epiak/main.go              # wire cause finder, runner, summarizer, MCP
locales/{en,pt-BR}.json        # server strings: candidate texts, errors, default template line
web/app/src/
├── routes/settings/Ai.tsx (+ module.css)       # NEW lazy screen
├── components/ProbableCause.tsx (+ module.css) # NEW block on the incident page
├── routes/{Incident,KnowledgeEntry,Insights}.tsx  # + block, rewrite, hit rate
├── routes/settings/sections.ts                 # + AI section
├── api/screens.json                            # + new writes
└── locales/{en,pt-BR}.json                     # + ai.*, cause.*
web/app/e2e/ai.spec.ts          # NEW
bench/                          # + fake provider, storm scenario, rules timing
docs/guide/                     # + AI section (en, pt-BR)
specs/002-checks-incidents/contracts/templates.md  # + {probable_cause}
```

**Structure Decision**: `cause` depends on the database, the engine's graph and the query engine,
never on `ai` or `notify`; `ai` depends on `knowledge` (bundle, drafts) and `cause` (storing the model
text) and is reached by `notify` and the API through hooks set in `main.go`; `mcp` depends only on an
`http.Handler` and the settings, so it is tested against a stub handler and against the real API.

## Delivery order

1. Migration; `cause` rules with their store and tests; the bundle's `signals.probable_cause`;
   `probable_cause` on `GET /incidents/{id}`. **Story 1 through the API.**
2. Renderer hook, `{probable_cause}`, default templates, the templates contract. **Story 1 reaches
   Telegram.**
3. `ai` provider store, client, prompts, runner, usage; `/ai/*` routes; configuration export.
   **Story 2 through the API.**
4. Model cause and the `cause` edit; ratings route; Insights hit rate. **Story 3 through the API.**
5. Summarizer and rewrite proposals; knowledge routes extended. **Story 4 through the API.**
6. MCP endpoint, tools, tests; `mcp_enabled`; spec 006's screens test extended. **Story 5.**
7. UI: incident block and rating, Settings › AI, rewrite, Insights figure; screens map.
   **Stories 1 to 4 on screen.**
8. Playwright with axe, benchmark storm and rules timing, guide in both languages, lab run with
   the AI gateway and a local model (SC-006), production switch-on after merge.

## Complexity Tracking

No violations to justify.
