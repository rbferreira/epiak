# Tasks: Panels tab and width

- [x] T001 `panels.Store.ReorderCharts` and `ErrOrder`; `TestReorderCharts` (missing, extra, repeated, empty, another panel's charts, revoked)
- [x] T002 `PUT /panels/{id}/charts/order`, audited as `panel.chart_order`; `TestPanelBoardOrder` (order applied and seen by the wall, wrong lists 400, unknown 404, panel session 403)
- [x] T003 `screens.json`: the three entries now served by `PanelCard.tsx`
- [x] T004 `panels-data.ts` and tests (live/revoked split, shift, miniature layout, chart identity, search)
- [x] T005 `PanelCard.tsx`: badge, Segmented content, miniature, board with reorder and remove, revoke
- [x] T006 `PanelPicker.tsx`: searchable list of own and host charts, already-on-board marked, board limit
- [x] T007 `Panels.tsx`: header, New panel flow ending on the link, three steps when empty, revoked group, Confirm
- [x] T008 `Charts.tsx` tabs as Segmented; `CopyText` on theme tokens
- [x] T009 Width: `Form.module.css` page and box, Knowledge entries
- [x] T010 Catalogs en and pt-BR (and the audit label); guide en and pt-BR
- [ ] T011 Look at it at 1920 and 390 px, light and dark (needs the UI build on the lab; orchestrator)
