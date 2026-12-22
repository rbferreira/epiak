# Feature Specification: System signals and a health checks list

**Feature Branch**: `sys-signals` (parts 1 and 3), then one branch for part 2

**Created**: 2026-11-29

**Status**: Parts 1, 2 and 3 built and tested on the lab; part 2 also on a real machine (T054);
parts 1 and 3 not yet (T040)

**Input**: The maintainer's decision of 2026-11-29 to bring this idea from a rival product (ideas only,
no code or text), after the design study of the same day (core comparison, sections E.2 and E.3),
checked against the code. Built on the branch of spec 081 (`docker-1`), whose package delivery
(`Epiak-Agent-Collectors`) it needs.

**Decisions this spec builds on**: ADR-0003 and ADR-0004 (series, retention), ADR-0005 (thresholds
and margins), ADR-0007 (history retention), ADR-0008 (the agent), ADR-0011 (the agent's budget),
ADR-0019 (package delivery by announced collectors); spec 005 (packages), spec 010 (probable
cause), spec 043 (chart events), spec 076 (health score), spec 081 (Docker, the pattern for a new
collector), DESIGN.md §2 (colour means an open problem) and §4.

## What is wrong today

1. A host can lose a process to the kernel's OOM killer, start with a wrong clock, fault in the
   kernel, restart after a power cut or sit for weeks on pending security updates, and Epiak says
   nothing: the only trace is `node_boot_time_seconds`, which the uptime chart draws.
2. A one-off happening (a reboot, an OOM kill) leaves no record. Chart events know incidents,
   maintenance, action runs, agent updates and configuration changes; the probable cause of an
   incident that opens right after a reboot cannot say so.
3. Whether a host is healthy is spread over charts, thresholds and incidents. There is no single
   place that says, in words, "this host: up 41 days, no OOM kills, clock fine, 12 updates pending".

## User stories

### US1: A host's page says how it is, in plain words (P1)

An administrator opens a host and, above the charts, reads a **Health checks** block: a verdict
("2 to look at" or "All passing") and a list of facts: booted 41 days ago after a clean shutdown;
no OOM kills in 24 hours; kernel with no faults flagged; clock synchronised; 12 updates pending,
3 of them security; no reboot required; the agent's version and whether it is connected; swap
used 4%. What needs someone is in colour with its word and links to its incident; what is only a
fact is gray. A fact Epiak cannot read says "unknown" and why.

**Acceptance**:
1. A healthy host shows "All passing" and no coloured row.
2. A host with an open OOM incident shows "1 to look at"; the OOM row has the incident's severity
   word and links to it.
3. On a distribution with no reboot marker and no readable kernel files, the reboot row says
   "unknown: this distribution has no reboot-required marker", not "no".
4. A host with no agent shows only what its other sources give, or no block at all.
5. At 390 px the block has no sideways scroll.

### US2: The things that go wrong quietly open an incident on their own (P1)

After upgrading the server and the agents, every host with the Linux package gets, without anyone
configuring anything: an incident when the kernel kills a process for memory (more serious at three
in half an hour), when the machine restarted after an unclean shutdown, when the kernel flags a
fault, when the clock has not been synchronised for 15 minutes, and, as information, when a reboot
has been required for a week or security updates have waited for a week. Each can be turned off, or
adjusted, like every other default threshold, and per host.

**Acceptance**:
1. A host whose agent is one version behind keeps working, with the old rules' series absent: the
   new rules open nothing and say nothing (no "no data" incident either).
2. An OOM kill opens the incident within one minute of the kill and closes by itself 30 minutes
   after the last one.
3. A planned reboot (`reboot`, `systemctl reboot`) opens no incident; a power cut opens *restarted
   after an unclean shutdown* for an hour.
4. Turning a rule off in Settings closes its open incidents.

### US3: What happened is on the charts, and the probable cause knows it (P2)

A reboot and an OOM kill (with the name of the process when the kernel log can be read) are marks
on the host's charts, in the layer of spec 043. When an incident opens within an hour of one on the
same machine, the probable cause offers it as a candidate: "web1 restarted after an unclean
shutdown 6 min earlier".

### US4: Listening ports and the firewall (P3, part 2, specified here, built later)

Epiak says which ports a host listens on, which of them another machine can actually connect to,
and when the firewall turned off or changed. See part 2.

## Requirements

### Part 1: the agent and the server

#### What is collected, and from where

- **FR-001** `vmstat` and `timex`, node_exporter collectors the binary already contains, join the
  collectors an agent can run (`collect.Optional`) and the linux package. `vmstat` is limited to the
  field `oom_kill` (`--collector.vmstat.fields=^oom_kill$`), so it costs one line of
  `/proc/vmstat`. The package keeps `node_vmstat_oom_kill`, `node_timex_sync_status`. The kernel's
  offset is not kept: it is meaningful only under the PLL discipline and says nothing about a host
  synchronised by a daemon that steps the clock.
- **FR-002** Two new collectors of Epiak's own, `system` and `updates`, both in
  `internal/agent/system`, announced in `Epiak-Agent-Collectors` (`collect.Known()`), skipped by an
  agent that does not know them, so an agent one version behind keeps its package and
  simply lacks the series (spec 081, FR-001 and FR-002). `LegacyCollectors` does not change.
- **FR-003** `system` emits, on every gather, only from files it opens with `O_NOFOLLOW` and a
  size cap (4 KiB):

  | Series | Type | When |
  |---|---|---|
  | `epiak_kernel_taint{flag}` | gauge 1 | one per fault flag set in `/proc/sys/kernel/tainted`: `machine_check` (bit 4), `bad_page` (5), `oops` (7), `warning` (9), `soft_lockup` (14). Nothing otherwise. Bits 0, 12 and 13 (proprietary, out-of-tree and unsigned modules: ZFS on a Proxmox node) are never emitted |
  | `epiak_reboot_required` | gauge 0/1 | 1 when required, 0 when known not to be, **absent** when the host cannot tell |
  | `epiak_reboot_required_since_timestamp_seconds` | gauge | with `epiak_reboot_required` 1: the marker's modification time, or that of the newer kernel's files |
  | `epiak_last_shutdown_clean` | gauge 0/1 | after a reboot seen by the agent, 1 when the agent was stopped by the system (SIGTERM) before the machine went down, 0 otherwise; kept across agent restarts of the same boot; **absent** until the agent has seen a reboot |
  | `epiak_system_source{source,state}` | gauge 1 | one per source (`taint`, `reboot_required`, `shutdown`, `updates`, and `host_kernel` in a container) with its state: `ok`, `unsupported`, `container` or `error` |

  Cardinality: at most 5 flags + 1 + 1 + 1 + 5, in practice 5 series on a healthy host.
- **FR-004** *Reboot required*: `/run/reboot-required` (Debian family) when present. Without it,
  the newest installed kernel of the running kernel's flavor (the last alphabetic part of its
  release, `pve`, `generic`, `lts`) found under `/usr/lib/modules` or `/lib/modules`, compared
  numerically with `/proc/sys/kernel/osrelease`: a newer one means required, since its directory's
  modification time. No kernel directory readable, or in a container with no marker: the source
  is `unsupported` and the series is absent. Kernel directories are not scanned beyond 64 entries.
