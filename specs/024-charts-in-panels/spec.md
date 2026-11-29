# Feature Specification: Charts in Panels

**Feature Branch**: `024-charts-panels`

**Created**: 2026-11-13

**Status**: Implemented

**Input**: User description (maintainer, 2026-11-13): "The Charts screen, I'm a bit unsure it makes
sense... let's keep it for now. Panels is bad. The idea is interesting, but maybe join charts with
panels. Export the chart (to become a panel), something like that."

**Decisions this spec builds on**: ADR-0009 (charts and "My charts"); spec 004 US5 and FR-018 to
FR-020 (panel access: a one-time link, a read-only session, revocation); spec 006 (every write has
a screen). No new ADR: a panel gains content to show; who may read what stays as spec 004 has it.

## The problem

A panel can show one thing: the overview. The Charts screen holds a person's pinned charts, but a
pinned chart is private to its user and can only be looked at on a laptop. Someone who wants the
disk graph of a server on the wall has no way to put it there. And the two screens sit side by
side in the side bar without knowing about each other.

## What changes

A panel access gets a **content**: `overview` (what a panel shows today, the default),
`charts` (a board of charts) or `charts_alerts` (the overview's verdict and open incidents at the
top, the board below). A panel's board is a list of chart definitions of its own, the same shape
as a pinned chart (a host chart by its id, or a PromQL expression). Any chart can be sent to a
panel from where it is shown; the Charts screen can send all of a person's pinned charts at once;
and the Panels screen becomes a tab of the Charts screen.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Show a chart on a wall (Priority: P1)

An administrator looks at a host's disk chart, presses **Show on a panel**, and picks "New
panel" with a name, or an existing panel. The chart joins that panel's board; a panel created
this way shows charts. The device that opens the panel's link sees the chart large, with its
current value readable from across a room, updating by itself.

**Why this priority**: it is the maintainer's "export the chart to become a panel".

**Independent Test**: from a host page, send a chart to a new panel; claim the link in another
browser context; the chart and its number are on screen with no login, and the next minute's
data arrives without a reload.

**Acceptance Scenarios**:

1. **Given** a chart on a host page or in Explore, **When** an administrator uses **Show on a
   panel** and names a new panel, **Then** a panel access is created with content `charts`, the
   chart is on its board, and the one-time link is shown.
2. **Given** an existing panel, **When** the administrator picks it, **Then** the chart is added
   to its board, whatever its content (a panel showing the overview then changes nothing until
   its content is changed, FR-004).
3. **Given** a claimed panel with a board, **When** its page is open, **Then** each chart shows
   its title, the current value of each series in large type, and the chart itself, and the page
   says whether it is live (FR-008).
