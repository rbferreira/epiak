# Feature Specification: The incident timeline, as it was

**Feature Branch**: `timeline-back`

**Created**: 2026-11-29

**Status**: Implemented

**Input**: The maintainer, after seeing v0.0.43 in production (translated): "I want the timeline
back as it was! It lost all its charm this way!"

**Decisions this spec builds on**: spec 084, whose timeline half it reverts. No ADR.

## What happened

Spec 084 rebuilt **Incidents > Timeline** as a dense list (counters as views, rows grouped by day,
fourteen events a screen). It answered a measured complaint (86 px a row) but took away what the
screen was liked for: the alternating cards along a line. A measurement does not outrank the
person who looks at the screen every day.

## What is restored (FR-001 to FR-004)

- **FR-001**: the screen is the one of v0.0.42 (commit `7a532af`): a line down the middle, the
  events of the period as cards on either side, newest first and alternating from the right, a
  heading per day, "see more" every 30 lines, the line on the left edge on a phone.
- **FR-002**: the card content, spacing, symbols and entrance are those files, byte for byte
  (`IncidentTimeline.tsx`, `IncidentTimeline.module.css`, `Incidents.tsx`, `incidents-data.ts`).
- **FR-003**: the `?show=` parameter, the three counters and the list model (`timelineListModel`)
  go, with their strings and tests. `?view=timeline` is unchanged, so the overview's link works.
- **FR-004**: the loading and "no event" states are the old ones.

## What stays of spec 084

The knowledge library and drafts lists, the bulk discard of drafts, `GET /knowledge?status=all`,
`GET /incidents?sort=resolved`: untouched. The incident API still sends `resolution` and
`maintenance`; the screen no longer reads them.

One fix that does not change the look is kept on the old code (FR-005): a period that runs up to now
has no end, so a new incident less than a minute old is not cut off by the floored minute
(`periodEvents(..., to | null)`, with its test). The "Yesterday" label and the day groups of the
list went with the list: the old screen labels days "Today" or by date.

## Success criteria

- **SC-001**: the restored files equal those at `7a532af`, apart from FR-005.
- **SC-002**: `tsc`, vitest, lint, build and `npm run check` (both locales complete, no unused key)
  pass; the e2e spec asserts the cards are there, alternate, link to their incident, and nothing
  scrolls sideways at 390 px.

## Tasks

- [x] T001 Restore the screen, its CSS, the URL state and the data helpers from `7a532af`.
- [x] T002 Re-apply the open-ended period fix and its test.
- [x] T003 Remove the list model, its tests and the catalog keys only it used.
- [x] T004 Replace the e2e spec; mark spec 084's timeline half as reverted.
