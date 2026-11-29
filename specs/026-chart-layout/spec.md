# Feature Specification: Chart Layout

**Feature Branch**: `ui-charts2`

**Created**: 2026-11-14

**Status**: Draft

**Input**: The maintainer's feedback on v0.0.9: the charts of a host page still differ in size;
the legend should read "name, value" on the left and "min, max" on the right; the overview's
"CPU of the busiest hosts" has end-of-line numbers that look stuck, and would be better smaller
with a table beside it.

**Decisions this spec builds on**: ADR-0009 (one chart, uPlot), ADR-0014 and
`docs/design/DESIGN.md` (tokens only, square corners). No new ADR: layout only, no data or API
change, no migration.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Every chart card is the same size (Priority: P1)

On a host page, the Charts screen and a panel's board, all cards of a grid have the same height,
whatever their legend holds. A card with many lines (filesystems) does not grow its row.

**Acceptance Scenarios**:

1. **Given** a grid of charts with legends of one, three and five lines, **Then** every card has
   the same height and no row is taller than another.
2. **Given** a legend longer than three lines, **Then** three are visible and the rest scroll
   inside the legend; the plot keeps its size.
3. **Given** a card with a short legend, **Then** its plot takes the spare height, so the card
   has no empty band.

### User Story 2 - The legend reads name and value, then the range (Priority: P1)

Each legend line shows the swatch, the name and, right next to the name, the current value (or
the value under the cursor). The lowest and highest of the period are aligned at the right edge.
A long name is shortened before the value is pushed away.

### User Story 3 - The busiest hosts' CPU is a small chart and a table (Priority: P2)

On the overview, the chart has no labels drawn at the line ends. To its right is a table with a
row per host: swatch, host (a link), current, lowest, highest. On a narrow screen the table goes
under the chart. The values follow the cursor like every legend.

## Requirements

- **FR-001**: Grids of charts (`Host`, `MyCharts`, the panel board) give all cards one height:
  rows of equal height, the legend capped at three visible lines, the plot filling the rest.
- **FR-002**: Every host chart has the same plot minimum height (the former single-line one).
- **FR-003**: Legend line columns: swatch, name (shrinks and truncates), value (left-aligned,
  next to the name), range (right-aligned, only when the line moved, as before).
- **FR-004**: `Chart` has a `table` mode in place of `summary`: no end-of-line labels, no
  right gutter, the legend rendered as a table beside the plot (under it in a narrow card).
  `summary` and its drawing hook are removed (its only user was the overview).
- **FR-005**: The table's host column links to the host page; numbers use tabular figures.

## Assumptions

- "The size of the second row" is read as: a two to three line legend over a 120px plot. The card
  height is whatever that card needs, and `grid-auto-rows: 1fr` makes every row that tall.
- The legend cap is three lines with scrolling, not a "+N" label: scrolling needs no new text.
- The table's name column is the series label, which for this chart is the host name.
- The hover value replaces "latest" in the table as in the legend; min and max stay fixed.
