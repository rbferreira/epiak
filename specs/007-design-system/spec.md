# Feature Specification: Design System

**Feature Branch**: `007-design-system`

**Created**: 2026-10-17

**Status**: Draft

**Input**: User description: "Apply the visual direction approved in the sketch reviews to the
daily screens of spec 004: one L-shaped bar with a 45-degree cut, gray from light gray to
charcoal, color only for what draws attention, numbers first; a go-to search; appearance choices
in Settings. Write the design pattern down so every later screen follows it."

**Decisions this spec builds on**: ADR-0009 (React, CSS modules and tokens, 250 KB budget, WCAG
2.2 AA, theme per device), ADR-0014 (the visual language and the bundled fonts), ADR-0010 (the query API the screens read metrics from). Spec 004 provides the
screens; this spec changes how they look and how the overview reads, not what they do.
`docs/design/DESIGN.md` holds the rules and values.

## Clarifications

### Session 2026-10-16 to 2026-10-17 (five rounds of a sketch of the overview)

- Q: What is the overview for? → A: "The goal of any good dashboard is to deliver information.
  The goal of a monitoring tool is to identify problems fast and draw attention to the alerts.
  Beauty comes built in." Practicality before beauty.
- Q: Colors? → A: Gray between light gray and charcoal; black and white only in details; a
  little more saturation than pastel on the states, but not loud. Tinted cards were rejected
  ("a fruit salad; everything calls for attention and nothing does").
- Q: A big headline number ("1 PROBLEM")? → A: No.
- Q: The frame? → A: One L-shaped bar, top and left, not rounded and not split; square, with the
  end cut at 45 degrees and two stripes following it (`___///`), at the end of the top bar and at
  the bottom of the side bar. A thinner top bar.
- Q: Top bar contents? → A: Left to right: EPIAK, Live, the alerts (with more emphasis), and the
  search at the far right. No page name, no environment tag. EPIAK appears once.
- Q: Side bar? → A: Settings right under the last place; the signed-in user at the bottom.
- Q: Search? → A: It goes somewhere (a host, an incident, a screen); it does not filter the
  dashboard.
- Q: Appearance choices (theme, glass or solid bar, plain or grid background)? → A: They leave
  the bars and live in Settings, in an Appearance section.
- Q: Charts and gauges? → A: Ring gauges made of ticks, as long as they do not draw attention;
  line charts with a color per series and their numbers visible; a vertical timeline for the
  last 24 hours, with a prominent place.
- Q: The word for a host that is up? → A: Less literal than "de pé": the catalog's "no ar" /
  "fora do ar" stays.
- Q: Content width? → A: The content fills the window; no empty band on the right.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - See what is wrong at a glance (Priority: P1)

An operator opens Epiak. The first row tells how many alerts are open by severity, how many hosts
are up and how many checks pass. Below it, the open alerts, most severe first, each with what is
wrong, its value and limit, how long it has been open and whether someone took it. Next to them,
what happened in the last 24 hours. With nothing open, the screen is gray and calm.

**Why this priority**: it is the reason the overview exists.

**Independent Test**: on the lab, with one critical and one medium incident open, a person who
has not seen the screen says which host is down and whether someone took it within 5 seconds.

**Acceptance Scenarios**:

1. **Given** one critical and one medium incident open, **When** the overview loads, **Then** the
   critical and medium counters show 1 in their colors, the other counters are gray, and the two
   alerts are listed critical first.
2. **Given** an alert nobody took, **When** it is shown, **Then** it says so with a pulsing mark
   and offers "I'm on it"; once taken, it names who took it and when.
3. **Given** nothing open, **When** the overview loads, **Then** no severity color appears on the
   screen except the small dots of "up".
4. **Given** incidents opened, acknowledged or resolved in the last 24 hours, **When** the
   overview loads, **Then** the timeline lists them newest first, open ones in their severity
   color and the rest in gray.

---

### User Story 2 - Read the numbers of every host (Priority: P1)

The host table of the overview shows, for each host with metrics, its CPU, memory and fullest
filesystem as numbers with a bar and the limit marked, problems first. Gauges above it summarize
the hosts with an agent, and a chart shows the CPU of the busiest hosts over 24 hours with each
host's current, minimum, average and maximum.

**Why this priority**: "who sees a monitoring tool wants to see numbers fast".

**Independent Test**: on the lab, fill a filesystem past 85% on the VM: its row moves up, the
value turns medium, and the gauge of disks turns medium.

**Acceptance Scenarios**:

1. **Given** hosts with an agent or exporter, **When** the overview loads, **Then** each row shows
   CPU, memory and the fullest filesystem, or a dash where there is no data.
2. **Given** a value past its limit, **When** it is shown, **Then** the value and its bar turn the
   medium color, and the row is ordered before healthy ones.
