# Feature Specification: Docker containers as first-class objects

**Feature Branch**: `docker-1` (part 1), then one branch per part

**Created**: 2026-11-29

**Status**: In progress: parts 1, 2 and 3 built (Podman amended on 2026-11-29); release to do (T009, T034)

**Input**: Backlog item *Docker and Podman* (#137, `v2`), promoted by the maintainer on 2026-11-29,
who delegated the design. Design input: the core comparison study of 2026-11-29 (sections E.1 and
F), checked against the code.

**Decisions this spec builds on**: [ADR-0019](../../docs/decisions/0019-collect-docker-containers-through-the-agent-as-sub-objects-of-their-host.md)
(the decision, its alternatives, security and costs), ADR-0003, ADR-0004, ADR-0005, ADR-0008,
ADR-0011, ADR-0017 (amended by 0019); spec 005 (packages), spec 012 (Coolify reader), spec 059 and
070 (agent features announced in a header), spec 077 and DESIGN.md §4 (the list pattern).

## What is wrong today

1. A Docker host is a black box: the agent reports `dockerd` among its known services and nothing
   else. A container in a restart loop, killed for memory or unhealthy is invisible until the service
   it backs fails a check.
2. The linux package's collector list goes unchanged to every agent, and an agent refused a package
   naming a collector it does not know (`internal/agent/collect/collect.go`, before this spec): adding
   any collector would leave every agent one version behind on its old package.

## User stories

### US1: A Docker host shows its containers, with nothing to set up (P1)

An administrator whose host runs Docker sees, on the host's page, its containers: name, image,
state, health, since when, restarts, CPU, memory and network, and the Compose project they belong to.
Nothing is installed or configured: the agent finds the engine's socket. A host without Docker shows
nothing about containers and costs nothing more.

**Acceptance**:
1. A host with Docker and the agent shows its containers within two minutes of the agent's update.
2. A host without an engine socket has no container series at all.
3. A container recreated by Compose (new id, same name) keeps its charts' history.
4. A Coolify application keeps one container object across deployments, whose names differ.

### US2: A container that fails opens one incident, and closes it when it recovers (P1)

A container that exits on its own, loops on restarts, is killed for memory or turns unhealthy opens
an incident with that reason. A `docker stop` opens nothing. A container that is down stays an open
incident until it runs again; a restart loop closes once it has been quiet for its window.

**Acceptance**:
1. `docker stop web` opens nothing; `kill -9` of the container's main process from the host's shell
   (not through Docker), with no restart policy, opens *exited with an error* for `web`.
2. A container restarting three times in 30 minutes opens *restart loop*, which closes by itself
   after 30 quiet minutes.
3. A host that goes down opens one incident, the host's; its containers are quiet under it.
4. A Coolify application that stops opens the Coolify resource's incident; its container is quiet
   under it.
5. Docker itself not answering opens *Docker unreachable*; its containers are unknown, not failed,
   and no container incident opens or closes because of it.

### US3: Containers across every host, in one list (P2)

**Containers** lists every container of every host, in the list pattern of spec 077: counters as
views (*Need attention*, *Running*, *Stopped*, *All*), a search, rows grouped by host, the state and
the reason in words. A row opens the container's charts.

### US4: What Epiak never reads is said plainly (P1)

The guide and the screen say what is collected and what is never read: environment variables,
mounts, logs and labels other than Compose's and Coolify's are never read; Epiak cannot start, stop
or change a container. Rootless Docker and rootless Podman are not read, and the guide says so.

## Requirements

### Part 1: agent and protocol

- **FR-001** Every agent announces the collectors it runs in `Epiak-Agent-Collectors`. The server
  sends each agent only the collectors it announced; to an agent without the header, only the
  eleven every earlier agent runs (`agentproto.LegacyCollectors`). This holds at the hello and on
  every package change.
- **FR-002** An agent skips and logs a collector it does not know, and applies the rest of the
  package, instead of refusing the package.
- **FR-003** The `docker` collector reads `/var/run/docker.sock`, then `/run/podman/podman.sock`.
  No socket: no series. Before connecting to Docker's socket it asks systemd whether
  `docker.service` is loaded and inactive or failed; if so it does not connect (socket activation
  would start Docker) and counts that engine as down. One engine is read at a time, chosen as
  FR-040 says; `epiak_docker_up` is 0 only when no present engine can be read.
- **FR-004** The engine client sends only `GET`, only to `/version`, `/containers/json`,
  `/containers/{64-hex id}/json` and `/events`, and, to a Podman engine only, a fifth path,
  `/v<digits.dots>/libpod/containers/{64-hex id}/json` (amended on 2026-11-29, FR-041); any other
  path is refused before a connection is used. It speaks the engine's API version, at least 1.41 and at most 1.47 (an engine whose oldest
  version is newer is spoken to in that one). Answers are capped (64 KiB version, 8 MiB list, 1 MiB
  inspect, 4 MiB events); an answer past its cap is an error. 2 s per call, 8 s per round; past the
  round's budget the round fails. The fifth path has the same caps and timeout; its answer is
  decoded to one field, `State.StoppedByUser`.
