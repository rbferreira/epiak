# Feature Specification: Insights

**Feature Branch**: `008-insights-screen`

**Created**: 2026-10-24

**Status**: Draft

**Input**: User description: "Insights screen for Epiak — see the "Insights" group in docs/backlog.md
(Insights screen, Noise avoided, Insights by saved view; MCP analytics tools and Demo mode stay out
of this spec). How incidents behave over time, computed only from what the checks-and-incidents spec
already stores. One API endpoint returns aggregates only. Tabs: Overview, Reliability, By object, By
label, plus "noise avoided" figures. Change vs previous period on every number; how each is measured
shown on screen. Follow docs/design/DESIGN.md. Keep it light and simple: homelab to mid-size."

**Decisions this spec builds on**: spec 002 (incidents, their timeline, impacts, unstable and
micro-outage incidents, maintenance, acknowledgment, the configured time zone), spec 004 (the UI, its
overview filter by name and label, its time switch), ADR-0005 (severities and "I'm on it"),
ADR-0007 (history retention, 5 years by default), ADR-0011 (resource budget), ADR-0014 and
`docs/design/DESIGN.md` (the look). The idea comes from the Insights screen of OpsiMate; ideas only,
no code (its license is AGPL-3.0).

**What this spec does not add**: no new collection and no new stored data. Every figure is computed
from what spec 002 already records. AI features, the MCP tools over these figures and a demo mode
are separate backlog items.

## Clarifications

### Session 2026-10-24

- Q: Is a filter in the screen's link enough, or should people save named views that both the
  overview and Insights offer? → A: The filter in the link now; named saved views go to the backlog,
  to be built if people miss them.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - How did this month go? (Priority: P1)

The person who looks after the environment opens Insights on the first of the month. In one screen
they see how many incidents there were, whether that is more or less than the month before, when
they tend to happen (hour of day, day of week), which objects and labels produce the most, and how
many are open now.

**Why this priority**: it answers the question every monitoring user eventually asks, "is it getting
better or worse?", with data Epiak already has. It is the screen's reason to exist.

**Independent Test**: in a lab with a known incident history (some generated over two months), the
counts, the change from the previous period and the hour and weekday distributions on screen match a
count made by hand from the incident list.

**Acceptance Scenarios**:

1. **Given** incidents over the last 60 days, **When** a person opens Insights, **Then** the period
   is the last 30 days, and the screen shows the number of incidents opened, the number resolved,
   the number open now, and for each count the change from the 30 days before.
2. **Given** a chosen period, **When** the screen shows incidents over time, **Then** each day (or
   each hour, for a period of two days or less) shows the incidents opened and, overlaid, the
   incidents resolved.
3. **Given** a chosen period, **Then** the screen shows incidents by hour of day and by day of week,
   in the time setting the rest of the UI uses, and the objects and label values with the most
   incidents.
4. **Given** a period with no incidents, **Then** the screen says so in words, and the numbers read
   zero, not empty.
5. **Given** a period whose previous period falls before the first recorded incident or outside the
   retention, **Then** the change reads "no comparison", never "+100%" or "0%".

---

### User Story 2 - How fast do we react and recover? (Priority: P1)

A small team wants to know whether they respond in time. On the Reliability tab they see how long
incidents take to be taken ("I'm on it") and to be resolved, how long objects go between failures,
how often a fix does not hold, and what share of incidents someone took at all. Each number says how
it is measured, and the typical case (median) and the bad days (90th percentile) sit beside the mean.

**Why this priority**: response and recovery times are the numbers that get quoted in a review or
used to decide whether something needs fixing for good.

**Independent Test**: for a set of lab incidents with known opening, acknowledgment and resolution
times, every figure on the tab matches a hand calculation with the definitions shown on screen.

**Acceptance Scenarios**:

1. **Given** resolved incidents in the period, **Then** the tab shows the time to recover (opening to
   resolution) as mean, median and 90th percentile, with the number of incidents measured.
2. **Given** notified incidents that someone took, **Then** the tab shows the time to take (opening
   to "I'm on it") as mean, median and 90th percentile, and the share of notified incidents that
   someone took.
3. **Given** objects with two or more incidents in the period, **Then** the tab shows the mean time
   between failures, from one opening to the next on the same object.
4. **Given** incidents resolved in the period, **Then** the tab shows the share whose object opened a
   new incident within 24 hours of the resolution ("the fix did not hold").
5. **Given** the tab, **Then** each figure carries one sentence saying how it is measured, and a
   trend chart shows time to recover and time to take per day over the period.

---

### User Story 3 - What keeps failing? (Priority: P2)

Someone wants to find the objects worth fixing for good. The By object tab lists every object that
had an incident in the period, sortable by number of incidents, total time down, time to recover,
time between failures and how often the fix did not hold. The By label tab does the same for the
values of one label key (for example `site` or `role`), so a person can see that one site produces
half of the incidents.

