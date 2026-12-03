# Docker containers

On a host with [the Linux agent](agent.md), Epiak reads the containers of the host's Docker engine:
name, image, state, health, restarts, exits, CPU, memory, network. Nothing is installed or
configured: the `docker` collector is part of the linux package, and the agent finds the engine's
socket by itself. A host with no engine costs nothing more. The decision behind it is
[ADR-0019](../decisions/0019-collect-docker-containers-through-the-agent-as-sub-objects-of-their-host.md).

## What is read

- **The engine**, through its socket, `/var/run/docker.sock` (or rootful Podman's
  `/run/podman/podman.sock`), with `GET` requests to a fixed set of paths only: the version, the container
  list, a container's details, the container events since the last minute, and, for Podman only,
  the details of a container that just stopped, to learn whether a person stopped it. Once a minute;
  only containers that changed are read in detail.
- **Usage**, from the kernel's cgroup v2 files of each running container (CPU time and limit, memory
  without the file cache, memory limit, swap, processes) and its network bytes. Docker's `stats` call
  is never used.
- **Of a container's labels, only** `com.docker.compose.project`, `com.docker.compose.service` and
  Coolify's `coolify.managed`, `coolify.type`, `coolify.applicationUuid`, `coolify.serviceUuid`,
  `coolify.databaseUuid` and `coolify.pullRequestId`.

Each container gets about 15 series while it runs, 6 while it is stopped: `epiak_container_running`,
`epiak_container_exits_total`, `epiak_container_cpu_seconds_total`,
`epiak_container_memory_working_set_bytes` and so on, labelled with the container's name; the image
is on `epiak_container_info` only. `epiak_docker_up` says whether the engine answered. A host shows
at most 150 containers, the running ones first; the rest are counted as "more not shown".

A container keeps its name, and its history, when Compose recreates it with a new id. A Coolify
application keeps one name across deployments (Coolify adds a date to the container's name at each
one, which Epiak leaves out). An exit after a `docker stop` or `docker kill` is told apart from an
exit nobody asked for.

## Where you see them

- **The host's page** has a **Containers** section when the host has a Docker or Podman engine (and
  none when it does not). Its header says the engine and its version, how many containers run and
  how many are stopped, and how many more the agent left out ("3 more not shown"). A row is the
  container's name, a badge only when something needs someone (*Incident*, *Unhealthy*,
  *Restarting*, *Exited*, *Out of memory*, *Vanished*), and its state in words: "running for 3 d",
  "exited 2 h ago with code 137", "stopped 5 h ago". A second line appears only when there is
  something to say: the image as `repository:tag`, the Compose project, its health, the restarts of
  the last 24 hours, and the Coolify resource, as a link, when the container belongs to one. CPU and
  memory sit at the right, read for the whole host in one query. What needs someone is first, then
  what runs, by name, then what is stopped. Above ten containers there is a filter field; above
  thirty the section folds to the ones that need someone, with **Show all**.
- **Containers**, the fourth choice of **Hosts** (beside *List*, *Tree* and *Map*), lists every
  container of every host: the counters are the views (*Need attention*, which it opens on when it
  counts something, *Running*, *Stopped*, *All*), the search finds a name, an image, a host or a
  Compose project, and the rows are grouped under their host. The view and the search are in the
  address (`/hosts?view=containers&show=all&q=web`); the old `/containers` address still opens it.
- **A container's own page** (a row's name, or **Charts** in its menu) has its charts: CPU in cores,
  memory with its limit drawn as a dashed line, network, and the exits and kills for memory.
- **The overview's last 24 hours** has a line for what containers did: an exit nobody asked for, a
  new image behind a name, a kill for memory, a vanishing. They are information, not incidents; one
  line stands for a host, a kind and an hour, so a crash loop is one line.
- **The MCP server** has `list_containers` (read only). It hands back the host, name, image, state,
  health, Compose project and open incident of each container, and never labels, ports, ids or
  environment.

Operators and administrators also see the row's action, and its **···** menu; viewers see the
containers and their charts and nothing to press.

## What opens an incident

| Rule | Opens when | Closes when | Default |
|---|---|---|---|
| Exited | a container stops by itself with an error (an exit nobody asked for) and stays down for a minute | it runs again | high |
| Restart loop | it exits without being asked at least four times in 30 minutes | it has been quiet for 30 minutes | high |
| Out of memory | the kernel killed a process of it for memory (in the last 15 minutes) | 15 quiet minutes | medium |
| Unhealthy | its healthcheck fails for two minutes | it is healthy, or it is gone (Exited takes over) | high |
| Image changed | the image behind a name changed (within the hour) | an hour later | info |
| Docker unreachable | the engine does not answer | it answers again | high |
| Vanished | a container you **expect** is gone from the engine's list | it is back, or you forget it | high |