- **FR-005** Of the engine's answers only these fields are decoded: id, names, image, image id,
  created, state, the health hint of the status text, ports and the allow-listed labels from the
  list; state (status, pid, exit code, OOM-killed, started, finished, health status), restart count,
  network mode, restart policy, image id and configured image from an inspect; type, action, actor id
  and the name attribute from an event. Allow-listed labels: `com.docker.compose.project`,
  `com.docker.compose.service`, `coolify.managed`, `coolify.type`, `coolify.applicationUuid`,
  `coolify.serviceUuid`, `coolify.databaseUuid`, `coolify.pullRequestId` (plus the Swarm service and
  slot, read for the name only, never sent). Environment, mounts, `State.Error`, health logs and other
  labels are never decoded.
- **FR-006** Usage comes from cgroup v2 files found through `/proc/<pid>/cgroup` (`0::` line) under
  `/sys/fs/cgroup`; network bytes from `/proc/<pid>/net/dev` without `lo`, not for the `host`, `none`
  and `container:` network modes. No `stats` call. Files are opened without following symbolic
  links and capped at 64 KiB.
- **FR-007** Without cgroup v2 (no `cgroup.controllers`), or when a file cannot be read, the usage
  series are absent, never zero. The list says `cgroup_v2: false`.
- **FR-008** An engine that does not answer, an API older than 1.41, a round past its budget, or a
  list of containers none of which can be inspected: `epiak_docker_up 0` and no other series (but
  `epiak_container_engine_up` on a host with several engine sockets), and no list is sent (the
  server keeps the last one).
- **FR-009** A container's name is its engine name, except: a Swarm task is `<service>.<slot>`; a
  container with `coolify.managed=true` whose name ends in Coolify's deployment stamp
  (`-YYYYMMDDTHHMMSS`, or 12 digits) is named without it. Two containers with one name: the newest
  holds it, the other keeps its engine name (with 12 characters of its id if that is taken too).
- **FR-010** Series (labels `container`, and `mode` for CPU; the server adds `host`):

  | Series | Type | When |
  |---|---|---|
  | `epiak_docker_up` | gauge | every round on a host with a socket: 1 when the engine read answered |
  | `epiak_container_engine_up{engine}` | gauge | every round, only on a host with more than one engine socket |
  | `epiak_docker_containers`, `epiak_docker_containers_omitted` | gauge | engine read |
  | `epiak_container_info{container,image,compose_project,compose_service}` | gauge 1 | every container |
  | `epiak_container_running` | gauge 0/1 | every container; paused is 0 |
  | `epiak_container_exits_total` | counter | every container: exits not asked for, from 0 at the agent's start |
  | `epiak_container_oom_kills_total` | counter | every container: the larger of `memory.events` `oom_kill` growth and the engine's `oom` events, from 0 |
  | `epiak_container_healthy` | gauge 0/1 | running, with a healthcheck past `starting` |
  | `epiak_container_started_timestamp_seconds` | gauge | running |
  | `epiak_container_cpu_seconds_total{mode=user\|system}` | counter | running, cgroup v2 |
  | `epiak_container_cpu_limit_cpus` | gauge | running, with a CPU limit |
  | `epiak_container_memory_working_set_bytes` | gauge | running: `memory.current` − `inactive_file` |
  | `epiak_container_memory_limit_bytes` | gauge | running, with a limit |
  | `epiak_container_swap_bytes`, `epiak_container_pids` | gauge | running, when the file exists |
  | `epiak_container_network_{receive,transmit}_bytes_total` | counter | running, own network |
  | `epiak_container_last_exit_code` | gauge | not running, has exited |
  | `epiak_container_exit_requested` | gauge 0/1 | not running, when known how it exited |
  | `epiak_container_image_changed_timestamp_seconds` | gauge | after the image behind the name changed |

  15 series per running container with limits, 6 per stopped one.
