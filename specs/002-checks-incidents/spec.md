# Feature Specification: Checks and Incidents

**Feature Branch**: `002-checks-incidents`

**Created**: 2026-10-14

**Status**: Draft

**Input**: User description: "Checks and incidents: hosts and active checks run by the server,
metric thresholds, the incident engine with dependencies, flapping, reminders, acknowledgment and
maintenance, Telegram and webhook notifications with editable message templates, Epiak's own
lifecycle notifications, and availability (SLA) reports."

**Decisions this spec builds on**: ADR-0003 (check and collection intervals, check data rolled up
exactly), ADR-0005 (incident model, severities, dependencies, flapping, reminders, maintenance,
notifications, message templates), ADR-0007 (incidents are history; a failed backup raises an
incident), ADR-0008 (the agent, which adds local checks and actions in a later spec), ADR-0011
(resource budget, including checks and an incident storm). This spec does not restate their
technical choices; it states what a user can do and observe.

## Clarifications

### Session 2026-10-14

- Q: Can users create their own thresholds in this spec? → A: No. Thresholds come with the
  monitoring packages; users adjust or disable them. Thresholds written freely in PromQL stay on the
  backlog, for an advanced part of the interface.
- Q: Who may acknowledge an incident from Telegram? → A: Anyone in a configured chat, recorded with
  their Telegram name; the chat is the trust boundary. Linking Telegram accounts to Epiak users, so
  that only operators and administrators can acknowledge from Telegram, is on the backlog.
- Q: Does time in maintenance count in availability reports? → A: The user chooses, per report.
  By default it is left out of the percentage, and the report shows how much was left out.
- Q: What counts as a state change for flapping? → A: Incidents opening and closing, not individual
  results. Short failures that never become an incident are caught by a separate rule: 15 of them
  within 30 minutes open a Medium "micro-outages" incident, for someone to look into.
- Q: What severity does a failing collection target get? → A: High. Missing metrics blind the
  thresholds: a disk can fill or a service stop unseen, so the reminder every 2 hours is worth it.
