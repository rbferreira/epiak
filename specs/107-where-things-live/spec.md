# Feature Specification: Things in the Place People Look for Them

**Feature Branch**: `places`

**Created**: 2026-12-03

**Status**: Draft

**Input**: Issue #347. The maintainer, 2026-12-03: "tem umas opções que eu acho que talvez não
façam sentido serem 'escondidas' dentro das configurações. Mas isso precisa ser visto e pensado
com calma. Tipo página de status, deveria estar junto de gráficos, painéis, não escondido nos
ajustes. Containers deveria estar em hosts com um filtro só pra ele e não num menu separado.
Plugins deveria ter uma seção separada pra eles mesmo que fosse dentro dos ajustes. E os plugins
instalados deveriam ser facilmente listados/removidos."

**Decisions this spec builds on**: `docs/design/DESIGN.md` (the frame, "A list of things",
settings screens, marks), spec 030 (settings screens), spec 077 (the list pattern), ADR-0017
(plugins), ADR-0019 (containers as sub-objects of their host).

## User Scenarios & Testing

### User Story 1 - Status pages beside charts and panels (P1)

1. **Given** the Charts place, **Then** its switch has three choices: My charts, Panels, Status
   pages. Status pages is the screen that lives in Settings today, unchanged in what it does, at
   the address `/charts/status-pages`.
2. **Given** the old address `/settings/status-pages` (a bookmark, a link in a guide), **Then** it
   goes to the new one.
3. The Settings index no longer lists it. The go-to field (Ctrl K) finds it under its new place.
   Who may see and change it does not change (an administrator).

### User Story 2 - Containers inside Hosts (P1)

1. **Given** the Hosts place, **Then** its view switch has a fourth choice, Containers, beside
   List, Tree and Map: it shows what the Containers place shows today (its counters as views, its
   search, its list grouped by host), at `/hosts?view=containers`, and the address keeps the
   containers' own view and search.
2. **Given** the side bar and the phone's bottom bar, **Then** Containers is no longer a place of
   its own. The old address `/containers` (and its `?view=`) goes to the new one, keeping the
   view.
3. **Given** a container's own page (`/hosts/<host>/containers/<name>`), **Then** nothing changes
   but its way back, which returns to the containers view of Hosts.
4. **Given** the Hosts counters, **Then** they stay the hosts' counters in the three host views;
   in the containers view the counters are the containers' own.

### User Story 3 - Plugins with a section of their own (P1)

1. **Given** the Settings index, **Then** Plugins is a group of its own ("Plugins"), not a card
   among the system ones. In it: the installed plugins and, as their own cards when they are in
   use, what each official integration needs (the Proxmox clusters and the Coolify instances stay
   where they are; this group is about plugins).
2. **Given** the Plugins screen, **Then** every installed plugin is a row of a list: its name,
   its version and who made it in the line of facts, its state as a mark (on, off, failing), how
   many objects it reads, when it last read. The row's one action is the likely next step (Turn
   on, or Open); behind the toggle: Turn off, Remove.
3. **Given** Remove, **Then** a confirmation says in plain words what goes with it (its settings,
   the hosts it created and their history, or what stays), and removes it. Turn off keeps
   everything and stops reading.
4. **Given** no plugin installed, **Then** the screen says so and offers the way to install one.

### User Story 4 - What else lives in Settings (P2, a document, not code)

1. A table of every screen under Settings today: what it is, who uses it and how often, and a
   suggestion (stays, moves where, becomes part of what), for the maintainer to decide "com calma".
   Nothing in it is implemented in this spec.

## Requirements

- **FR-001** No API change. Routes move; every old address keeps working through a redirect that
  keeps the query string.
- **FR-002** The screens follow `docs/design/DESIGN.md` as it is on this branch (marks from
  `components/Mark`, one empty state, the three kinds of button, "A list of things").
- **FR-003** Every sentence in English and Brazilian Portuguese (`docs/design/MESSAGES.md`).
- **FR-004** The guides that name the old places (`docs/guide/` in both languages) say the new
  ones.
- **FR-005** Works at 390 px wide with no sideways scroll; the phone's bottom bar keeps four
  places and "More".

## Success criteria

- **SC-001** Unit tests for the redirects and for what the go-to field lists.
- **SC-002** Browser tests: the three old addresses land on the new places; the containers view
  inside Hosts lists and filters; a plugin is listed, turned off and removed from its row.
- **SC-003** The existing browser tests pass, with the ones that named the old places updated.
