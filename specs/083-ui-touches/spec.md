# Feature Specification: Five interface touches

**Feature Branch**: `ui-touches`

**Created**: 2026-11-29

**Status**: In progress

**Input**: A review of Epiak's interface against a rival's (ideas only: nothing of its code, texts
or styles is used). The maintainer chose five touches to bring over, in Epiak's own language
(DESIGN.md: tokens only, square corners, colour only on what needs someone).

**Decisions this spec builds on**: spec 007 (the overview), spec 010 (the probable cause), spec 056
(forecasts), spec 077 and 078 (list screens), spec 004 (the go-to field) and DESIGN.md §4 and §5. No
ADR: the overview grows one field and the API one read.

## What is wrong today

1. With no alert open, the overview's Alerts panel is an empty half screen; with one or two it is a
   mostly empty column beside a long timeline (issue #287 fixed the height, not the emptiness).
2. An alert row says what failed and for how long, but not the likely cause Epiak already found, and
   it offers only "I'm on it" or "Open".
3. The keyboard reaches the go-to field (`Ctrl K`) and nothing else; a screen of Settings, which
   holds most of what there is to find, is not in it.
4. A check's list rows say its state now, not how it has been behaving.
5. A host's row shows CPU as one number; a trend needs a click.

## User stories

### US1: A calm state that says something true (P1)

Under no alert, and under one or two, the Alerts panel keeps facts that fill the rest of it, in
quiet type: **Last incident** (how long since it was resolved, which, a link), **Next to watch**
(the nearest forecast of the forecast panel, only when one exists) and **Watched** (how many hosts
and checks). No illustration, no colour. With three or more alerts the list fills the panel and
the facts are not shown.

### US2: The cause and one next step on the alert row (P1)

An alert row shows the first sentence of the incident's probable cause (the model's text when it
wrote one, else the rules' best candidate) and one more action beside the existing one: **See check**
for a check, **See host** for a host or its agent, **See charts** for a threshold's series (the
host's page, which opens on its charts). One extra action per row; the rest stays behind the menu.

### US3: `G` then a key, and Settings in the go-to (P2)

`G` and then a key goes to a place (`G O` overview, `G I` incidents, `G K` knowledge, `G H` hosts,
`G M` map, `G N` insights, `G A` SLA, `G C` charts, `G S` settings). Nothing happens while typing in
a field, with a dialog or a menu open, or with a modifier held; the second key has 1.5 s. The rail's
tooltip says it, and a "Keyboard" list is one click from the go-to's foot. Every screen of Settings
the person may open is found by its name or by a few words of its own, in both languages.

### US4: A strip of a check's last results (P2)

A strip of the last 30 results (up, slow, down, maintenance, no result yet) on a host's checks, on a
check's page and under each object of the availability report. Bars are neutral gray; only a result
that failed has a colour (`--crit`). The strip is one image with a label that sums it up in words,
and each bar says its time and what it was. A result is **slow** when it took more than three times
the median of that check's passing results and at least 200 ms.

### US5: A CPU line on the host row (P3)

On a desk (900 px and up) a host's row draws the last hour of CPU as a thin line under the CPU
meter, for the hosts on the page that send the metric, from one query for all of them. It is gray;
only a host with an open incident about its CPU takes that incident's severity colour.

## Requirements

- **FR-001** `GET /overview` carries `cause` on each open incident that has one: the first sentence,
  at most 160 characters, in the reader's language. One query for all incidents.
- **FR-002** `GET /checks/heartbeats` answers the last results (30 by default, 60 at most) of the
  enabled checks, or of `ids`, in parallel arrays by check id, from the samples the scheduler wrote;
  one request for a whole list. A host's host check names its host.
- **FR-003** The CPU lines come from one range query (`POST /prometheus/api/v1/query_range`) for the
  hosts on the page, at most 200, at a 3 minute step.
- **FR-004** Strings in pt-BR and en; the parity check passes. Every colour a token.
- **FR-005** At 390 px no page scrolls sideways. Nothing here animates.

## Success criteria

- **SC-001** With no alert the Alerts panel has no empty area taller than a fact; with one alert it
  does not stretch an almost empty column.
- **SC-002** `G H` from any screen opens the hosts; typing `gh` in the search field does not.
- **SC-003** The strips and the lines add one request each per list, whatever its length; the
  heartbeat answer is about 270 bytes per check.

## Tasks

- [x] T001 Go: the cause on the overview (`internal/cause` `GetMany`, `internal/api/live.go`), with tests.
- [x] T002 Go: `GET /checks/heartbeats` (`internal/query` `Samples`, `internal/api/heartbeats.go`), with tests.
- [x] T003 UI models with tests: `overviewModel.ts`, `shortcuts.ts`, `heartbeatModel.ts`, `hostSparkModel.ts`.
- [x] T004 UI: the screens, strings, and `e2e/ui-touches.spec.ts`.
- [ ] T005 Lab gate and the browser test; screenshots with production's data; release.