- **FR-011** Exits come from the events between two rounds (`since`, `until`). A `die` preceded by a
  `kill` or a `stop` of the same container, or followed by a `stop`, was asked for; any other `die`
  counts in `epiak_container_exits_total`. When the events cannot be read, a running container whose
  start time changed with no `die` seen counts one exit, and how it exited is unknown. The first round
  is a baseline: no events read, counters at 0, a stopped container has no `exit_requested`.
- **FR-011a** (Podman) The exit rules of FR-011 differ for Podman, whose events have no `stop`; see
  FR-041.
- **FR-012** At most `agentproto.MaxContainers` (150) containers per host get series and a place in
  the list, running first, then by name; the others are counted in `epiak_docker_containers_omitted`
  and the list's `omitted`.
- **FR-013** `Results.Containers` carries the complete list (`agentproto.ContainerReport`, `v: 1`)
  when it changed since it last reached the server and after every connection. A server from before
  this spec ignores it. The server keeps the last list per host (`agent_containers`), ignores a list
  of an unknown version and cuts one past the cap.
- **FR-014** The agent keeps in its state directory (`docker.json`) each container's image id and how
  it last exited, forgetting a container not seen for 30 days. An agent that restarts still knows
  that `db` was stopped on purpose, and that `web`'s image changed.
- **FR-015** The linux package (version 5) names `docker`; its keep rule `epiak_.*` already keeps the
  series.

### Part 2: server model, API, incidents

