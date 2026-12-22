# Feature Specification: Web UI

**Feature Branch**: `004-web-ui`

**Created**: 2026-10-16

**Status**: Draft

**Input**: User description: "The web UI of ADR-0009: ready-made screens for everything specs 001 to
003 expose through the API, the incident flow designed for a phone, pinned charts and the Explore
page, and the few API additions the screens need." Split in the clarify session: this spec holds the
screens of daily use; the configuration screens are spec 006.

**Decisions this spec builds on**: ADR-0009 (the UI: single-page app embedded in the server, session
cookie, live updates, ready-made screens plus pinned charts, phone-first incident flow, display
rules, size budget), ADR-0010 (the query API and the Explore page), ADR-0003 (charts show their
resolution), ADR-0005 (severities, "Open in Epiak", "I'm on it"), ADR-0008 (the agent's install
command and a host's actions), ADR-0011 and ADR-0013 (the overview and host page latency limits, measured with
three users browsing). Specs 001 to 003 provide every operation through the API; this spec gives the
daily ones a screen, and adds only what a screen needs and the API lacks. Spec 006 gives a screen to
every configuration.

## Clarifications

### Session 2026-10-16

- Q: One spec for every screen, or two? → A: Two. This spec (004) holds what is used every day:
  login and first start, the overview, the incident flow on a phone, host and check pages with their
  charts, the availability report, "My charts", Explore and the panel mode, plus the few screens the
  first five minutes need (add a host, add a Telegram channel and test it). Spec 006 holds the
  configuration screens: editing checks, targets, thresholds, channels and templates, maintenance
  windows, users, API tokens, settings, TLS, backups, import and export, agents and the audit log.
  Until spec 006, those are done through the API, as today.
- Q: How does the overview organize 500 hosts below the incidents? → A: A list, problems first, with
  search by name and a filter by label. A dependency tree view (nodes and their dependents, with the
  same filters), chosen by each user instead of the list, is wanted for v2 and goes to the backlog.
- Q: Is a panel mode, the overview left open on a TV or a second monitor, part of this spec? → A:
  Yes: a full-screen, read-only overview that does not expire, opened with a dedicated access that an
  administrator creates and can revoke, with no interactive login on the TV.

### Amendment 2026-11-13 (overview density)

The overview's two lists no longer stretch to each other and no longer grow with the day. Open alerts
are one dense row each (severity, name, reason, age, who is acting, the button at the right); the list
shows 6 and "See more (N)" opens the rest in place (up to 20, then "See all" goes to the incidents
screen). The last-24-hours timeline shows 8 lines with the same "See more". Events of the same kind,
severity and name (and, for openings, the same reason) inside one minute are one line, "8 x name ...",
with a button that lists the incidents behind it; acknowledgements are never merged. The columns align
to the top. Touch targets stay 44 px under `pointer: coarse` only.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Handle an incident from a phone (Priority: P1)

It is 3 a.m. A Telegram message says a host is down, with two services impacted. The on-call person
taps "Open in Epiak" on their phone. The incident page opens (after a login, if the phone has no
session), and shows what failed, since when, its severity, what it impacts and what happened so far.
They tap "I'm on it", see the host's charts for the last hour, and, deciding to reboot it, put the
host in maintenance for 30 minutes. All with one thumb, without zooming.

**Why this priority**: this is the moment the UI is judged (ADR-0009), and the reason the
notifications carry a link at all.

**Independent Test**: on a phone-sized browser, open the link of a real incident from the lab, log
in, press "I'm on it", open the host's charts, put the host in maintenance; check the Telegram
message shows who took it and the maintenance silences the host.

**Acceptance Scenarios**:

1. **Given** an incident message with "Open in Epiak", **When** the link is opened on a phone with no
   session, **Then** the login screen appears and, after logging in, the incident page opens, not the
   overview.
2. **Given** the incident page, **When** it loads, **Then** it shows the failed object, the severity
   by name and color, when it started, its state, the impacted objects, and the timeline of the
   incident (opened, notified, taken, updates).
3. **Given** an operator on the incident page, **When** they press "I'm on it", **Then** the incident
   shows them as handling it, as it does when the button is pressed on Telegram.
4. **Given** the incident page, **When** the person picks "maintenance" and a duration, **Then** the
   failed object is in maintenance from that moment, and the page says until when.
5. **Given** a viewer, **When** they open the incident page, **Then** they see everything, and the
   actions they are not allowed to take are not offered.
