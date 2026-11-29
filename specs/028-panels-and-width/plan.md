# Implementation Plan: Panels tab and width

**Spec**: [spec.md](spec.md) | **Builds on**: spec 024, ADR-0014, `docs/design/DESIGN.md`

## Summary

A UI rewrite of the Panels tab on top of the existing API, one small endpoint (the board's
order), and a shared layout change for pages and boxes of fields.

## Technical Context

- **API / store**: `panels.Store.ReorderCharts` (the same all-or-nothing shape as
  `charts.Store.Reorder`: ids equal the board's, positions rewritten in one transaction, only for
  a live panel) and `PUT /panels/{id}/charts/order`; `panels.ErrOrder` maps to 400
  `invalid_input` on `ids`. No migration.
- **UI**: `routes/Panels.tsx` (page, new-panel flow, revoked group), `PanelCard.tsx` (card,
  badge, miniature, board, reorder), `PanelPicker.tsx` (searchable add list), `panels-data.ts`
  (pure helpers with tests), `Panels.module.css`. `Charts.tsx` uses `Segmented`. `CopyText` uses
  the theme's tokens.
- **Width**: `Form.module.css` (`.page`, `.box`), `Knowledge.module.css` + `Knowledge.tsx`
  (`wideEntries`). Nothing in tokens, fonts or colors.
- **Screens map**: `PATCH /panels/{id}`, `DELETE /panels/{id}/charts/{chart}` and the new
  `PUT .../order` point at `PanelCard.tsx`.
- **Docs**: `docs/guide/ui.md` and `pt-BR/ui.md`, section "A panel on a wall".

## Verification

Go: `internal/panels` and `internal/api` (`TestReorderCharts`, `TestPanelBoardOrder`,
`TestEveryWriteHasAScreen`), lint on both. UI: eslint, tsc, vitest, `npm run check`.
