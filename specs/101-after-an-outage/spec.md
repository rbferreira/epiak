# Spec 101: after an outage, Epiak says it once

Issue #330. The maintainer, a homelab operator, after a power cut: "Power went, everything switched
off, the machines came back, Epiak started and fired dozens of alerts! Is that right? If it is, it
should not be."

It is what the code does, and it should not be. In his case Epiak was away for 6 minutes and sent
**39 messages in 8 minutes**; one of them was about something that needed him (a machine that did not come back). The rest: one fact said twelve
times (six machines restarted without a clean shutdown, each with its probable-cause message), services
that failed for a few seconds or minutes while still starting, a "restart loop" that was the boot, and
probable-cause messages for incidents already closed.

**The rule:** when Epiak comes back from being away, it waits for things to come up, says after five
minutes what is still out, and after ten what did not come back. Three messages, not 39.

Builds on spec 099 (plain messages, occurrences as informative records) and on the engine's existing
wait after a node's incident (`ReleaseS`). No new ADR: ADR-0005 already names the unclean stop; this
spec is how Epiak behaves after it. No schema change is expected; say so in the plan if one is needed.

## 1. The settling time

Epiak **settles** after a start when it was away in a way that takes other things down with it:

- its previous stop was not clean (a crash, a power cut), or
- it was away for 2 minutes or more (the machine under it was rebooted), or
- the machine it runs on restarted while it was away, however quickly (spec 116, FR-005).

A restart for a release (clean, a few seconds) does not settle: nothing changes for it.

Settling lasts **at most 10 minutes from the start**, and ends at 5 when nothing is held then
(FR-010). The times are fixed, not settings: long enough for a
hypervisor to start its guests and their services, short enough that a real loss is said within a
quarter of an hour of the power coming back.

While settling:

- **FR-001** No incident opens. A failure that would be confirmed is held instead, with its true
  start; this covers checks, hosts, agents, readers (Proxmox, Coolify, plugins), reader states such as
  "stopped after running", and limits.
- **FR-002** What was open before Epiak went away stays open and may recover as on any day; its
  closing is said as on any day.
- **FR-003** A held failure that passes before the settling ends is forgotten: no incident, no
  message, no timeline line. Its results are in the charts and in the availability as measured.
- **FR-004** Occurrences seen while settling (a machine that restarted without a clean shutdown, a
  kill for lack of memory) are still recorded as informative records, without a message of their own.
- **FR-005** The Overview and the Incidents screen say, in one line, that Epiak is settling and until
  when, and how many things are still out. No new screen.

When the settling ends:

- **FR-006** Every failure still held opens as an ordinary incident, with the start it really had.
  None of these openings sends its own message: they are in the summary (section 2). From then on each
  incident behaves as any other (reminders, recovery, closing).
- **FR-007** If Epiak is stopped again while settling, the next start decides again from the rules
  above; nothing held is kept across the stop.

## 2. Three messages at most

The maintainer on the first draft (two messages, ten silent minutes): "10 min is too long in silence,
there should be a partial one. Epiak was restarted… as it is today; after 5 min something like 'some
hosts are still out, waiting 5 minutes for them to come back' (maybe with a summary of what is still
out). After 10 min the real alerts."

**At the start.** The message that exists today (`started`, `restarted`) gains the wait:

> ⚡ Epiak came back at 16:06 after 6 min away, without a clean shutdown. It waits up to 10 min for
> everything to come up before opening alerts.

> ⚡ O Epiak voltou às 16:06 depois de 6 min parado, sem ter sido desligado direito. O Epiak espera até
> 10 min para tudo subir antes de abrir alertas.

A start that does not settle keeps today's sentence.

**After 5 minutes, the partial.** What is still held, by its title, no incident yet:

> 5 min after Epiak came back, 4 things are still out:
> • The host nas2 does not answer the ping.
> • The check http of media1 is failing.
> • The Coolify container media is unhealthy.
> • The agent of web3 is not sending data.
> Epiak waits another 5 min before opening alerts.

> 5 min depois da volta do Epiak, 4 coisas ainda estão fora:
> • O host nas2 não responde ao ping.
> • A checagem http de media1 está falhando.
> • O contêiner media do Coolify não está saudável.
> • O agente de web3 não está enviando dados.
> O Epiak espera mais 5 min antes de abrir alertas.

**After 10 minutes, the summary**, with the incidents that open now:

> After the stop at 15:59: 6 machines restarted without a clean shutdown (pve1, pve2, pve3, web1,
> git1, nas1), which points to a power cut. 1 thing did not come back:
> • The host nas2 does not answer the ping.
> Everything else is back. Left off because they do not start at boot: lab1, notes.

> Depois da parada das 15:59: 6 hosts reiniciaram sem desligar direito (pve1, pve2, pve3, web1,
> git1, nas1), o que indica queda de energia. 1 coisa não voltou:
> • O host nas2 não responde ao ping.
> Todo o resto voltou. Ficaram desligados por não iniciarem no boot: lab1, notes.

- **FR-008** The lines of what is still out (partial) and of what did not come back (summary) are the
  titles the incidents have or would have, most severe first, at most 10, then "and N more". In the
  summary each incident's link follows the channel's habit.
- **FR-009** "which points to a power cut" is said only when two or more machines restarted without
  a clean shutdown, or one did and Epiak's own stop was not clean. One machine alone is named without
  the guess. No machine: the sentence is left out. *Replaced by spec 119: only two or more machines
  apart from each other are a possible power cut.*
- **FR-010** Nothing held at 5 minutes: the second message is the last one, with the unclean
  restarts and "everything came back" ("Depois da parada das 15:59, tudo voltou."), and the settling
  ends there. Nothing left at 10 minutes after a partial: the same closing message.
