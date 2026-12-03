# Feature Specification: Screens with Room

**Feature Branch**: `respiro`

**Created**: 2026-12-03

**Status**: Draft

**Input**: Issue #332. The maintainer, 2026-12-02, with four screenshots: "Percebi que temos muito
texto colado e isso dificulta num sistema que a premissa deveria ser bater o olho e identificar.
Talvez um pouco disso seja culpa minha porque eu te proibi de usar muitas cores e você levou super
ao pé da letra. Olha só o tanto que o texto é socado! Talvez faltem divisões claras." He was shown
each screen as it is and in two proposals (A: room and hierarchy only; B: A plus colour and shape
with a purpose) and chose, on 2026-12-03: **B on the four screens**, and of the open incidents on
the Overview: "Espaçado demais" (too much room).

**Decisions this spec builds on**: ADR-0014 and `docs/design/DESIGN.md` (tokens only, square
corners), with one rule relaxed by the maintainer's choice: colour is still never decoration, but
it may mark what differs from the rest (a kind, a state, a severity), not only what needs someone.
Spec 077 (the Discovery list is the pattern for lists), spec 084 (knowledge lists), spec 090 (cited
answers), spec 099 and `docs/design/MESSAGES.md` (every sentence).

## What made the screens read as packed text

Title, text and detail had almost the same weight; lines had little room and one hairline between
them; each line repeated what the group's header already said; text ran from edge to edge with
conclusion and evidence in one block; time, author and state changed place on every line; colour
and shape said almost nothing.

## User Scenarios & Testing

### User Story 1 - The knowledge base, grouped by object (P1)

1. **Given** a group, **Then** its entries do not repeat the object's name the group's header
   already says: a title that starts with the object's name and a separator shows the rest.
2. **Given** a wide screen, **Then** kind, state with age, and author are columns, the same on
   every line; on a phone they wrap under the title.
3. **Given** three or more entries in a row with the same kind and the same state, **Then** they
   are one line that says how many and what ("7 incident reports in draft"), with their range and
   the newest one's age, and it opens to show them. Selecting, opening and the bulk actions work on
   the entries inside as before.
4. **Given** kinds and states, **Then** a small label marks a kind written by a person (a
   resolution, a note) and the state that differs; what repeats is said once, in the group's header
   and in the folded line, not on every line.

### User Story 2 - Open incidents on the Overview (P1)

1. **Given** an open incident, **Then** a thin bar of its severity's colour runs down its left
   edge, and its severity is a small label.
2. **Then** how long it has been open is always at the right, the probable cause is quieter than
   the title and at most about 72 characters wide, and who is acting is at the right of the last
   line; only an incident nobody took carries colour there.
3. **Then** it is compact: the maintainer found the proposal's spacing too much. An incident with a
   two-line cause takes at most about a quarter more height than before this change, not twice.

### User Story 3 - The probable cause on the incident's page (P1)

1. **Given** an answer, **Then** its summary is the first thing, in a block of its own at most about
   72 characters wide, with how sure the model says it is as a label in the header.
2. **Given** an answer that says what to check first (a new, optional field), **Then** that
   sentence comes right under the summary, named. An answer from before this change has none and
   shows none.
3. **Then** the reasoning and its evidence are folded: one line says how many points and how many
   facts, and opens them, each point numbered with its facts as short items with the kind of fact
   as a small label. The rating buttons and the watch panel stay where they are and work as before.

### User Story 4 - The "What we know" panel (P1)

1. **Given** an entry about this very host or object, **Then** it stands out at the top ("Last
   time on web1"), marked as the same host, and is not repeated below.
2. **Given** entries found by their words on other hosts, **Then** they are one group with a name
   that says so, once, instead of the same reason under each.
3. **Then** each entry's kind is a small label at the right, the same labels as in the knowledge
   base.

## Requirements

- **FR-001** Tokens only; every new colour use is a `color-mix` of existing tokens or an existing
  token; square corners; both themes; no sideways scroll at 390 px; every screen passes the
  accessibility test in both themes (contrast 4.5:1 for text on the ground it sits on).
- **FR-002** No API change for screens 1, 2 and 4. Screen 3 adds one optional field to the
  probable cause's answer, `check_first` (one sentence), asked from the model and stored with the
  answer; an older answer without it reads as before.
- **FR-003** The incident timeline (`IncidentTimeline.module.css`, the card structure of
  `Incidents.tsx`) does not change.
- **FR-004** Every new sentence is in English and Brazilian Portuguese and follows
  `docs/design/MESSAGES.md`; plurals have their forms.
- **FR-005** What is folded is a `details` element or behaves as one for the keyboard and a screen
  reader; nothing is reachable only by hover.

## Success criteria

- **SC-001** The four screens in the demo, in both themes, wide and at 390 px, as screenshots the
  maintainer can compare with before.
- **SC-002** The interface tests and the browser tests pass, with new ones for the folded line
  (User Story 1.3), the grouping of "What we know", and the folded reasoning.