A `docker stop` (or a `podman stop`) opens nothing. While Docker does not answer, its containers are *unknown*, not
failed: no container incident opens or closes because of it. When the host is down, only the host's
incident opens, and when a Coolify application is stopped, only Coolify's. The thresholds are in the
host's **Thresholds** section like any package's, and can be changed per host.

A host's first report is a silent baseline: containers already stopped or running when the agent
first reads them are not events, and exits are counted from then on.

### Expected containers

A container that is simply gone from a list may be a deployment you meant. Marking one **Expect it**
says the opposite: it should always be there, and if the engine stops listing it, Epiak opens
*Vanished*. **Stop expecting** takes the mark off. A container that is gone and expected keeps its row
until it is back or you forget it; one that is not expected leaves a line in the overview's timeline
and its row goes after 30 days. **Forget**, in the menu of a gone container, removes it now, after a
confirmation; it closes the incident it opened. A container the agent still lists cannot be forgotten.

Marking and forgetting are recorded in the audit log (`container.update`, `container.forget`).

## What is never read

- Environment variables, mounts and volumes, logs, a healthcheck's output, error messages, and every
  other label. Labels often hold secrets (a reverse proxy's passwords, for one): they are dropped as
  the answer is read, before anything else sees them.
- Epiak **cannot start, stop, restart, exec into, pull or change** a container. The agent has no code
  that sends anything but those `GET` requests, and the server has no way to ask it to.

## Podman, rootless engines, older systems

- **Rootful Podman** (`/run/podman/podman.sock`, from `podman.socket`) is read through its
  Docker-compatible API. The socket is **not enabled by default** (not on the Red Hat family, not on
  Ubuntu): run `systemctl enable --now podman.socket`. Without it the agent has no socket to read and
  the host shows no containers, with no message. Podman 5 on AlmaLinux 9 is read the same way as 4.9. Each connection starts a short-lived `podman system service` process, so
  expect one a minute.
  - **`podman stop` is not a crash.** Podman does not log a stop, so the agent asks Podman's own
    record of whether a person stopped the container (`podman stop`, `kill`, `pod stop`, or stopping
    its systemd unit). `podman restart` and a restart policy are told apart by the order of Podman's
    events. This needs **Podman 4.7 or later** (Ubuntu 24.04 has 4.9). On an older Podman an exit
    that ends with 0, 137 or 143 (what a stop leaves) is shown as unknown and not counted, and any
    other exit code is counted as a failure.
  - **Containers removed when they exit** (`--rm`, which Quadlet units use) are gone before anything
    can be asked: a stop of their unit is told from a crash only when the program ends with 0, 137
    or 143.
  - **A pod's infra container** (named `<12 hex>-infra`) is listed like any container; it holds the
    pod's published ports.
  - Health checks, CPU, memory and network work with Podman's systemd and cgroupfs cgroup managers.
    A container whose main process is killed for memory leaves no OOM count (Podman does not log it);
    its exit, not asked for, still shows.
- **Docker and Podman on one host.** One engine is read, never both: the first, Docker then Podman,
  that answers and has containers. A Docker that is installed but stopped, or has no containers, does
  not hide Podman; with containers on both, Docker is read and the Podman ones are not. The
  series `epiak_container_engine_up{engine="docker"|"podman"}` says whether each socket answered
  (only on a host with both sockets), and `epiak_docker_up` whether the engine being read did.
- **Known limit, a kill for memory in a blink:** a container whose child process is killed for memory
  and that exits within about 0.3 seconds may show as a crash with no memory kill counted.
- **Rootless Docker and rootless Podman** (a socket under `/run/user/<uid>/`) are **not read**.
  Their containers do not appear.
- **cgroup v1** (Ubuntu 20.04, Debian 10, hybrid layouts): states, health, exits and images are
  read; CPU, memory and network are not, and the screen says "usage unavailable".
- **Docker older than 20.10** (API 1.41) is not read.
- If `docker.service` is stopped on purpose, the agent does not touch its socket, since systemd would
  start Docker again for it; it reports the engine as down.
- **Docker inside an LXC container** is read by an agent installed in that LXC, not by the Proxmox
  node's agent.

## The cost

Each container is about 11 series on average (15 while it runs with limits, 6 while stopped), and the
list is about 440 bytes per container. Before a package is applied, the host's **package** choice shows
the series it will keep, and how many of them are the containers': they are counted as they are, not
scaled. At most 150 containers per host are read.