- **FR-020** A `containers` table (migration `0048`): host, name, engine name, id, image, image id,
  Compose project and service, Coolify kind and uuid, ports, state, health, started, finished, exit
  code, exit asked for, OOM-killed, restart count, first seen, last seen, gone at, `expected` (a
  person's switch, default off). `container_hosts` keeps, per host, what the agent last said of its
  engine (kind, version, cgroup v2, omitted), which stored list was applied, and when
  `epiak_docker_up` was last seen. Both are filled from `agent_containers` (`internal/containers`):
  at start for every host whose stored list was not applied yet (an installation upgraded from
  part 1), and after each list the agent sends. Matched by (host, name). A name absent from a
  complete list (`omitted` 0) is gone (`gone_at`, state `gone`); absent from a list that left some
  out, its state is `unknown`. A gone row is removed 30 days after it went, never while it has an
  open incident; a host whose engine has not been seen for 30 days loses its rows and its stored
  list (FR-027).
- **FR-021** Engine objects, from `containers.Store.Nodes`, for every host with a row in
  `container_hosts`: `docker:<host>` (parent `host:<host>`, high, confirmed after 120 s) and
  `container:<host>/<name>` for each container not gone, or gone and expected, or gone with an open
  incident (parents `docker:<host>`, and the linked Coolify resource's host, FR-024; high, confirmed
  after 120 s so a recreation between two rounds is not a vanishing). A linked container is `Quiet`.
  A container's place in the hosting chain is its host's: its parents lead to the host, and the
  host's own parents (a Proxmox node, a Coolify server) follow; nothing more is stored.
- **FR-022** A package threshold that names the `container` label (`labels: [container]`) has its
  series parented on `container:<host>/<name>` as well as on the host, so a host, an engine or a
  Coolify resource that is down holds it. Two package fields say what a **missing series** means,
  designed once for this spec and spec 087:
  - `held_while: <PromQL>`: while the expression returns a series whose labels are all in the
    missing series' labels, the series is held: its incident neither closes nor changes. The
    container rules use `epiak_docker_up == 0`, since the agent sends nothing else while Docker is
    down. A failed query of the guard holds too (a failed query is not missing data).
  - `missing: no_data | recovered | removed` (default `no_data`): how an incident closes once the
    series has been missing for the threshold's duration and nothing holds it. Spec 087's
    `kernel_fault`, `reboot_required` and `security_updates` are `recovered` (their series end when
    the condition does); the container rules whose series exist for every listed container are
    `removed` (missing with Docker up means the container went away).
- **FR-023** Rules and their defaults, in the linux package (**version 7**), each with
  `labels: [container]`, `held_while: epiak_docker_up == 0`, and their catalog texts
  (`notify_name_linux_<name>`, `notify_reason_threshold_linux_<name>`, `threshold.name.linux_<name>`):

  | Rule | Expression | Op, value | Default | Missing | Closes |
  |---|---|---|---|---|---|
  | `container_restart_loop` | `round(increase(epiak_container_exits_total[30m]))` | `>` 2 | high, `for_s` 0 | removed | after 30 quiet minutes |
  | `container_exited` | `max by (host, container) ((epiak_container_last_exit_code > 0 and on (host, container) epiak_container_exit_requested == 0) or epiak_container_running * 0)` | `>` 0 | high, `for_s` 60 | removed | when the container runs again (the expression returns 0: a real recovery) |
  | `container_oom_killed` | `round(increase(epiak_container_oom_kills_total[15m]))` | `>` 0 | medium, `for_s` 0 | removed | after 15 quiet minutes |
  | `container_unhealthy` | `1 - epiak_container_healthy` | `>` 0 | high, `for_s` 120 | no_data | when healthy; a container that stops has no health, and *exited* takes over |
  | `container_image_changed` | `time() - epiak_container_image_changed_timestamp_seconds < bool 3600` | `>` 0 | info, `for_s` 0 | removed | one hour after the change |

  Two rules of the first draft are **engine states**, not thresholds, because each is the state of an
  object other things depend on:
  - *Docker unreachable* is `docker:<host>` failing: reported every minute from
    `epiak_docker_up` (0 fails, 1 passes, absent reports nothing), reason `@docker_unreachable`.
    A threshold's series is an object of its own; the containers need a parent that fails.
  - *Vanished* is `container:<host>/<name>` failing while the container is gone from a complete
    list and `expected` is on, reason `@container_vanished`; it closes when the name is back or the
    person forgets it. Every vanishing, expected or not, is a timeline entry (FR-026).
  Container objects are reported only while `epiak_docker_up` is 1: a stale list says nothing.
  An exit with the OOM flag is *exited* (code 137) and, separately, *OOM-killed*; the "killed for
  memory" wording is the OOM rule's, not a second reason on *exited*.
- **FR-024** Coolify link: a container whose `coolify.<kind>Uuid` (the kind from `coolify.type`, or
  the first of application, service, database present) equals the uuid of a host's `coolify_id`
  (`application/<uuid>`, `service/<uuid>`, `database/<uuid>`) is linked to that host. A uuid is
  unique, so the server's host is not compared (the agent's host and the Coolify server's host can
  be two objects until spec 069 joins them). A wrong, missing or unknown label is "not linked",
  never an error. The link is computed when the nodes are built, not stored.