**Why this priority**: it turns the overview's numbers into a to-do list; useful, but read less often
than the first two stories.

**Independent Test**: with lab objects carrying known labels and known incidents, every row of both
tabs matches a hand count, and sorting by each column orders the rows correctly.

**Acceptance Scenarios**:

1. **Given** the By object tab, **Then** each row shows the object, its incidents in the period, its
   total time down, its time to recover, its time between failures, its "fix did not hold" share,
   its last incident and whether it has one open now, and the row opens the object's page.
2. **Given** a label key chosen on the By label tab, **Then** each value of that key shows the same
   figures over the incidents of the objects carrying it, objects without the key are counted in a
   row of their own, and the tab says what share of incidents carries the key.
3. **Given** either tab, **When** the person asks for a file, **Then** they get the table as CSV.

---

### User Story 4 - What did Epiak spare us? (Priority: P2)

The person who chose Epiak wants to see, and show, how much noise its grouping kept away. A part of
the Overview tab counts what did not become a message: objects that joined an incident instead of
alerting on their own, state changes folded into unstable incidents, short failures folded into
micro-outage incidents, and incidents recorded during maintenance without a notification. Beside
them, the number of messages actually sent.

**Why this priority**: it makes the "one problem, one notification" principle visible as a number,
which is also the strongest argument for Epiak. It needs the counts of User Story 1 first.

**Independent Test**: provoke a node outage with five dependent guests, a flapping check and an
outage inside a maintenance window in a lab; the figures show five impacted objects kept quiet, the
flapping changes, one maintenance incident, and the number of messages the channels received.

**Acceptance Scenarios**:

1. **Given** incidents with impacted objects in the period, **Then** the screen shows how many
   objects joined an incident instead of opening their own.
2. **Given** unstable and micro-outage incidents in the period, **Then** the screen shows how many
   state changes and short failures they folded, and into how many incidents.
3. **Given** incidents during maintenance, **Then** the screen shows how many were recorded without
   a notification.
4. **Given** notifications in the period, **Then** the screen shows how many messages were sent, so
   the reader can compare.

---

### User Story 5 - Narrow it to part of the environment (Priority: P3)

A team that looks after only some of the machines wants Insights about those. The same search by
name and filter by label the overview offers narrow every figure on the screen, and the screen's
link carries them, so a team bookmarks or shares its own Insights.

**Why this priority**: valuable for mid-size installations with several teams; a homelab rarely needs
it.

**Independent Test**: with a label filter applied, every figure on every tab matches the same figures
computed by hand over only the matching objects.

**Acceptance Scenarios**:

1. **Given** a label filter, **Then** every figure, chart and table covers only incidents whose root
   object matches, and the screen says that a filter is on.
2. **Given** a filtered screen, **When** the person copies the link and opens it elsewhere, **Then**
   the same period and filter apply.

---

### Edge Cases

- An incident merged into another (spec 002, FR-012a) counts once, as part of the incident it joined.
- An incident still open: counts in "opened" and "open now", not in time to recover.
- An incident closed because its object was removed, or because data stopped: counts in "opened",
  not in time to recover, time between failures or "fix did not hold"; the screen's definitions say so.
- An incident opened and still open across the period's start: counts as open now, not as opened in
  the period.
- An unstable incident counts as one incident; its state changes count only among the noise avoided.
- An incident opened during maintenance and never notified: not part of time to take or of the share
  taken, since no one was asked.
- A Medium or Info incident: notified once with no reminders (spec 002, FR-016), so it is taken less
  often; the time to take and the share taken can be read per severity.
- Epiak's own incidents (spec 002, FR-030): count like any other, under the Epiak object.
- A label changed during the period: incidents count under the object's labels as they are now. The
  screen says so in the By label definitions.
- A long outage skews the mean: the median and 90th percentile sit beside it, and the screen says why.
- Days inside the period without a measurement: the trend line breaks there instead of drawing a
  slope across the gap.
- A period longer than the history retention: the screen covers what is kept and says from when.
- A very large history (years, tens of thousands of incidents): the screen stays within the times of
  SC-002.

## Requirements *(mandatory)*

### Functional Requirements

**Period and comparison**

- **FR-001**: Insights MUST offer the periods last 24 hours, last 7 days, last 30 days (the default),
  last 90 days, last 12 months, and a chosen start and end within the history retention.
- **FR-002**: Every count and duration MUST show its change from the previous period of the same
  length, as a percentage and a direction word, or "no comparison" when that period has no history.
- **FR-003**: Time series MUST be bucketed per hour for periods of two days or less and per day
  otherwise, and hour-of-day and weekday figures MUST use the time setting the rest of the UI uses
  (spec 004).

**Overview**

- **FR-004**: The Overview MUST show incidents opened, incidents resolved and incidents open now;
  incidents opened and resolved over time; incidents by hour of day and by day of week; incidents by
  severity; and the ten objects and ten label values with the most incidents.
