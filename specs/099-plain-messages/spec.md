# Spec 099: messages a newcomer understands

The maintainer, running Epiak in production (2026-12-01): "The messages are VERY bad, totally
counter-intuitive. Anyone arriving at Epiak now does not understand half of the messages. If I, who
have experience and built the system, have difficulty, imagine someone who does not know it."
Three reports, each checked in the production database: #321, #322, #323.

**Builds on**: spec 002 (incidents, resolutions, notification templates), spec 020 (On demand,
`hosts.stopped_normal`), spec 032 (nothing opens in maintenance), spec 081 (containers, the package
thresholds of containers), spec 087 (system signals, ports and firewall), spec 098 (the name a person
gives a Coolify container). No new ADR: no structural decision changes; one engine rule is fixed, two
resolution values are added, and words change.

## What was wrong, and why

- **#321: marking a host On demand closed its incident as "back to normal".** app-vm was down
  with an open incident; the maintainer switched On demand on. The next ping, now muted, read as a
  pass, and the engine closed the incident the way it closes any pass: `recovered`, "app-vm voltou
  ao normal". It had not come back: it was still off, and being off had just become normal for it.
  The close was right; its reason was wrong.
- **#322: On demand silenced the host's ping but not its agent.** build-vm was down, its agent's
  silence held under the host's incident (impacted). Marking it On demand closed the host's
  incident; closing an incident releases what it held, and a released object counts its
  confirmation again from that moment (spec 002, FR-013). The agent's silence is reported **once**,
  when it starts (`agentsrv.checkLiveness` reports changes only), so nothing passed through
  `Report`, the only place that applied the mute. One minute later (`ReleaseS` of an agent) the
  engine's `Tick` confirmed the old failure and opened `agent:build-vm`: `Tick` and `confirm` never
  asked whether the object was muted. The same hole held for every object whose failure is
  reported once (a check's failure re-reported every run was silenced; an agent, a container's
  engine or a series whose incident had just been released was not), and an incident already open on
  an object of the host when it was marked (or when it switched off) stayed open.
- **#323: "jc8wo4cwg4ks em docker1 · imagem nova voltou ao normal".** A container run
  by Coolify was redeployed with a new image; `linux_container_image_changed` (info) opened, and an
  hour later its window ended and it closed `recovered`. Three faults in one line: the container is
  called by Coolify's uuid, not by the name a person gave it (spec 098 already knows it); the
  threshold's short name is glued to the host with "·"; and a thing that **happened** is closed as if
  a **state** had returned to normal.
- Behind the three, the general fault: the words were written object by object, by whoever built
  each part, and read as internal notes. A title is a host name glued to a short code ("app-node3 ·
  swap"), a reason is a fragment ("4.2%, threshold < 5%"), a closing is one word ("recovered",
  "Resolvido · recuperado") whatever closed it, and the same idea has several names (impacted,
  affected; micro-outages, short failures; threshold, limit).

## Requirements

### A. On demand (#321, #322)

