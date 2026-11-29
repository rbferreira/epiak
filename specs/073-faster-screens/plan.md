# Implementation Plan: Faster Screens on Small Machines

**Branch**: `faster-screens` | **Date**: 2026-11-16 | **Spec**: [spec.md](spec.md)

## Summary

`internal/knowledge/search.go` `List` ranks through the FTS index alone (`bm25`, ids only), then
filters by id in batches of 256 in rank order until the page and 1,001 passing matches are known.
`bySubjects` in `retrieve.go` is split in two: ids first, entries after. `listChecks` in the API
reads one host. The UI reads `total_capped`. `bench/run/screens.py` measures both screens one request
at a time.

## Constitution Check

| Principle | How this plan meets it |
|---|---|
| II. Lightweight | The point of the spec; measured before and after on one core |
| III. API first | One additive response field; contract updated |
| VIII. Written first | Spec, plan and tasks before the code |
| IX. Global | "1,000+" through the catalogs, en and pt-BR |

## Decisions

- **Rank over the index, filter by id.** `SELECT rowid FROM knowledge_fts WHERE knowledge_fts MATCH ?
  ORDER BY bm25(...), rowid DESC` costs ~19 ms for 10,000 matches against ~50 ms for the same
  ranking through the join. The filters (`status`, `type`, `subject`) then run on batches of ids
  (`WHERE e.id IN (...) AND ...`), stopping at 1,001 passing ids. Exact order, exact filters.
- **Entries fetched once the page is known** (by id, put back in rank order in Go).
- **No cache, no migration**: see the spec's assumptions.

## Files

- `internal/knowledge/search.go` (+ `search_test.go`), `retrieve.go`.
- `internal/api/knowledge.go`, `monitoring.go` (+ tests); the query-count test.
- `specs/073-faster-screens/contracts/rest-api.yaml`.
- `web/app/src/routes/Knowledge.tsx`, `api/knowledge.ts`, locales.
- `bench/run/screens.py`; `docs/guide/` (en, pt-BR), `docs/backlog.md`.