- Q: Between what can dependencies be declared? → A: Only on hosts: a host or a standalone check
  depends on hosts. Dependencies between any two objects (a service on another service's check)
  are on the backlog as an advanced feature.
- Q: What if a service check confirms its failure before its host does? → A: When a check of a host
  starts failing, Epiak runs the host check at once, out of schedule, so both are known together;
  the service waits for the host's outcome. If both are down, the service is part of the host's
  incident. If the service's incident was already notified, it is merged into the host's incident
  and its message says so.
- Q: Is the resolution of an already-notified incident notified during maintenance? → A: Yes, it
  closes the thread that was already open. Anything that starts inside the window is silent from
  start to end: if the host goes down again, or goes down and comes back, within the window, nothing
  is notified.
- Q: What happens when a check stops flapping while down? → A: The unstable incident goes on as a
  normal outage, with reminders, in the same thread. The message says it plainly: "instability
  became an outage: down" ("instabilidade evoluiu para incidente: fora do ar"), never "stabilized".
- Q: Who sets a webhook's secret? → A: Epiak always generates it and shows it once, so every secret
  is strong and the administrator pays attention to saving it. A lost secret is replaced by
  generating a new one.
- Q: What happens to a host's thresholds when the host goes down? → A: They depend on the host and
  stay silent while it is down, but they are not listed as impacted: they measure the hardware, and
  listing every collector would bury the services that matter. The same holds for the host's
  collection targets. When the host comes back, a threshold or target still failing opens its own
  incident.
- Q: What severity does an unstable incident have? → A: Its check's severity: a critical host ping
  that flaps is as serious as one that is down.
- Q: How can maintenance recur? → A: Weekly (chosen days) or monthly (a day of the month, or the Nth
  weekday, such as the second Tuesday), chosen by the user; a cron expression is available as an
  advanced option.
- Q: When a root recovers, when do impacted objects still failing open their own incidents? → A:
  Only after failing for their confirmation time again, so guests still booting after their node
  returned do not each notify.
- Incidents and notification deliveries are history, as ADR-0007 already says: they follow the
  history retention of spec 001 (FR-018), and an open incident is never deleted.

### Session 2026-10-15

Found while running the quickstart on the lab machine.

- Q: Does a host added through a configuration file get its ping check, as one added through the
  API does? → A: Yes, when the file lists no `checks` for it. `checks: {}` means no checks, and an
  export always writes the key, so a host without a ping keeps none when the file is imported
  elsewhere.
- Q: Do incidents that open and close during maintenance count toward flapping? → A: No.
  Maintenance often means restarts on purpose; they must not leave the object unstable when the
  window ends.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Know within a minute when something is down (Priority: P1)

An administrator adds a host by name and address. Epiak starts pinging it at once, with no other
setting. They add checks for the services on it: a TCP port, a DNS answer, a web page with an
expected status and content, the expiry of a TLS certificate. When a check fails for a minute,
Epiak opens an incident and shows it. When the check passes again, the incident closes.

**Why this priority**: "is it up?" is the first question of monitoring (Principle I), and it works
with no agent and no exporter (Principle IV).

**Independent Test**: add a host and a web check against a test server, stop the server, see an
incident open within the confirmation time, start the server, see the incident close at the next
successful check.

**Acceptance Scenarios**:

1. **Given** a running Epiak, **When** the administrator adds a host with a name and an address,
   **Then** a ping check is created for it with default settings, and the host shows as up or down
   within one check interval.
2. **Given** a host, **When** the administrator adds a check of type TCP, DNS, HTTP(S) or TLS
   certificate, with its parameters, **Then** the check runs at its interval and shows its last
   result, its latency and the reason of the last failure.
3. **Given** a check that starts failing, **When** it has failed continuously for its confirmation
   time (60 s by default), **Then** an incident opens with the check's severity. A failure that
   recovers before the confirmation time opens nothing.
4. **Given** an open check incident, **When** the check succeeds once, **Then** the incident
   closes, with its duration.
5. **Given** an HTTP(S) check with a method, headers, a body, an expected status and expected
   content, **When** the response differs from the expectation, **Then** the check fails and its
   reason says what differed.
6. **Given** a TLS certificate check, **When** the certificate is due to expire within the notice
   period (30 days by default), **Then** an Info incident is recorded; within the alert period
   (14 days by default), or once expired or invalid, the check fails with its severity.
7. **Given** any check, **When** the user queries its results through the query API, **Then** its
   result and latency are available as series, like any collected metric.

---

### User Story 2 - One problem, one notification (Priority: P1)

An administrator connects a Telegram chat and a webhook. When a host goes down, they receive one
message whose first line says how bad, what, and how much was affected. Its services and every
host that depends on it are listed as impacted, not notified one by one. When the host comes back,
the original message is updated and a resolution message arrives as a reply.

**Why this priority**: an alert storm is the failure Principle VII forbids, and notifications are
how the user learns of a problem at all.

**Independent Test**: with a fake Telegram endpoint, take down a host that has 3 checks and 7
declared dependents, and count the messages: one on opening, one resolution reply, and one edit of
the original.

**Acceptance Scenarios**:

1. **Given** a Telegram channel configured with a bot and a chat, **When** the administrator sends
   a test message from Epiak, **Then** it arrives, or Epiak shows why it could not be sent.
2. **Given** a host with service checks and declared dependents, **When** the host goes down,
   **Then** exactly one incident opens and one message is sent. Failures of its checks and of its
   dependents, direct or transitive, join that incident as impacted.
3. **Given** an incident with impacted objects, **When** the root recovers and an impacted object
   is still failing, **Then** that object opens its own incident and notifies.
4. **Given** any notified event, **Then** the first line of the message carries the severity
   marker, the object, what happened and the size of the impact, and makes sense alone in a phone
   notification preview.
5. **Given** a resolved incident on Telegram, **Then** the original message is edited to show the
   resolution and its duration at the top, and a resolution message is sent as a reply to it.
6. **Given** a webhook channel, **When** an incident is opened, reminded, becomes unstable, is
   acknowledged or is resolved, **Then** one signed request carrying the full incident data is
   sent, and its signature verifies with the channel's secret.
7. **Given** a dependency that would create a cycle, **When** the administrator declares it,
   **Then** it is refused, and the refusal names the cycle.

---

### User Story 3 - Take ownership and stop the noise (Priority: P2)

An operator receives a reminder at 3 a.m. for an incident still open. They press "I'm on it" in the
message. Reminders stop, and everyone sees who took it and when. A check that keeps going up and
down produces one "unstable" incident instead of a message per change.

**Why this priority**: an open incident must not be forgotten, and a flapping check must not drown
the channel; both make the notifications trustworthy.

**Independent Test**: with a fake clock, keep an incident open and see reminders at 30 min
(Critical) and 2 h (High); acknowledge it and see them stop; then make a check change state 4 times
in 30 min and see one unstable incident.

**Acceptance Scenarios**:

1. **Given** an open Critical incident, **When** 30 minutes pass without acknowledgment, **Then** a
   reminder is sent as a reply to the original message; every 2 hours for High; never for Medium or
   Info.
2. **Given** an open incident, **When** an operator presses "I'm on it" in the message or in Epiak,
   **Then** its reminders stop, who acknowledged it and when is recorded and shown, and its
   resolution is still notified.
3. **Given** a check whose incident opens and closes so that it changes state 4 times within
   30 minutes, **Then** the fourth change is notified as "unstable" instead; further changes are
   recorded and not notified; after 30 minutes without a change, the incident ends with a summary
   such as "went down 11 times in 2 h".
4. **Given** a check with 15 short failures within 30 minutes, none lasting the confirmation time,
   **Then** one Medium "micro-outages" incident opens with the count, and closes after 30 minutes
   without a short failure.
5. **Given** a check with flapping detection, micro-outage detection or reminders switched off,
   **Then** every state change notifies, short failures open nothing, or no reminder is sent,
   respectively.
6. **Given** a Telegram "I'm on it" press by anyone in a configured chat, **Then** the incident is
   acknowledged, and the acknowledgment records their Telegram name and the channel. A press coming
   from any chat that is not configured changes nothing.

---

### User Story 4 - Silence planned work (Priority: P2)

An administrator plans a reboot of a hypervisor node on Saturday night. They put the node in
maintenance with a window. During the window, its incidents and those of everything depending on it
are recorded and marked as maintenance, and nothing is notified. If a problem is still there when
the window ends, it is notified once.

**Why this priority**: without maintenance, planned work produces false alarms, and users learn to
ignore the channel.

**Independent Test**: with a fake clock, put a host in maintenance, take it down, see an incident
recorded and no message; end the window with the host still down and see one message.

**Acceptance Scenarios**:

1. **Given** any object, **When** an operator switches maintenance on, or schedules a window with a
   start and an end, **Then** the object and everything that depends on it are in maintenance for
   that time.
2. **Given** an object in maintenance, **When** it fails, **Then** the incident is recorded, marked
   as maintenance, and not notified.
3. **Given** a window that ends with a problem still present, **Then** it is notified once, as a
   new opening.
4. **Given** an incident notified before maintenance started, **When** it resolves inside the
   window, **Then** its resolution is notified. **Given** a problem that starts inside the window,
   **When** it resolves inside the window, or starts again, **Then** nothing is notified.
5. **Given** a recurring window (for example every Sunday from 02:00 to 04:00), **Then** each
   occurrence starts and ends on time in Epiak's configured time zone, across daylight-saving
   changes.

---

### User Story 5 - Alert on metric thresholds (Priority: P2)

A threshold watches a metric collected from an exporter, for example disk usage above 90% or a
temperature above 80 °C. When the condition holds for 5 minutes, an incident opens. It closes only
when the value moves back past the threshold by a margin, so a value hovering on the line does not
open and close repeatedly.

**Why this priority**: availability alone misses the slow problems (a disk filling, a host
overheating) that capacity monitoring exists for.

**Independent Test**: with a fake clock and synthetic data, raise a value above a 90% threshold for
5 minutes and see an incident; lower it to 89% and see it stay open; lower it to 87.9% and see it
close.

**Acceptance Scenarios**:

1. **Given** a threshold with a value, a duration and a severity, **When** a series crosses it for
   the duration, **Then** one incident opens for that series, naming the series and the value.
2. **Given** an open threshold incident on a percentage metric with a 90% threshold, **When** the
   value drops to 89%, **Then** it stays open; at 87.9% it closes. For other units, the margin is 2%
   of the threshold value: an 80 °C incident closes at 78.3 °C.
3. **Given** a threshold, **When** an administrator changes its value, duration, margin or
   severity, or disables it, **Then** the change applies from the next evaluation.
4. **Given** a threshold incident whose series stops receiving data, **Then** after the threshold's
   duration it closes, marked "no data"; the missing data is reported by the collection itself.
5. **Given** any user, **Then** they cannot create a threshold of their own in v1; thresholds come
   only with the monitoring packages.

---

### User Story 6 - Report availability (Priority: P3)

An administrator needs the availability of a service over the last month, or the last year, for a
report. Epiak gives the percentage, the downtime and the list of incidents behind it, for a check or
a host, over any period within the retention.

**Why this priority**: availability reports are in scope for v1, and their data is exact at every
age (ADR-0003), but they matter after the alerting works.

**Independent Test**: build check history spanning raw data and several rollup levels, ask for the
availability over the whole period, and compare it with the value computed from the original
results.

**Acceptance Scenarios**:

1. **Given** a check with history, **When** a user asks for its availability over a period,
   **Then** Epiak returns the percentage, the total downtime and the incidents in the period.
2. **Given** a period spanning raw data and rolled-up data, **Then** the availability equals the
   value computed from the original results.
3. **Given** a period in which Epiak itself was not running, **Then** that time is reported as "no
   data", separately, and is not counted as up or down.
4. **Given** a period that includes maintenance, **When** the user asks for the report, **Then**
   they choose whether time in maintenance counts. By default it does not: it is left out of the
   percentage, and the report says how much time was left out. With the choice turned on, failures
   during maintenance count as downtime like any other.

---

### User Story 7 - Know when Epiak itself has a problem (Priority: P3)

The administrator receives a message when Epiak starts, when it is shut down on purpose, and when
it started without a clean shutdown. Problems Epiak detects in itself (a failed automatic backup, a
rollup that fails, a notification channel that stops delivering) open incidents like any other.

**Why this priority**: a monitoring system that fails silently is worse than none; ADR-0005 and
ADR-0007 require these signals.

**Independent Test**: stop Epiak cleanly and start it again (two messages); kill it and start it
again (one "restarted unexpectedly" message); make the automatic backup fail and see a Medium
incident.

**Acceptance Scenarios**:

1. **Given** configured channels, **When** Epiak starts after a clean stop, after a crash, or is
   stopped on purpose, **Then** a message says which of the three happened.
2. **Given** a failed automatic backup or a failed rollup, **Then** an incident of severity Medium
   opens on the Epiak object, and closes when the next run succeeds.
3. **Given** two channels, **When** one of them keeps failing to deliver, **Then** an incident
   opens and is notified through the other channel.

---

### Edge Cases

- Epiak restarts while incidents are open: they stay open, their reminders continue on schedule,
  and no opening is notified twice.
- A check's interval is longer than its confirmation time: after the first failure, Epiak re-runs
  the check at a short retry interval, so the incident still opens within about the confirmation
  time.
- A host has no ping check (the address does not answer ping by design): it has no up/down state of
  its own; its service checks then open their own incidents.
- An object is removed while it has an open incident: the incident closes, marked "object removed".
- An object depends on a host that is in maintenance and fails on its own: it is also in
  maintenance, because maintenance covers everything that depends on the object.
- An impacted object recovers while the root is still down: it is marked recovered inside the
  incident; nothing is notified.
- Many unrelated incidents open at once (for example a switch whose dependency was never declared):
  each one notifies, Telegram's sending limits are respected, and messages are delivered in order,
  late rather than lost.
- A notification cannot be delivered: it is retried with growing delays for up to one hour, then
  recorded as failed, and the failure is visible in Epiak's status.
- A message template produces a first line longer than a phone preview: the impact count is
  shortened first and the object name is never dropped.
- A dependency points to an object that is later removed: the dependency is removed with it, and the
  change is in the audit log.
- The system Epiak runs on forbids unprivileged ping: the ping check fails with a reason that says
  how to allow it, and Epiak keeps running without elevated privileges.

## Requirements *(mandatory)*

### Functional Requirements

**Hosts and checks**

- **FR-001**: Administrators MUST be able to add, change and remove hosts: a name, an address
  (name or IP, IPv4 or IPv6), labels, and the objects it depends on.
- **FR-002**: Adding a host MUST create a ping check for it by default, which decides whether the
  host is up. The administrator MAY remove or replace it. A host added through a configuration
  file that lists no `checks` for it gets the same ping check; `checks: {}` means none.
- **FR-003**: Administrators MUST be able to add, change and remove checks of these types, attached
  to a host or standing alone:
  - ping (ICMP);
  - TCP connect to a port;
  - DNS: a name and record type, optionally a server and an expected answer;
  - HTTP(S): URL, method, headers, body, expected status, expected content (text or pattern),
    redirects followed or not, basic or bearer authentication, custom certificate authority or,
    explicitly, no certificate verification;
  - TLS certificate: host and port, with a notice period and an alert period in days.
- **FR-004**: Each check MUST have an interval (default 30 s, 10 s to 1 h), a timeout (default
  10 s, at most the interval), a confirmation time (default 60 s), a severity, and switches for
  flapping detection, micro-outage detection and reminders (all on by default).
- **FR-005**: Each check MUST show its state (up, down, unknown, in maintenance), its last result
  time, its latency and the reason of its last failure.
- **FR-006**: Check results and latencies MUST be stored as series, kept and rolled up like
  collected metrics, and queryable through the query API.
- **FR-007**: Collection targets (spec 001) MUST be attachable to a host. A target that cannot be
  collected for its confirmation time MUST open an incident, like a check.

**Thresholds**

- **FR-008**: A threshold MUST have a condition on a metric, a value, a duration (default 5 min), a
  margin (default 2 percentage points for percentages, 2% of the value otherwise) and a severity.
  Thresholds come with the monitoring packages; administrators MUST be able to adjust their value,
  duration, margin and severity, or disable them, and MUST NOT be able to create new ones in v1.
- **FR-009**: A threshold MUST open one incident per series that meets the condition for the
  duration, and close it when the value moves back past the threshold by the margin.

**Incidents**

- **FR-010**: Each incident MUST have one root object, a severity, a state (open, acknowledged,
  unstable, in maintenance, resolved), a start, an end, a list of impacted objects, and a timeline
  of every event, with who did what.
- **FR-011**: The severity levels MUST be Critical, High, Medium and Info, with the meaning and
  notification behavior of ADR-0005. Defaults: ping Critical, other checks and target collection
  High, Epiak's own problems Medium. An unstable incident keeps its check's severity.
- **FR-012**: While an object has an open incident, failures of objects depending on it, directly or
  transitively, MUST join that incident as impacted and MUST NOT open their own.
- **FR-012a**: When a check of a host starts failing, Epiak MUST run the host's check at once, and the
  failing check MUST wait for the host's outcome before opening its own incident. When the host is
  down, the check joins the host's incident; an incident already opened for it MUST be merged into
  the host's, and its message MUST be updated to say so.
- **FR-012b**: Collection targets attached to a host, and thresholds on their series, MUST stay silent
  while the host has an open incident, and MUST NOT be listed among its impacted objects.
- **FR-013**: When the root of an incident recovers, every impacted object still failing MUST open
  its own incident. (How long it has to come back first: spec 116, FR-001 to FR-004.)
- **FR-014**: Dependencies MUST be: a check, an attached collection target, and a threshold
  incident on a series from that target depend on their host (automatic); anything else is declared
  by the administrator. A dependency that would create a cycle MUST be refused.
- **FR-015**: A check whose incidents open and close 4 times within 30 minutes (counting each
  opening and each closing as a change) MUST become one unstable incident, whose later changes are
  recorded but not notified, and which ends after 30 minutes without a change with a summary of
  what happened. Openings and closings while the check is in maintenance MUST NOT count. The counts
  and times MUST be adjustable, and the behavior MUST be possible to switch off per check.
- **FR-015a**: A check with 15 failures within 30 minutes that each recovered before the
  confirmation time MUST open one Medium "micro-outages" incident naming the count, which closes
  after 30 minutes without such a failure. The count, the window and the severity MUST be
  adjustable, and the behavior MUST be possible to switch off per check. It does not change the
  check's own state.
- **FR-016**: Open incidents MUST be re-notified every 30 minutes (Critical) or 2 hours (High) until
  acknowledged or resolved; never for Medium or Info. Intervals MUST be adjustable and reminders
  MUST be possible to switch off per check.
- **FR-017**: Operators and administrators MUST be able to acknowledge an incident in Epiak. Anyone
  in a configured Telegram chat MUST be able to acknowledge it from the message, recorded with their
  Telegram name. Acknowledging stops reminders and records who and when.
- **FR-018**: Incidents MUST survive restarts of Epiak without being lost or notified twice.

**Maintenance**

- **FR-019**: Operators and administrators MUST be able to put any object in maintenance with a
  switch, or with a scheduled window (start and end), once or recurring: weekly on chosen days,
  monthly on a day of the month or the Nth weekday, or, as an advanced option, a cron expression.
- **FR-020**: Maintenance MUST cover the object and everything that depends on it. Incidents during
  maintenance MUST be recorded, marked as maintenance, and not notified.
- **FR-021**: A problem still present when maintenance ends MUST be notified once.

**Notifications**

- **FR-022**: Administrators MUST be able to add, change, test and remove notification channels of
  two kinds: Telegram (bot and chat) and webhook (URL and secret). Every channel receives every
  notified event. Secrets follow FR-007 of spec 001. A webhook secret is always generated by Epiak and
  shown once, at creation or when the administrator asks for a new one.
- **FR-023**: Each message MUST follow the first-line rule of ADR-0005: severity marker, object,
  what happened, size of impact, readable alone in a phone preview. The details follow on the next
  lines: start time, impacted objects (the first few, then "+N"), and the "Open in Epiak" and
  "I'm on it" actions.
- **FR-024**: On Telegram, reminders and resolutions MUST be sent as replies to the original
  message, and the original MUST be edited to show the resolution.
- **FR-025**: Each webhook request MUST carry the event, the incident id, severity, root object,
  impacted objects, timestamps and the first-line summary, and MUST be signed with the channel's
  secret.
- **FR-026**: Administrators MUST be able to edit the message template of each event, from a
  documented list of variables, with a live preview and one-click restore of the default.
- **FR-027**: Undeliverable notifications MUST be retried with growing delays for up to one hour,
  then recorded as failed and shown in Epiak's status.
- **FR-028**: Messages MUST be written in the channel's language, English or Brazilian Portuguese.

**Epiak itself**

- **FR-029**: Epiak MUST notify when it starts, saying whether it follows a clean stop or not, and
  when it is stopped on purpose.
- **FR-030**: Problems Epiak reports about itself in its status (spec 001 FR-019 and FR-026), a
  notification channel failing repeatedly, and a clock so far behind the newest stored sample that
  new samples are refused, MUST open incidents on an Epiak object.

**Availability reports**

- **FR-031**: Users MUST be able to get, for a check or a host and any period within the retention,
  the availability percentage, the total downtime, the time without data, the time in maintenance,
  and the incidents in the period.
- **FR-031a**: The report MUST let the user choose whether time in maintenance counts toward
  availability. By default it is left out of the percentage.
- **FR-032**: Availability MUST be exact over raw and rolled-up data alike.

**General**

- **FR-033**: Every operation in this spec MUST be available through the public, versioned API, and
  every configuration MUST be part of the configuration export and import of spec 001.
- **FR-034**: Every change in this spec, and every acknowledgment and maintenance action, MUST be
  recorded in the audit log.
- **FR-035**: Every user-facing message in this spec, including the default notification templates,
  MUST be translatable, with English and Brazilian Portuguese provided.
- **FR-036**: Epiak MUST stay within the resource budget of ADR-0011 with checks and incidents
  running, including its incident storm.
- **FR-037** (added 2026-11-22, issue #270): A check's id MUST never be given to another check,
  whatever removed the first one (a person, its host, an agent's file) and also after a restore
  that keeps history. On an installation where an id was already given again, what is older than
  the check that has it and bears another name (incidents, impacts and their knowledge) MUST move
  to an id no check has; history under the same name stays, and the audit log is never rewritten.

### Key Entities

- **Host**: something with an address that is monitored: name, address, labels, dependencies, its
  checks and attached collection targets.
- **Check**: an active probe run by Epiak: type, parameters, interval, timeout, confirmation time,
  severity, switches (flapping, micro-outages, reminders); produces results and latencies.
- **Threshold**: a condition on a metric with a value, duration, margin and severity.
- **Dependency**: "this object depends on that one"; automatic or declared; never forms a cycle.
- **Incident**: one problem on one root object, with severity, state, impacted objects and a
  timeline.
- **Maintenance window**: an object, a start and an end, optionally recurring weekly, or an open
  switch.
- **Notification channel**: Telegram or webhook, with its secret, language and delivery status.
- **Message template**: the text of one event on one channel kind, built from named variables.
- **Delivery**: one notification to one channel, with its attempts and outcome.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: A service that goes down is notified within 90 seconds with default settings, in 95%
  of the tests.
- **SC-002**: A host with 3 checks and 7 dependents going down and coming back produces exactly one
  incident and two Telegram messages (opening and resolution reply), plus one edit, in 100% of the
  tests.
- **SC-003**: A check flapping for 2 hours produces at most five notifications: at most three
  before it is declared unstable, the unstable notice, and the closing summary.
- **SC-004**: No notification is sent for objects in maintenance, in 100% of the tests; a problem
  still present at the end of a window is notified exactly once.
- **SC-005**: With a 40-character object name, every default template shows the severity marker,
  the object and the event within the first 60 characters, in both languages.
- **SC-006**: Availability over a period spanning raw and rolled-up data equals the value computed
  from the original results, in 100% of the tests.
- **SC-007**: With 500 hosts and 5 checks each at the default interval, and the incident storm of
  ADR-0011, Epiak stays within the standard-profile budget.
- **SC-008**: A user adds a host and receives a test notification on Telegram in under 5 minutes,
  without reading documentation.

## Assumptions

- Checks run from the Epiak server. Local checks and actions on hosts come with the agent spec
  (ADR-0008); the agent's liveness is a check of that spec.
- Automatic dependencies of Proxmox guests on their node come with the Proxmox monitoring package
  spec. This spec provides automatic dependencies in general and the check-on-host one.
- The thresholds and their default values come with the monitoring packages spec. This spec
  provides the threshold engine.
- The screens for everything in this spec belong to the UI spec. Until then, every operation is
  available through the API, and the Telegram and webhook messages are the visible output.
- Notification routing (which channel gets which severity), escalation, on-call schedules, other
  channels and the external heartbeat are on the backlog (ADR-0005).
- Defaults chosen without a clarification question, each changeable by an administrator:
  - After a first failure, a check is re-run every 10 s (or at its own interval, if shorter) until
    it succeeds or the confirmation time passes.
  - Times in messages and recurring windows use Epiak's configured time zone, by default the time
    zone of the machine it runs on.
  - A channel's language defaults to the language of the administrator who creates it.
  - The "Open in Epiak" action needs Epiak's public address to be set; without it, the action is
    left out of the message.
  - Telegram is reached by Epiak, outbound only; nothing on the Internet needs to reach Epiak for
    the buttons to work.
  - Ping works without running Epiak as root.
