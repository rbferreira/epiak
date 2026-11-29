# Feature Specification: Audit, Maintenance and Agents as lists of things

**Feature Branch**: `settings-lists`

**Created**: 2026-11-28

**Status**: In progress

**Input**: Issue #294, item 2 of the order suggested by the review of the list screens (#289). The
maintainer asked for it directly, without a mockup: the three settings lists get the treatment the
hosts list got (spec 078).

**Decisions this spec builds on**: spec 006 (the three screens: stories 3 and 6), ADR-0008 (agent
updates in waves), spec 077, spec 078 and DESIGN.md §4 "A list of things". No ADR: the audit API
grows two filters and a count.

## What is wrong today

1. **Audit** (829 entries in 30 days in production, 262 of them sign-ins and 444 Epiak's own work):
   a full date with seconds on every row, the detail as raw JSON, filters that need the exact
   action name (`host.update`), and the sign-ins and the model's drafts bury the changes people
   made.
2. **Maintenance** (10 windows, all ended): each row has Edit and a red "Remove window"; names wrap
   mid-word; the 30-day calendar is a row per window, mostly empty.
3. **Agents** (21): names wrap mid-word; 20 rows repeat "connected · updated to v0.0.41"; the one
   that matters (ops-dashboard, v0.0.3, silent since 28/10) is first but does not stand out.

## User stories

### US1: Audit opens on the changes people made (P1)

Counters as views: **Changes by people** (the default), **Epiak by itself**, **Sign-ins**, **All**,
kept in `?view=`. A person is a user, a token, or someone acting from a chat (an acknowledgement
from Telegram is recorded by Epiak in their name). Sign-ins are login, login.failed and logout;
the counter says how many failed.

- One search instead of "who" and "action": it matches the actor, the action code, the object and
  the detail, and the action's words in the reader's language ("manutenção" finds
  maintenance.create). The period stays.
- Rows grouped by day (Today, Yesterday, then the weekday and date), the time of day on each row
  (the full time on hover).
- A row: the action in words and what it touched (a link for a host, a check, an incident or a
  knowledge entry), under it the detail as facts ("changed address", "gateway → core-gw",
  "10.100.0.0/23 · on schedule") and the action code; who did it in words ("Proxmox reader ·
  homelab", "the model"), and from where for a person. A failed sign-in carries a badge in `--med`.

### US2: Maintenance opens on what runs now and what is planned (P1)

Counters as views: **Now and planned** (the default when it counts something, All otherwise),
**Ended**, **All**. Groups in a fixed order: Now (what ends first on top), Planned (what starts
first), Ended (what ended last).

- A row: the host or check (a link), cut with an ellipsis, never wrapped; under it the schedule,
  the note and who made it. When: "ends in 2 h", "in 3 days", "ended 12 days ago", the date under it.
- One action: **End now** while a one-off or "until I end it" window runs, **Edit** while one is
  planned; the rest (edit, remove) in the row's menu. The edit form opens below its row.
- The calendar of the next 30 days lists only the windows that still run, and is not shown in
  Ended or when none does.

### US3: Agents opens on the ones that need someone (P1)

Counters as views: **Need attention** (silent, behind, or whose last update failed; the default
when it counts something, in `--med`), **Current**, **All**. Silent agents first, then the rest by
name.

- A current agent is one line: its name, its version, "connected".
- An agent that needs someone has a `--med` rule and a badge per reason (Silent, Behind, Update
  failed in `--crit`), and a second line: when it was last heard, the update going on or the one
  that failed.
- **Update** only for an agent that is behind and connected (the server refuses a silent one).

## Requirements

- **FR-001** `GET /audit` takes `view` (people, epiak, sign_ins), `q` and `q_actions`; an unknown
  view is `400 invalid_input`.
- **FR-002** `GET /audit/counts` answers how many entries each view holds, and the failed sign-ins,
  for the same period and search.
- **FR-003** Strings in pt-BR and en; the parity check passes.
- **FR-004** Every colour a token; severity colour only on what needs someone.

## Success criteria

- **SC-001** With production's data, Audit opens on the changes people made, without a sign-in or
  a discovery scan, and no row shows JSON.
- **SC-002** With production's data, Maintenance opens on All (nothing runs or is planned) and
  Agents on Need attention with ops-dashboard alone.
- **SC-003** At 1440 × 900 no row is taller than 64 px and no name wraps; at 390 px no page scrolls
  sideways.

## Tasks

- [x] T001 Go: the audit views, search and counts, with tests.
- [x] T002 UI models (`auditModel.ts`, `maintenanceModel.ts`, `agentsModel.ts`) with tests.
- [x] T003 UI: the three screens on shared parts (`ListParts.tsx`, `Lists.module.css`), strings, e2e.
- [ ] T004 Lab gate; screenshots with production's data; release; check SC-001…SC-003; close #294.
