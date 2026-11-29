# Feature Specification: Network Storm

**Feature Branch**: `019-network-storm`

**Created**: 2026-11-13

**Status**: Draft

**Input**: GitHub issue #37, "a 20-second gateway blip produced ~29 Telegram alerts". On
2026-11-12 02:00 UTC the gateway and the Internet blipped for about 20 seconds. Epiak runs its
HTTP, TLS and ping checks from one place, so all of them failed together; 29 incidents (#172 to
#200) opened and notified within a minute and a half, all closing by themselves. The `internet`
ping (8.8.8.8) opened at 02:00:04 and the `gateway` ping at 02:00:11, after the first
dependents; none of the HTTP checks declared a dependency on either.

**Decisions this spec builds on**: ADR-0005 (incidents follow dependencies; a failure waits its
confirmation time; what depends on a failing object is held under its incident). Spec 002 gives
the engine, spec 006 makes every setting editable on a screen, spec 014 the recovery window.
No new ADR: this adds one setting and uses the dependency rules that ADR-0005 already has.

## The problem

Epiak's promise is one problem, one alert. The dependency rules keep it for what Epiak knows is
connected: a host outage is one incident listing its services. But everything Epiak probes from
the server shares one thing nobody declares: Epiak's own way out to the network. When that
breaks, each probe fails for the same reason and each is announced alone. The order makes it
worse: the probes failed before the gateway's own ping did, so even a declared dependency on the
gateway would have lost the race for the first few.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - A network blip is one alert, not thirty (Priority: P1)

The administrator names the hosts that are Epiak's own path to the network (`gateway`,
`internet`) in the server settings. When the gateway blips for 20 seconds and twenty HTTP, TLS
and ping checks fail meanwhile, Epiak notifies the incidents of the gateway and the Internet
and nothing else. The twenty checks are recorded, listed as impacted by the one that holds them,
and when the network is back everything closes.

**Why this priority**: it is the whole feature; it is what the issue asks for.

**Independent Test**: the issue's timeline replayed against the engine on a fake clock: the
Internet and the gateway fail at +0 and +7, twenty checks fail between +1 and +30, all recover
by +60. Before: 22 openings notified. After: 2.

**Acceptance Scenarios**:

1. **Given** the path hosts named, **When** a blip fails the path and many server-side probes,
   **Then** at most the path hosts' incidents are announced (one opening and one resolution
   each), and no other incident is opened for a probe that failed while the path was down.
2. **Given** the same blip, **When** the incidents are read, **Then** each failing probe is
   listed as impacted by the path host's incident, with the times it failed and recovered.
3. **Given** a probe that fails before the path host's own check has failed (the first checks
   of the issue, 7 seconds ahead of the gateway), **When** the path host then fails, **Then**
   the probe joins its incident; it was never announced on its own.
4. **Given** the path host is failing but not yet confirmed, **When** a probe fails, **Then**
   the probe waits for the host's verdict instead of opening an incident.

---

### User Story 2 - A real failure still alerts, and the network's return is trusted (Priority: P1)

With the network fine, a single service failing is announced as before, a few seconds after its
confirmation time. When the network returns, a probe that is still failing opens its own
incident and notifies like any other.

**Why this priority**: the issue's last criterion; a guard that hides real failures is worse
than the storm.

**Independent Test**: engine tests: a lone failure with the path fine; a probe that never
recovers after the path does.

**Acceptance Scenarios**:

1. **Given** the path hosts named and healthy, **When** one service fails, **Then** its incident
   is announced as soon as each path host has reported once after the failure (Epiak runs their
   checks at once when a probe starts to fail), and never later than 30 seconds after the failure
   began.
2. **Given** a check whose confirmation time is longer than 30 seconds, **When** it fails with
   the path healthy, **Then** it is announced at its confirmation time, as before.
3. **Given** a blip that has ended, **When** a probe is still failing a minute after the path
   host last failed, **Then** it opens an incident of its own and notifies.
