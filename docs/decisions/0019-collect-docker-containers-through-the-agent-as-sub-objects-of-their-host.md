---
status: accepted
date: 2026-11-29
decision-makers: maintainer
---

# Collect Docker containers through the agent, as sub-objects of their host

Decided by the maintainer on 2026-11-29; the design was delegated and is recorded here.

## Context and Problem Statement

A Docker host is a black box to Epiak today. The agent sees `dockerd` among its known services
(`internal/agent/collect/services.go`) and nothing behind it: no container list, no exits, no
restart loops, no per-container CPU or memory. The backlog's item *Docker and Podman* (#137, `v2`)
was promoted by the maintainer on 2026-11-29, and the design was delegated.

ADR-0017 had put Docker and Podman among future discovery plugins and said they would wait for a
decision on plugins that run on the agent. A Docker engine is reached through a unix socket on its
own host, and reading that socket is root on that host: a plugin on the server could only read it if
the socket were exposed over the network, which nobody should do.

A study of a comparable open-source product (AGPL-3.0, read for ideas only) showed the
pitfalls to avoid: a relational row per container per minute, two Docker API calls per container per
minute (inspect and `stats`), history broken at every recreation because rows key on the container
id, and incidents that expire on a timer while the container is still down.

This ADR decides how containers are collected, what they are in Epiak's model, and where the line
of what the agent may do with the Docker socket is drawn. Spec 081 builds it in three parts.

## Decision Drivers

* No new component to install per host: the agent already runs as root on every Linux host
  (ADR-0008, Principle V).
* The agent's budget: 25 MB of memory, 1% of a core at 60 s, a binary no larger than the stock
  node_exporter (ADR-0011).
* A compromised server, or a bug, must not be able to drive Docker through the agent (ADR-0008:
  a compromised server must not become a way to run commands).
* History survives a recreation: Compose and Coolify replace containers with new ids.
* Unknown is never zero: an unreadable engine or file says "unknown", not "stopped" or "0 bytes".
* Containers must not flood the Hosts list, the 500-host budget, or the incident list: one stopped
  application must be one incident.

## Considered Options

* **A. A `docker` collector built into the agent, reading the engine socket through a GET-only
  allow-listed client and usage from cgroup v2 files; containers as sub-objects of their host**
  (chosen).
