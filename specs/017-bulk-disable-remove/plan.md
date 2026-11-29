# Implementation Plan: Disable and Remove Many at Once

**Branch**: `017-bulk-disable-remove` | **Date**: 2026-11-13 | **Spec**: [spec.md](spec.md)

## Summary

One route, `POST /api/v1/bulk`, in `internal/api/bulk.go`. A single function builds the plan
(an item per object, with what it takes) inside a write transaction and, unless `dry_run`, applies
it with the inventory and targets stores' `*Tx` methods in the same transaction. The selection bar
gains Disable, Enable and Remove; a confirmation dialog renders the server's plan.

## Technical Context

- No migration. No new configuration, so `configio` is untouched.
- **API**: administrator, default body limit. Error codes `bulk_empty`, `bulk_too_many`,
  `bulk_bad_action` in `locales/{en,pt-BR}.json`. Skip reasons are codes the UI translates.
- **Plan and apply share one path** (`bulkRun(ctx, tx, req, apply)`): effects are read from the
  transaction before any write; with `apply` false nothing is written. A test calls both and
  compares.
- **Atomic**: `db.Write` rolls back on any error; the engine and collector reload (`a.changed`,
  `a.reloadCollection`, windows reload) happen after commit. A test seam (`bulkStep`) lets a test
  fail after N objects.
- **UI**: `forms/bulk-plan.ts` (types and pure helpers, tested), `forms/BulkConfirm.tsx` (the dialog
  on `Confirm`'s styles), `BulkBar` gains the three actions and asks the server for the preview.
  `api/screens.json` lists `POST /bulk` -> `forms/BulkBar.tsx`.

## Constitution Check

| Principle | How this plan meets it |
|---|---|
| III. API first | One public route, a screen that uses it |
| VI. Secure | Admin only; audited per object; refuses what the single actions refuse |
| VIII. Written first | This spec, plan and tasks before the code |
| IX. Global | Both catalogs; guide in both |

## Project Structure

```text
internal/api/bulk.go, bulk_test.go
internal/api/api.go                      # register (one line)
web/app/src/forms/{bulk-plan.ts, bulk-plan.test.ts, BulkConfirm.tsx, BulkBar.tsx}
web/app/src/api/screens.json
web/app/src/locales/{en,pt-BR}.json, locales/{en,pt-BR}.json
docs/design/DESIGN.md, docs/guide/ui.md (+ pt-BR), docs/backlog.md
```