6. **Given** the incident resolves while the page is open, **When** that happens, **Then** the page
   shows it as resolved without a reload.

---

### User Story 2 - See at a glance what is up and what is down (Priority: P1)

Someone opens Epiak. The overview tells them, before anything else, whether everything is fine; if
not, the open incidents come first, most severe on top. Below, every host and standalone check with
its state. When something changes, the overview changes within seconds, without a reload. If the
live connection drops, the page says it is no longer live.

**Why this priority**: the overview is the first screen and the one left open on a wall or a second
monitor; it is Principle V in one page.

**Independent Test**: with the lab's hosts, stop one; the overview shows its incident within 5 s of
the incident opening, with no reload. Block the browser's live connection; the overview says "not
live" and keeps updating at a slower pace.

**Acceptance Scenarios**:

1. **Given** no open incident, **When** the overview opens, **Then** it says all is well, with the
   count of hosts and checks that are up.
2. **Given** open incidents, **When** the overview opens, **Then** they are listed first, most severe
   first, each with what failed, since when and how many objects it impacts.
3. **Given** 500 hosts, **When** the overview opens, **Then** it is usable within the limits of
   ADR-0011, and a host can be found by typing part of its name or a label.
4. **Given** an open overview, **When** an object changes state, **Then** the change appears within
   5 s, with no reload.
5. **Given** the live connection is lost, **When** it stays lost, **Then** the page shows that it is
   not live, keeps refreshing at least every 30 s, and returns to live when it can.

---

### User Story 3 - A host's page and its charts (Priority: P1)

From the overview, someone opens a host. They see its state, its checks, its agent, its incidents and
its charts: CPU, memory, disks, filesystems, network and load. They change the period from the last
hour to the last year; the charts say which resolution they show. They pin the memory chart to "My
charts".

**Why this priority**: after "is it up", "how is it doing" is the second question Epiak answers
(Principle I), and the charts are the heaviest part of the UI.

**Independent Test**: open a lab host with an agent, switch between 1 h, 24 h, 7 d, 30 d, 1 y and 5 y;
each chart renders, names its resolution, and stays responsive; pin one chart and find it in "My
charts".

**Acceptance Scenarios**:

1. **Given** a host, **When** its page opens, **Then** it shows the host's state, its checks with
   their states, its dependencies, its agent (if any) and its recent incidents.
2. **Given** a host with metrics, **When** its page opens, **Then** it shows the fixed set of charts of
   FR-021 for the last 24 hours.
3. **Given** a chart, **When** the period changes, **Then** the chart shows the resolution in use, and
   says so when a value is approximate (ADR-0010).
4. **Given** a chart, **When** the person drags across part of it, **Then** the chart zooms to that
   part.
5. **Given** a chart, **When** the person presses "pin", **Then** the chart appears in their "My
   charts" with the same series.
6. **Given** a host with no metrics (ping only), **When** its page opens, **Then** the chart area
   says why there are none and how to get them (agent or exporter).

---

### User Story 4 - First start and the first host, without documentation (Priority: P2)

A new user installs Epiak and opens it. They change the default password, and the empty overview
offers the next steps: add a host, install the agent or add a check, add a Telegram channel and send
a test. Five minutes later their first host is monitored and their phone has received a test
message.

**Why this priority**: the first five minutes decide whether Epiak is "simple outside" (Principle V),
and spec 002 promised them (its SC-008).

**Independent Test**: a person who has not used Epiak, on a fresh install, reaches a test message on
their Telegram in under 5 minutes, without opening the docs.

**Acceptance Scenarios**:

1. **Given** a first start with the default password, **When** the administrator logs in, **Then**
   the only thing they can do is set a new password (Principle VI); then the automatic backup's
   password is shown once, with a way to copy it, as in spec 001.
2. **Given** a first start, **When** the administrator is moving Epiak from another machine,
   **Then** they can restore a backup instead of starting from scratch, as in spec 001.
3. **Given** no hosts, **When** the overview opens, **Then** it shows the steps to the first
   monitored host and the first channel, each a link to the screen that does it.
4. **Given** the "add host" screen, **When** a host is added, **Then** it offers ping (the default),
   the agent install command, or an exporter target, with the command ready to copy.
5. **Given** a new Telegram channel, **When** the person presses "send test", **Then** they see
   whether it was delivered or why it failed.

---

### User Story 5 - The overview on a wall (Priority: P2)

