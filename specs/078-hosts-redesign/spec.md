# Feature Specification: Hosts list redesign

**Feature Branch**: `hosts-redesign`

**Created**: 2026-11-27

**Status**: In progress

**Input**: Issue #292, from the review of the list screens (#289). The maintainer approved a mockup
with production's data and answered its three questions: a disk past its limit counts as attention
(reversed on 2026-12-22: a number alone never does, see US1 and US2);
grouping is a toggle button, "Group", by where the host comes from or not at all; the screen opens
on Attention when something needs it, on All otherwise. And: hosts in maintenance go at the end, not
at the start as today.

**Decisions this spec builds on**: spec 004 (the hosts table), spec 017 (bulk changes), spec 021
(where a host runs, labels), spec 052 (the tree), spec 077 and DESIGN.md §4 "A list of things" (the
pattern this list now follows). No ADR: the API grows one field.

## What is wrong today

1. It opens on everything, and the 11 hosts in maintenance come first: rank put maintenance before
   up.
2. The six counters on top are not filters; "Only problems" is a button in the toolbar.
3. Eight controls wrap to two lines; on a phone the first host is at y = 598.
4. CPU, memory, disk and last data are four dashes on the 52 hosts without an agent.
5. An open threshold incident on a host (app-node3, swap 100%) does not show on its row: the row
   says up.

## User stories

### US1: Views that answer "what needs me?" (P1)

The counters are the views: **Attention**, **Up**, **Maintenance**, **Disabled**, **All**. A
counter is a filter; the view is kept in `?view=`. Without one the screen opens on Attention when
it counts something, on All otherwise. `?problems=1` (the old toggle) reads as Attention.

- **Attention**: a host neither in maintenance nor disabled that is down, impacted, unknown, has a
  failing part, or an open incident on one of its threshold series. A number alone, however high,
  never puts a host here: only what the server has judged (an open incident, a failing check) does.
  A standalone check: down, impacted or unknown.
- **Up**: up and nothing above. **Maintenance**, **Disabled**: by state. **All**: everything.
- The views split the rows: each row is in exactly one of the first four.
- Attention's counter carries `--med` when it counts something (DESIGN.md §2).

### US2: Order, and maintenance at the end (P1)

Everywhere rows are ranked (`rank`): down, impacted, failing parts, unknown, up, **maintenance**,
disabled. Inside a rank, the busiest numbers first, then by name.

### US3: Group, a toggle (P1)

A **Group** button (`aria-pressed`, kept on this browser) groups the rows by where the host comes
from, in a fixed order: each Proxmox cluster (its nodes, then its guests by node), each Coolify
instance, each plugin (UniFi…), hosts added by hand, then standalone checks. A heading row gives
the group's name, its count and a short context ("3 nodes · 27 guests"). Off, one list in rank
order.

### US4: A row of two lines (P1)

| Column | First line | Second line (mono, muted) |
|---|---|---|
| Host | name (link), the reasons for attention as badges, its labels | address · where it runs · how many depend on it |
| State | the state badge | "data 22 s ago", or "alerts silenced" / "not collected" |
| Collection | Agent, Ping, Coolify, None | the check types |
| Now | CPU, memory and fullest disk with a bar, for hosts that send numbers | — |
| | **···**: a menu (open, edit, all charts) | |

- A badge per reason: an open threshold incident (its name, coloured by severity, linking to it),
  failing parts. A number past a limit is no reason: the meters and numbers stay in the neutral
  colour, with no mark at a limit and no rule on the row.
- A host without numbers says so in one muted phrase ("ping only, no numbers"; "container state
  only"), not four dashes.
- No row taller than 64 px on a desk.
- Phone (< 760 px): a block per host: name and badges, the meta line, then state, the numbers and
  the last data on one line.

### US5: One line of tools (P2)

Search, label, saved views, and List · Tree · Map on one line at 1440 px. The add buttons move to
the page head. The selection bar appears with a selection, as before. The label sort and the
problems toggle go: the views and Group replace them.

## Requirements

- **FR-001** `GET /overview` adds, per host row, `alerts`: the ids of the open incidents rooted on
  that host's threshold series (the series' node carries its host).
- **FR-002** Strings in pt-BR and en; the parity check passes.
- **FR-003** Every colour a token; severity colour only on what is open.

## Success criteria

- **SC-001** With production's data the screen opens on Attention: pve1, app-node1, app-node3
  and grid-node-03, app-node3 with its swap incident.
- **SC-002** In All, the 11 hosts in maintenance come after the hosts that are up.
- **SC-003** At 1440 × 900 the tools are one line; no row is taller than 64 px.

## Tasks

- [x] T001 Go: `alerts` on the overview's host rows, with a test.
- [x] T002 UI data: views, attention, origin groups, rank with maintenance last (`hosts-data.ts`,
  `overview-data.ts`) with tests.
- [x] T003 UI: the screen (`Hosts.tsx`, `Hosts.module.css`), strings, e2e.
- [ ] T004 Lab gate; screenshots with production's data; release; check SC-001…SC-003; close #292.
