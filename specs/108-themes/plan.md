# Plan: Themes

## Survey (2026-12-03, before any change)

`web/app/src` has 78 CSS modules (5,875 lines). What they write today:

| What | Count | Where |
|---|---|---|
| `border-radius: 0` | 24 | 18 files: inputs, selects, buttons, the switch, code boxes |
| `border-radius: var(--radius)` (`--radius` is `0`) | 14 | AskPromQL, Mark, SavedViews, Explore, Host, MyCharts |
| `border-radius: 50%` (a round dot) | 9 | Mark, Status, HostPresence, the timelines' resolved symbol, StatusPage |
| `border-radius: 1px` (a square dot) | 4 | Status, StatusPage |
| `box-shadow: var(--lift)` (a panel) | 53 | 31 files |
| `box-shadow: var(--float-shadow)` (a floating thing) | 12 | 11 files |
| literal cast shadows | 0 | every cast shadow is a token; the rest are inset rules (lines) and glows |
| `background: var(--panel)` | 113 | 43 files: panels, cells, rows, menus, dialogs, a symbol's hollow |
| `background: var(--raised)` | 113 | heading rows, inputs, hovers, tooltips |
| a 1 px gap grid on a `--line` ground (counters) | 9 | Overview, Availability, Insights, Containers, Found, Hosts, Lists, HostHeader, When |
| `backdrop-filter` | 2 (+2 off) | Layout (the glass bar) |
| `clip-path` | 8 | Layout ×5 (the frame's cut and stripes, the alert button), Page (the session card's band), Panel (panel mode's band), Button (the ink's 45° edge) |

Inline styles in TSX write none of these. The chart canvas reads `--line`, `--line-2`, `--muted`.

### Device preferences today

`theme/theme.ts`: `theme` (system/light/dark), `bar` (glass/solid), `background` (plain/grid), each
in `localStorage` (`epiak.theme`, `epiak.bar`, `epiak.background`, removed when default), written on
`<html>` as `data-theme`, `data-bar`, `data-grid` by `applyAppearance()`, called in `main.tsx`
before the first render. `MySettings.tsx` › Appearance shows a `Segmented` per choice and applies
it at once (`setAppearance`), outside the save bar.

## Design

- **`data-look`** on `<html>`: `glass-a`, `glass-b`, or absent (Instrument). A fourth key
  `epiak.look` in `theme.ts`, same pattern. Panel mode (`/panel`) holds `instrument` while it is
  mounted.
- **Shape tokens** (Instrument / Glass A / Glass B): `--r-small` 0/0/8px, `--r-panel` 0/0/18px,
  `--r-panel-in` (the panel's radius inside its border), `--r-bar` 0/0/16px, `--r-pill`
  0/0/999px, `--r-tick` 1px (a square dot), `--frame-float` 0/0/10px, `--frame-cut` 1/1/0,
  `--rule-x`/`--rule-y` 0/0/6px·8px (where a 4 px severity rule sits).
- **Surface tokens**: `--surface-ground` (panel), `--surface-head` (its heading row),
  `--surface-edge` (border), `--surface-light` (inner light), `--surface-shadow`,
  `--surface-filter`; `--surface-cell`, `--surface-seam`, `--surface-cell-ring` for the 1 px gap
  grids; `--float-ground`, `--float-filter` for menus, dialogs, pickers, tooltips;
  `--frame-ground`, `--frame-filter`, `--frame-light` for the bars; `--canvas-image`.
  Instrument's values are today's literals and tokens (`--panel`, `--raised`, `--line`, `--lift`,
  `none`, `0`), so no pixel moves.
- **The cut** moves to one shared module, `components/Cut.module.css`, composed by the frame, the
  session card's band and panel mode's band. Its geometry reads `--frame-cut`.
- **The 4 px severity rule** (`ProblemRule.module.css`) becomes a pseudo-element placed by
  `--rule-x`/`--rule-y` with `--r-pill` ends: the same pixels in Instrument, inset and rounded in
  Glass B (the drawing's `.alert::before`).
- **Canvas**: `body::before`, fixed, `--canvas-image` (radial shapes from `--s1`, `--s6`, `--s2`;
  light: tints toward white so muted text on the canvas keeps 4.5:1).
- **Fallbacks**: `@supports not (backdrop-filter)` and `prefers-reduced-transparency: reduce` set
  the glass grounds to the solid `--panel`/`--raised`/`--bar` and the filters to `none`, shapes
  kept.

## Order

1. Survey (this file). 2. Tokens with Instrument's values; every module moved; screens' browser
tests unchanged. 3. FR-002 rule test. 4. The "Look" preference and its control. 5. Glass A, then
Glass B, screen by screen. 6. Fallbacks. 7. `contrast.md`. 8. DESIGN.md "Themes", ADR-0014 note.
9. Browser tests of SC-002, the screenshot script of SC-004.