A team keeps the overview on a TV in the room. An administrator creates a panel access called
"office TV" and opens the link it gives in the TV's browser. The TV shows the overview full screen,
readable from across the room, and keeps it current for weeks, with no one logging in. When the TV
is replaced, the administrator revokes the access, and the old TV stops showing anything.

**Why this priority**: an overview on a wall is how many teams see an outage first, and a login that
expires every few hours would leave the screen dark when it matters.

**Independent Test**: create a panel access, open its link in a lab browser, leave it 24 hours while
a lab host fails and recovers: the screen follows both, with no login. Revoke the access: within a
minute the screen says access was revoked.

**Acceptance Scenarios**:

1. **Given** an administrator, **When** they create a panel access with a name, **Then** they get a
   link that works once, within 10 minutes.
2. **Given** that link, **When** it is opened on a device, **Then** the device shows the overview in
   the panel layout, live, and the link stops working for any other device.
3. **Given** a panel, **When** days pass, **Then** it stays open and live, with no login, until the
   access is revoked.
4. **Given** a panel, **When** someone at that device tries to change anything or open another
   screen, **Then** nothing is offered: a panel only reads the overview and the incidents on it.
5. **Given** panel accesses, **When** an administrator lists them, **Then** each shows its name, when
   it was created and when it was last seen, and can be revoked; creation, first use and revocation
   are in the audit log.
6. **Given** a panel that loses its connection, **When** it stays lost, **Then** the screen says so
   plainly, with the time of the last update.

---

### User Story 6 - Availability report (Priority: P3)

A manager asks for last month's availability of the web services. Someone opens the report, picks
the month and the objects, and reads the percentages, with maintenance excluded and each outage
listed.

**Why this priority**: the report exists in the API since spec 002; it is read monthly, not daily.

**Independent Test**: for a lab object with a known outage and a known maintenance window, the
report on screen matches the API's report.

**Acceptance Scenarios**:

1. **Given** a period and a set of objects, **When** the report opens, **Then** it shows each
   object's availability, its outages and the maintenance excluded, as the API computes them.
2. **Given** the report on screen, **When** the person asks for a file, **Then** they get the same
   report as CSV.

---

### User Story 7 - My charts and Explore (Priority: P3)

An administrator who knows PromQL opens Explore from the advanced menu, types a query with
autocompletion of metric and label names, sees the chart, and pins it. On "My charts" they reorder
their pinned charts by dragging.

**Why this priority**: pinned charts replace a dashboard editor for "these four charts together"
(ADR-0009), and Explore keeps PromQL out of normal use (ADR-0010). Both serve the experienced user.

**Independent Test**: pin three charts from host pages and one from Explore; reorder them; log in
from another browser: the same charts in the same order.

**Acceptance Scenarios**:

1. **Given** Explore, **When** a person types, **Then** metric names, label names and label values
   are suggested from the stored data.
2. **Given** a query over a limit (ADR-0010), **When** it runs, **Then** the error says which limit,
   and the rest of the UI is unaffected.
3. **Given** pinned charts, **When** they are dragged into a new order, **Then** the order is kept for
   that user on every device.
4. **Given** a pinned chart, **When** it is removed, **Then** it disappears only from that user's
   page.

---

### Edge Cases

- A session expires while a form is half filled: after logging in again, the person returns to the
  same screen; what was typed may be lost, and the screen says so if it is.
