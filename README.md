<div align="center">

<img src="docs/images/banner.svg" alt="Epiak" width="720">

**Monitoring for servers, networks and services that explains what broke, in one binary that fits a Raspberry Pi.**

[![License: Apache-2.0](https://img.shields.io/badge/license-Apache--2.0-blue.svg)](LICENSE)
[![Release](https://img.shields.io/github/v/release/rbferreira/epiak)](https://github.com/rbferreira/epiak/releases)
[![Go](https://img.shields.io/badge/go-1.27-00ADD8.svg)](go.mod)

English | [Português (Brasil)](README.pt-BR.md)

</div>

![Epiak overview: hosts, checks and open incidents on one screen](docs/images/overview.png)

Epiak (Old Tupi *epîak*, "to see, to look") watches hosts, services and the network, opens one
incident per outage instead of one alert per symptom, and remembers how the last one was fixed.
It looks for the middle ground between the big systems (Zabbix, Prometheus, Checkmk) and the small
ones (Beszel, Uptime Kuma): the depth of the first, the weight and the simplicity of the second.

## Why Epiak

**One binary, secure from the first start.** The server is a single static Linux binary with the
web interface, the time-series database and the configuration database inside. It serves HTTPS
from the first start (a self-signed certificate until you give it another), and the reference
profile for 50 hosts is 1 vCPU and 512 MB of memory.

**It reads what you already run.** Native, read-only readers for Proxmox VE and Coolify; Windows
through `windows_exporter`; any Prometheus-format exporter; and sandboxed WebAssembly plugins for
other sources (UniFi is one). The query API is Prometheus-compatible, so Grafana connects with no
plugin.

**It finds things and draws the map.** Network discovery of the ranges you register, a network map
by subnet, dependencies derived automatically (guests depend on their node, services on their
host), and one incident per outage that lists everything the outage took down.

**It remembers.** When an incident resolves, Epiak drafts what happened; a person adds the cause
and the fix, and the next failure of that object shows "last time, this fixed it". A probable
cause is proposed by rules, with no AI. Optionally, a model of your choice (a local one through
Ollama works) writes summaries and a second probable cause whose claims each cite the facts they
rest on, and an MCP server lets assistants read the same context. With the Epibot plugin you can
also ask in your own words, and let an agent look into a host you gave it access to: it runs only
what Epiak's own rules call reading, and a repair is a plan that waits for your yes
([Epibot](docs/guide/epibot.md)).

**Five years of history in little disk.** Detail fades in steps as data ages; minimums, maximums
and availability counts stay exact. In the benchmark of [ADR-0011](docs/decisions/0011-set-the-resource-budget.md),
500 hosts with the Essential package take about 16.5 GB for five years. The interface is in
English and Brazilian Portuguese.

## What it isn't

- **Containers are watched, not managed.** The agent reads a host's Docker containers (state,
  restarts, exits, usage, with their screen, charts and incidents), but Epiak cannot start, stop or
  restart one, keeps no container logs, and reads rootful Podman with known limits and rootless
  engines not at all ([Docker containers](docs/guide/docker.md)).
- **Not a log collector.** It stores metrics, check results and incidents, not logs.
- **The agent is Linux-only and runs as root.** Windows machines are read through
  `windows_exporter`, with no agent and no actions. An unprivileged agent is planned.
- **Checks run from the server, and from agents you allow.** A network check can also run from the
  agents of hosts whose `/etc/epiak/vantage.yaml` allows it, combined with a rule (down when all
  fail, or when any fails). There is no fleet of probes around the world: the vantages are your
  own hosts.
  (Hosts you name can stand for "the network is fine", so a network outage does not open an
  incident per service.)
- **Not a hosted service.** You run it, on your own machine.
- **Not high availability.** One server, with backups and a way to restore or move them.

## Try it in two minutes

`epiak demo` starts the real server on a made-up homelab with months of history. Nothing is
installed and nothing leaves the machine ([details](docs/guide/demo.md)).

```sh
# Download epiak-linux-amd64 (or -arm64) from the latest release, then:
chmod +x epiak-linux-amd64
./epiak-linux-amd64 demo          # prints http://127.0.0.1:8080 and a password, once
```

## Install

Prebuilt files are on the [releases page](https://github.com/rbferreira/epiak/releases): the server
and the agents for Linux (amd64 and arm64), with `SHA256SUMS`. A container image is published too.

```sh
# Container: set both passwords (12+ characters). The data lives in the volume.
docker run -d --name epiak --restart unless-stopped -p 8443:8443 \
  -e EPIAK_ADMIN_PASSWORD='choose-a-long-password' \
  -e EPIAK_BACKUP_PASSWORD='another-long-password' \
  -v epiak-data:/var/lib/epiak \
  --sysctl net.ipv4.ping_group_range="0 65534" --cap-drop ALL --cap-add NET_RAW \
  ghcr.io/rbferreira/epiak:v0.2.2
# then open https://<this machine>:8443 and sign in as admin
```

```sh
# Binary: server and agents for the machine's architecture, from the release v0.2.2
sudo install -d /var/lib/epiak/agents
sudo cp epiak-agent-linux-* /var/lib/epiak/agents/
sudo env EPIAK_ADMIN_PASSWORD='…' EPIAK_BACKUP_PASSWORD='…' ./epiak-linux-amd64 --data-dir /var/lib/epiak
```

To build from source (Go 1.27.4 and Node 22): `make ui && make release VERSION=v0.1.0`, or
`docker compose up -d --build` after `cp .env.example .env`.

The [installation guide](docs/guide/install.md) covers bare metal, VM, LXC, Docker and Coolify,
the service unit, the first sign-in, installing agents and upgrading. To have an AI assistant do
it all, hand it [INSTALL-WITH-AI.md](INSTALL-WITH-AI.md).

## What you get

### Incidents that say what happened and what worked last time

One incident per outage, one conversation per incident (Telegram, email, ntfy, Discord, Slack or
a signed webhook), flapping folded into one "unstable" incident, reminders until someone says
"I'm on it", maintenance windows, escalation, routing and on-call schedules. Quiet hours on a
channel hold the quieter notices at night. Each incident shows its timeline, the probable cause,
and the fix that worked before; taking it starts a watch, with no model, that says whether the
fix held.

![An open incident with its probable cause and the last fix](docs/images/incident.png)

### Hosts, with history as long as you keep it

Host pages with charts from a minute to five years, the metrics the packages keep, presence
history, latency, and disk-full forecasts shown only when the problem is close. Pin charts, write
PromQL in Explore, or let Epiak turn a question into a query for you to review.

The agent also reads the host's Docker or Podman containers (state, restarts, exits, usage, with
their own screen and incidents), a health list (updates and reboot pending, swap, clock, how the
last shutdown ended, kernel faults) and the listening ports and firewall: a new port that the
server can reach opens an incident until someone accepts it.

![Containers, a view of Hosts: every container of every host, what needs someone first](docs/images/containers.png)

![A host page: health checks, listening ports and firewall, containers and charts](docs/images/host.png)

### Discovery and the network map

Register a range and Epiak scans it without root (ICMP, TCP, mDNS, NetBIOS, reverse DNS), also
passively and from agents on other segments. The Found list identifies devices (vendor, type,
name), suggests checks and a package, and links an object seen by several sources into one. The
map shows hosts and found devices by subnet, in tree and radial views.

![The network map of a subnet](docs/images/network-map.png)

![The Found list: devices to monitor, with what Epiak suggests](docs/images/discovery.png)

### One list for everything

Hosts, checks and objects in a list you can search, filter by label, save as a view, and act on
many at once (disable, remove).

![The hosts list](docs/images/hosts.png)

### Insights

How incidents behaved against the previous period: time to recover, time to take, how often a fix
did not hold, noise avoided, and tuning suggestions drawn from your own history. A health report
and a weekly check-up can be sent on a schedule.

![The Insights screen](docs/images/insights.png)

### A knowledge base tied to what is monitored

Notes, runbooks and links hang from objects, labels and the dependency graph, so a runbook for
every `role=db` host reaches the right incidents. Drafts are written for you; confirmed knowledge
is always written by a person.

![The knowledge base](docs/images/knowledge.png)

### Status pages, the phone and the wall

A public status page shows only the chosen objects under names you typed, with a 90-day strip. The
incident flow is designed for a phone and installs as an app; a panel mode serves a TV.

![A public status page](docs/images/status-page.png)

![An incident on a phone](docs/images/phone-incident.png)

### And also

Ping, TCP, DNS, HTTP(S) (with an expectation on a JSON value), certificate and internet-speed
checks, tried with **Test** before they are saved and, if you allow it, run from agents too; local checks and actions on hosts
(with a verify-after-action and read-only diagnostics); alert rules in PromQL and threshold
backtests; encrypted backups, off-site targets (S3-compatible and SFTP), restore and moving to
another machine; the whole configuration as YAML; users, roles, API tokens and an audit log;
remote-write from Prometheus; an external heartbeat.

## Architecture

```mermaid
flowchart LR
  subgraph Server["epiak (one static binary)"]
    UI["Web UI"]
    API["REST, Prometheus-compatible query API, MCP"]
    TSDB[("Time-series DB")]
    SQL[("SQLite: configuration, incidents, knowledge")]
    Eng["Checks, incident engine, discovery"]
    Host["Plugin host (wazero sandbox)"]
  end
  Agents["Linux agents"] -- "mTLS, outbound only" --> Server
  Exp["Prometheus exporters, windows_exporter"] --> Server
  Rd["Proxmox VE, Coolify readers"] --> Server
  Plug["WebAssembly plugins, e.g. UniFi"] --> Host
  Server --> Notif["Telegram, email, ntfy, Discord, Slack, webhooks"]
  Graf["Grafana, PromQL clients"] --> API
  Ast["AI assistants (MCP)"] --> API
```

## Resource budget

Measured on every release and published in [ADR-0011](docs/decisions/0011-set-the-resource-budget.md).
Both profiles use the defaults: checks every 30 s, collection every 60 s, raw data for 15 days,
five years in total.

| Profile | Monitored | Machine for the server | Peak memory limit | Disk, five years (with backups) |
|---|---|---|---|---|
| Small | 50 hosts, Essential package | 1 vCPU, 512 MB, 8 GB disk | 384 MiB | 6 GB |
| Standard | 500 hosts, Essential package | 2 vCPUs, 2 GB, 40 GB disk | 1.5 GiB | 30 GB |

The Linux agent uses about 19 MB of memory and its binary is 14.7 MB.

## Security in brief

- HTTPS from the first start; agents authenticate with mutual TLS, and only dial out.
- Passwords are hashed with Argon2; roles and API tokens; an audit log of sign-ins and changes.
- Secrets (channel passwords, tokens) are stored encrypted and never shown again; backups are
  encrypted.
- Plugins run in a WebAssembly sandbox and need approval for the hosts they reach.
- Text that comes from monitored hosts is fenced as data before it reaches a model or an MCP
  client. AI is off until an administrator chooses a provider.
- Two-factor sign-in with an authenticator app (required of administrators on a new
  installation), a list of sessions, and the password asked again before sensitive changes.
- The agent runs as root in this version (see [What it isn't](#what-it-isnt)).

Report a vulnerability as described in [SECURITY.md](SECURITY.md).

## Documentation

| Topic | English | Português (Brasil) |
|---|---|---|
| Index of all guides | [docs/README.md](docs/README.md) | [docs/README.md](docs/README.md) |
| The web interface | [ui](docs/guide/ui.md) | [ui](docs/guide/pt-BR/ui.md) |
| Installing and starting | [install](docs/guide/install.md) | [instalação](docs/guide/pt-BR/install.md) |
| Accounts, two-factor and sessions | [accounts](docs/guide/accounts.md) | [contas](docs/guide/pt-BR/accounts.md) |
| Collecting metrics, Grafana | [collecting](docs/guide/collecting.md) | [coleta](docs/guide/pt-BR/collecting.md) |
| Checks | [checks](docs/guide/checks.md) | [checagens](docs/guide/pt-BR/checks.md) |
| Incidents and notifications | [incidents](docs/guide/incidents.md) | [incidentes](docs/guide/pt-BR/incidents.md) |
| Proxmox VE and packages | [packages](docs/guide/packages.md) | [pacotes](docs/guide/pt-BR/packages.md) |
| Coolify | [coolify](docs/guide/coolify.md) | [coolify](docs/guide/pt-BR/coolify.md) |
| Docker containers | [docker](docs/guide/docker.md) | [contêineres](docs/guide/pt-BR/docker.md) |
| Windows | [windows](docs/guide/windows.md) | [windows](docs/guide/pt-BR/windows.md) |
| Network discovery | [discovery](docs/guide/discovery.md) | [descoberta](docs/guide/pt-BR/discovery.md) |
| Plugins | [plugins](docs/guide/plugins.md), [writing one](docs/plugins/guide.md) | [plugins](docs/guide/pt-BR/plugins.md), [escrever um](docs/plugins/pt-BR/guide.md) |
| Probable cause, AI and MCP | [ai](docs/guide/ai.md) | [ia](docs/guide/pt-BR/ai.md) |
| Backups and moving | [backups](docs/guide/backups.md) | [backups](docs/guide/pt-BR/backups.md) |
| Architecture decisions | [docs/decisions](docs/decisions/) | |
| Visual language | [DESIGN.md](docs/design/DESIGN.md) | |

## How it is built

Nothing is built before it is written down: a [constitution](.specify/memory/constitution.md) of
principles no decision may violate, [architecture decision records](docs/decisions/) for every
structural choice, and a [specification](specs/) for every feature, written before the code. The
[ideas that set Epiak apart](docs/what-makes-epiak-different.md) and what is still open are
tracked in the open.

## License

Apache License 2.0. See [LICENSE](LICENSE) and [NOTICE](NOTICE).
