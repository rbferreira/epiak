---
status: accepted
date: 2026-10-13
decision-makers: maintainer
---

# Adopt a dependency-aware incident model with Telegram and webhook notifications

## Context and Problem Statement

Constitution Principle VII requires "one problem, one notification": alerts respect dependencies,
grouping and deduplication. The aspiration is that a notification names the probable cause and
lists what was impacted.

The common failure modes, seen in the maintainer's current setup (Prometheus + Alertmanager +
a Telegram bridge), are:

- a host outage producing a burst of separate alerts, one per guest and service;
- generic messages that do not say what broke, or how badly;
- a flapping check producing a message on every change;
- an open incident at 3 a.m. that nobody notices until morning;
- no alert at all when the monitoring server itself restarts.

ADR-0003 defines checks (active probes) and collection (metrics). This ADR defines how both turn
into incidents and notifications.

Terms used below:

- **Object**: anything monitored, such as a host, a guest (VM or container), a network device or a
  service check.
- **Incident**: one problem, with a lifecycle. It belongs to one root object and lists the
  impacted objects.
- **Impacted**: an object whose failure is explained by an open incident on an object it depends
  on.

## Decision Drivers

* A host outage produces exactly one notification, listing what it took down.
* The phone notification preview alone says how bad, what, and how much.
* No silent failure: open incidents are not forgotten, and Epiak's own restarts are visible.
* Every noise-reduction behavior can be switched off where the user wants the raw stream.
* Simple defaults that work without configuration (Principle V).

## Considered Options

* Label-based grouping with inhibition rules (the Alertmanager model)
* An explicit dependency graph, mostly derived automatically
* No dependencies, one alert per failing check (the Uptime Kuma model)

## Decision Outcome

Chosen option: **an explicit dependency graph, mostly derived automatically**, feeding a single
incident model.

### Severity

Severity is a property of each check or threshold, set by the monitoring package and adjustable by
the user.

| Level | Meaning | Notification |
|---|---|---|
| Critical | total outage | always |
| High | partial outage: something is down, the rest works | always |
| Medium | degradation: up, but unhealthy (disk 90%, high latency) | yes |
| Info | worth recording, nobody needs to act now (certificate expires in 30 days) | panel only |

### Opening and closing incidents

- **Checks.** An incident opens when a check has failed continuously for **60 s** (configurable
  per check). It closes at the first successful result.
- **Metric thresholds.** An incident opens when the condition has held for **5 min** (configurable
  per threshold).
  - It closes when the value goes back past the threshold by a margin. The margin is
    **2 percentage points** for percentage metrics: a 90% threshold closes below 88%. For other
    units it is **2% of the threshold value**: an 80 °C threshold closes below 78.4 °C.
  - The margin is configurable per threshold.
  - Thresholds and their severities ship with the monitoring packages. Each one can be adjusted or
    disabled.

### Dependencies

| Edge | Source |
|---|---|
| A service check depends on its host | automatic |
| A Proxmox guest (VM or container) depends on the node it runs on | automatic, follows migrations |
| Anything else (a host depends on a switch, a switch depends on the router) | declared by the user in a "depends on" field |

- The graph must stay acyclic. The API rejects an edge that would create a cycle.
- While an object has an open incident, failures of objects that depend on it, directly or
  transitively, join that incident as **impacted**. They do not open their own.
- If an impacted object is still failing when the root incident resolves, it opens its own
  incident and notifies.
- Discovering network topology automatically (SNMP, controller APIs) is on the roadmap, not in v1.

### Flapping

- If a check changes state **4 times within 30 min**, its changes are merged into one **unstable**
  incident.
- While unstable, individual changes are recorded in the panel and are not notified.
- The unstable incident ends after **30 min** without a state change. The closing notification
  summarizes what happened, for example "went down 11 times in 2 h".
- A per-check switch turns flapping detection off. With it off, every change notifies. Default: on.

### Reminders and acknowledgment

- While an incident stays open, it is re-notified every **30 min** for Critical and every **2 h**
  for High. Medium and Info get no reminders.
- An **"I'm on it"** button acknowledges the incident. It stops its reminders and records who
  acknowledged and when. The resolution is still notified.
- A per-check switch turns reminders off. Default: on.

### Maintenance

- Any object can be put in maintenance with an on/off switch, or through a scheduled window with a
  start and an end. Recurrence is left to the spec.
- During maintenance, incidents on the object and on everything that depends on it are recorded
  and marked as maintenance, and are not notified.
- If a problem is still present when maintenance ends, it is notified then.

### Notifications

Channels in v1 are **Telegram** and **webhook**. Messages use the configured language
(Principle IX).

**Message rule: the first line carries severity, target, what happened and the size of the
impact.** It must make sense alone, because a phone notification preview cuts everything after it.
Severity is shown by a colored marker only (🔴 Critical, 🟠 High, 🟡 Medium, 🔵 Info), never spelled
out, to keep the line short.
The target name is never dropped; the impact count goes last and is shortened first. Details go on
the following lines: the start date and time, the impacted objects (the first few, then "+N"), and
action buttons ("Open in Epiak" and "I'm on it").

