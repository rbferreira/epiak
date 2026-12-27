# Spec 119: a power cut is one thing on the screen

The maintainer, 2026-12-26, after a power cut: "Opening Epiak now, there is NO information about it.
To make it worse, several alerts that host X was not shut down properly. Epiak should know that all
the hosts went down. Why did it mark only these?"

What happened, read from production: the power went at 17:38 and Epiak came back at 17:48. It said so
in three messages (spec 101) and kept nothing: the settling's line leaves the screen after ten minutes,
and spec 101's FR-012 (a timeline line for the stop) was never built. What stayed was **seven critical
incidents** for one cause, only for the machines with a kernel of their own. The containers that went
down with their nodes were not named anywhere, because an agent in a container cannot tell a clean
shutdown. One desktop turned on at 18:07, after the settling, and alerted by itself.

**The rule:** machines that lose power together are one outage, kept, and shown as one card in place
of an incident for each.

Builds on spec 101 (settling), spec 087 (what an agent says of the last shutdown) and spec 111 (Epiak's
own absences). Replaces spec 101's FR-009 and closes its FR-012 for a power cut. No new ADR.

## 1. What is an outage

- **FR-001** An outage is recorded when, after a start that settles, **two or more machines apart from
  each other** restarted without a clean shutdown while Epiak was away. A guest counts as the machine
  it runs on: a hypervisor that crashes with ten guests is one machine, and no outage. (Before, one
  machine and Epiak's own unclean stop were enough to blame the power.) A guest that was killed on a
  machine that did not itself restart uncleanly says nothing of the power, and does not count.
  Power that comes back for a few minutes and goes again is one outage, from the first stop.
- **FR-002** It is called a **possible power cut**, never a certain one: Epiak sees machines stop
  together, not the mains.
- **FR-003** Its hosts are those that reported in the five minutes before Epiak was last alive and
  whose machine, by its own word (agent) or by its cluster (Proxmox), started after that. A container
  is there by its boot, though nobody can say whether its shutdown was clean. A host that reports and
  did not restart (a laptop on its battery) is not in it.
- **FR-004** A host that reported before and does not report after the settling is in the outage as
  **not back**, or as **off** when Epiak expects it off (On demand, or a guest that does not start at
  boot). When it returns, at any time in the next 30 days, the outage says when.
- **FR-005** It is kept with its hosts across restarts of Epiak. A host that is renamed keeps its
  place; one that is removed leaves it.

## 2. No incident for each machine

- **FR-006** While Epiak settles, "restarted without a clean shutdown" is held like any other failure.
  If the restart belongs to an outage it opens nothing, then or later. Otherwise it opens at the end
  as an informative record without a message, as before.
- **FR-007** The same for a host of the outage that returns after the settling: no incident, no
  message. It is marked as back on the card.
- **FR-008** A machine of the outage that restarts **again**, more than ten minutes after Epiak came
  back, is not covered: that is an incident, as on any day.
- **FR-009** What did not come back opens its own incident at the end of the settling, as before.

## 3. The card

- **FR-010** The Overview and the lists of the Incidents screen show the outage at the top, where the
  settling's line is, for 24 hours. The Incidents timeline shows it among its cards, at the time it
  began, for as long as it is kept. One screen never shows it twice, and the Overview's 24 hours do not
  say that nothing happened under it.
- **FR-011** The words:

  > **17:38 · Possible power cut**
  > 22 hosts went down and came back. 1 is not back yet: nas2.
  > Epiak was away from 17:38 to 17:48. *Show*

  > **17:38 · Possível queda de energia**
  > 22 hosts caíram e voltaram. 1 ainda não voltou: nas2.
  > O Epiak ficou fora das 17:38 às 17:48. *Mostrar*

  Hosts expected off are said apart, without counting as not back ("1 continua desligado, sem alerta:
  lab1."). While Epiak settles: "23 hosts caíram, 9 já voltaram."
- **FR-012** *Show* lists each machine with the time it returned and, under it, the hosts that run on
  it. Every name is a link to its host.
- **FR-013** The card's mark is the diamond in the critical colour (DESIGN.md, Timeline). It has no
  button to take it: what needs someone is the incident of what did not come back.

## 4. The message

- **FR-014** The summary of spec 101 says the outage in the card's words and names the machines:

  > Possível queda de energia às 17:38. 22 hosts caíram e voltaram, em 4 máquinas: pve1, pve2, pve3 e
  > nas1. 1 coisa não voltou:
  > • O host nas2 está fora do ar.

  Without an outage, the unclean restarts are named as before, with no guess about their cause.
- **FR-015** The webhook of `settled` gains `outage` (`started_at`, `hosts_back`, `machines`), null
  without one. `unclean_hosts` keeps naming every machine that said so.

## 5. For programs and assistants

- **FR-016** `GET /outages?since=&until=` (read) lists the outages, newest first, with their hosts.
  The MCP tool `list_outages` gives the same: the assistant no longer finds an incident per machine,
  so it must find this.

## Out of scope

- Machines that fall together while Epiak stays up (Epiak on a UPS): each opens its incident, as now.
- An absence of Epiak alone, or with one machine: the Availability screen has it.
- Outages from before this version.

## Acceptance

1. The case of 2026-12-26 with invented names: three nodes, a VM and containers on them, two machines
   of their own, a desktop that returns at minute 29, one machine that never does, a laptop that
   stayed on. One outage; no incident for a restart; one incident, the machine that did not return;
   no message at minute 29; the laptop is not in the outage; the containers are, under their nodes.
2. One node crashes with Epiak and its guests: no outage; the node's record opens, silently, and the
   summary names it without mentioning the power.
3. A machine of the outage that restarts again an hour later opens its incident.
4. Epiak restarted for a release 20 minutes after the outage: the outage is still there and nothing
   opens for its restarts.
5. A host off on purpose is said apart and is not "not back".
6. The Overview and both shapes of Incidents show the card once each, in both languages.

## Implementation notes

- `internal/outage` keeps the record (tables `outages` and `outage_hosts`) and works it out from the
  stored series, every 15 s in the first hour and every 5 min while something is not back:
  `node_boot_time_seconds`, its Windows equal, `pve_uptime_seconds`, `epiak_last_shutdown_clean`, and
  the guest's node from `pve_guest_info`. Only samples taken after Epiak came back count as "now".
- The engine asks one question, whether an outage covers a host's restart, and holds the answer in
  memory: no query runs with the engine locked.
- shortcut: a VM whose hypervisor Epiak does not read counts as a machine of its own.
- A host without an agent and outside a cluster is not in the outage: nothing says it restarted. When
  it does not come back it has its incident.