* **B. A separate collector container per host with a filtering socket proxy** (that product's design).
* **C. Scraping cAdvisor or a Docker exporter as targets.**
* **D. Every container a host**, as Coolify resources are.
* **E. As A, but with per-container usage from the engine's `stats` endpoint.**
* **F. A server-side discovery plugin (ADR-0017) reading the Docker API remotely.**

## Decision Outcome

Chosen option: **A**, because it adds nothing to install, fits the agent's budget, keeps every
answer of the engine on the host until it is reduced to a fixed set of fields, and places containers
in the dependency model without making them hosts.

### Collection

- The agent's `docker` collector is part of the **linux** monitoring package. It is on wherever the
  package is; on a host with no engine socket it emits nothing and costs nothing. There is nothing to
  configure.
- Sockets tried, in order: `/var/run/docker.sock` (rootful Docker), `/run/podman/podman.sock`
  (rootful Podman's Docker-compatible API).
- **The client is GET-only and allow-listed**: `/version`, `/containers/json`,
  `/containers/{64-hex id}/json`, `/events`. It has no way to send another method or path; the
  allow-list is a tested function. No `exec`, `attach`, `logs`, `start`, `stop`, `kill`, `pull`,
  `stats`, `images` or `system` call exists in the agent.
- Each round (60 s, inside an **8 s budget** with 2 s per call): list every container; read the
  container events since the last round with `since` and `until` (the engine answers and ends,
  without streaming); inspect only the containers whose id, state or health hint changed or that
  an event named, plus all of them every ten rounds. A round that runs out of budget, or an engine
  that does not answer, emits `epiak_docker_up 0` and nothing else.
- **Usage comes from cgroup v2 files**, found through `/proc/<pid>/cgroup` of the container's main
  process: `cpu.stat`, `cpu.max`, `memory.current`, `memory.stat`, `memory.max`,
  `memory.swap.current`, `memory.events`, `pids.current`; network bytes from `/proc/<pid>/net/dev`,
  not for containers on the host's network. **No `stats` call is ever made.**
- An exit preceded by a `kill` or a `stop` event was asked for through the API (`docker stop` logs
  `kill`, `die`, `stop`); any other `die` is an exit nobody asked for. The engine keeps a bounded
  backlog of events (256 in Docker's daemon), so when the events are missing a restart is still
  counted from the container's changed start time, and how it exited is "unknown".
- Before connecting to Docker's socket the agent asks systemd whether `docker.service` is loaded
  and stopped; if so it does not connect, since `docker.socket` would start Docker again.
- The first round is a **silent baseline**: counters start at zero, a container already stopped has
  no "asked for or not" verdict. The image behind each name and how each container last exited are
  kept in the agent's state directory, so an image changed while the agent was down is seen and a
  container down before an agent restart stays down.

### Identity and data

- A container is known **by name, never by id**. Two refinements: a Swarm task by its service and
  slot (`api.2`), and a Coolify application container by its name without the deployment stamp
  Coolify adds at every deployment (`<uuid>-20261129T101530` → `<uuid>`, verified in Coolify's
  source). During a rolling update the newest container holds the name.
- **Measurements are Prometheus series** over the existing remote-write path: about 15
  `epiak_container_*` series per running container and 6 per stopped one, plus `epiak_docker_up`,
  `epiak_docker_containers` and `epiak_docker_containers_omitted`. Labels are `container` (and
  `mode` for CPU); the image and the Compose project and service appear only on
  `epiak_container_info`. **No id, state or exit code is ever a label.**
- **A cap of 150 containers per host**, running ones first; the rest are counted in
  `epiak_docker_containers_omitted` and shown as "N more not shown".
- **The container list travels in `agentproto.Results.Containers`**, complete each time, sent when it
  changes and after every connection, versioned (`v: 1`). Fields: names, id, image and image id,
  state, health, start, finish, restart count and policy, network mode, exit code and whether it
  was asked for, OOM-killed, ports, and the allow-listed labels.
- **Never read or sent**: environment variables, mounts and volumes, `State.Error`, the healthcheck's
  output, logs, and every label but `com.docker.compose.project`, `com.docker.compose.service`,
  `coolify.managed`, `coolify.type`, `coolify.applicationUuid`, `coolify.serviceUuid`,
  `coolify.databaseUuid` and `coolify.pullRequestId`. The decoding structs simply have no field for
  the rest; event attributes, which carry every label, are reduced to the name.

### Model and incidents

- A container is **a sub-object of its host**: a `containers` table on the server and an engine
  object `container:<host>/<name>` whose parent is `host:<host>`, so a host that is down silences
  its containers. Containers are not hosts: they do not enter the Hosts list, the host budget, the
  health score or ping checks.
- A container that carries a Coolify resource's uuid is linked to that resource and stays quiet
  under it: the Coolify resource is the root incident, since it was there first.
- Alert rules are package thresholds where a window fits and engine states where a state fits:
  a restart loop and an OOM kill are windows that close themselves; unhealthy and exited with an
  error stay open until the container recovers; an image change and a vanished container are
  information. Spec 081 lists them with their defaults.

### Package delivery

Adding a collector to the linux package would make every agent already deployed refuse its next
package (an agent refused a collector it did not know, and kept its old package). From this version:

- every agent announces the collectors it runs in the `Epiak-Agent-Collectors` header;
- the server sends each agent only the collectors it announced, and to an agent without the header
  only the eleven collectors every earlier agent runs;
- an agent skips and logs a collector it does not know instead of refusing the package.

This is a feature announcement, like the uninstall and scan features of specs 059 and 070, rather
than a comparison of version numbers: development builds have no number, and the announcement stays
right whatever the next collectors are.

### Relation to other decisions

- **ADR-0003 (collection model)**: containers follow the agent's 60 s collection and the same
  retention ladder; nothing new is stored outside the TSDB except the current list.
- **ADR-0008 (agent)**: the agent stays outbound-only and still runs no command for the server. The
  Docker socket is read only, through four GET paths, and no protocol request names a Docker path:
  the server cannot ask the agent to do anything with Docker.
- **ADR-0011 (budget)**: see the costs below; the linux package's cost estimate must include the
  containers (spec 081, part 3).
- **ADR-0017 (plugins)**: this amends its follow-up 5 for Docker and Podman. A local engine is read
  by the agent's built-in collector, not by a plugin; the question of plugins that run on the agent
  stays open for other sources.

### Cost per host

Estimates, to be measured on a real Docker host before the release (spec 081, SC-005):

| Measure | 30 containers, 25 running | Notes |
|---|---|---|
| Engine calls per round | 2 (list, events) + inspects of what changed | all 30 inspected every 10 rounds |
| Files read per round | about 250 small files | 9 per running container |
| Agent CPU | well under 0.1% of a core | the round is a few milliseconds of I/O; measured: not yet |
| Agent memory | under 1 MB more | the inspect projections and the state |
| Agent binary | +204 KiB on amd64 (16.05 → 16.26 MB, measured) | standard library only; arm64 15.0 MB; stock node_exporter 17.3 / 16.0 MB |
| Series | about 400 | 15 × 25 + 6 × 5 + 3; the linux package alone is about 120 |
| TSDB on disk | about 1.2 MB per host per day raw | 2.06 B per sample (ADR-0004) |
| Server memory | about 0.5 MiB per host | 1.25 KiB per active series; 100 such hosts ≈ 50 MiB |

At the cap, 150 running containers make about 2,250 series, under the default limit of 10,000 per
host.

### Consequences

* Good, because a Docker host shows its containers, their usage, exits and restarts with nothing more
  to install or configure.
* Good, because the agent cannot change anything in Docker by construction, and the secrets a
  container's environment and labels hold never leave the host.
* Good, because history follows a container through recreations and Coolify deployments.
* Good, because the per-container cost is a few file reads, not API calls that grow with the host.
* Bad, because the agent reads the Docker socket as root: a flaw in the agent's own decoding of the
  engine's answers is a flaw in a root process. The answers are capped (8 MiB for the list, 1 MiB per
  inspect, 4 MiB for the events) and decoded into fixed structs, and symbolic links are not followed
  in the files read.
* Bad, because **rootless Docker and rootless Podman are not read**: their sockets live under
  `/run/user/<uid>/` and belong to a user's own namespace. They get no container data in this version.
* Bad, because **rootful Podman** works through its Docker-compatible API but is less proven: its
  socket activation starts a `podman system service` process at every connection (one a minute), and
  its events depend on Podman's events backend; when they are missing, restarts are inferred from
  start times and exits stay "unknown".
* Bad, because on **cgroup v1** (Ubuntu 20.04, Debian 10, hybrid layouts) there is no usage: state,
  health, exits and image only. A fallback to `stats` can come later if someone asks.
* Bad, because a host running more than 150 containers sees only 150.
* Bad, because a container started with `docker run` without `--name` gets a random name and is a new
  object each time: it is shown, never expected.

### Confirmation

- Tests (spec 081): the allow-list refuses every path but the four; the client sends only GETs; an
  answer past its cap is an error; the list carries none of the environment, mounts, free text or
  other labels of the recorded answers; the first round is silent; a `docker stop` is told from a
  crash; a restart is counted without events; cgroup v1 gives no usage series; an engine that fails
  gives `epiak_docker_up 0` only; a stopped `docker.service` is not connected to; the cap leaves the
  stopped containers out first; an agent from before the header gets the package without `docker`,
  and an agent skips a collector it does not know.
- Before the release: the collector run against a real Docker host and a real Podman host, and the
  ADR-0011 agent benchmark repeated on a Docker host.

## Pros and Cons of the Options

### A. Built into the agent, GET-only, cgroup files

* Good, because nothing new to install, one code path, and the cost does not grow with API calls.
* Bad, because a root process parses the engine's answers (mitigated by caps and fixed structs).

### B. A collector container with a socket proxy

* Good, because privileges are split: only the proxy touches the socket, and it projects answers.
* Bad, because two more containers on every host, a second agent to update, and a design that fits a
  container-per-host product, not a single static agent already running as root.

### C. cAdvisor or a Docker exporter

* Good, because no code of Epiak's own.
* Bad, because one more thing to install and update per host, hundreds of series per container
  without a package to choose them, and no exits, health or "asked for" verdict.

### D. Every container a host

* Good, because every host feature would apply at once.
* Bad, because dozens of rows per Docker host in the Hosts list, the host budget, the health score and
  the ping checks; and a container is not a machine.

### E. Usage from `stats`

* Good, because it works on cgroup v1 too.
* Bad, because one call per running container per round, up to a second each on some engines: the
  cost that grows with the host.

### F. A server-side plugin

* Good, because it reuses ADR-0017's sandbox.
* Bad, because it needs the Docker API exposed over the network, which is remote root on the host.

## Amendment, 2026-11-29: Podman (decided by the maintainer)

A test on a real machine (Docker 29.1, Podman 4.9.3, rootful) found two defects, and the maintainer
decided to fix them. This amends two lines of the decision above; the rest stands. The detail is
spec 081, "Podman" (FR-040 to FR-044).

- **The allow-list has a fifth path, for Podman only**:
  `GET /v<digits.dots>/libpod/containers/{64-hex id}/json`, an exact tested pattern, never a general
  libpod pass-through, with the same caps and timeouts, decoded to one field (`State.StoppedByUser`).
  Why: Podman's events carry no `stop` (its compatible and its own event streams were both checked), so
  `podman stop` looked like a crash and would have fired *restart loop* and *exited with an error*.
  Podman's own record of who stopped the container is the only evidence, and it is read only for
  containers that died in the round and are still stopped. It is a read of one container's state,
  like the fourth path; the argument of ADR-0008 (the server cannot ask the agent to do anything with
  the engine) is unchanged.
- **One engine at a time, chosen by whether it has containers.** Sockets were tried in order and the
  first that existed won, so a Docker installed and stopped hid a running Podman. Now every present
  socket is asked; the engine read is the first that answers and has containers (else the first that
  answers). With containers on both, Docker is read and Podman is not: the alternative, reading
  both, needs an engine in every container's name and key, in the list and in every series, for a
  host that is rare. `epiak_container_engine_up{engine}` says what each socket did, on hosts with
  more than one.
- **Unknown stays unknown.** On Podman a die that nothing settles (before 4.7, no `StoppedByUser`; a
  container removed by `--rm`) is counted only when its exit code is none a stop leaves (not 0, 137
  or 143), and never called asked for.
- Rootless Podman remains unread.

## More Information

- Design input: the core comparison study of 2026-11-29 (sections E.1 and F), against Epiak's code.
- Coolify's container labels and names were read in Coolify's source (`bootstrap/helpers/docker.php`,
  v4.x): resources are labelled `coolify.<type>Uuid`, and an application's container name gains a
  `-YYYYMMDDTHHMMSS` stamp at every deployment unless it keeps a consistent name.
- Docker's daemon keeps the last 256 events in memory (`daemon/events/events.go`, `eventsLimit`);
  `docker stop` logs `kill`, then `die`, then `stop` (`daemon/stop.go`, `daemon/kill.go`).