- **FR-011** The partial and the summary are new notification events (`settling`, `settled`), each
  with its own template and variables (`{stopped_at}`, `{unclean_hosts}`, `{still_out}`,
  `{not_back}`, the counts, `{left_off}`), a webhook payload with the same facts as lists, and a
  place in the channel filters beside `restarted`. Both languages; wording under
  `docs/design/MESSAGES.md`.
- **FR-012** The timeline keeps one line for the stop ("Epiak was away from 15:59 to 16:06") and the
  ordinary lines of the incidents that opened.

## 3. A guest that does not start at boot is not a problem after its node restarted

The maintainer, on the three things the first reading called real: "only one is true; the two guests
should not be there because they do not start at boot. Epiak should check that before the alert."

- **FR-013** A Proxmox guest found stopped after having run opens "stopped after running" today.
  When its node started **after** the guest was last seen running and the guest is not set to start
  at boot (`onboot`, which the reader already stores as `pve_onboot_status`), it stopped because the
  node did and stays off by its own configuration: no incident, at any time, settling or not. It
  reads as a guest that is off normally, like one never seen running. If its start-at-boot setting
  could not be read, today's rule applies.
- **FR-014** A guest that **is** set to start at boot and is still stopped at the end of the settling
  is a real loss and opens as today.
- **FR-015** The summary names the guests left off by FR-013 in one closing line, so that the
  operator who expected one of them knows why it is off. It is not an alert and is not counted in
  "did not come back".

## 4. What the burst showed that is wrong on any day

- **FR-016 The closing of an informative record sends no message.** The maintainer: "a notification
  should definitely not send an alert that it is leaving. We got that wrong." Something that only
  happened (a new image, a restart without a clean shutdown, a kill for lack of memory, a firewall
  change, a new port) is said once, when it happens; an hour later its record closes as noted, in
  the timeline and on its page, with no notification on any channel. (In v0.1.1 the six unclean
  restarts sent six "returned to normal" an hour after the power cut.)
- **FR-017 A probable-cause message is not sent for an incident that is already closed.** The cause
  is still kept on the incident. (Four of the messages were causes for incidents closed two to three
  minutes earlier.)
- **FR-018 No probable-cause message for the incidents of the summary** at their opening: the stop is
  the cause, and the summary says it. The cause can still be asked for on the incident's page.
- **FR-019 A container's exits in its host's first 10 minutes after a boot do not make a restart
  loop.** When power returns a container often falls a few times in the first minute because what it
  depends on (a database) is not up yet, then runs. `container_restart_loop` counted those four exits
  for half an hour while the container was up and stable. A loop that goes on after those 10 minutes
  opens as today.

## Out of scope

- Many machines going down while Epiak stays up (Epiak on a UPS): the dependency tree already folds
  guests under their node; grouping unrelated hosts that fall together is another spec.
- The severity of "restarted without a clean shutdown" on an ordinary day (it stays as it is).
- A setting for the 10 minutes.

## Acceptance

1. **The case of 2026-12-02 as a test.** An engine and notifier test replays it with invented names:
   Epiak away 379 s, unclean; six hosts report an unclean reboot; a reader fails once and passes;
   three checks are refused for 70 s and pass; a check answers 503 for 5 min 30 s and passes, and its
   Coolify container is unhealthy for 6 min; a container reports four exits in its first minute and
   runs; two guests without start at boot are stopped after running, their node restarted; a host
   never answers. Result: **three** messages (the start with the wait; the partial at 5 min with the
   host, the check and the container; the summary at 10 min with six machines, one line, two guests
   left off), **one** incident open, six informative records, no cause message, and no message an
   hour later when the six records close.
2. A clean restart of 10 s opens an incident for a check that fails 60 s after the start, as today.
3. A clean stop of 3 minutes settles.
4. An incident open before the stop that passes while settling closes and says so.
5. A failure held while settling that still fails at the end opens with its real start, and its
   reminder later is an ordinary reminder.
6. Nothing held at 5 minutes: two messages, the second says everything came back, and a check that
   starts failing at minute 7 opens after its own confirmation time.
7. A guest set to start at boot and still stopped at 10 minutes opens "stopped after running"; one
   not set to start at boot never does after its node restarted, also on an ordinary day (a node
   rebooted by hand while Epiak runs); one stopped by hand while its node keeps running opens as
   today.
8. A cause that arrives after its incident closed sends nothing, on any day.
9. A container that keeps exiting after its host's first 10 minutes opens a restart loop.
10. Both catalogs complete; the messages inventory (`specs/099-plain-messages/messages.md`) gains
    the new rows.

## Implementation notes

- No schema change. The settling lives in the engine's memory (`internal/incident/settle.go`); a held
  failure is a confirmed failure marked `settleHeld`, the same shape as a failure deferred by
  maintenance or held for an On-demand host. A stop while settling forgets it (FR-007).
- The start message keeps today's first line and duration and gains one sentence, `{settle_wait}`.
- The lines of the partial and of the summary are the incidents' own titles (FR-008), so they read
  as the code titles them today ("The host nas2 is down"), not as the examples above.
- The machines of the summary are listed in the order their records opened; a guest's record waits
  for its host to answer, so guests come after the machines they run on.
- FR-013 needs the node's uptime from the cluster read and the guest's start-at-boot setting; the
  last time a guest was seen running is kept in memory, and for a guest not seen running since the
  start it is bounded by when the previous run was last alive.
- FR-019: up to 40 minutes after a boot only the exits since minute 10 are counted; before minute 10,
  none (the threshold's expression in `internal/packages/defs/linux.yaml`).
- FR-012's timeline line "Epiak was away from 15:59 to 16:06" was not done here. Spec 119 shows it on
  the card of a possible power cut; an absence of Epiak alone is on the Availability screen.