- **FR-001** A new resolution, `on_demand`: an incident closed because its object belongs to a host
  that is On demand and off. It closes:
  - every open incident rooted at the host or at an object that belongs to it (its agent, checks,
    threshold series, containers and their engine, ports, firewall: `Node.Host`, or an object that
    depends on the host), at the moment the host is marked On demand while off, or later at the
    first engine tick after it switches off;
  - the host's own incident when its next result is muted (#321), instead of `recovered`;
  - an open incident of an object of the host whose first result after a server restart passes (an
    agent reads as not silent for its first minute): the engine waits for the host's state before
    deciding, closing it `on_demand` while the host is off and `recovered` once it answers (in
    production the agent's incident of #322 closed `recovered` 3 seconds after an upgrade restart).
  The closing line of the incident's timeline names who marked the host when the closing follows the
  marking (within 10 minutes), as `disabled` does (spec 020).
- **FR-002** No incident opens for an object of an On-demand host that is off, by any path: a failure
  reported once and confirmed later by the engine's tick, a failure released by a closing parent
  incident, a failure that was waiting for its parent (#322). Such a failure is **held**, not
  dropped: when the host is on again (its result passes, or a reader sees it running), the held
  failure starts its confirmation again from that moment (its `ReleaseS`, else its `ConfirmS`), so a
  machine that boots while its agent reconnects opens nothing, and an agent still silent a minute
  after the machine runs does open.
- **FR-003** "Running is monitored" stays: an On-demand host whose result passes, or that a reader
  has just seen running, is monitored like any host (unchanged rule of spec 020, #259).
- **FR-004** An object of an On-demand host that is off shows as `maintenance` on the overview, as the
  host does (its agent no longer shows "down").
- **FR-005** `on_demand` is not counted for escalation (spec 042), like `disabled`.
- **FR-006** The words: the closing, everywhere it is read, says what was done, by whom when known,
  and the consequence (see `messages.md`, rows A1–A6): the overview's and the Incidents timeline,
  the incident page's "What happened", the hosts list (an On-demand host that is off reads "On
  demand: off, no alerts" instead of "Silenced"), and the resolved notification of every channel
  ("Closed because the host was set to On demand: being off is normal for it now."). Un-marking
  changes nothing by itself; the host's switch hint says what each position does.

### B. Things that happen are not states (#323)

- **FR-007** A package threshold may be declared an **occurrence** (`occurrence: true` in its
  package): it describes something that happened, kept open for a window, not a condition that ends.
  Enumerated from the packages and the code (spec 087's windows):

  | Threshold | What happened | Window |
  |---|---|---|
  | `linux_container_image_changed` | the container was updated to a new image | 1 h |
  | `linux_container_oom_killed` | the kernel killed the container for lack of memory | 15 min |
  | `linux_oom_kill`, `linux_oom_kill_many` | the kernel killed programs for lack of memory | 30 min |
  | `linux_reboot_unclean` | the machine restarted without a clean shutdown | 1 h |
  | `linux_firewall_changed` | the firewall configuration changed | 1 h |
  | `linux_firewall_reduced` | the firewall lost protection (stopped, rules or a file lost) | 24 h or until restored |
  | `linux_port_exposed` | a new port became reachable from other machines | 7 d or until accepted or closed |

  Not occurrences (they describe a state that ends): restart loop, exited, unhealthy, every
  "used/available" threshold, temperatures, clock, reboot required, security updates, kernel fault
  (it lasts until the next boot), the UniFi, Proxmox, Coolify and Windows thresholds, micro-outages
  (`/blips`), a certificate's notice, a vanished container (`@container_vanished`: it is expected and
  missing until it returns or is forgotten).
- **FR-008** A new resolution, `noted`: an occurrence's incident that ends because its window is over
  (or its condition reads false) closes `noted`, never `recovered`. `removed` and `no_data` keep their
  meaning. Existing rows with `recovered` still render (as "back to normal"); no migration.
- **FR-009** A `noted` closing reads "noted" (pt-BR "registrado"); on the timelines the closing line of
  a noted incident is not shown (the opening already said what happened), and its card says "noted"
  instead of how long it "lasted". The resolved notification (severities above info) says "Noted: it
  happened once; nothing is failing now."
- **FR-010** A container run by Coolify is named in every message as the screens name it (spec 098):
  the Coolify resource, plus its component when the resource runs several containers on the host,
  never the uuid. The rendering of a coded name looks the title up (`containers.Store.Titles`);
  stored names do not change.

### C. Every message says who, what and why

- **FR-011** `specs/099-plain-messages/messages.md` inventories every sentence Epiak shows about
  incidents and events, per surface, before and after, in both languages, with the three reported
  cases first.
- **FR-012** Titles (`notify_name_*`) are a plain phrase, never a host and a short code glued with
  "·": a condition on a host reads "<condition> on <host>" ("Low memory on web1", "Pouca memória em
  web1"); something about a container or a host as subject reads as a sentence ("blog on docker1
  was updated to a new image", "web1 restarted without a clean shutdown").
- **FR-013** Reasons are clauses that follow a title after a colon: a threshold's reason is "<value>
  (limit <limit>)", numbers written as the reader writes them (4,2 in Portuguese); the coded reason
  (`@code|param|…`) and every API and webhook field keep their shape.
- **FR-014** A timeline line is "<title>: <what>": the opening says the reason ("web1 is down: no reply
  to ping"), the closing says its real reason (back to normal, closed because the host was disabled, set
  On demand, put in maintenance, removed, its data stopped arriving, noted). The incident page's closing
  line is one full sentence with who.
- **FR-015** The notification's first line no longer appends "crossed its threshold" to a package
  threshold's title (the title already says what is wrong); the other event phrases are plain
  ("is down", "agent stopped reporting"); the resolved message's second line says why it closed when it
  did not recover.
- **FR-016** The same idea in the same words: "impacted" becomes "affected" everywhere a person reads
  it, "micro-outages" "brief drops", "threshold" "limit".
- **FR-017** The incident timeline's layout is untouched (`IncidentTimeline.module.css`,
  `Incidents.tsx`); only the words its cards show change, through `timeline-data.ts`.

## Decisions taken

- **Close, not hide, on marking.** Marking a host On demand closes its open incidents with their own
  resolution instead of leaving them open in maintenance: the maintainer's rule for maintenance is
  that such an incident "should not even exist" (spec 032).
- **Who is named only on the incident page.** The incident list and the notification payload carry no
  "who" for a closing; adding a field to the snapshot would change the webhook payload. The
  incident's timeline event already carries `by`, and the page says it; the timeline and the
  notification say what was done without the name.
- **Occurrences are declared, not guessed.** A flag in the package, read by the engine through the
  object (`Node.Occurrence`), not a list of codes in the engine.
- **No new concept for occurrences.** They stay incidents (spec 087 decided so, so they are on the
  host's page and in the history); only their closing changes.
- **Statement titles.** A threshold's title says the condition, so the notification's first line needs
  no "crossed its threshold" and a timeline line reads as a sentence. The hosts list's badge keeps the
  title without the host's name ("Low memory" on web1's row).

## Success criteria

- **SC-001** Table tests in `internal/incident` (`TestOnDemand…`): marked while down (incidents close
  `on_demand`, named who); marked, then the agent silent (nothing opens over 5 minutes, the #322
  sequence reproduced first and failing before the fix); marked and running, a threshold breaches
  (opens); un-marked while stopped (opens again); a held agent opens a minute after the machine
  runs if it stays silent, and not if it reconnects.
- **SC-002** An occurrence closes `noted`, a condition `recovered` (engine and threshold tests).
- **SC-003** Renderer tests: titles in both languages without "·"; a Coolify container named by its
  resource; the resolved summary for each non-recovered resolution.
- **SC-004** vitest: the timeline's words per resolution, a noted closing hidden, the badge's name.
- **SC-005** `messages.md` covers every surface in both languages; catalogs complete in both.

## Tasks

- [x] T001 Spec and `messages.md`
- [x] T002 FR-001–FR-005: engine (`internal/incident/engine.go`), `OnDemandBy` from `PATCH /hosts`;
  tests `internal/incident/ondemand_test.go`
- [x] T003 FR-007–FR-009: `packages.Threshold.Occurrence`, `thresholds.Absence.Occurrence`,
  `Node.Occurrence`, `incident.Noted`; flags in `defs/linux.yaml`; tests
- [x] T004 FR-010: `containers.Store.Titles`, `notify.Renderer.ContainerTitle`; tests
- [x] T005 FR-012, FR-013, FR-015, FR-016: server catalogs and `render.go`; tests updated
- [x] T006 FR-006, FR-009, FR-014: UI words (`timeline-data.ts`, `Timeline.tsx`,
  `IncidentTimeline.tsx`, `Incident.tsx`, `Incidents.tsx`, `hosts-data.ts`, `Hosts.tsx`), both
  catalogs; vitest
- [x] T007 Contract (`contracts/rest-api.yaml`), guide pages in both languages

## Review round (2026-12-01)

An independent review of the engine and a reading of the inventory and screenshots. What changed:

- **FR-018** After a restart, a failure of a part of an On-demand host whose state is not known yet
  (no result, no reader's read) is held like one of a host that is off, for at most 5 minutes; once
  the host is known on, or the wait is over, it counts again from then. A passing result held as
  an impact waits the same way, and an impact that leaves because its machine is off says so
  (`impact_recovered` with `reason: on_demand`).
- **FR-019** Only a host that is On demand and off closes as `on_demand`; a machine muted by its
  reader's stale read keeps `recovered`. Who marked a host is recorded after the change is stored,
  survives a reload, moves with a rename, is forgotten on un-marking, and never names a closing
  timed before the mark.
- **FR-020** Names are text in every channel: escaped in the e-mail's HTML (already), Markdown
  characters escaped in Discord's embed and neutralised in Slack's section; Telegram, ntfy and
  webhooks send plain text. Affected names in notifications and on the incident page go through
  the same naming (a container by its Coolify resource), and the overview's container lines carry
  the resource's name (`title`, optional, in `GET /containers/events`).
- **FR-021** Words: a closing that did not come back reads "closed" (pt-BR "encerrado") in the
  incident's header and facts, the timelines' small line and the notification (`{outcome}`, a new
  template variable); "what happened" names what was affected and collapses a run of ups and downs
  into one line with its count and period; kernel fault flags, UniFi port names, Coolify statuses
  and common exit codes are said in words; a failed service reads init-neutrally ("The chronyd
  service failed on web1"), with no "systemd" or "unit".

- [x] T008 FR-018–FR-019: `internal/incident/engine.go`, `internal/api/monitoring.go`; tests
  `ondemand_review_test.go`
- [x] T009 FR-020–FR-021: `render.go`, `senders_more.go`, `containers.go`, `Incident.tsx`,
  `incident-story.ts`, timelines, catalogs; tests `words_test.go`, vitest

## A thing that ends is not data that stopped (issue #326, 2026-12-01)

Seen on real machines: `kill -9` of a service opens "The chronyd service failed on web1"; starting
it again, the agent stops sending `epiak_systemd_unit_failed{unit}` (the series exists only while
the unit is failed), the series lingers in the five-minute look-back, then the wait for missing data
passes and the incident closes `no_data`: "its data stopped arriving, so Epiak cannot tell whether it
recovered", for a service that is running.

- **FR-022** A package threshold may carry `ended_when` and `ended_proof`, both PromQL (a package
  that sets one sets the other, and never on an occurrence). `ended_when` names the series that
  stopped being sent **while their source kept reporting**: the series' last sample is older than
  a companion series of the same push, matched on the agent's whole identity (`host`, `instance`,
  `job`, all set by the server) with the companion collapsed per identity, so a host with two
  companion series cannot make the query fail for the fleet. `ended_proof` is the companion's own
  word that the source could answer. Such a series is a remnant of the five-minute look-back and
  never the condition: it opens nothing, whatever the companion says later. When the proof also
  holds, the incident closes `recovered` after **two evaluations in a row** (a failed query, a
  silent host, a source that could not answer: nothing ends; the wait for missing data, `no_data` or
  the package's `missing`, is unchanged). In practice the close comes one to two evaluation
  intervals (30 to 60 s) after the first push without the unit, against five minutes and more.
  What the code guarantees: an agent sends one remote-write request per round, the server stores
  it in one appender commit, and the storage isolates readers from a half-committed append, so a
  push is seen whole; the two-evaluation rule is for what that does not cover (a list that was
  partial, an agent that read it badly).
- **FR-023** Declared where the code proves a series is sent only while its condition holds, and the
  same collector says it answered: `unit_failed` (`epiak_systemd_up` 1), `kernel_fault` (the `taint`
  source `ok`), `reboot_required` (`epiak_reboot_required` 0), `security_updates`
  (`epiak_updates_pending{kind="security"}` 0). Not declared where the value itself says it:
  filesystem, memory, CPU, swap, inodes, read-only filesystem, container exited (0 while running),
  restart loop, ports and firewall (the server writes a final 0), every Proxmox, Coolify, UniFi and
  Windows threshold; nor where a vanished series is ambiguous (`container_unhealthy`: a container
  that stops or is still starting has no health); nor on occurrences, which end by their window.
- **FR-024** The closing is the ordinary `recovered` one, nothing new to word: "The chronyd service
  failed on web1: resolved after 6m" / "O serviço chronyd falhou em web1: resolvido após 6m".

- [x] T010 FR-022-FR-024: `packages.Threshold.EndedWhen`/`EndedProof`, `thresholds.Absence`, flags in
  `defs/linux.yaml`; tests `internal/thresholds/ended_test.go` (fakes and the real expressions against
  stored samples), `packages_test.go`, `words_test.go`

## An out-of-memory kill says whose limit it was (issue #329, 2026-12-01)

Seen in production: two notifications for a Proxmox host, "out of memory ... 1.00 in the last 30
minutes" and then "repeatedly ... 8.00". The maintainer looked at the host, 19 of 32 GB in use, and
concluded the alert was wrong. It was true, and said the wrong thing. Every kill in the host's
kernel log was a **memory-cgroup** kill inside one LXC guest that reached its own 4 GB limit: the same
service stopped and restarted in a loop. The counter the thresholds watch (`node_vmstat_oom_kill`)
cannot tell that from the machine running out; the words blamed the host and named neither the guest
nor the program.

- **FR-025** The agent tells the two cases apart from the two lines the kernel writes for a kill. The
  `oom-kill:constraint=…` line says what ran out (`CONSTRAINT_MEMCG`: one cgroup, `oom_memcg` is
  its path; `CONSTRAINT_NONE`, `CPUSET`, `MEMORY_POLICY`: the machine) and the `Killed process`
  line names the victim; the first is kept until the second arrives, and they are matched by pid. The
  `oom_kill` host event keeps its `process` and `scope` details and gains `place_kind` and `place`
  for a cgroup kill: `lxc` (the numeric guest id, `/lxc/117` and `/lxc.payload.117`), `container`
  (the first 12 characters of a Docker, Podman or CRI id), `service` (the unit) or `other` (the last
  part of the path). Both lines are parsed with fixed patterns and bounded lengths, and the names
  cleaned as before; no new source is read and nothing is executed. Without the first line (an older
  kernel) the `Memory cgroup out of memory` prefix still says `cgroup`, without a place.
- **FR-026** The server names the place as a person knows it, when an incident of `linux_oom_kill`
  or `linux_oom_kill_many` is worded (`oomwhere`, read from the host events of the incident's
  window: from 35 minutes before it opened to 5 minutes after, open or closed alike, so the sentence keeps describing the event that raised it; the newest 200 kills of the window): a guest is the monitored host whose
  `proxmox_id` is `lxc/<id>` in the reporting host's cluster (the only one with that id only when the reporting host has no cluster), a
  container is the container whose engine id starts with the 12 characters, by its Coolify title as
  every message says it (FR-010), a service is its unit without `.service`; when Epiak does not know
  it, "container 117". The machine outweighs a group when both were killed in the window; among
  several groups the one hit most often is named.
- **FR-027** The words (title, then the reason after it):

  | What | English | Portuguese |
  |---|---|---|
  | a guest or container | "notes (on pve9) reached its own memory limit" | "notes (em pve9) atingiu o próprio limite de memória" |
  | a service | "The foo service on pve9 reached its own memory limit" | "O serviço foo em pve9 atingiu o próprio limite de memória" |
  | the whole machine | "pve9 ran out of memory" | "pve9 ficou sem memória" |
  | the incident of repeated kills | the same, "again and again" | the same, "várias vezes" |
  | reason, a group | "the kernel stopped notes-server 8 times in the last 30 minutes; the limit belongs to the container, not to the host" | "o kernel encerrou notes-server 8 vezes nos últimos 30 minutos; o limite é do contêiner, não do host" |
  | reason, the machine | "the kernel stopped java 3 times in the last 30 minutes" | "o kernel encerrou java 3 vezes nos últimos 30 minutos" |

  With no kill read (an agent that cannot read the log, an older one) the generic title stays and its
  reason reads "programs were stopped for lack of memory 8 times in the last 30 minutes".
- **FR-028** A count of things that happened is a whole number with its noun, "1 time", "8 times"
  ("1 vez", "8 vezes"), never "1.00" or "8,00": `linux_oom_kill`, `linux_oom_kill_many` and
  `linux_container_oom_killed`, in notifications, webhooks, the digest, the incident's title and
  reason (the knowledge pages and the probable cause get the whole count through `Renderer.Reason`, without the place). The host's health item says, under its count, where the latest kill
  happened ("notes reached its own memory limit and notes-server was stopped; the host was not
  out of memory").
- **Where the incident lives.** On the host that reported the kill: the guest of an LXC has no kernel
  of its own (its agent is sealed, `epiak_system_source{state="container"}`, and raises no kill), so
  one event never opens two incidents; a VM guest has its own kernel and its own kills, which are not
  the node's. No cross-host correlation was built.
- **Two thresholds, two incidents.** `oom_kill` (one kill) and `oom_kill_many` (more than two) stay
  two objects and open two incidents a minute apart for one run of kills. Folding them into one whose
  severity rises needs a dependency between two thresholds of the same host (the engine's parents mean
  "held while the parent is down", not "absorbed"), which is not small; left as it is. Both now say the
  same place and program, so the second reads as the first escalating.

- [x] T011 FR-025: `internal/agent/system/kmsg.go`; tests `TestOOMKnowsWhoseLimitWasHit`
- [x] T012 FR-026: `internal/oomwhere`; tests `oomwhere_test.go`
- [x] T013 FR-027, FR-028: `notify.Renderer.Title`/`ReasonOf`, `locales/`, `hosthealth`, the host health
  note; tests `oom_test.go`, `hostHealthModel.test.ts`

## Third round (2026-12-02): one pattern

The maintainer read the rewrite ("no geral ficou melhor"), flagged 46 rows and pointed at the lack
of one pattern; he answered four proposed rules. The pattern is written down in
`docs/design/MESSAGES.md` and applied to every message, in both languages.

- **FR-022** Every title is a sentence naming its subject by kind; the server writes it for every
  incident (`title`, an added field of the incident in the API, and the `{title}` template variable),
  and a host row's short form (`part`).
- **FR-023** Every closing is two sentences: what ended or was done, with who when known, then that
  the incident closed. The server writes them (`closing`, `closing_tail`, `{closing}`,
  `{closed_after}`). A recovery says what came back: the threshold evaluator reports the passing value
  (`@threshold|…`), the engine keeps it in the closing event (`back`), and the sentence quotes it.
- **FR-024** Who removed a host or a check is carried to its incidents' closing (`RemovedBy`, like
  `DisabledBy`).
- **FR-025** Silence is not a recovery: a limit whose series stops because its host stopped answering
  or its agent stopped sending keeps its incident open, and a `data_stopped` event says so once
  ("Os dados pararam de chegar às 22:10 porque o host web1 parou de responder; o incidente continua
  aberto."). It closes when the data is back and the condition gone, or as before when the host
  answers and the series is still missing (`no_data`, now worded as what it is: the measure no longer
  arrives from a host that still answers).

- [x] T010 `docs/design/MESSAGES.md`
- [x] T011 FR-022–FR-025: `internal/notify/words.go`, `render.go`, catalogs, `internal/incident`,
  `internal/thresholds`, the API; tests `sentence_test.go`, `words_test.go`, `notify_test.go`,
  `thresholds_test.go`
- [x] T012 UI words through the server's sentences; vitest; `messages.md` regenerated with the first
  rewrite and the 46 flagged rows

## A new attempt is not a recovery, and a host's event is said once (issues #831, #832, 2026-12-24)

A service a timer started every four hours failed on each run. Each new run took the unit out of
state failed for two minutes, so its incident closed ("runs again") and a new one opened when the run
failed: five high incidents in a day, each with its opening, cause, reminders and closing. The same
day an On-demand host with five open incidents switched off, and five identical closing messages
arrived, none saying which incident it closed.

- **FR-026** A unit that failed and is starting again has not come back: the agent keeps it in the
  failed list while it is in state `activating`, until a run ends well (the unit is active, or
  inactive with nothing failed). A unit that only starts, never having failed, is not listed.
- **FR-027** A failed unit that a systemd timer starts (`TriggeredBy` names a `.timer`) is scheduled
  work, and its failure does not alarm: the agent sends it as `epiak_systemd_task_failed{unit}`
  instead of `epiak_systemd_unit_failed{unit}`, and the linux package's `task_failed` limit records it
  with severity `info` ("The scheduled task backup failed on the host web1"), which sends no message.
  The maintainer's decision: the timer runs it again by itself. An agent from before this keeps
  sending such a unit as a failed service.
- **FR-028** The closings that one event of a host causes in one pass (it switched off while On
  demand, was disabled, was removed) are one message: the most severe incident's, the oldest of
  them, naming the others (`Snapshot.EndWith`, `end.with` in the delivery), the first five and then
  how many more. Each incident still has its own closing on its page.
- **FR-029** A closing whose first sentence is about the host names what closed: "With that, the
  incident "new port tcp/8554" was closed after 7 h 13 min.", for a limit of a package.

Not covered: the limits of a removed host that the evaluator forgets one at a time close in separate
passes, so each still sends its own message.

