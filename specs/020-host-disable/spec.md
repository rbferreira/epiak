# Feature Specification: Disable a Host

**Feature Branch**: `020-host-disable`

**Created**: 2026-11-13

**Status**: Draft

**Input**: The maintainer, 2026-11-13: "Besides maintenance, we need a button to disable the host,
for machines that start on demand. Today if I delete an on-demand machine in Epiak, the Proxmox
reader recreates it and it alerts again. I just found out a host can be disabled by selecting it in
the list and choosing a bulk change, but there is no Disable button on the host itself."

**Decisions this spec builds on**: spec 002 (incidents, maintenance), spec 005 (Proxmox VE reader,
`proxmox_ran`), spec 012 (Coolify reader), spec 017 (bulk disable, which this changes), spec 006
(every setting has a screen), ADR-0014 / `docs/design/DESIGN.md` (look). No new ADR: one flag on
the host and one more state, no new decision about architecture.

## The problem

1. A host has no switch of its own. Spec 017's bulk "Disable" only switches the host's checks off,
   so the host still alerts through its agent, its thresholds and what a reader says of it, and
   the only place to find the action is a menu on the Hosts list.
2. The way people retire a machine that is only up sometimes (an on-demand guest) is to delete it.
   A host a reader created comes back at the next read, with a new ping check, and alerts again.
3. Even a guest disabled by bulk that ran once and is stopped now opens an incident
   (`proxmox_ran`: a guest that ran and stopped is a shutdown by mistake that must be heard). For a
   machine that starts on demand every stop is normal.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Disable and enable a host from its page (Priority: P1)

An administrator opens a host and chooses **Disable** in its header. From then on the host is
marked "disabled" everywhere and nothing about it alerts. **Enable** in the same place undoes it.

**Acceptance Scenarios**:

1. **Given** a host with checks, an agent, thresholds and an open incident, **When** it is
   disabled, **Then** its checks stop running, nothing on it opens an incident (checks, a
   threshold on its metrics, its agent not reporting, a reader's state of its guest or resource),
   and its open incidents close with a timeline line "host disabled" naming who did it.
2. **Given** a disabled host, **Then** its history (charts, past incidents) stays, it stays in the
   inventory and the Hosts list, marked "disabled" on the overview, the list and its own page, and
   it is counted as neither up nor down: the Hosts counters have a separate "Disabled" figure.
3. **Given** a disabled host, **When** it is enabled, **Then** monitoring resumes as for any host,
   starting from "unknown" until the next result.
4. Only whoever may edit hosts (administrators) sees and may use the action; the same permission
   as `PATCH /hosts/{name}`.

### User Story 2 - A disabled host stays disabled when a reader reads it (Priority: P1)

An on-demand guest is disabled. The Proxmox or Coolify reader keeps reading its guest: it may
update the host's address and parent, but never enables it and never creates a second host for it.

**Acceptance Scenarios**:

1. **Given** a disabled host the Proxmox reader created, **When** the cluster is read again
   (running or stopped), **Then** it is still disabled, there is still one host, and no incident.
2. **Given** a host linked to a reader, **When** the person asks to delete it, **Then** the
   confirmation says the reader will create it again at the next read and offers **Disable**
   instead (a button in the dialog); deleting is still possible.
3. **Given** the guest leaves the cluster for good, **Then** the host leaves with it as before
   (a disabled host is not a reason to keep a machine that no longer exists).

### User Story 3 - A machine that is off on purpose (Priority: P2)

A second switch on the host page, **Stopped is normal**, for a host a reader reads: while its guest
is stopped nothing alerts (its ping, its checks, the reader's own "stopped" state), and the host is
shown in maintenance. While it runs, everything is monitored as usual, so a service that fails on a
running on-demand machine is heard.

**Acceptance Scenarios**:

1. **Given** the option set on a guest that ran and stops, **Then** no incident opens for the
   guest, nor for its ping or its checks while it is stopped, and none is left from before.
2. **Given** the same guest running with a failing service check, **Then** the incident opens as
   for any host.

### User Story 4 - Bulk and single agree (Priority: P1)

The selection bar's Disable and Enable on hosts set the same flag as the page, with the same
effects and the same audit entry; its confirmation says what that means.

### User Story 5 - Everything is in the file, the API and the guide (Priority: P2)

The flags are in the configuration export and import, in `GET`/`PATCH /hosts/{name}`, in the audit
log, and in the guide (English and Brazilian Portuguese).

## Requirements *(mandatory)*

- **FR-001**: A host has two flags, `disabled` and `stopped_normal`, both false by default, in
  `GET /hosts`, `GET /hosts/{name}` and set by `PATCH /hosts/{name}` (optional booleans, same
  `If-Match` version and permission as the other fields). The audit entry is `host.update` with
  the field names, as for any change; a change of `disabled` also says `disabled: true|false`.
- **FR-002**: A disabled host's state is `disabled`. Its checks, its agent's "not reporting"
  object, the targets attached to it and every threshold series of its metrics belong to it: they
  are not monitored (no result changes any state, nothing opens) and the scheduler does not run
  its checks. Its own object stays in the graph, so what depends on it keeps its parents.
- **FR-003**: Disabling closes every open incident rooted at the host or at an object that belongs
  to it, with resolution `disabled`; the timeline's closing line names who disabled it. Whatever
  the incident held is released as for any resolution. Enabling clears the state: objects start
  `unknown`.
- **FR-004**: The overview and `GET /overview` count `disabled` apart from `up`, `down`,
  `impacted`, `maintenance` and `unknown`. A disabled host is listed, marked, last in the order,
  and its problems are not counted. The Hosts counters add "Disabled".
- **FR-005**: `POST /bulk` with `disable` or `enable` on a host sets the flag instead of switching
  its checks; the checks keep the state they had. The preview lists the open incidents that close;
  a host already in the requested state is `unchanged`. A check selected with its own host is
  still `with_host`.
- **FR-006**: The Proxmox VE and Coolify syncs never change `disabled` or `stopped_normal`, never
  create a second host for a linked member, and may still update address and parent. Their
  stopped or exited reports about a disabled host are ignored.
- **FR-007**: With `stopped_normal` and the guest not running, the reader's stopped report is not
  a failure, and failures of the host's own check and of what depends on it are not counted while
  the guest stays stopped; the host shows as `maintenance`. With the guest running nothing changes.
  A Coolify resource exited is not a failure for such a host.
- **FR-008**: The host page's header has **Disable**/**Enable** and, for a host a reader reads,
  the **Stopped is normal** toggle with a one-line explanation. Removing a host a reader reads
  says in its confirmation that the reader will create it again and offers Disable. English and
  Brazilian Portuguese for every text.
- **FR-009**: `configio` exports `disabled: true` and `stopped_normal: true` under the host, and an
  import applies them; absent means false.
- **FR-010**: Guide in both languages; backlog marked.

## Decision: is "on demand" a mode on top of Disabled? (yes, `stopped_normal`)

`proxmox_ran` exists to hear a shutdown by mistake: a guest seen running that stops opens an
incident, while a guest that was already stopped when the reader met it (and does not start at
boot) is in maintenance. An on-demand machine runs often, so after its first run every stop is
"by mistake" for the reader, and a host created while running has a ping that fails each time it
stops. Disabled does not fit: while the machine runs the person wants it monitored. The cleanest
answer is not a schedule or a count but a statement of intent on the host: "stopped is normal".
It reuses the reader's own knowledge of whether the guest runs (the read that already exists), adds
no new loop, and leaves the running case untouched. A maintenance window does not do it because
the stops are not at known times.

## Assumptions

- A host does not store who disabled it: the audit log has it (actor, time). The incident's
  closing line carries the name of the person who made the request.
- The agent keeps sending metrics for a disabled host and they are stored, so charts and history
  stay; only monitoring stops. A host that should stop sending is retired by removing its agent.
- Local checks (defined in a file on the host, run by the agent) keep running on the agent, but
  their results change no state while the host is disabled.
- A reader's report that a guest left the cluster still removes a host it created even if
  disabled: the machine is gone. A disabled host the reader only adopted is just unlinked.
- `stopped_normal` is meaningful only for a host a Proxmox VE or Coolify reader reads and is
  offered only there; the API accepts it on any host (so a file imported before the reader link
  exists keeps it) and it does nothing without a reader.
- The mute from `stopped_normal` follows the read: a read older than half an hour no longer mutes
  (the reader's own rule for stopped guests), so a cluster that stops answering lets it go. A
  guest that stops is covered from the next read (the reader's interval), so a ping that fails
  sooner than that can still open an incident, which that read then closes.
- Coolify: only a resource exited counts as "stopped" (not a server that is unreachable).
- A host depending on a disabled host is not disabled; the disabled host never fails, so nothing
  is held or impacted by it.
- Migration number 0015 was assigned to this spec; the columns are `hosts.disabled` and
  `hosts.stopped_normal`.

## Revision 2026-11-14

The maintainer kept the idea and rejected its wording (issue #170): the switch is now called
**On demand** (pt-BR **Sob demanda**), and its explanation is one short line ("Stopped: no alerts.
Running: monitored."), so it no longer stretches the host card. The field stays `stopped_normal`.