- **FR-005** *Clean or unclean shutdown*. The agent keeps `system.json` in its state directory:
  the boot id (`/proc/sys/kernel/random/boot_id`) of the last start, the last verdict, and the
  events not yet delivered. At start it **removes** the marker `shutdown.json` if one exists after
  reading it; on `SIGTERM` or interrupt, before anything else, it writes the marker with the
  current boot id. A start with a boot id different from the stored one is a reboot: it is clean
  when the marker names the stored boot id. A first start is a baseline: no verdict, no event. A
  start with the same boot id is an agent restart and changes nothing. *Known weakness, documented*:
  an agent stopped by hand and never restarted before a crash reads as clean. In a container the
  boot id is the node's: the source is `container` and nothing is emitted.
- **FR-006** `updates` reads the **local caches**, never the network. A refresh of its count
  starts in the background, never inside the gather, when the signature of the package database
  changes (apt: `/var/lib/dpkg/status` and `/var/lib/apt/lists`; dnf: the rpm database and
  `/var/cache/dnf`; apk: `/lib/apk/db/installed` and `/var/cache/apk`), at most every 30 minutes,
  and once after the agent starts (60 seconds later). It runs a fixed argument list, no shell, with
  `LC_ALL=C`, at the lowest priority, with a 60 second timeout and 2 MiB of output:
  - apt: `apt-get -s -o Debug::NoLocking=1 upgrade`; `Inst` lines are the pending updates, and the
    ones whose origin names a `-security` suite or `Debian-Security` are the security updates.
  - dnf (or `yum` where there is no `dnf`): `dnf -q --cacheonly check-update` (exit 100 is "there
    are updates") and the same with `--security`; a failing security call leaves the security
    count unknown.
  - apk: `apk version -l '<'`; the security count is unknown.
  Anything else (pacman, zypper): source `unsupported`, no series.
  The agent never runs `apt-get update` or the equivalent: how old the lists are is reported.
- **FR-007** `updates` emits:

  | Series | When |
  |---|---|
  | `epiak_updates_pending{kind="all"}` | the count is known |
  | `epiak_updates_pending{kind="security"}` | the security count is known |
  | `epiak_updates_lists_timestamp_seconds` | the modification time of the lists (apt), the metadata (dnf) or the cache (apk) |
  | `epiak_updates_security_since_timestamp_seconds` | with security updates pending: when the agent first counted them, kept in `system.json` across restarts, reset when the count is 0 |

  An unreadable source is `epiak_system_source{source="updates",state="error"}` and no count:
  never a zero.
- **FR-008** In a container (`collect.inContainer`), the kernel is the node's: `node_vmstat_*`,
  `node_timex_*`, `epiak_kernel_taint` and the shutdown verdict are not sent, and
  `epiak_system_source{source="host_kernel",state="container"}` says why. The node's own agent
  reports them (the same decision as the sensors, spec 013). The reboot marker and the updates are
  the container's own and are sent.

#### One-off happenings

- **FR-009** `agentproto.Results.Events []HostEvent` (`key`, `at`, `kind`, `detail`
  string-to-string, at most 50 per report). The agent sends the events it has not delivered, in
  every report after one is raised and after a connection; it deletes them from `system.json` on
  success. Kinds in this spec: `reboot` (detail `shutdown`: `clean`, `unclean` or `unknown`, and
  `boot`: a short hash of the boot id) and `oom_kill` (detail `process`: the command name, at most
  32 characters of `[A-Za-z0-9._:+@/-]` and nothing else; `scope`: `cgroup` or `host`; `count`
  when several kills share one record). A server from before it ignores the field.
- **FR-010** The `system` collector opens `/dev/kmsg` with `O_NONBLOCK` (the agent runs as root;
  nothing new is asked), positions it at the end, and each round reads what arrived. Of each line
  only `Killed process <pid> (<comm>)` and the prefix `Memory cgroup out of memory` are read: a
  line is text any process can write, so it is reduced to those fixed fields and is never stored
  or sent as it is. The key is `oom:<boot>:<kernel sequence number>`. A host whose kernel log
  cannot be opened (a container, a refusal) falls back to the change of `oom_kill` in
  `/proc/vmstat`: one event per round that saw it, with `count` and no process, and says so once
  in the agent's log.
- **FR-011** `host_events` (migration `0047`): `id`, `host_id` (cascade), `at`, `kind`, `dedupe`
  (the agent's key, unique with the host, so a resent event is stored once), `detail` (JSON),
  `recorded_at`. A host keeps at most 500; at most 60 are stored per host per hour, and the ones past
  it are counted in one `events_dropped` row of that hour. They are deleted with the history setting's
  retention (`agentsrv.PruneHistory`). Detail values are cut at 64 characters on the way in, and a
  kind the server does not know is stored but not drawn.
- **FR-012** Chart events (`internal/chartevents`) read `host_events` for a host object and
  return `reboot` and `oom_kill` marks with their detail; the web layer words them. The probable
  cause (`internal/cause`) offers, for an incident whose root runs on a host, that host's
  `reboot` and `oom_kill` events of the previous hour as candidates of kind `event`, after changes
  and before metrics, with a catalog sentence in both languages.

#### Rules (linux package, version 6)

- **FR-013** Seven thresholds, all with the existing off switch (global in Settings, and per host),
  `for_s` and severity adjustable like the others:

  | Rule (`linux_<name>`) | Expression | Default | Closes |
  |---|---|---|---|
  | `oom_kill` | `round(increase(node_vmstat_oom_kill[30m]))` `>` 0 | medium, `for_s` 0 | 30 minutes after the last kill |
  | `oom_kill_many` | the same `>` 2 | critical, `for_s` 0 | same |
  | `reboot_unclean` | `(time() - node_boot_time_seconds < bool 3600) * on (host) (1 - epiak_last_shutdown_clean)` `>` 0 | critical, `for_s` 0 | one hour after boot |
  | `kernel_fault` | `epiak_kernel_taint` `>` 0, label `flag` | medium, `for_s` 0 | at the next boot (the series ends) |
  | `clock_unsynced` | `1 - node_timex_sync_status` `>` 0 | medium, `for_s` 900 | when synchronised |
  | `reboot_required` | `(time() - epiak_reboot_required_since_timestamp_seconds) / 86400` `>` 7 (days) | info, `for_s` 0 | when rebooted |
  | `security_updates` | `(time() - epiak_updates_security_since_timestamp_seconds) / 86400` `>` 7 (days) | info, `for_s` 0 | when none is pending |

  A plain reboot has no rule: it is a mark on the charts and the timeline (FR-012), so a planned
  reboot opens nothing. An update-lists-are-stale rule is not made: the age is a fact on the health
  list. The windows are expressions, not machinery: the evaluator already keeps a series that
  returns a value open until it stops (spec 081, FR-023).
- **FR-014** Every rule has its texts in both languages: the incident's name (`notify_name_linux_<name>`
  in `locales/`), its reason (`notify_reason_threshold_linux_<name>`), and its row in Settings
  (`threshold.name.linux_<name>` in the web locales). A test already fails without the names.
- **FR-015** Delivery: `installThresholds` defines the new rows at every start, so an existing
  installation has them after upgrading the server; they are enabled. A host's agent receives
  `vmstat`, `timex`, `system` and `updates` only if it announces them. The new rules on a host
  whose series are absent are quiet: an absent series is not an incident and a window that never
  opened is not "no data".

### Part 2: ports and firewall

#### What the agent sends

- **FR-020** The agent observes listeners: the sockets in `LISTEN` state of `/proc/net/tcp{,6}`,
  and the bound, unconnected UDP sockets of `/proc/net/udp{,6}` that are not ephemeral, of the
  network namespace it runs in. Collector `listeners` (announced). Complete list in
  `Results.Listeners` (protocol, bound address, port, owner `comm`, `ephemeral`) when it changes
  and after every connection, through the same one-sender-at-a-time reporter as the container list
  (`internal/agent/report`). The owner is looked up **only for a new listener**, by one walk of
  `/proc/<pid>/fd` for all the new ones together (at most 20,000 processes, 400,000 descriptors,
  2 seconds), twice at most for one listener; `comm` only, never a command line, cut at 32
  characters and cleaned like the OOM process name. A TCP listener on an ephemeral port (the
  kernel's outgoing range) is reported only after three rounds in a row, so a short-lived one never
  is; so is a UDP socket in that range (a client's comes and goes; WireGuard's 51820 stays), and
  both are marked `ephemeral` and never alert. An unreadable table (any but
  an IPv6 table a kernel does not have, or one over 200,000 lines) makes the round **unknown**:
  nothing is queued and `epiak_system_source{source="listeners",state="error"}` says so; never an
  empty list. A Docker published port with `userland-proxy` off is a NAT rule and no listener:
  it comes from the container list (spec 081).
- **FR-022** Firewall: collector `firewall` (announced). `Results.Firewall`, when it changes and
  after every connection, holds the state (`active`, `inactive`, `failed`) of the services
  `ufw`, `nftables`, `firewalld`, `iptables`, `ip6tables`, `pve-firewall` that systemd has (asked
  through the client the agent already holds), whether systemd answered for all of them
  (`systemd`), and for each of these files its path, the first 8 bytes of its SHA-256, and how many
  lines look like rules: `/etc/ufw/*.rules`, `/etc/ufw/ufw.conf`, `/etc/default/ufw`,
  `/etc/nftables.conf`, `/etc/iptables/rules.v4` and `rules.v6`, `/etc/sysconfig/iptables` and
  `ip6tables`, `/etc/firewalld/firewalld.conf` and `direct.xml`, `/etc/firewalld/zones/*.xml`,
  `/etc/firewalld/ipsets/*.xml`, `/etc/pve/firewall/*.fw` (`cluster.fw` first). At most 64 files:
  the directories are taken in that order and the last ones cut, and a directory cut there or at
  its 128 entries is named in `truncated`. Contents are never sent, and nothing is executed (`iptables`, `nft`):
  the live ruleset, which Docker and Proxmox rewrite all the time, is not read. Each file is
  opened without following a symbolic link and read to at most 2 MiB (a larger one is marked
  `truncated`), in a directory that must itself be a real directory, at most 128 entries of it;
  a file whose size, time and inode are unchanged is not read again. The one thing taken from a
  file's text is ufw's `ENABLED=yes|no` (ufw's unit stays active after `ufw disable`). A rule
  count is a measure of "fewer than before", not a parser: `-A` lines for ufw and iptables, lines
  with a verdict for nftables, rule elements for firewalld, the lines of `[RULES]` for Proxmox, and
  one for each default policy that refuses (nftables `policy drop`, iptables `:INPUT DROP`, ufw's
  `DEFAULT_*_POLICY="DROP"`), so relaxing one is fewer rules. A report that takes protection away
  from the last one sent (a service stopped or gone, a file gone, fewer rules) is sent only when
  the next round reads it again.
  `epiak_system_source{source="firewall"}` says `ok`, `unsupported` (no systemd, no file),
  `container` (the firewall is the node's) or `error`.
- Both collectors share `epiak_system_source` with the `system` collector, which alone describes
  it. A test registers every announced collector in the agent's real registry together
  (`TestEveryAnnouncedCollectorRegistersTogether`), since two collectors describing one series
  made a whole package fail on every host while each passed its own test.
- The linux package that names them is **version 8** (version 7 went to the container rules of
  spec 081, merged first; the migration is `0050_host_ports_firewall.sql` for the same reason).
- An agent that does not announce the collectors gets a package without them; a server that does
  not know `Results.Listeners` or `Results.Firewall` ignores them (tested both ways).

#### What the server keeps and observes

- **FR-021** Tables `host_listeners` (current state, first and last seen, scope, owner, whether
  it was in the host's baseline, what the server observed), `host_ports_state`,
  `host_accepted_ports`, `host_firewall` (migration 0050). `host_events` gets `port_opened`,
  `port_closed` (not for loopback or ephemeral listeners, and once for a port bound on several
  addresses; a listener missing from a report is kept for a day, `gone_at`, migration 0052, and
  is the same listener if it comes back, so `port_closed` is recorded, dated when it went, only
  when the day is over; it stops counting as exposed after 15 minutes, `GoneQuiet`, and one back
  after that is connected to again before it can alert again), `firewall_disabled`, `firewall_enabled`, `firewall_weakened` (reason
  `rules_removed` or `file_gone`) and `firewall_changed`; chart events and the cause finder read
  them. **The first report of a host is a silent baseline**, for listeners and for the firewall.
- **Reachability is observed, never inferred, and the policy is this.** The server makes one TCP
  connect, with the probe package's TCP check, to **the address Epiak already has for the host**
  (never to an address the agent names), to a port that host's agent says it listens on, bound
  anywhere but loopback and not ephemeral. UDP is never tried: a connect cannot prove it, so a UDP
  listener is listed with `reachable: unknown` and never alerts as reachable, and the screen says
  so. The check runs
  - once when a listener is new (and once for the ports of a host's baseline, to show what is
    reachable; they never alert),
  - again for every port of a host when its firewall report changes (a rule may have opened or
    closed one),
  - and once a day.
  A connect that fails is tried once more three minutes later before the answer is `no`, and while
  the host itself is failing a failed connect changes nothing.
  An accepted port is never tried, not even when the firewall changes. The answer is written to
  the listeners it speaks for: the port's wildcard binds and a bind on the host's own address; a
  bind on another specific address is `unknown` and not tried. A pass takes at most 8 ports of a
  host before its limit, never-tried ports first, then the oldest answers. At most four connects run at once, 64 in a pass, 8 for one
  host, 2 seconds each; a disabled host and one with no address are never tried. The result
  (`yes` or `no`) is stored with its time. **The setting `ports_probe` (Settings > Server,
  agents) is global and on by default; off, nothing is tried, reachability stays "not checked"
  and no port alerts.** The default is "on for the host Epiak already watches, for a port its own
  agent reported", which is what makes the check a measurement of the monitored network and not a
  scanner; an administrator who does not want the server to connect to hosts at all turns it off.
- **The rule *New port reachable from other machines*** (`linux_port_exposed`, medium): the server
  writes `epiak_port_exposed{host,proto,port}` = 1 every minute while a TCP listener is non-baseline,
  not ephemeral, not loopback, observed `yes`, not accepted, first seen less than a week ago
  (the window a port is "new") and not missing from the reports for 15 minutes or more, and a 0
  once when that stops, so the incident closes by itself when the port is accepted, closed for 15
  minutes, or stops being new. **Accepting** a port
  (`PUT /hosts/{name}/ports/{proto}/{port}/accepted`, role operator, audited as
  `host.port_accept` or `host.port_unaccept`, the *Disable* and *Enable* button in the Ports block of
  the host page) is kept by protocol and port, so it survives the listener closing and coming back,
  and never expires. Since #418 any listed port can be accepted, one bound to loopback only too, so
  it stays quiet if it later opens to other machines.
- **The rules *Firewall protection reduced*** (`linux_firewall_reduced`, medium, label `reason`):
  `epiak_firewall_reduced{host,reason}`: `service_stopped` while a service has been seen running
  and none is now (or ufw's `ENABLED` is `no`, or the service's unit is gone while systemd answers:
  its package was removed; a host that never ran a firewall, or whose report has no service to
  tell by, is not reduced), and `rules_removed` or `file_gone` for a day after a file lost rules or
  went, or until the files and counts of before are back. A file of a directory either report cut,
  or a Proxmox guest's file that went (with its guest), is a change, not a loss. ***Firewall configuration changed*** (`linux_firewall_changed`, info):
  `epiak_firewall_changed{host}` for an hour after any other change. An unreadable source is
  "unknown", never "everything closed" or "the firewall is gone".

#### The health list and the screen

- **FR-023** The health list gains, after `swap`, *ports* (open to other machines, new, reachable
  from the server, on this machine only; the state is `attention` while `port_exposed` has an
  incident, `note` when a port is new, and `unknown` with its reason when the agent has sent no
  list, is behind, or cannot read the tables) and *firewall* (running or not, when it last changed,
  why it is reduced, how many files are watched; `attention` while `firewall_reduced` or
  `firewall_changed` has an incident; `unknown` with `no_service` when the host has none of the
  services read; left out in a container). Both link to the **Ports and firewall** block of the host
  page (`GET /hosts/{name}/ports`): one row per protocol and port (all addresses bound merged),
  what needs someone first, the owner and "published by Docker: the host's firewall rules do not
  apply" with the container's name when the container list names the published port, how the
  server observed it, and one action on every row (#418): *Disable* (the server's accepting) or
  *Enable*, for any port, new or not, one only this machine reaches too.

### Part 3: the health list

- **FR-030** `GET /api/v1/hosts/{name}/health` (see `contracts/rest-api.yaml`), read access, built
  on the server from the same incidents and series the rest of Epiak uses, so it can never disagree
  with them. It returns a verdict and ordered items; an item carries `id`, `state`, `value` (the
  facts, never a sentence), and, when there is one, `severity`, `incident` and `chart`.
- **FR-031** States: `ok`; `note` (a fact worth reading, nobody needed); `attention` (an incident
  of the item is open: its `severity` and `incident` are given); `unknown`, with `why` (a code:
  `no_marker`, `unsupported`, `unreadable`, `agent_old`, `baseline`). The verdict counts the items
  in `attention`, and the ones `unknown`. An item whose source does not apply to the host (a
  container's kernel, an agent-only fact on a host with no agent) is left out, not shown unknown.
- **FR-032** Items, in this order: `agent` (version, connected, update available), `boot`
  (booted at, uptime, the shutdown before it: clean, unclean or unknown), `oom` (kills in the last
  24 hours), `kernel` (flags set), `clock` (synchronised), `updates` (pending, security, how old
  the lists are), `reboot_required` (and since), `swap` (total, used percent). The state of an item
  with a rule is `attention` while that rule's incident is open and `note` when the fact is not
  good and no incident is open (the rule is off or still inside its wait); `ok` otherwise.
- **FR-033** Host page: a **Health checks** block under the header (`Host.tsx`), collapsible state
  not kept. The verdict on top in words ("2 to look at", "All passing", "All passing, 1 not
  known"); rows of label, fact and, for `attention`, the severity word in its colour (`--crit`,
  `--high`, `--med`; info and notes in `--muted`) with a link to the incident; a link to the chart
  where there is one (uptime, swap). Unknown is `--muted`, with its reason in words. 390 px: one
  column, no sideways scroll. The block is not drawn when there are no items. Logic in
  `hostHealthModel.ts`. Strings in both locales.
- **FR-034** The order and wording of the items are decided on the screen; the API only gives facts,
  so the screen speaks the reader's language and the MCP server and the health report can use the
  same answer later. The health score of spec 076 may take its losses from these items later.

## Success criteria

- **SC-001** On a Debian host with the agent of this branch: the series of FR-003 and FR-007
  appear within two minutes, `reboot` and `systemctl reboot` leave a clean reboot mark and no
  incident, `echo b > /proc/sysrq-trigger` leaves an unclean one and the critical incident, a
  program killed by `systemd-run -p MemoryMax=64M` leaves an OOM mark with its name and the medium
  incident. (Not done: needs a real machine; see T040.)
- **SC-002** An agent of the previous release against this server keeps its package and shows no
  new incident; this agent against a server from before it keeps working. (Tested.)
- **SC-003** The agent's CPU cost per round stays negligible: no package manager runs inside a
  round; a round adds three small file reads and one non-blocking read. Binary delta, measured on
  the lab with the Makefile's flags (`-trimpath -s -w`) against the branch this one is built on
  (`d88e981`): amd64 16,257,184 to 16,326,816 bytes (+68 KiB), arm64 15,007,904 to 15,073,440
  (+64 KiB). No dependency was added.
- **SC-004** Everything the page says appears in a test with the series that produced it.

## Tasks

### Part 1: agent and server

- [x] T001 `agentproto`: `HostEvent`, `Results.Events`, `MaxEvents`; tests with an old reader.
- [x] T002 `internal/agent/system`: taint, reboot required, shutdown verdict and marker, boot
  state file, the source series; tests against fixture trees.
- [x] T003 `internal/agent/system`: kernel log reader (OOM events) and the vmstat fallback; tests.
- [x] T004 `internal/agent/system`: updates (apt, dnf, apk) with an injected runner; signature and
  debounce; tests (apt end to end; the dnf and apk parsers on hand-written output: real outputs are
  T040).
- [x] T005 `collect`: `vmstat` and `timex` in `Optional`, the flag, the `system` and `updates`
  collectors, `Known()`, the container filter; tests.
- [x] T006 Agent wiring: marker on stop, events in `Results`, state file.
- [x] T007 Migration `0047_host_events.sql`; `agentsrv` stores events (dedupe, caps), prunes them.
- [x] T008 `chartevents` and `cause`: host events; tests.
- [x] T009 Linux package version 6: collectors, keep rules, seven thresholds, texts in `locales/`
  and `web/app/src/locales/`; tests.

### Part 3: the health list

- [x] T020 `GET /hosts/{name}/health` (`internal/api/health.go`), tests over a fake query.
- [x] T021 `hostHealthModel.ts` and tests; `HostHealth.tsx`, styles, the host page.
- [x] T022 Chart event wording and marks for `reboot` and `oom_kill`.
- [x] T023 Strings in both locales; Playwright test `e2e/health.spec.ts` (written; run by the
  orchestrator).
- [x] T024 Guides: `docs/guide/packages.md`, `docs/guide/pt-BR/packages.md`, `docs/guide/agent.md`.

### Before release (needs a real machine)

- [ ] T040 On a Debian and a RHEL-family host, and in a Proxmox LXC: run SC-001; compare
  `epiak_updates_pending` with `apt list --upgradable` and `dnf check-update`; verify what
  `/dev/kmsg`, `adjtimex` and `/proc/sys/kernel/tainted` give inside the container; record here.

### Part 2

- [x] T050 Listeners in the agent, `Results.Listeners`, `host_listeners`, `port_opened/closed`.
- [x] T051 Server-side reachability, accepted ports, the rule, the screen to accept a port.
- [x] T052 Firewall fingerprint and service state, `Results.Firewall`, rules.
- [x] T053 The two health items.
- [x] T054 On a real machine (Ubuntu 24.04 VM with Docker, ufw, a test server of this branch):
  the first report was a silent baseline; a new listener on 0.0.0.0 was seen with its owner, tried
  once and, being reachable, opened the rule within about two minutes; accepting it closed the
  incident; closing it closed the incident and recorded `port_closed`; a loopback listener was
  recorded and silent; `ufw enable` gave `firewall_enabled`; with ufw on, a new port was
  "not reachable" until `ufw allow` opened it (the firewall change made the server try again), and
  `ufw delete` made it "not reachable" again with `firewall_weakened` (rules removed) and the
  medium incident; `ufw disable` gave `firewall_disabled` and the reduced rule; a port published by
  `docker run -p 8088:80` was owned by `docker-proxy`, linked to its container and reachable with
  ufw on. Found and fixed: switching the firewall also raised "configuration changed" (now only a
  change that is only a change does), and an accepted port kept its old answer after a firewall
  change (it is now tried again). The agent's whole cost: 13 ticks of CPU in 300 seconds (about
  0.04%), 23 MB resident. Binary delta against the branch this one is built on: amd64
  16,355,488 to 16,449,696 bytes (+92 KiB), arm64 15,138,976 to 15,204,512 (+64 KiB).
- [x] T055 Review round (false alarms first). A listener that rebinds no longer reopens *Port
  exposed*: one missing from a report is kept a day (`gone_at`, migration 0052) and comes back as
  the same listener (first sighting, baseline, acceptance). Two timers: it still alerts for 15
  minutes (`GoneQuiet`), so a rebind changes nothing and a port really closed recovers within
  minutes; back after that, it is connected to again (its old answer is not trusted) and alerts
  again only if it answers and nobody accepted it. `port_closed` stays at the end of the day,
  dated when the port went, so a port that came back within the day was never "closed". A loss of the firewall must be
  read on two agent rounds in a row before it is sent (a file read empty mid-write, `/etc/pve` away
  while its service restarts), and a weakening ends when its files and counts are back. A report
  past 64 files names the directories it cut and nothing in them is "gone" or "fewer"; a Proxmox
  guest's file going with its guest is a change. An accepted port is never connected to (T054's
  "tried again after a firewall change" is reversed: the screen says "Accepted: the server does
  not connect to it"). One connect speaks only for the wildcard binds and the host's address.
  Also: a removed firewall package counts as stopped (`systemd` in the report), relaxed default
  policies count as fewer rules, iptables-services and more firewalld and ufw files are read, a
  lasting UDP socket of the outgoing range is listed, passes are shared between hosts, event keys
  name their file or address, a listener that leaves the outgoing range is tried. The wire
  additions (`systemd`, `truncated`) are `omitempty`; no rule or series changed, so the linux
  package stays at version 8. **Known limits**: the two-round confirmation is the agent's, so an
  agent of before this round sends a dip at once (none was released); what a removed firewall
  leaves is told by an agent that says systemd answered, so a host where systemd does not answer
  (no systemd, a broken bus) still reads as "unknown"; a Proxmox node with more than 64 firewall
  files is not watched for lost guest files beyond the cut; firewalld's `ipsets` and
  `firewalld.conf` are hashed but not counted, so a default zone switched or an ipset emptied is
  a change, not a loss; a port that comes and goes every half hour reopens its incident each time
  it comes back reachable, until someone accepts it; a port closed shows no `port_closed` on the
  chart until a day later (dated when it went); the
  iptables-services and firewalld additions were tested on fixtures only, not on a real RHEL-family
  host (T040 covers that host).
