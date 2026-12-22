# Feature Specification: A restart is said once

**Feature Branch**: `quiet-return` (parts 1 and 2), `quiet-restart` (parts 3 and 4)

**Created**: 2026-12-21

**Status**: Draft

**Input**: Issues #470, #471, #472, #473. The maintainer, 2026-12-21, after restarting his three
Proxmox nodes for security updates: "recebi uma enxurrada de alertas... exatamente o que a gente
promete não fazer. Se eu rebootei o proxmox, não era pros hosts dependentes alertarem. Da mesma
forma os itens monitorados do host (tipo certificado) não deveriam alertar também."

**Builds on**: ADR-0005 (the incident engine), spec 002 (dependencies, FR-011 to FR-014), spec 003
(the agent), spec 019 (the network's own waits), spec 087 (what happened on a machine: restarts,
clean or not), spec 101 (after an outage Epiak says it once), `docs/design/MESSAGES.md`.

## The problem

Three restarts, about four minutes each, produced 19 incidents and 52 messages. The dependencies
were declared: every guest depends on its node. Four things failed, measured in production:

1. **In an orderly shutdown the leaves go first** (10 incidents). A node stops its guests for one
   or two minutes and only then stops answering, for about 40 seconds. The engine holds a dependent
   only while its parent is already failing, so each guest opened an incident while its node still
   answered. One level down the same happens: a guest's agent and services stop while the guest
   still answers ping. The server knew in time: the node's agent closed its connection 48 seconds
   before the first alert.
2. **When the parent answers again, the dependents are let go at once** (6 incidents). A failure that
   waited for an unconfirmed parent opened in the instant the parent passed: four incidents in one
   millisecond, closed 3 to 25 seconds later, because the guests were starting.
3. **Epiak restarted with its own node and did not notice** (1 incident). A clean stop of 85 seconds
   does not settle (spec 101), though the whole node had restarted.
4. **Two checks belong to one host and test another** (2 incidents): they test a name that lands on a
   different host than the one they are filed under.

## 1. What depends on something that came back gets time to come back (#470)

- **FR-001** When an object passes again after failing, whether its failure had opened an incident
  or not, every object that depends on it and is still failing without an incident of its own
  counts again from that moment, and its failure counts only after the **return time** (3 minutes)
  or its own confirmation time, whichever is longer. This replaces "its confirmation time again" in
  spec 002, FR-013, and covers a dependent that was waiting for the parent's outcome, one held by
  the parent's incident, and one whose own failure was not confirmed yet.
- **FR-002** Each level counts from the return of what it depends on: a guest from its node, a
  service from its guest.
- **FR-003** A dependent does not open while something it depends on is failing and undecided
  (not confirmed, or confirmed and itself waiting): it never announces itself ahead of the parent
  that then lists it.
- **FR-004** The network's return keeps its own times (spec 019): a probe released because Epiak's
  path to it came back has nothing to start, and counts as before.
- The return time is fixed, not a setting.

## 2. Epiak settles when its own machine restarted (#471)

- **FR-005** A start settles (spec 101) also when the machine Epiak runs on started after Epiak's
  previous run ended, however short the time away and however clean the stop. A restart of the
  service on the same boot, as a release does, does not. Where the machine's start cannot be read,
  nothing changes.

## 3. A machine that says it is shutting down (#472)

### The agent

- **FR-010** When the agent is told to stop **and its system is shutting down**, it says so to the
  server before it exits: one last heartbeat carrying `leaving` with the kind (`reboot`,
  `poweroff`, `halt`, `kexec`, or `unknown`). It knows from the service manager: systemd's state
  `stopping` and the job that is queued; OpenRC's runlevel `shutdown` (kind `unknown`). Without
  either it says nothing.
- **FR-011** It waits at most 2 seconds for the server's answer and never holds the shutdown longer.
  A stop of the service alone (an update, a restart of the unit) says nothing. In a container it
  speaks for the container's own system, so a guest stopped by its node says it too. The unit Epiak
  installs is ordered so that the network and the service manager's bus are still there when the
  agent is stopped.
- **FR-012** An older server ignores the field; an older agent never sends it. Nothing else of the
  protocol changes. A notice that never arrives (a hard stop, a lost packet, a manager Epiak does
  not know) changes nothing: the day goes as before this spec.

### The window

