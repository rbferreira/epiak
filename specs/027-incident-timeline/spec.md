# Feature Specification: Incident Timeline

**Feature Branch**: `incidents-timeline`

**Created**: 2026-11-14

**Status**: Implemented

**Input**: Maintainer feedback on v0.0.9: the overview's "Last 24 hours" ends in a link to the list of
all incidents, where there is no timeline; the Incidents screen should offer a switch, in the style
of the other segmented controls, between the list and a timeline whose line runs down the middle
with the events alternating left and right.

**Decisions this spec builds on**: DESIGN.md section 4 (symbols and the segmented control). No new
ADR, no API change: the timeline is built in the browser from `GET /incidents`, as the overview's
is (spec 004).

## User Scenarios & Testing

### User Story 1 - Switch the Incidents screen to a timeline (P1)

At the top of Incidents there is a sliding "List | Timeline" control. Choosing Timeline replaces the
resolved list by the events of the period (openings, acknowledgements, resolutions), newest first,
as cards alternating on both sides of a central line. The choice is in the link (`?view=timeline`).

**Acceptance Scenarios**:

1. **Given** the list view, **When** the control is moved to Timeline, **Then** the URL carries
   `view=timeline`, the other parameters stay, and opening that link shows the timeline.
2. **Given** the timeline, **When** the period, the search or the severity changes, **Then** the
   events are those of the matching incidents in that period, as in the list.
3. **Given** more than 30 lines, **Then** the first 30 show and "See more (N)" adds 30 more.
4. **Given** a phone (under 640 px), **Then** the line is at the left edge and all cards are on
   its right.

### User Story 2 - The overview leads to the timeline (P2)

The overview's "Last 24 hours" keeps its inline "See more" past 8 lines; its footer link reads
"See the full timeline" and opens `/incidents?view=timeline`. The list stays one click away.

## Requirements

- **FR-001**: The screen offers the List and Timeline views through `Segmented`, same sliding style.
- **FR-002**: The timeline view groups events as the overview does (`groupEvents`), over the
  chosen period, honoring search and severity.
- **FR-003**: Cards carry the time, the symbol on the line (DESIGN.md section 4), the name, the
  reason and the duration or state; days are separated on the line.
- **FR-004**: Cards ease in; `prefers-reduced-motion` turns it off (global rule in `tokens.css`).
- **FR-005**: Texts exist in `en` and `pt-BR`.

## Assumptions

- The open-incidents panel stays on top in both views.
- Sides alternate from the right, continuing across days, so columns stay balanced.
- The timeline asks `GET /incidents?state=all&since&until&limit=1000` (the same cap and notice as
  the list); events of incidents merged into another are left out, as in the overview.
- Time sits at the top of each card, not apart from it, so the cards stay self-contained on a phone.
