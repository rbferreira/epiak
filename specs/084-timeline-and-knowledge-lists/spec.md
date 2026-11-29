# Feature Specification: The incident timeline and Knowledge as lists of things

**Feature Branch**: `timeline-compact`

**Created**: 2026-11-29

**Status**: In progress

> **The timeline half of this spec (Incidents > Timeline as a list) was reverted by spec 093**: the
> maintainer wanted the alternating cards back. The Knowledge half stays.

**Input**: Items 4 and 7 of the review of the list screens (#289), approved by the maintainer after
Hosts (spec 078) and the three settings lists (spec 079). Same treatment: DESIGN.md §4 "A list of
things".

**Decisions this spec builds on**: spec 009 and 023 (knowledge and its two places), spec 017 (bulk
actions: one request, one transaction, one audit entry per object), spec 077, 078 and 079 (the
pattern and its shared parts, `routes/settings/ListParts.tsx` and `Lists.module.css`). No ADR: one
route for discarding many drafts, and one more value for a list filter.

## What is wrong today

Measured with production v0.0.39 (review #289):

1. **Incidents › Timeline** (248 events in 7 days): alternating cards on both sides of a central
   line, median 86 px a row, six events a screen. The overview's own timeline shows the same events
   at 46 px. No day is a group you can scan, the time is on the card, and there is nothing to ask
   "what needs someone" of: open, resolved and closed-by-Epiak events are one stream.
2. **Knowledge** (12 entries in the library, 128 drafts in the queue): cards of 130 px, a title, a
   line of text, a meta line with a full timestamp with seconds. The question of the screen is the
   queue, and it is a banner and a second tab. 128 drafts can only be opened one by one: there is no
   way out of the queue except 128 visits.

## User stories

### US1: The timeline opens on what is still open (P1)

On Incidents, the timeline mode shows counters as views, kept in the address (`?show=`, because
`?view=` already says list or timeline and the overview links to it):
**Open now** (`open`: events of incidents still open; the default when it counts something, in
`--med`), **Set aside by Epiak** (`quiet`: events of incidents Epiak kept silent in maintenance or
closed without a recovery: no data, removed, disabled), **All events** (`all`). The search and the severity filter stay, and the
counters follow them. The period stays.

- Rows are grouped by day (Today, Yesterday, then the weekday and date), each row has its time of
  day, the full time on hover.
- The header row is for screen readers only, so the screen keeps its height for events.
- A row is two lines, at most 64 px: a symbol of DESIGN.md §4 (a diamond for an opening, a square
  for someone taking it, a dot for the resolution), the incident's name as a link and what
  happened ("web-01 is down", "taken by alexander", "back to normal"); under it, in mono muted, the
  severity, how long it was open or lasted, and the object.
- Events of one kind that read the same in the same minute stay one row ("8 x back to normal") and
  its one action, **Show 8**, lists them below the row.
- Colour only on what is open: a 4 px rule in the severity's colour on a row whose incident is
  still open, and the symbols keep their colour as the timeline of DESIGN.md §4 says. A resolved
  incident's text is `--muted`.

### US2: Knowledge opens on the drafts waiting for someone (P1)

Counters as views, in `?view=`: **Drafts waiting for you** (default while there are any, in
`--med`), **Library** (confirmed), **All** (drafts, library and archived). The search and the type
filter stay and apply to the view.

- A row is two lines: the title with its badges (expired, archived), and under it in mono muted the
  kind, when it was written or last confirmed ("3 h ago"), by whom (a person, the model, Epiak) and
  the incident it came from. A column says what it applies to.
- One action per row: **Review** for a draft, **Open** for an entry; the rest in the row's menu
  (discard a draft; archive or restore an entry) for those who may write.
- Groups in a fixed order: drafts by what they are about (as the queue did), the library by kind
  (resolution, runbook, known issue, postmortem, note), All by status (drafts, library, archived).

### US3: A way out of 128 drafts (P1)

In the drafts view, an operator ticks drafts (or all of the view) and chooses **Discard**. A dialog
lists every draft by title and says nothing else changes: confirmed entries are never touched.
Confirming discards them in one step. Confirming many is not offered: a draft needs a person to
read it and give the fix (spec 009); discarding is what a pile of stale drafts needs.

## Requirements

- **FR-001** `GET /knowledge` accepts `status=all` (drafts, library and archived together, newest
  first). An unknown status is still `400 invalid_input`.
- **FR-002** `GET /knowledge/summary` also answers how many entries are confirmed and archived:
  `{drafts, confirmed, archived}`.
- **FR-003** `POST /knowledge/discard` with `{ids: [...]}` discards those drafts in one
  transaction (operator; a token may not, as for a single discard). 1 to 200 ids, duplicates
  collapse. A confirmed or archived entry, or one that is gone, is skipped with a reason
  (`not_draft`, `not_found`) and nothing else changes. One `knowledge.discard` audit entry per
  discarded draft, marked `bulk`. The answer lists what was discarded and what was skipped.
- **FR-004** Incidents' timeline mode has the three views, `?show=open|quiet|all`, the search and
  the severity in the address; the counters count the events of the period after the search and the
  severity.
- **FR-005** Both screens use the shared parts (`ViewCounters`, `GroupHead`, `RowMenu`, the list
  styles) with table semantics: a `<table>`, a header row, a `<tbody>` per group whose heading
  cell has `scope="rowgroup"`.
- **FR-006** Strings in pt-BR and en; the parity check passes; keys the old screens used and the
  new ones do not are removed.
- **FR-007** Every colour a token; severity colour only on what is open. No new dependency.

## Success criteria

- **SC-001** At 1440 x 900, the timeline with nothing open shows at least 14 events before the
  first scroll, and no row is taller than 64 px (production's data: 248 events in 7 days).
- **SC-002** At 390 px no page scrolls sideways, on either screen.
- **SC-003** Knowledge opens on the drafts while there are any, and no row is taller than 64 px;
  discarding the 128 drafts takes one selection and one confirmation.
- **SC-004** A search, a view and a type survive a reload and the back button (they are in the
  address).

## Out of scope

- The entry's own page, and confirming drafts in bulk (above).
- The overview's timeline, which is the model for the compact row and is not changed.
- Moving the shared list parts out of `routes/settings/`: imported from there for now.

## Tasks

- [x] T001 Go: `status=all`, the counts in the summary, `POST /knowledge/discard`, with tests;
  contract.
- [x] T002 `timelineListModel.ts` (views, counts, days, rows) with tests; `incidentsModel` for
  `?show=`.
- [x] T003 `IncidentTimeline` rebuilt as the list; the Incidents screen's counters.
- [x] T004 `knowledgeModel.ts` (views, groups, rows, selection) with tests.
- [x] T005 `Knowledge.tsx` rebuilt as the list, the bulk bar and its confirmation.
- [x] T006 Strings in both locales, unused keys removed; `screens.json`; Playwright specs.
- [ ] T007 Lab gate; screenshots with production's data; release; check SC-001 to SC-004.