4. **Given** a probe that fails within a minute after the path returned and passes again within
   that minute, **When** the incidents are read, **Then** it left none (the network's, not its).

---

### User Story 3 - Set it where the settings are (Priority: P1)

The administrator finds "Epiak's path to the network" in Settings → Server → Alerts, with a hint
that says what it is for. It is saved, refused and audited like every other server setting, and
it travels in the configuration export and import.

**Why this priority**: Principle III: a setting that only an API call can change is not done.

**Independent Test**: set it on the screen, reload, see it kept; export, see it in the file;
import another value, see it applied.

**Acceptance Scenarios**:

1. **Given** the Server screen, **When** it opens, **Then** the field is in the Alerts group,
   empty by default, with an example and a hint, in English and Brazilian Portuguese.
2. **Given** a value that is not a list of up to eight distinct host names, **When** it is
   saved, **Then** it is refused naming what is allowed, and nothing changes.
3. **Given** a configuration export, **When** the hosts are set, **Then** the file carries them;
   importing a file with them sets them, and a file without the key leaves them unchanged.

### Edge Cases

- **A named host that does not exist** is ignored (it may be added later, or imported after the
  settings). Nothing breaks.
- **The path hosts' own checks** are not held by the path (a check of the gateway is the
  gateway's), nor is a host the gateway depends on (a switch upstream of it): they are nearer to
  Epiak than the path.
- **What the server does not probe** (an agent's report, thresholds, collection targets, the
  Proxmox and Coolify readers) is not held: its failure does not come from Epiak's path.
- **Nothing named** (the default) changes nothing: not one notification differs from before.
- **A probe that fails during a blip and recovers after the path host closed** leaves no
  incident: the history holds what was announced or held under an incident; the check's own
  series and state keep the failure.
- **A restart during a blip**: the engine has heard from no path host yet, so a failing probe
  waits up to 30 seconds for one, then proceeds as without it.
- **A slow Telegram**: one send that hangs (the network is down) no longer holds the channel
  for over a minute (FR-007).

## Requirements *(mandatory)*

### Functional Requirements

- **FR-001**: The server settings MUST have a list of host names, "Epiak's path to the
  network" (`vantage_hosts`), empty by default. Every object decided by a probe Epiak runs from
  the server (ping, TCP, DNS, HTTP and TLS checks, their host checks, and a TLS check's expiry
  notice) MUST depend on each of those hosts, in addition to its declared dependencies, except
  the hosts themselves, what already depends on one, and what one depends on.
- **FR-002**: While a path host has an open incident, the failures of what depends on it through
  FR-001 MUST be recorded as impacted by it, as declared dependencies are, and MUST NOT notify.
  Their incidents, timelines and recoveries stay in the history.
- **FR-003**: A probe's failure MUST NOT open an incident of its own until each path host has
  reported after the failure began, for at most 30 seconds counted from the failure's start; a
  probe whose confirmation time is longer than that does not wait.
- **FR-004**: When a probe of another host begins to fail, the scheduler MUST run the host
  checks of the path hosts at once, so FR-003 is met within the probe's own timeout and not at
  the next scheduled run.
- **FR-005**: A probe's failure MUST NOT open an incident of its own within one minute after a
  path host last failed; if it is still failing then, it opens one and notifies as usual.
- **FR-006**: The setting MUST be readable and writable through the settings API (up to eight
  distinct host names; anything else refused naming what is allowed), editable on the Server
  settings screen in both languages, audited, and carried by the configuration export and import.
- **FR-007**: A send to Telegram (any call of the Bot API except the long poll) MUST give up
  after 15 seconds, not after the HTTP client's 70 seconds, so a hung send does not hold its
  channel's queue.
- **FR-008**: The incidents guide (English and Brazilian Portuguese) MUST explain the setting,
  what it holds, how long a failure waits, and what it does not cover.

### Key Entities

- **Server settings**: gain `vantage_hosts`, a list of host names.
- **Node (engine)**: gains `Probe` (decided from the server) and `Vantage` (the path hosts it
  was made to depend on); the engine reads them, the inventory sets them.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: On the issue's timeline, notifications enqueued fall from 44 (22 openings and 22
  resolutions) to 4 (2 openings and 2 resolutions); openings from 22 to 2, within the issue's
  "1 to 2 alerts".
