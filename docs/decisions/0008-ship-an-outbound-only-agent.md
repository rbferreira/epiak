---
status: accepted
date: 2026-10-13
decision-makers: maintainer
---

# Ship an outbound-only Linux agent with embedded collectors and host-defined actions

## Context and Problem Statement

The constitution makes the agent an optional extension: everything basic works without it
(checks from the server, scraping of existing exporters). This ADR decides what the agent is, for
the hosts where it is installed. It is the recommended path in v1, because only an agent can:

- collect host metrics without a separate exporter;
- send data from hosts behind NAT or a firewall that the server cannot reach;
- run local checks, defined on the host, in the style of Zabbix `UserParameter`;
- run the remediation actions of ADR-0005.

The agent is also the part of Epiak that runs on every monitored host, so it is where a security
mistake costs the most.

A measurement compared an agent skeleton, the same skeleton with the node_exporter collectors
embedded, and the stock node_exporter. All were built with Go 1.27, statically, from node_exporter
v1.12.1. They ran on a simulated host: a VM with Ubuntu 24.04, 2 vCPUs, 2 GB of memory, 3 disks,
2 network interfaces, and Docker running 3 service containers (462 systemd units).

| Measure | Agent skeleton (HTTPS, TLS, JSON) | Skeleton + embedded collectors | Stock node_exporter |
|---|---|---|---|
| Binary, amd64 / arm64 | 6.7 / 6.1 MB | 14.7 / 13.6 MB | 17.3 / 16.0 MB |
| Memory (RSS) | — | ~19 MB | ~21 MB |
| Series, default collectors | — | 713 | 764 |
| Series, defaults plus systemd | — | 1,742 | 2,138 |

Gathering time with the collectors embedded:

| Collector set | Series | Time per gather |
|---|---|---|
| All 49 default collectors | 713 | 3 ms |
| 9 collectors of the Essential package | 368 | 0.7 ms |
| The same 9 plus systemd | 1,742 | 19 ms |

Two observations shaped the decision:

- The systemd collector alone produced about 1,370 series: one per unit and per state, five states
  for each of the 462 units. That is more than every other collector combined, and it matches the
  maintainer's environment, where systemd unit states were 29% of all series (ADR-0003).
- A first run inside a Linux container gave inflated counts (1,806 series, 83 ms per gather),
  because the container sees part of its Proxmox host's `/sys`. Measurements of the agent must run
  on a VM or a physical host.

## Decision Drivers

* One thing to install per host.
* A compromised Epiak server must not become a way to run arbitrary commands on every host.
* Works behind NAT, with no inbound port on the host.
* Light on the host: memory and binary size at or below the stock node_exporter.
* Simple to install, update and remove (Principle V).

## Considered Options

* An agent with the node_exporter collectors embedded
* An agent running alongside a separately installed node_exporter
* No agent: agentless monitoring only

## Decision Outcome

Chosen option: **an agent with the node_exporter collectors embedded**, outbound-only, for Linux.

### Platforms

Linux on amd64 and arm64 (ADR-0002), as a static binary with a systemd unit. Windows and macOS are
on the backlog; until then they are monitored without an agent.

### Collection

- The agent embeds the collectors of `github.com/prometheus/node_exporter/collector` as a library.
  Only the package `internal/agent/collect` imports it, enforced in CI as in ADR-0004. The version
  is pinned in `go.mod`.
- The monitoring package assigned to the host decides which collectors run, so unneeded collectors
  cost nothing. The agent then drops, series by series, what the package does not keep, before
  sending.
- The stock systemd collector is not used by the default packages. A small collector of Epiak's own
  reports only failed units: one series per failed unit, and none when all is well. The packages
  spec defines it.
- Metrics are sent in the Prometheus remote-write format (Principle IV).
- If the server cannot be reached, the agent keeps data on its disk, bounded to 2 hours or 64 MB,
  whichever comes first, and sends the oldest data first when the connection returns. Past the
  bound, the oldest data is dropped and the gap is reported.

### Connection and enrollment

- **Outbound only.** The agent opens no port. It connects to the server over HTTPS (TLS 1.3) and
  keeps one connection open, through which the server sends requests (run an action, update).
- **Enrollment** follows a one-command install. The admin clicks "Add host" and gets a command
  like this one:

  ```
  curl -fsSL --pinnedpubkey 'sha256//<server key hash>' https://epiak.example.com/install.sh \
    | EPIAK_URL=https://epiak.example.com EPIAK_TOKEN=<token> EPIAK_PIN=<server key hash> sh
  ```

  - The token is single-use, expires after 1 hour, and the server keeps only its hash.
  - The server key hash in the command pins the server's TLS key, so the install is safe even with
    a self-signed certificate. With a certificate from a public authority, the pin is not needed.
  - The script detects the architecture, downloads the agent binary from the server, checks its
    SHA-256, installs the systemd unit and starts it.
  - On first contact, the agent exchanges the token for a **client certificate** signed by Epiak's
    own certificate authority. The token is then dead. From there on, the agent authenticates with
    that certificate (mutual TLS).
  - The certificate is renewed automatically before it expires. Removing a host in the UI revokes
    its certificate.
- **Liveness.** The server treats the agent connection like a check on the host: no contact for
  60 s opens an incident (ADR-0005). A ping check on the same host tells "agent stopped" apart from
  "host down".

### Actions and local checks