Lifecycle on Telegram:

| Event | Behavior |
|---|---|
| Opened | a new message |
| Reminder | a new message, sent as a reply to the original |
| Unstable start / end | a new message |
| Resolved | **both**: the original message is edited to show the resolution and its duration at the top, **and** a new resolution message is sent as a reply to the original. Tapping the reply jumps to the incident |

**Webhook.** One JSON POST per event, for the events `opened`, `reminder`, `unstable`,
`acknowledged` and `resolved`. The payload carries the incident id, the event, severity, root
object, impacted objects, timestamps and the first-line summary. Requests are signed with an
HMAC-SHA256 header over the body, using a per-webhook secret.

**Epiak's own lifecycle.** Epiak sends a notification when it starts and when it is shut down
intentionally. A start that did not follow an intentional shutdown says so ("restarted
unexpectedly").

### Non-goals and backlog

Not in v1:

- **Escalation.** Example: severity rising with the number of repeats.
- **Predictive alerts.** Example: "disk full in ~6 days". When built, they fire only when the
  problem is imminent, and appear in the panel only.
- **External heartbeat ("dead man's switch").** Planned for v2: opt-in, off by default, with the
  user choosing the URL.
- **Routing rules.** Which recipient gets which severity is a spec.
- **On-call schedules.**
- **Channels beyond Telegram and webhook.**

### Consequences

* Good, because a host outage produces one message listing its guests and services, instead of a
  burst.
* Good, because the preview alone tells the user what broke and how badly.
* Good, because open incidents keep reminding until someone acknowledges them, and silent restarts
  of Epiak are visible.
* Good, because every noise-reduction behavior (flapping, reminders, dependencies through
  maintenance) can be turned off per check.
* Bad, because dependencies outside Proxmox must be declared by hand until topology discovery
  exists. Until then, an undeclared switch outage still produces one incident per host.
* Bad, because closing a check incident at the first success can make it reopen quickly. Flapping
  detection is what absorbs this.
* Bad, because severity is carried by color alone in the first line, which color-blind users may
  not tell apart. The level is spelled out in the panel and in the webhook payload.
* Bad, because Telegram message editing and reply threading tie the notifier to Telegram's API.
  The webhook carries the same events for any other system.

### Confirmation

Tests drive each of these scenarios through the incident engine with a fake clock:

- A Proxmox node goes down with 7 guests and 3 service checks: one incident, 10 impacted, one
  notification.
- A guest still fails after its node recovers: a new incident for the guest.
- 4 state changes in 30 min produce one unstable incident. 30 min of stability close it with a
  summary. With the switch off, every change notifies.
- Reminders are sent at 30 min and 2 h; an acknowledgment stops them; the switch disables them.
- A 90% threshold incident stays open at 89% and closes at 87.9%. An 80 °C incident closes at
  78.3 °C.
- During maintenance nothing is notified. A problem still present at the end of the window
  notifies once.
- The first line of every message template, filled with a 40-character target name, shows
  the severity marker, target and event within the first 60 characters.
- Webhook signatures verify with the configured secret.
- An edge creating a dependency cycle is rejected by the API.

## Pros and Cons of the Options

### Label-based grouping with inhibition rules

* Good, because it is proven at scale and flexible.
* Bad, because the dependencies live in rules the user must write and keep in sync with reality. A
  guest migrating between nodes silently breaks them.
* Bad, because grouping by label shows that alerts share a label, not that one caused the others.

### An explicit dependency graph

* Good, because the most common dependencies (service on host, guest on node) are derived with no
  user effort and follow migrations.
* Good, because "probable cause plus impacted list" falls out of the graph directly.
* Bad, because the graph must be maintained, and manual edges can go stale.

### No dependencies

* Good, because it is the simplest to build and explain.
* Bad, because it is exactly the alert storm Principle VII forbids.

## More Information

- The message, resolution and switch behaviors were shaped in the design interview on 2026-10-13.
- Related: ADR-0003 (checks and collection); a future ADR on the agent, which executes
  auto-remediation; specs for the monitoring packages and for notification routing.
- Revisit if users need recurring maintenance windows or routing in v1, or if a channel other than
  Telegram becomes the main one.

**Addendum (2026-10-13): customizable message templates.** Raised in the review of this ADR, to
address the color-only severity marker and personal preference in general.

- Each notification event (opened, reminder, unstable, resolved, Epiak lifecycle) has a message
  template per channel. The user can edit it in the UI, with a live preview.
- A template is built from named variables, one per item of the message. Examples:
  - severity: `{severity_marker}`, `{severity_name}`;
  - what happened: `{target}`, `{event}`;
  - impact: `{impacted_count}`, `{impacted_list}`;
  - time: `{started_at}`, `{duration}`;
  - links: `{link}`.
- The full list is a spec.
- The shipped default templates follow the first-line rule above. A user who needs the severity in
  words adds `{severity_name}`.
- Restoring the default is one click.
- Templates change only the text of Telegram messages. The webhook payload is structured and always
  carries every field.