- **FR-025** API (see `contracts/rest-api.yaml`), read access: `GET /hosts/{name}/containers`,
  `GET /containers` (every host, with `view` and `q`), `GET /containers/counts`,
  `GET /containers/events` (the overview's timeline). The two writes, `PATCH
  /hosts/{name}/containers/{container}` (`expected`, operator) and `DELETE
  /hosts/{name}/containers/{container}` (forget a gone one, operator; `container_present` when it is
  still listed), are built in the store (`SetExpected`, `Forget`) and routed in part 3 with their
  screen, since every write needs one; until then nobody can turn `expected` on, and *Vanished*
  opens nothing. Part 3 adds `GET /hosts/{name}/containers/{container}/charts`. Both writes tell the
  engine at once (`Changed`), so an expected container becomes an engine object, and a forgotten one
  stops being one.
- **FR-026** One-off container happenings go to `host_events` (no new table), at most one per
  container, kind and hour (the count kept in the row), at most 60 a host an hour together with the
  agent's: `container_image_changed` (detail `container`, `image`), `container_exited` (an exit
  nobody asked for: `container`, `exit_code`, `restarts`), `container_oom_kill` (`container`,
  `exit_code`), `container_vanished` (`container`, `image`). The first list of a host is a baseline:
  no entries. Chart events draw them on the host's charts; the probable cause offers them as
  `event` candidates for an incident on the host, and, for an incident of a container, only that
  container's (an image change in the hour before is the typical one).
- **FR-027** Decisions on the rest of Epiak:
  - **Hosts list, overview, counters, health score, host budget**: containers are sub-objects and
    count nowhere. The overview's rows come from hosts, checks and targets; an open container rule
    counts in its host's alerts, as any threshold of the host does.
  - **Dependency tree and network map**: containers are not drawn. Both are built from hosts and
    their dependencies; the dependency graph of the engine holds them (cause, AI read it).
  - **SLA and availability report**: nothing, unless asked.
  - **MCP and the AI context document**: names, states, images, health, Compose project and the
    open incident only; never labels, ports, ids or environment (part 3 adds the MCP tool on
    `GET /containers`).
  - **Retention**: a container's series follow the TSDB retention; its row goes 30 days after it is
    gone (FR-020); its timeline entries follow the history retention of `host_events`.
  - **A host that stops having Docker**: the agent sends no `epiak_docker_up`; the engine is
    `unknown` in the API, the objects are not reported (their state is unknown), the rows keep
    their last state with their last seen, and open container incidents close by their `missing`
    rule. After 30 days without the engine, the rows and the stored list go.

### Part 3: screens

- **FR-030** Host page: a **Containers** section (list pattern, spec 077) when the host has a list:
  name, image, state in words, since, restarts, CPU and memory sparklines; "N more not shown" when
  the agent left some out; "usage unavailable (cgroup v1)" when the list says so. A row opens the
  container's charts (charts with `for: container` and a `$container` placeholder in the linux
  package), and holds the *expected* switch.
- **FR-031** A **Containers** screen with every host's containers (US3), reachable from the nav.
- **FR-032** The linux package's cost estimate counts the containers (ADR-0011: the cost is shown
  before a package is applied).
- **FR-033** Strings in en and pt-BR; tokens only; colour only on what needs someone; 390 px without
  sideways scroll.

## Podman (amendment, 2026-11-29)

A test on a real machine (Docker 29.1 and Podman 4.9.3, rootful, Ubuntu 24.04) found two defects,
and the maintainer decided to fix them, which amends FR-004 and ADR-0019. Everything below was
checked on that machine unless it says otherwise.

- **FR-040 Which engine.** Every present engine socket is asked each round (a stopped Docker is not
  touched, FR-003). The engine read is the first, in the order Docker, Podman, that answers and
  lists at least one container; when none lists any, the first that answers. The engine already
  being read goes first, so it keeps its place while it has containers. Consequences: Docker only
  or Podman only is read as before; Docker stopped or unused next to a Podman that runs containers
  reads Podman; with containers on both, Docker is read and Podman is not (one engine per host, so
  names stay unique and the list has one `engine`; the guide says it). Changing engine starts a new
  baseline: exits and events start from zero, as after an agent restart. Per engine honesty:
  `epiak_container_engine_up{engine}` (docker, podman) says whether each socket answered, emitted
  only when the host has more than one socket, so single-engine hosts have no new series;
  `epiak_docker_up` stays "the engine read answered", so a Docker stopped on purpose beside a working
  Podman raises no *Docker unreachable*.
- **FR-041 Stop is not a crash.** Podman 4.9 emits `die` and `cleanup` and nothing else for
  `podman stop`; its compatible events and its own `/libpod/events` are the same (libpod only spells
  `die` as `died`). `podman kill` does emit `kill`, and `podman restart` emits `restart` before the
  `die`, while the restart policy emits it after. So, on Podman:
  1. a `kill`, or a `restart` before the die, means asked for (no request to Podman);
  2. a `restart` after the die is the restart policy at work: the exit was nobody's request;
  3. any other die is settled, if the container is still stopped, by Podman's own inspect,
     `GET /v4.0.0/libpod/containers/{id}/json`, whose `State.StoppedByUser` is true for `podman stop`,
     `kill`, `pod stop` and a stopped systemd unit. Podman added the field in 4.7 (absent from
     4.6.0, present in 4.7.0: read in Podman's source), where it is `omitempty`, so a missing field
     means false from 4.7 on and means nothing before: below 4.7 the inspect is not asked;
  4. what is still open (before 4.7, a container already removed by `--rm`, one running again with no
     restart event) is judged by the exit code of the die: 0, 137 and 143 (clean, SIGKILL, SIGTERM)
     are what a stop leaves, so they stay **unknown** (not counted, `exit_requested` absent); any
     other code is the program's own failure and counts. Unknown is never counted nor called asked
     for.
  The choice of the fifth path over no new path: nothing in Podman's events says "stop" (checked on
  both streams), so a die with no kill cannot be told from a crash without Podman's record. The
  libpod inspect is asked only for containers that died in the round, still stopped, and not asked
  for, once each, and decoded to that one flag.
- **FR-042 Docker keeps its rules.** On Docker nothing changes: the `restart` event is read only for
  Podman (Docker logs it after the start, where it would hide the next crash), and the libpod path is
  never sent.
- **FR-043 Facts checked.** Healthchecks work (the status text and the inspect carry the
  health; `epiak_container_healthy` follows). Usage is read through `/proc/<pid>/cgroup`, so it
  works under Podman's systemd cgroup manager (`/machine.slice/libpod-<id>.scope`) and cgroupfs
  (`/libpod_parent/libpod-<id>`). An OOM kill of a process while the container lives is counted from
  `memory.events`; a container whose main process dies of OOM is gone before the cgroup can be read,
  Podman 4.9 emits no `oom` event and its inspect says `OOMKilled: false`, so only the exit
  (137, not asked for) shows. A pod's infra container is an ordinary container in Podman's
  compatible list (named `<12 hex>-infra`, no label or field marks it) and is listed like the
  others; it holds the pod's published ports. A Quadlet or other `--rm` container is removed when it
  dies: its exits are counted under FR-041 (4) and its series end when it is gone; `systemctl stop`
  of its unit ends with 137 or the program's own code, so a stop is told from a crash only when the
  program exits 0, 137 or 143.
- **FR-044 Rootless.** Rootless Podman (a socket under `/run/user/<uid>/podman/`) is not read, as
  before: the agent would have to find and enter other users' sessions, a decision for a spec of its
  own. The guide says so.

Not verified: Podman 5.x (the field and events are expected to be the same; the version gate is
`>= 4.7`), Podman before 4.7 (read from Podman's source only, the machine has 4.9.3), rootless,
and the libpod inspect on a very large pod.

## Success criteria

- **SC-006** On Podman, `podman stop` leaves `epiak_container_exits_total` unchanged and
  `exit_requested 1`; a crashing container counts once per crash; a Docker stopped on purpose does
  not hide Podman (tested on a real machine, 2026-11-29).
- **SC-001** On a Docker host with Compose projects, every container shows within two minutes, and
  a recreation keeps the history (tested on a real host before release).
- **SC-002** `docker stop` opens no incident; a crash loop opens one *restart loop*; a stopped
  Coolify application opens one incident, Coolify's.
- **SC-003** None of the environment, mounts, logs or non-allow-listed labels of a real host's
  containers appears in the agent's requests to the server (checked by capturing a results body).
- **SC-004** An agent already deployed keeps applying its package after the server is updated
  (tested: an agent of the previous release against this server).
- **SC-005** The ADR-0011 agent benchmark on a Docker host with 30 containers stays within the
  budget; the binary delta is recorded in ADR-0019.

## Tasks

### Part 1: agent and protocol (this branch)

- [x] T001 `agentproto`: `HeaderCollectors`, `LegacyCollectors`, `Package.For`; `ContainerReport`,
  `Container`, `ContainerLabels`, `MaxContainers`, `Results.Containers`; tests (old and new readers).
- [x] T002 Server: the stream keeps the agent's announced collectors; the package at the hello and
  on every change is cut to them; tests for an old agent and a new agent against this server.
- [x] T003 Agent: announce `collect.Known()`; skip an unknown collector; `SetDocker`; systemd
  `UnitState`; tests.
- [x] T004 `internal/agent/docker`: allow-listed GET client, projections, events, cgroup v2 and
  network readers, names, exits, cap, state file, series; tests against recorded answers and a fake
  cgroup tree in `testdata/`.
- [x] T005 Agent wiring: the collector in the round, the list sent on change and after a connection.
- [x] T006 Linux package version 5 with `docker`; `packages.Collectors`.
- [x] T007 Server keeps the last list per host (migration `0046_agent_containers.sql`,
  `Service.Containers`); test.
- [x] T008 ADR-0019, this spec, the guide (en, pt-BR).
- [x] T009a Podman amendment (FR-040 to FR-044): the engine choice, the libpod path, the tests with
  recorded answers (`internal/agent/docker/podman_test.go`, `testdata/api/*podman*`,
  `libpod-inspect-*`), a real-machine run on Docker 29.1 and Podman 4.9.3.
- [ ] T009 Before release, on a real host (the lab has no Docker): run the agent of this branch on a
  Docker host with a Compose project, a container with a healthcheck, one with `--restart always`
  that exits 1, and one with a memory limit that allocates past it; compare the series and the list
  with `docker ps`/`docker inspect`; `docker stop` one and check `exit_requested 1`; stop
  `docker.service` with `docker.socket` active and check the agent does not start it; then the same
  on a Podman host (rootful socket). Record the results here and the measured costs in ADR-0019.

### Part 2: server model, API, incidents

- [x] T020 Migration `0048_containers.sql`: `containers` and `container_hosts` (FR-020), filled from
  `agent_containers` at start (`SyncAll`) and after each list (`agentsrv.Config.ContainersSaved`);
  matching by (host, name); gone, unknown and removal rules (`Prune`). `internal/containers`.
- [x] T021 Engine objects `docker:<host>` and `container:<host>/<name>` (FR-021) from
  `containers.Store.Nodes`, joined in `cmd/epiak/monitoring.go`; reported by `containers.Monitor`
  from `epiak_docker_up`. The hosting chain needs nothing stored: a container's parents lead to its
  host and on to the host's own.
- [x] T022 Thresholds of FR-023 in `linux.yaml` (package version 7) with their catalog texts;
  container series parented on the container object; `missing` and `held_while`
  (`thresholds.Absence`), also applied to spec 087's rules (FR-022).
- [x] T023 *Vanished* for expected containers as an engine state; timeline entries in
  `host_events` for image changes, exits, OOM kills and vanishings (FR-026), served by
  `GET /containers/events` and drawn on the host's charts.
- [x] T024 Coolify link (FR-024) by uuid when the nodes are built. **Not verified on a real Coolify
  host** (the lab has none): a wrong label is "not linked"; check `docker inspect` of an
  application, a service and a database before the release (with T009).
- [x] T025 The read API of FR-025 with its error codes in the catalog; the store's `SetExpected` and
  `Forget` with tests; their routes, audit entries (`container.update`, `container.forget`) and
  screen are part 3's (T031).
- [x] T026 Probable cause: container events as `event` candidates, the container's own for an
  incident of a container (FR-026); `hostOf` keeps a container on its own host.

### Part 3: screens

- [x] T030 Charts for containers: `for: container` and `$container` in `internal/packages` (as
  Proxmox's `node`/`guest` and Coolify's `server`/`resource`), linux package charts: CPU, memory and
  limit, network, restarts. `GET /hosts/{name}/containers/{container}/charts`; the host's own page
  leaves them out; a container's page (`/hosts/{name}/containers/{container}`) draws them.
- [x] T031 Host page Containers section (FR-030), model in `*Model.ts` with vitest tests.
  Route `PATCH /hosts/{name}/containers/{container}` (`containers.Store.SetExpected`, operator,
  audit `container.update`) and `DELETE …` (`Forget`, operator, audit `container.forget`, then
  `Changed` so the engine drops the object), each listed in `web/app/src/api/screens.json` with this
  section; the overview's timeline reads `GET /containers/events`.
- [x] T032 Containers screen (FR-031), nav entry, e2e test in `web/app/e2e/` (`containers.spec.ts`,
  with the API's answers mocked: the e2e server has no Docker). The nav entry is in the side bar
  after Hosts, labelled "Docker" (the bar is 66 px wide; "Containers" does not fit), named
  "Containers" everywhere else; on a phone it is under "More".
- [x] T033 Package cost estimate with containers (FR-032): `container_series` in the package preview;
  a container's series are counted as they are, not scaled by the lab VM's ratio.
- [x] T035 MCP tool `list_containers` (FR-027): read only, names, states, images, health, Compose
  project and open incident; never labels, ports, ids or environment.
- [x] T036 The overview's timeline reads `GET /containers/events`: one line per host, kind and hour,
  at most 12 lines.
- [x] T037 The guide (`docs/guide/docker.md`, pt-BR): the screens, the rules, expected containers,
  the known limits of Podman 4.9 and of two engines on one host.
- [ ] T034 Strings in both locales (done); lab gate; screenshots; release; tick SC-001…SC-005;
  close #137.