- The "Open in Epiak" link points to an incident that was resolved, or to an object since removed:
  the page says so, and shows what it can (the resolved incident's timeline).
- Epiak has no public address set: notifications carry no link (spec 002); the UI tells the
  administrator, on the settings screen, why the link is missing.
- The browser's language is neither pt-BR nor English: the UI uses English until the user chooses.
- A user is disabled or their role is lowered while logged in: their next request is refused or
  limited, and the screen reflects it without a reload.
- A chart of five years on a slow phone: it stays interactive, at a coarser resolution, and says so.
- Two browser tabs open: both stay live; logging out in one logs out the other.
- A tab is left open across a release: the first click on a screen it had not opened yet loads
  the new build and opens that screen (FR-032a).
- A Go build without the UI: the server serves a page saying the UI was not built (ADR-0009).
- A restore replaces the configuration under open sessions: those sessions end, and users log in
  again. Panel accesses not in the restored backup stop working.
- A panel link opened a second time, or after 10 minutes: refused, with a message saying a new link
  is needed.
- A configuration with no screen yet (until spec 006): the screen that shows it says it is changed
  through the API, with a link to the API reference.

## Requirements *(mandatory)*

### Functional Requirements

**Delivery and access**

- **FR-001**: The UI MUST be served by the Epiak server itself, from the same binary and the same
  HTTPS port, with no other process or service (ADR-0009).
- **FR-002**: The UI MUST use only the public, versioned API. Every call it makes MUST be in the API
  reference, and no endpoint MUST exist only for the UI (Principle III).
- **FR-003**: Login MUST create a session that the browser keeps in a cookie the page cannot read;
  every change MUST be protected against cross-site requests; logout MUST end the session on the
  server.
- **FR-004**: A user who must change their password MUST be able to do nothing else first, in the UI
  as in the API (Principle VI).
- **FR-005**: Every screen MUST offer only the actions the user's role allows; an action refused by
  the server MUST be explained, not shown as a generic error.
- **FR-006**: A link to any screen of the UI MUST survive a login: after logging in, the person lands
  on the screen the link pointed to.

**Live updates**

- **FR-007**: The API MUST offer a stream of events for state changes of objects and incidents, to
  which any authenticated client can subscribe; the UI MUST use it to update without reloads.
- **FR-008**: When the stream is not available, the UI MUST say that it is not live and MUST refresh
  what is on screen at least every 30 s, returning to live when it can.

**Screens**

- **FR-009**: The overview MUST show, in this order: whether all is well, the open incidents by
  severity, and every host and standalone check with its state, in a list; it MUST search by name
  and filter by host label.
- **FR-010**: The incident page MUST show the failed object, the severity by name and color, the
  state, the start, the impacted objects and the timeline; it MUST offer "I'm on it" and maintenance
  for the failed object to users allowed to use them.
- **FR-011**: The host page MUST show the host's state, checks, dependencies, labels, agent, recent
  incidents and charts; the check page MUST show the check's state, recent results, response time
  chart and incidents.
- **FR-012**: Besides the screens that read, this spec MUST provide the screens the first monitored
  host and the incident flow need: the first-start steps of spec 001 (new password, the automatic
  backup's password shown once, restore from a backup), add a host (with ping, the agent's install command or an exporter
  target), add a Telegram channel and send it a test, put an object in maintenance from its page or
  its incident, run a host's action from its page, and the user's own settings (password, language,
  UTC switch). Every other configuration gets its screen in spec 006.
- **FR-013**: Changes to an object MUST be sent with the version the screen showed; when the object
  changed meanwhile, the screen MUST say so and show the current version.
- **FR-014**: Actions with consequences (running an action on a host, maintenance of an object with
  dependents, revoking a panel access) MUST state what will happen and ask for confirmation.
- **FR-015**: The availability report MUST show the API's figures for a chosen period and set of
  objects, and MUST offer them as a CSV file.
- **FR-016**: Secrets MUST never be shown back: a field for a secret shows only whether one is set,
  and a secret Epiak generates is shown once, at creation, with a way to copy it (Principle VI).
- **FR-017**: With no hosts, the overview MUST show the steps to the first monitored host and the
  first channel, each leading to the screen that does it.

**Panel mode**

- **FR-018**: Administrators MUST be able to create a named panel access. Epiak MUST give a link that
  works once, within 10 minutes; opening it MUST start a read-only session on that device that does
  not expire until the access is revoked.
- **FR-019**: A panel session MUST show only the overview, in a full-screen layout readable from a
  distance, with its open incidents, live as in FR-007 and FR-008; it MUST NOT be able to change
  anything, or to read any other screen or API.
- **FR-020**: Panel accesses MUST be listed with their name, creation time and last contact, and MUST
  be revocable; a revoked panel MUST stop showing data within 1 minute. Creation, first use and
  revocation MUST be recorded in the audit log.

**Charts**

- **FR-021**: Until the monitoring packages (spec 005), a host with node_exporter metrics MUST show a
  fixed set of charts: CPU, memory, filesystem use, disk throughput, network throughput and load.
- **FR-022**: Every chart MUST name the resolution it shows, MUST warn when a value is approximate
  (ADR-0010), MUST zoom by dragging, and MUST stay interactive over five years of one series.
- **FR-023**: Every chart MUST have a "pin" action. Pinned charts MUST be kept per user on the
  server, MUST be shown on a "My charts" page in a grid, and MUST be reordered by dragging. The API
  MUST offer pinned charts like any other object.
- **FR-024**: Explore MUST be reachable from an advanced menu only, MUST accept PromQL with
  suggestions of metric names, label names and label values, MUST chart the result and MUST allow
  pinning it. No other screen MUST require PromQL (ADR-0010).

**Display**

- **FR-025**: Severity MUST always be shown with its name next to its color, never by color alone.
- **FR-026**: Times MUST be shown in the browser's time zone, with a switch to UTC kept per user.
- **FR-027**: Light and dark themes MUST follow the system setting, with a manual switch.
- **FR-028**: Contrast MUST meet WCAG 2.2 AA, and every action MUST work with the keyboard alone.
- **FR-029**: The incident flow (overview, incident page, "I'm on it", maintenance, one host's
  charts) MUST work one-handed on a phone; the other screens MUST work on a phone without being
  optimized for it.

**Languages**

- **FR-030**: Every text of the UI MUST come from the translation catalogs, in English and Brazilian
  Portuguese, with the same keys in both (Principle IX).
- **FR-031**: The UI language MUST be the user's chosen language, kept on the server; before a choice,
  the browser's language if it is one of the two, English otherwise.

**Budget**

- **FR-032**: The first load MUST be at most 250 KB of JavaScript, compressed; screens other than the
  overview MUST load their code on demand (ADR-0009).
- **FR-032a**: A tab opened before a release MUST still open every screen. When a screen's code
  cannot be loaded and the server's page is of another build than the one running in the tab, the
  tab MUST load the page again, at the address of the screen asked for. When the server does not
  answer, or its page is of the same build, the tab MUST show the failure and MUST NOT reload.
- **FR-033**: With three users browsing the overview, host pages and the availability report, Epiak
  MUST stay within the limits of ADR-0011 and ADR-0013, including the overview's and the host page's
  latency limits.

### Key Entities

- **Pinned chart**: a chart one user keeps on "My charts": its title, its series (as the host page
  or Explore defined them), its period and its position. Belongs to one user; removed with them.
- **Event**: a change pushed to clients: an object's state, an incident opened, updated or resolved.
  Carries what a screen needs to update, never a secret.
- **User preferences**: the user's language and the UTC switch, kept with the user.
- **Panel access**: a named, revocable, read-only access for one device showing the overview: who
  created it, when, its one-time link's expiry, its last contact.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: On a phone, from tapping "Open in Epiak" to "I'm on it" takes under 30 s for a logged-in
  user, and every step of the incident flow works with one thumb.
- **SC-002**: Every step of the incident flow and of the first monitored host can be done from a
  screen, with no API call by hand.
- **SC-003**: A change of state reaches an open overview within 5 s of the server registering it.
- **SC-004**: A person new to Epiak monitors their first host and receives a test notification on
  Telegram in under 5 minutes, without the documentation.
- **SC-005**: The first load stays within 250 KB of JavaScript, compressed, and the overview and host
  pages stay within the latency limits of ADR-0011 at 500 hosts.
- **SC-006**: An automated accessibility check finds no serious violation on any screen, and the
  incident flow can be completed with the keyboard alone.
- **SC-007**: A chart of five years of one series, mixing raw data and rollups, stays responsive to
  zoom and pan on a mid-range phone.
- **SC-008**: Every text on screen is translated in both languages: the check of identical catalog
  keys passes, and no screen shows a text outside the catalogs.
- **SC-009**: A panel stays live for 7 days with no interaction, and stops within 1 minute of its
  access being revoked.

## Assumptions

- Supported browsers: the current and previous major versions of Chrome, Edge, Firefox and Safari,
  on desktop, Android and iOS.
- The UI needs a connection to Epiak; it does not work offline, and it sends no notifications of its
  own. Telegram and webhooks remain the notification channels.
- Pinned charts belong to one user; shared pages, a dashboard editor and a public status page are out
  of scope (ADR-0009).
- The host page's chart set is fixed until spec 005, which makes it follow the host's package.
- Uninstalling the agent from the UI and automatic remediation stay out of scope (spec 003).
- Times in reports use Epiak's configured time zone, as in spec 002; the switch of FR-026 changes
  only how times are shown on screen.
- A user's preferences start from the browser's language and the system theme, and are changed on the
  user's own settings screen.
- The minimal first-start page of spec 001 is replaced by the UI's own first-start and login screens.
- Principle III ("every configuration editable in the UI") is met when spec 006 is done, before v0.1.
  Until then, configuration is done through the API, as in specs 001 to 003.
- The overview's dependency tree view is on the backlog (clarification).