- **SC-002**: A single service failing with the path healthy is announced no later than 30
  seconds after it began to fail, and at the moment the path hosts report when the scheduler
  triggered them (a few seconds).
- **SC-003**: With `vantage_hosts` empty, the engine's behavior is the same as before this
  spec: every existing test passes unchanged.
- **SC-004**: The setting appears on the Server screen and in the configuration file; the check
  that every API write has a screen keeps passing.

## Assumptions

Made without the maintainer, who was away. Each can be changed by editing this section and the
constants it names.

- **An explicit setting, not a burst guard.** The issue offers three approaches. The path hosts
  (the issue's approach 1, made implicit so that no check needs editing) meet every criterion
  and keep Epiak's dependency model the only mechanism. A burst guard (approach 2: many probes
  failing in a short window become one grouped incident) needs a threshold, a new kind of
  incident without a root object, new message templates in two languages, and can hide a real
  failure of several services at once. A per-channel rate limit (approach 3) would hide
  alerts instead of explaining them. Installations that never set the path get today's behavior;
  the backlog records the burst guard and a detected default gateway as follow-ups.
- **No default path.** Epiak does not guess which host is the gateway: the guess needs the
  server's route table, which differs by platform and container, and a wrong guess would hold
  real failures. The setting is empty until an administrator names the hosts.
- **The two waits are constants**: 30 seconds for the path to report after a failure begins
  (`incident.VantageWait`) and 60 seconds of quiet after the path last failed
  (`incident.VantageQuiet`, the same minute as the default confirmation time). Not settings: two
  more numbers for the administrator to tune, with no case yet that needs it.
- **"At once" for a lone failure means "after the path answers".** The issue asks that a service
  failing alone alert at once. The price of never announcing a probe before the network has been
  checked is the time it takes to check: with the scheduler's trigger (FR-004) that is the ping
  timeout, a few seconds; with the default confirmation time of 60 seconds it is nothing.
- **A failure within a minute after the path returned is the network's.** If it does not clear in
  that minute it is announced a minute late at most. The issue's timeline has checks failing up
  to 30 seconds into a 20-second blip, so a quiet time shorter than that would let the last of
  them through.
- **Failures held while no path incident is open leave no incident.** If the path host's
  incident is already closed (or never opened: its own confirmation time is longer than the
  blip) and the probe recovers within the quiet minute, nothing is recorded but the check's own
  series. Path hosts should confirm quickly (the guide says so); otherwise a probe that
  outlasts them, with the host unconfirmed, is released as the declared dependencies are
  today.
- **Only server-side probes.** Agent reports, thresholds and collection targets already depend
  on their host, which they reach through the agent's own connection. The Proxmox and Coolify
  readers also go through the network; they confirm after a minute and are one incident per
  cluster, so they are left out and listed in the backlog.
- **A named host's own checks are exempt**, as are hosts upstream of the path in the declared
  graph: the path cannot hold itself, and a declared dependency wins over the implicit one.
- **Telegram: a 15-second bound per call**, the value `Test` already used. The incident #201
  message, "context deadline exceeded", is the HTTP client's 70-second timeout, set for the
  long poll, applying to every send. The queue sends one delivery at a time per channel and
  retries after 5 s, 15 s, one minute (unchanged). With a quarter of the alerts, a burst is not
  a concern, and no rate limit is added.
- Out of scope: the burst guard, a per-channel rate limit, a detected default gateway, hosts
  that are the path of a remote site (a path per site), and the readers.