- **FR-013** The server records the notice as something that happened on the host (`shutdown`, with
  its kind; spec 087) and opens a **restart window** for it: 10 minutes at most for `reboot` and
  `kexec`, 3 minutes at most for `poweroff`, `halt` and `unknown`, where nothing says the machine
  comes back (a guest stopped by its restarting node is covered by the node's window).
- **FR-014** While the window is open nothing opens for the host, for what belongs to it (its
  agent, checks, limits, targets, what a reader says of it) or for what depends on it, directly or
  through others. A failure that would be confirmed is held with its true start; one that passes
  before the window ends is forgotten, as in spec 101. Only failures that began after the notice,
  or within 30 seconds before it, are held: what was failing earlier is not explained by the
  shutdown. What was open before stays as it is. Informative records (spec 099) are recorded as on
  any day.
- **FR-015** The window ends when the host is back: its agent connects again or sends a heartbeat,
  10 seconds or more after the notice, or the host's own check passes again after failing inside
  the window for more than 10 seconds (a host that is back with a dead agent is not "restarting";
  one answer lost while the machine stops its services is not a return). From that moment, and for
  the return time, FR-001 applies to everything the window covered, whether it was already failing
  or begins to fail: each thing has its return time, level by level.
- **FR-015a** A window under another's (a guest stopped by its restarting node says so too, and its
  own window is the shorter) does not end by time while the other is open: it has the return time
  from the other's return, so the guest is named in the message when its agent is back, and is an
  incident when it is not. When the other ends by time, it ends with it. It costs the guest's
  budget no more than its own time (#479).
- **FR-016** A window that reaches its time ends: what is held is confirmed, parents first, and
  opens as on any day with the start it really had, the dependents listed in the host's incident.
  The probable cause says the host was shut down by a command on itself, and when.
- **FR-017** One host gets at most 30 minutes of window in any 24 hours. A notice past that is
  recorded and holds nothing: an agent cannot keep its host, and what depends on it, quiet. No
  window is silent: each is on the host's timeline, and ends in the message of FR-018 or in an
  incident.
- **FR-018a** A window open when Epiak itself stops is not kept. When Epiak's machine restarted,
  its start settles (FR-005); otherwise what the window held is judged as on any day.

### What is said

- **FR-018** One message says a restart, after it: who restarted, from when to when, and which
  machines restarted with it. "pve1 restarted: away from 10:21 to 10:25. With it: web1, db1 and 3
  more." Only windows that ended by a return are in it, each machine under the one it depends on;
  machines of unrelated roots get messages of their own. It is sent 30 seconds after the last
  return among them, without waiting for windows still open longer than the return time. A machine
  turned off and on again is said the same way. The message makes no promise: what does not come
  back becomes an incident and is said then. While Epiak settles (spec 101) there is no such
  message: the restart is part of the outage the summary closes.
- **FR-019** It goes to the channels an incident of that host would reach. It has no buttons and
  opens no incident.
- **FR-020** While a window is open, the screens say **Restarting** (or **Shut down by command**,
  by kind) for the host and for what the window covers and is failing, in place of "down", with
  since when and until when Epiak waits; the overview says it in one line, where the settling says
  its own. The host's timeline shows the shutdown and the return. Each row of the overview that
  is restarting carries `restart_kind` (the window's kind), so no screen needs a second request to
  say which of the two it is.
- **FR-021** The time away counts as time away: availability and SLA do not change. A maintenance
  window is still how a planned restart is excused.
- **FR-022** Every sentence in `en` and `pt-BR`; the guide (`incidents.md`, `agent.md`) says it.

## 4. Where a check lands (#473)

- **FR-030** For a check probed from the server (http, tcp, tls) that is not its host's own check,
  Epiak keeps the address its runs connect to. When three runs in a row that connected reached the
  same single address, and that address belongs to exactly one other host (its configured
  address, or one a reader or its agent reports for it; never a loopback, link-local or bridge
  address, never one two hosts claim), the check **depends on that host too**: an automatic
  dependency, shown as Epiak's. It is kept while the check fails, and across a restart of Epiak,
  and dropped only when three connected runs in a row say otherwise. A dependency that would make a cycle is not added. The
  check's own host stays its parent. A Proxmox VE cluster's or a Coolify instance's reader depends,
  by the same rule, on the host whose configured address is the IP its URL names, so that host's
  restart window covers the reader too.
- **FR-031** The check's page says where it lands ("This check tests an address of web2"), with a
  link to that host. Nothing moves by itself, and nothing is offered to move.

## Not in this spec

A node without an agent (a reader could see its guests stopping; later). A shutdown that hangs
with the host still answering: when its window ends, what is held opens as on any day. A machine
whose start takes longer than its window (a server with a long power-on test): it alerts at the
window's end, and a maintenance window excuses it. Extending the return time while the returned
system says it is still starting. A setting for the return time or for the restart message.
Excusing a restart from availability. Windows asked by a person (that is a maintenance window,
spec 032).

## Success criteria

- **SC-001** The timeline of 21 December 2026, replayed (three nodes restarting in turn, their
  guests' agents and checks as production recorded them): no incident opens. Messages: one per
  restarted node Epiak watched from outside, and for its own node the summary of spec 101.
- **SC-002** A guest that does not start after its node is back opens one incident 3 minutes after
  the node's return, listing its services; a node that never comes back opens one incident 10
  minutes after its notice, listing its guests.
- **SC-003** Stopping only the agent's service, or updating the agent, opens no window; the
  agent's silence is an incident after its minute, as today.
- **SC-004** On the disposable VM: `reboot` inside it produces the notice, the window, no incident
  and one message; `systemctl restart epiak-agent` produces none of them.
