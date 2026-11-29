# Implementation Plan: PromQL Written From a Plain-Language Question

**Branch**: `promql-ai` | **Date**: 2026-11-16 | **Spec**: [spec.md](spec.md)

## Summary

A fifth feature of the AI runner (`promql_assist`). A person's question becomes a call of
`Runner.Do` (people first, never stopped by the cap), with a user message built from the question and
a catalog of metric and label names read from the TSDB. The answer is parsed with `query.Parse`, run
once with `query.Vector`, and kept in memory under a token for an hour; a rating of that token stores
a row in `promql_ratings`. The UI adds a box above Explore's query field: review the exact request,
send, then use, edit or discard the proposal.

## Constitution Check

| Principle | How this plan meets it |
|---|---|
| II. Lightweight | No new dependency; the catalog is two cheap queries; one table and one row per rating |
| VI. Secure by default | Off by default; nothing sent before a provider and a switch; no values sent |
| III. API first | Three routes; the box is one client of them |
| V. Simple outside | One box with three steps; nothing else on Explore changes |
| VIII. Written first | This spec, plan and tasks before the code |
| IX. Global | en and pt-BR for UI, server messages and the guide |

## Decisions

- **A fifth feature, not a new subsystem.** Same `ai_features` row, `Feature` settings, `Features`
  list, Settings › AI row and usage line as the others (ADR-0016). Migration `0037` rebuilds
  `ai_features` for the new CHECK value (the 0026 pattern) and creates `promql_ratings`.
- **Memory for proposals, a table only for ratings.** Rewrite proposals are kept in memory for an
  hour (spec 010); a proposal is stored only when a person rates it, so "nothing saved without the
  person's action" holds literally.
- **Parse, then run once.** `query.Parse` (no engine needed) rejects; `query.Vector` at now runs the
  engine's limits, as `check` does for alert rules (spec 062). A run error is shown, not hidden.
- **The catalog is read with the engine's label queries.** `Engine.LabelValues(__name__)` and
  `Engine.LabelNames` over the last seven days, capped at 300 and 50, so the request is bounded.
- **The shared request builder.** `ai.Body(feature, model, lang, user)` already is the one function
  the runner and the preview share (spec 010, R9); the promql user message comes from one function
  in the ai package used by both review and send.
- **Rating mirrors `cause_ratings`.** Verdict up/down, latest replaces, audit with the verdict; the
  hit rate joins the Insights report next to `probable_cause`.

## Files

- `internal/db/migrations/0037_promql_assist.sql`: rebuild `ai_features` with `promql_assist`; create
  `promql_ratings`.
- `internal/ai/provider.go`: feature constant, `Features` list.
- `internal/ai/prompts.go`: instructions for the feature.
- `internal/ai/promql.go` (new): catalog, user message, parse and run of the answer, the in-memory
  proposals, rating store (`Rate`, `Rating`, hit-rate counts).
- `internal/ai/features.go`: `Assist.PreviewPromQL`, `Assist.Suggest` (the call), kept proposals.
- `internal/api/ai.go` + `internal/api/promql.go` (new): routes, error mapping, audit.
- `internal/insights/promql.go` (new), `insights.go` (one field in the report).
- `internal/api/api.go`: nothing new unless route registration needs it (`registerAI` gets the routes).
- `specs/072-promql-from-a-question/contracts/rest-api.yaml`.
- `web/app/src/api/ai.ts` (feature union, `promql_assist` status), `web/app/src/routes/Explore.tsx`
  (box), `web/app/src/routes/PromQLAsk.tsx` (new: the box as a component), `web/app/src/routes/settings/ai.ts`
  (feature union), `web/app/src/locales/{en,pt-BR}.json`, `locales/*.json` (server), `screens.json`.
- `docs/guide/` and `docs/guide/pt-BR/` (AI page), `docs/backlog.md`.

## Testing

- `internal/ai`: table tests for the catalog (names, no values), the request (names in, seeded value
  digits out), the parse (four bad answers refused, a good one accepted), the proposal expiry.
- `internal/api`: with the fake model (`aitest`): no provider and feature off make zero requests;
  an unparseable answer returns the failure and no proposal; a good answer returns the token and the
  check; rating stores once and replaces; expired rating refused; Insights counts the rating.
- UI: one vitest for the pure helper that builds the review text, if one is needed.