4. **Given** a non-administrator, **When** they look at a chart, **Then** there is no **Show on a
   panel** control (panels are the administrator's, spec 004 FR-018).

### User Story 2 - Send my charts to a panel (Priority: P2)

On the Charts screen an administrator chooses some or all of their pinned charts and presses
**Show on a panel**: new panel or an existing one. The charts are copied to the panel's board;
later changes to the pinned charts do not follow (the board is the panel's own).

**Acceptance Scenarios**:

1. **Given** pinned charts, **When** the administrator sends three of them to a new panel,
   **Then** the panel's board has those three in the order they have on the Charts screen.
2. **Given** a panel board, **When** the administrator opens it on the Panels tab, **Then** each
   chart is listed with a remove button, and the panel's content can be changed.

### User Story 3 - Charts and Panels in one place (Priority: P2)

The side bar has one entry, **Charts**. Its page has two tabs: **My charts** (as today) and, for
administrators, **Panels** (the screen of spec 004, with each panel's content and board).
`/panels` goes to the Panels tab.

### User Story 4 - A panel reads only what it shows (Priority: P1)

A panel session is still read-only and still has no login. It may read the overview only if its
content includes the overview, and the data of its own charts only. It cannot run any other
query, list metrics, labels or series, and cannot see another panel's charts.

**Acceptance Scenarios**:

1. **Given** a panel with content `charts`, **When** it asks for `/overview`, **Then** the answer
   is 403.
2. **Given** a panel with a board, **When** it asks the Prometheus-compatible API for a range or
   instant query that is one of its charts' expressions, **Then** it gets the data; for any other
   expression, or for series, labels, label values or metadata, 403.
3. **Given** a panel with content `overview`, **When** it asks for any query, **Then** 403 (it has
   no board it may read).
4. **Given** content `charts`, **When** its event stream is open, **Then** it carries no
   overview events, only the keep-alive and the end of the session.

## Requirements *(mandatory)*

- **FR-001**: A panel access has a content, one of `overview` (default), `charts`,
  `charts_alerts`. Panels created before this spec are `overview` and behave as before.
- **FR-002**: A panel has a board of at most 24 charts, each a chart definition validated as a
  pinned chart is (kind, fields, unit, period, PromQL syntax), with a position. Removing a
  panel's access does not delete its board until the access is pruned with it.
- **FR-003**: Administrators list, add (one or several at once, in one transaction), and remove
  board charts, and change a panel's content. Each is audited (`panel.update`,
  `panel.chart_add`, `panel.chart_remove`) beside `panel.create` and `panel.revoke`.
- **FR-004**: Content and board are independent: changing the content does not touch the board,
  adding a chart to a panel does not change its content, except when the panel is created from a
  chart or from the Charts screen, which creates it with content `charts`.
- **FR-005**: A panel session reads its board at `GET /api/v1/panel/charts`: the content and the
  charts resolved to queries (a host chart resolved from the host's current package, so a package
  update reaches the wall; a chart whose host or package chart is gone is left out).
- **FR-006**: A panel session reads `/overview` only if its content is `overview` or
  `charts_alerts`, and the query API (`query`, `query_range`) only for expressions of its own
  board. `$window` in an expression matches the step's window, as the UI fills it. Anything else
  stays refused, as spec 004 FR-019.
- **FR-007**: The Charts screen's tabs, the **Show on a panel** control on every chart that has
  **Pin**, the Charts screen's **Show on a panel**, and the Panels tab (content choice, board
  list, remove) exist in the UI; every new write route is listed in `screens.json`.
- **FR-008**: Panel mode with a board is read from a distance: a grid of tiles, each with the
  chart's title, its series' current values at a large size (no hover), the chart below, a
  "live" or "not live since HH:MM" status, and, for `charts_alerts`, the overview's verdict and
  incident band above. It refreshes by itself every minute and when the connection returns.
- **FR-009**: Texts in English and Brazilian Portuguese (UI catalog and server catalog); the
  guide page in both.

## Success Criteria

- **SC-001**: A chart is on a wall in three clicks from where it is first seen.
- **SC-002**: Existing panels are unchanged: the migration changes no row's behaviour.
- **SC-003**: A test shows a panel session getting 403 on every route and query outside its
  content.

## Assumptions

Made without the maintainer, each easy to reverse:

1. **One content field on the panel, board of its own** (not a separate "board" entity shared
   between panels). It is the smallest model that answers "export a chart to become a panel";
   sharing one board between panels can come later by copying.
2. **The board is a copy** of chart definitions, not a reference to the user's pinned charts:
   pinned charts belong to a user and may be removed; a wall must not change when someone
   unpins. Host charts are stored as host + chart id and resolved when read, so package updates
   reach the wall.
3. **Three contents**, not a free mix: `overview`, `charts`, `charts_alerts`. A wall that shows
   both the object tiles and a board would be too dense to read from a distance; the verdict and
   incident band is the part of the overview worth keeping beside charts.
4. **Admins only** for every new write, as creating a panel already is. A viewer's pinned charts
   can be sent only by an administrator.
5. **Nav**: one entry "Charts" with tabs "My charts" and, for administrators, "Panels". Reason:
   the maintainer doubts that "Charts" stands alone; a panel is what a chart is *for* once it
   leaves the laptop, so the two meet in one place and the rail loses an entry. `/panels` keeps
   working (redirect). The go-to list loses "Panels" as a separate place.
6. **Board order** is the order of adding (a batch keeps the order it was sent in); no reorder
   endpoint now. To change it, remove and add again. Reordering is a follow-up.
7. **Board not in the configuration file**: panel accesses are not exported by `configio`
   either (they hold claims and sessions of devices, which a restored server would not have).
   The board lives in the database, so backups and restores carry it with its panel.
8. **Limit 24** charts per panel, more than a screen can show readably.
9. **Event stream** of a `charts` panel is filtered when it opens; a content change reaches an
   open stream on its next connection. REST reads follow the content at once.
10. **Current value**: for each series of a chart, from an instant query (the same expression
    with `$window` as 5 minutes); at most 4 series are shown large, the rest only in the chart.