Actions (remediation) and local checks are defined **on the host**, in YAML files under
`/etc/epiak/actions.d/`. The binary never changes to add one.

```yaml
actions:
  restart-nginx:
    run: systemctl restart nginx
    timeout: 30s

checks:
  mail-queue:
    run: /usr/local/bin/count-mail-queue.sh
    every: 60s
```

- The agent reads the directory at start and again when a file changes. Actions and checks then
  appear in the UI under the host.
- **A file is ignored if anyone other than root can write to it** (owner, group or other write
  permission, on the file or its directory). The agent reports the ignored file to the server.
- **The server sends only a name.** There are no arguments and no free text: what runs is exactly
  the `run` line in the file. An unknown name is refused, and the refusal is recorded.
- An action has a timeout. Its exit code and the first 4 KiB of its output go back to the server
  and into the audit log, with who or which incident triggered it.
- A local check runs at its own interval. Exit code `0` is up, anything else is down. If its output
  is a number, it is also recorded as a gauge.
- Actions are never created or edited from the server. This was weighed and rejected: it would make
  anyone who controls the Epiak server root on every host.

### Privileges

In v1 the agent runs as **root**. This keeps installation and actions simple: restarting a service
needs root, and nothing extra has to be configured. The risk is limited by the rules above:

- the agent opens no port, so nothing on the network can reach it directly;
- it runs only what root wrote on the host;
- it authenticates the server by its pinned key or public certificate, and itself by a client
  certificate.

Running the agent as an unprivileged user, with a minimal root helper for actions, is on the
backlog.

### Updates

- The UI lists agents older than the server, with an update button per host and an "update all"
  button.
- A switch turns on **automatic updates**, off by default. When on, an update of the server rolls
  out to agents in two waves: a small first wave, then the rest once the first wave is healthy.
- An update downloads the new binary, checks its SHA-256, keeps the current one as `.prev`, and
  restarts. If the new agent does not connect back within 60 s, it is rolled back to `.prev`
  automatically, and the failure is shown in the UI.
- The server accepts agents of its own version and of the previous minor version, so updating the
  server never disconnects agents that have not been updated yet.

### Non-goals and backlog

- Windows and macOS agents.
- An unprivileged agent with a minimal root helper for actions.
- Arguments for actions.
- Uninstall from the UI; v1 documents a one-line uninstall.

### Consequences

* Good, because each host needs one install, and the agent with all its collectors is smaller and
  lighter than the stock node_exporter alone.
* Good, because collectors not needed by the monitoring package do not run at all: the Essential
  set gathers in 0.7 ms against 3 ms for the defaults, and 19 ms with the stock systemd collector.
* Good, because the agent works behind NAT and firewalls, with no inbound port.
* Good, because an attacker who controls the Epiak server can only trigger actions that root
  already wrote on each host.
* Bad, because adding an action means editing a file on each host. Users with many hosts need their
  own tool to distribute the file (Ansible, a script, the VM image).
* Bad, because the agent runs as root. A defect in the agent is a defect with root's power. The
  lack of an open port and the name-only actions reduce this; the unprivileged agent is on the
  backlog.
* Bad, because Epiak runs its own certificate authority for agents, with renewal and revocation to
  get right.
* Bad, because the node_exporter collectors are a second large dependency to keep updated,
  isolated in `internal/agent/collect`.

### Confirmation

- CI fails if any package outside `internal/agent/collect` imports node_exporter.
- The release benchmark measures the agent's binary size and memory against the stock node_exporter
  of the pinned version. The agent must not be larger or heavier.
- A test opens the agent's listening sockets: there are none.
- An enrollment test: a token works once, fails the second time, and fails after 1 hour. A wrong
  server key hash makes the install stop before downloading anything.
- An action file writable by group or other is ignored and reported. A request for an unknown name
  is refused and recorded. A request can never change the command that runs.
- An update to a binary that fails to connect rolls back to `.prev` within 60 s.
- An agent of the previous minor version connects to a newer server.
- With the server unreachable for 1 hour, no data is lost; past the bound, the oldest data is
  dropped and the gap is reported.

## Pros and Cons of the Options

### Agent with embedded collectors

* Good, because it is one install, and the collector choice happens at the source.
* Bad, because the collectors become Epiak's dependency to update.

### Agent alongside node_exporter

* Good, because the agent stays smaller, and node_exporter updates are independent.
* Bad, because every host needs two installs and two updates, and node_exporter always produces
  its full set of series, to be filtered afterwards: 2,138 on the simulated host with systemd, and
  about 2,265 per host in the maintainer's environment.

### No agent

* Good, because nothing is installed on the hosts.
* Bad, because it cannot reach hosts behind NAT, cannot run local checks or actions, and needs
  node_exporter installed anyway for host metrics. It remains supported, as the constitution
  requires, but not as the recommended path.

## More Information

- Decided in the design interview on 2026-10-13: embedded collectors, host-defined actions,
  Linux only, button updates with an automatic switch, root in v1.
- The enrollment flow follows the common one-command install pattern, with two additions: the
  server key is pinned in the command, and the token is exchanged for a client certificate.
- Related: ADR-0002 (Go, static binaries), ADR-0004 (dependency isolation), ADR-0005 (incidents and
  auto-remediation), ADR-0006 (license; node_exporter is Apache-2.0).
- Revisit if users ask for Windows, or if actions with arguments become a common need.