3. **Given** the CPU chart, **When** a person points at it, **Then** the values of each host at
   that moment appear.

---

### User Story 3 - Go anywhere from the keyboard or the top bar (Priority: P2)

From any screen, `Ctrl K` (or `/`, or the search field) opens a list. Typing part of a name lists
the matching hosts, checks, open incidents and screens; Enter opens the first.

**Why this priority**: at 500 hosts, scrolling is not a way to find one.

**Acceptance Scenarios**:

1. **Given** any screen, **When** the user types `Ctrl K` and "prox", **Then** the hosts whose name
   contains "prox" are listed, and Enter opens the first.
2. **Given** the list open, **When** the user presses Escape, **Then** it closes and the screen
   behind it has not changed.

---

### User Story 4 - Appearance belongs to the device (Priority: P3)

In Settings › Appearance, a user chooses the theme (light, system, dark), the bar (glass or solid)
and the background (plain or grid). The choice applies at once and stays on that device.

**Acceptance Scenarios**:

1. **Given** the bar set to solid on a television's browser, **When** the overview is open on a
   laptop with glass, **Then** each keeps its own choice.
2. **Given** a system that asks for reduced transparency, **When** the bar is set to glass,
   **Then** it is drawn solid.

---

### Edge Cases

- A host with no metrics (ping only) shows dashes, never zeros, and is not counted in the gauges.
- No host has metrics: the gauges and the chart are not shown.
- More than 50 open alerts: the list shows the first 20 and a link to all of them.
- The query API is slow or failing: the counters, alerts and timeline still show (they come from
  the overview and incident data); the metric cells show dashes and a notice says the metrics are
  not available.
- Panel mode follows the new look without the frame, and is always solid and plain.

## Requirements *(mandatory)*

### Functional Requirements

**Look**

- **FR-001**: Every signed-in screen MUST use the frame of `DESIGN.md`: one L-shaped bar with the
  45-degree cut and stripes; on a phone, a top bar with the cut and a bottom bar.
- **FR-002**: Every screen MUST use the tokens of `DESIGN.md` for color, type and spacing; no
  component writes a color of its own.
- **FR-003**: A severity color MUST appear only on something open now (alert, counter, value past
  its limit); severity and state MUST always come with their words (ADR-0009).
- **FR-004**: The fonts MUST ship with Epiak; no page load requests another host (ADR-0014).

**Overview**

- **FR-005**: The overview MUST show, in order: counters by severity and of hosts and checks;
  the open alerts and the timeline of the last 24 hours; gauges and the CPU chart when hosts have
  metrics; the host table.
- **FR-006**: An alert MUST show its severity, object, reason, value and limit when known, how
  long it has been open, its dependents, and who took it, or that nobody has.
- **FR-007**: The host table MUST show CPU, memory and the fullest filesystem per host, from the
  query API (ADR-0010), with each value's limit marked; rows with problems come first. It keeps
  the name and label filter of spec 004, which acts on the table only.
- **FR-008**: The timeline MUST list the openings, acknowledgements and resolutions of the last 24
  hours, newest first.

**Navigation**

- **FR-009**: A go-to list MUST open from every signed-in screen with `Ctrl K`, `/` or the search
  field, and list matching hosts, checks, open incidents and screens. It MUST NOT filter the
  screen behind it.
- **FR-010**: The top bar MUST show, left to right: the product name, the live status, the alert
  button (count and split by severity) and the go-to field. The side bar MUST list the places,
  then Settings, and the signed-in user at the bottom.

**Appearance**

- **FR-011**: Settings MUST have an Appearance section with theme (light, system, dark), bar
  (glass, solid) and background (plain, grid), kept on the device.
- **FR-012**: The bar MUST be drawn solid when the browser cannot draw glass or the system asks
  for reduced transparency; motion MUST stop when the system asks for reduced motion.

### Key Entities

No new data. Appearance choices live in the browser; metrics come from the query API; the
timeline comes from the incident list.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: With one open critical alert, a person new to the screen names the host and whether
  someone took it within 5 seconds.
- **SC-002**: The first load stays under 250 KB of JavaScript gzipped (ADR-0009).
- **SC-003**: axe reports no serious violation on any screen, in both themes.
- **SC-004**: On the Pi, small profile, three users browsing: the overview's own requests keep a
  p95 under 300 ms, and the metric queries of the host table under 500 ms.
- **SC-005**: No request leaves the Epiak server while any screen loads.

## Assumptions

- Proxmox gauges (nodes, guests, storage, backups) arrive with spec 005; until then the gauges
  summarize hosts with an agent or exporter.
- The configuration screens of spec 006 follow `DESIGN.md` from the start.