- **FR-005**: The Overview MUST show the noise avoided: objects that joined an incident as impacted,
  state changes folded into unstable incidents, short failures folded into micro-outage incidents,
  incidents recorded during maintenance without a notification, and the messages sent to channels.

**Reliability**

- **FR-006**: The Reliability tab MUST show time to recover (opening to resolution) and time to take
  (opening to "I'm on it"), each as mean, median and 90th percentile with the count measured, and
  the trend of both per bucket over the period.
- **FR-007**: The Reliability tab MUST show the mean time between failures (opening to next opening
  on the same object, over objects with two or more incidents), the share of resolved incidents whose
  object opened a new incident within 24 hours ("fix did not hold"; only recoveries that ended at
  least 24 hours before the end of the period, or before now if that is earlier, are counted), the share of notified incidents
  someone took, and incidents per day.
- **FR-008**: Time to take and share taken MUST count only incidents that were notified, and MUST be
  readable per severity.

**By object and by label**

- **FR-009**: The By object tab MUST list every object that was the root of an incident in the
  period with: incidents, total time down, time to recover, time between failures, "fix did not hold"
  share, last incident, and open now; sortable by each column, filterable by name, and linking to the
  object's page.
- **FR-010**: The By label tab MUST let the person choose a label key among those present, and MUST
  show the figures of FR-009 per value of that key, a row for objects without the key, the share of
  incidents that carry the key, and incidents over time for the most frequent values.
- **FR-011**: Both tables MUST be downloadable as CSV with the same rows and figures as on screen.

**Definitions and counting rules**

- **FR-012**: Every figure MUST carry, on screen, one sentence saying how it is measured, in the
  person's language.
- **FR-013**: Counting MUST follow the rules of the Edge Cases: merged incidents count once, open
  incidents are not in recovery times, incidents ended by removal or by missing data are left out of
  recovery, between-failure and "fix did not hold" figures, an unstable incident is one incident.

**Scope**

- **FR-014**: The search by name and the filter by label the overview offers MUST narrow every figure
  on the screen, and the period and filter MUST be part of the screen's link.

**General**

- **FR-015**: Every figure MUST come from one public, versioned API call that returns aggregates only,
  never the list of incidents, so the cost of the screen does not grow with what it shows (Principle
  III). The UI MUST use that same call.
- **FR-016**: Insights MUST be readable by every signed-in role (administrator, operator, viewer). It
  MUST NOT be part of the panel mode, which shows only the overview.
- **FR-017**: The screen MUST follow `docs/design/DESIGN.md`: severity colors only on what is open
  now (the open-now count), never on history; series colors for chart lines; changes from the previous
  period in words and neutral color, since a better or worse past is not something open.
- **FR-018**: The screen MUST be usable at phone width, with charts and tables stacked.
- **FR-019**: Every user-facing string, including the definitions, MUST be translatable, with English
  and Brazilian Portuguese provided.
- **FR-020**: Epiak MUST stay within the resource budget of ADR-0011 with people using Insights.

### Key Entities

- **Period**: a start and an end, and the previous period of the same length used for comparison.
- **Incident figure**: a count or a duration statistic (mean, median, 90th percentile, count measured)
  over the incidents of a period, with its previous-period value and its definition.
- **Noise avoided**: the counts of what spec 002's grouping kept from becoming a message, beside the
  messages actually sent.
- **Object row / label value row**: the figures of one root object, or of the objects carrying one
  value of a label key, over a period.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: Every figure on the screen, for a lab history of known incidents, matches a hand
  calculation made with the definition the screen shows.
- **SC-002**: With five years of history at the target scale of ADR-0011 (500 hosts), the screen
  shows its first figures in under 2 seconds for any period, and switching tabs or the label key takes
  under 1 second.
- **SC-003**: A person who has never seen the screen answers "were there more incidents this month
  than last?" and "which object fails most often?" in under 30 seconds.
- **SC-004**: Every figure's definition is on screen; a reader never needs the documentation to know
  what a number means.
- **SC-005**: Opening Insights adds no stored data and no collection: the database and the series
  count are the same before and after.

## Assumptions

- "Object" means the root object of an incident: a host, a standalone check, a collection target or
  Epiak itself. Impacted objects appear only among the noise avoided, so one outage is counted once
  (Principle VII).
- Labels are the hosts' labels. A check or target attached to a host counts under its host's labels;
  a standalone check counts in the "no label" row.
- Spec 002 records everything needed: opening, acknowledgment and resolution times, the resolution
  kind, merges, impacts, unstable changes, micro-outage counts, maintenance and notifications sent. If
  planning finds a figure that cannot be computed exactly from what is stored, the spec is updated
  first (Principle VIII).
- Only history within the retention of ADR-0007 can be shown.
- Figures per person (who took the most incidents) are left out: they invite reading the screen as a
  scoreboard of people, and a small team knows already. The audit log still records who did what.
