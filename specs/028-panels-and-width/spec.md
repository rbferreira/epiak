# Feature Specification: Panels tab clarity and the use of width

**Feature Branch**: `panels-ux` | **Created**: 2026-11-14 | **Status**: Implemented (not yet merged)

**Input**: maintainer feedback on production v0.0.9: "the Panels screen is very confusing to use"
and "on several screens you keep putting everything on the left and leaving an empty space on the
right". He likes small polished details (sliding segmented controls) and wants them consistent.

**Decisions this spec builds on**: spec 024 (charts in panels: what a panel shows, its board,
`Show on a panel`), ADR-0014 and `docs/design/DESIGN.md` (tokens only, square corners, color only
on what is open, the Segmented control of section 4). No new ADR: no decision changes.

## What was wrong (seen on the production screenshot, 1920x1080)

- The intro said a panel "shows the overview only", which stopped being true in spec 024.
- The create form was a narrow stack on the left; 60% of the screen was empty.
- After "Create a panel link" it was unclear where the link was and what to do with it.
- States ("in use", "waiting for the device", "revoked") read as loose text.
- What a panel shows was a raw `<select>`; its board was a list with "Remove" and nothing else:
  no preview, no way to add a chart from here, no reorder; revoked panels cluttered the list.
- The buttons used `Host.module.css` classes built on tokens that do not exist in the theme, so
  they looked like browser defaults.

## User Scenarios

### US1 - Make a panel and know what to do next (P1)

**Acceptance**: pressing **New panel** opens a dialog (name, what it shows as the sliding control).
Creating it replaces the form with the link, a **Copy** button and one line: "Open this link in
the browser of the TV to pair it", then that the link works once, within 10 minutes. The link is
the same one the API always returned.

### US2 - See and shape a panel (P1)

**Acceptance**: each live panel is a card in a grid that uses the width: name, a status badge (a
word with a mark; the only colored mark is the dot of "in use"), what it shows as a sliding
**Overview | Charts | Both**, a miniature of what the screen draws (overview strip, tiles of the
board, or both), its board, last contact, and Revoke (through the shared confirmation dialog). A
panel that is waiting or expired says what to do. With no live panel the tab shows three steps
instead of a blank page.

### US3 - Add and reorder charts from the panel (P1)

**Acceptance**: **Add charts** opens a searchable list of the person's own charts and of every
chart of every host's package (a chart already on the board is marked and cannot be added twice;
the list stops at the board's limit of 24). The board lists its charts with up and down buttons
(keyboard friendly) and Remove. The order is saved on the server and the wall follows it.

### US4 - Revoked panels get out of the way (P2)

**Acceptance**: revoked panels are folded under **Revoked (N)**; the group is absent when there
are none.

### US5 - Screens use their width (P1)

**Acceptance**: see the audit below. At 1920 px no audited screen has its content in a narrow
left stack with the right half empty; on a phone every screen is still one column.

### US6 - The same sliding control everywhere (P2)

**Acceptance**: the two tabs of Charts (My charts | Panels) are the Segmented control, not a
different strip.

## Requirements

- **FR-001** `PUT /api/v1/panels/{id}/charts/order` with `{"ids": [...]}`: administrators only; the
  ids must be exactly the charts of a live panel's board, once each, else 400 `invalid_input`
  (field `ids`) and nothing changes; an unknown or revoked panel is 404; a panel session is
  refused (it is read-only). Audited as `panel.chart_order`. It has a screen (`PanelCard.tsx`) and
  is listed in `screens.json`.
- **FR-002** No migration: the position column of `panel_charts` already orders the board.
- **FR-003** Every new string is in both catalogs; counts use a named `n`, not i18next's `count`,
  where the sentence has no plural (so no `_zero` form is owed).
- **FR-004** Buttons and fields on the tab come from `Form.module.css` and `Forms.module.css`
  (`primary`, `secondary`, `danger`), the Segmented component, and `Confirm`; nothing is a
  browser default.

## Width audit (1920 px)

The common cause was `.page { max-width: 1180px }` pinned to the left in `Form.module.css`, plus
forms whose controls were one column wide, plus lists that stayed one column.

| Screen | Before | Now |
|---|---|---|
| Charts > Panels | form stack at left, list 1180 px | header with action; cards in an auto-fill grid (min 460 px); three-step strip when empty; dialogs for new panel and chart picker |
| Charts tabs | plain underlined strip | Segmented control, as elsewhere |
| Settings subpages and forms (`Form.module.css` `.page`: Server, Backups, AI, TLS, Config file, Thresholds, Tokens, Users, Channels, Clusters, Coolify, Targets, Labels, Agents, Maintenance, Audit, My settings, New host/check...) | 1180 px at the left | limit raised to 1480 px and centered, so the gutters are balanced; a box of fields lays out in two columns when it has room for two (blocks such as rows, buttons, notices, textareas keep the whole row), one column on a phone |
| Settings index | already an auto-fill grid | unchanged |
| Knowledge (Library and Review queue) | one entry per full-width row | entries in as many columns of at least 520 px as fit; the object and incident pages keep their single column |
| Insights | counters, two-column grids | already used the width: no change |

Not touched on purpose (other work owns them): Availability, Incidents, Overview, the host metric
grid, `Chart.tsx`, theme tokens, fonts, colors.

## Assumptions

- "Mini preview" is a schematic drawn from the content and the board's titles, not a live render:
  the real wall needs a paired device and a session, and a faithful render would duplicate it.
- Reordering by up/down buttons, not drag: it works from the keyboard and on a phone, and `My
  charts` already offers drag for the user's own board.
- The chart picker copies a host chart as `"<host> · <chart name>"` with a 6 h period, the same
  title the host page gives it; the period of a board chart is not editable here (unchanged).
- `Both` is the short label for `charts_alerts`; the long label ("Charts with alerts") stays in
  the audit and the hints.
- Revoked panels are only listed (name, last contact): they cannot be restored or deleted today
  and this spec does not add that.
- A centered 1480 px page was chosen over stretching forms to the window: fields keep readable
  widths. Screens whose content is a grid already use the window.
- No screenshots were produced (the UI build on the lab fails on a missing font package, see the
  report); the layout was reasoned from the CSS and must be looked at by the orchestrator.
