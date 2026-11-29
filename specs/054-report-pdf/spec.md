# Feature Specification: Designed PDF of the Availability Report

**Feature Branch**: `report-pdf`

**Created**: 2026-11-15

**Status**: Draft

**Input**: Issue #86, "Designed PDF of the availability report" (maintainer, 2026-10-17): "Its own
template: cover with the period and the objects, the summary, each object's outages, page numbers.
In v1 the PDF is the browser printing the report as on screen."

**Decisions this spec builds on**: spec 023 (the report and its labels), spec 004 and spec 007
(the design system). Principle II (a single binary, no runtime dependency): no PDF library and no
server-side rendering. No new ADR: nothing here changes a decision.

## User Scenarios & Testing

### User Story 1 - A designed document from the browser's print (P1)

The maintainer chooses PDF in the availability report's Download menu. The browser's print opens,
and "Save as PDF" gives a document: a cover with the period and the objects covered, the summary in
numbers, the table of objects worst first, then each object's outages in a table, with page numbers
on every page and no application chrome.

**Acceptance Scenarios**:

1. **Given** the report on screen for a period and a set of objects, **When** PDF is chosen, **Then**
   the print preview starts with a cover page: the title, the period, the time of generation, the
   labels chosen (if any), and the names of the objects covered.
2. **Given** the print, **Then** no frame, toolbar, menu, alert button or screen heading of the
   application is printed; the document has the report's own heading only (on the cover).
3. **Given** the print, **Then** every page carries a page number "n / total" at the bottom right,
   and the brand "EPIAK" at the bottom left.
4. **Given** the print, **Then** after the summary and the table comes a section per object, worst
   first, with its availability and a table of its outages: start, end (or "still open"), length
   and reason. An object with no outage says so in one line.
5. **Given** a table row or an object's section, **Then** it is not split across pages, and the
   table header repeats on each page.

### User Story 2 - The screen does not change (P1)

The maintainer sees the same report as before on screen: the same toolbar, counters, table and
outage marks. Everything new is print-only.

**Acceptance Scenarios**:

1. **Given** the availability screen, **When** it is viewed (not printed), **Then** the cover and the
   outage sections are not displayed and the layout is the one of spec 023.
2. **Given** the dark theme, **When** the report is printed, **Then** the paper is white with dark
   text: the printed page does not inherit the screen's colours.

## Requirements

- **FR-001** The PDF is produced by the browser's print (`window.print()`). No PDF library, no
  server route, no change to the API or to server code.
- **FR-002** The Download menu's PDF item stays where it is and keeps its label; it calls the print.
  No second PDF control is added to the toolbar.
- **FR-003** Print-only elements (cover, outage sections) are hidden on screen and shown only in
  print. The on-screen markup of the report is unchanged.
- **FR-004** A print stylesheet hides the application chrome (the frame, the toolbar, the menus,
  the portals) and prints the report alone on white.
- **FR-005** `@page` sets an A4 page with margins, the brand at the bottom left and "n / total" at
  the bottom right (CSS margin boxes with `counter(page)` and `counter(pages)`).
- **FR-006** The print palette is light, set as design tokens in `web/app/src/theme/tokens.css`
  under `@media print`, so that a dark screen prints on paper.
- **FR-007** Every new text is in the UI catalog in `en` and `pt-BR` (`web/app/src/locales/`), with
  the parity test passing. Dates and numbers use the existing formatters.
- **FR-008** Outage rows in print do not link (no URL is printed); the rest is the data the screen
  already has (`report.incidents`, the period, the rows).

## Assumptions

1. **A4.** The maintainer is in Brazil; the page is A4 with 18 mm and 16 mm margins. Letter is not
   offered. (Browsers print Letter when the printer says so; `size: A4` is the default here.)
2. **Page numbers need margin boxes.** Chrome and Edge (131 and later) and Firefox print
   `counter(pages)` in margin boxes. Safari does not support margin boxes: its print has no page
   numbers, and the rest of the document is unchanged. Recorded here, not worked around.
3. **The PDF item is the existing one.** The Download menu already has "PDF" calling the print
   (spec 023). The issue's "PDF button" is read as that item; a second button would duplicate it.
4. **Outage lengths are clipped to the period**, as the strip on screen draws them: the part of an
   outage inside the period counts, and an open outage runs to the period's end.
5. **The cover is the print heading.** The on-screen heading and the `printHead` line of spec 023
   are replaced by the cover in print; on screen nothing changes.
6. **Language.** The document is printed in the language of the screen. CSS strings carry no text:
   the page numbers are digits only, and the brand is the product name.
