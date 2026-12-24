<div align="center">

<img src="docs/images/banner.svg" alt="Epiak: monitoring that explains what broke" width="720">

**It tells you what broke, what went down with it, and what fixed it last time.**<br>
One binary, on your own machine. Small enough for a Raspberry Pi.

[![License: Apache-2.0](https://img.shields.io/badge/license-Apache--2.0-blue.svg)](LICENSE)
[![Release](https://img.shields.io/github/v/release/rbferreira/epiak)](https://github.com/rbferreira/epiak/releases)
[![Go](https://img.shields.io/badge/go-1.27-00ADD8.svg)](go.mod)

**English** · [Português](README.pt-BR.md) · [Website](https://epiak-project.rafalab.dev) · [Docs](docs/README.md)

</div>

![Epiak overview: hosts, checks and open incidents on one screen](docs/images/overview.png)

Epiak (Old Tupi *epîak*, "to see, to look") is open-source monitoring for a homelab or a mid-size
infrastructure. It watches Linux and Windows machines, Proxmox VE, Docker, Coolify, your network and
anything that speaks Prometheus, and it is built on one idea: **one incident per outage, not one
alert per symptom**. It looks for the middle ground between the big systems (Zabbix, Prometheus,
Checkmk) and the small ones (Beszel, Uptime Kuma): the depth of the first, as light and as simple as
the second.

## One outage, one message

A hypervisor restarts in the middle of the night. Most monitoring pages you once for every VM on it,
every service in those VMs and every certificate behind them, and leaves you to work out which alert
is the cause and which are echoes.

Epiak knows what depends on what. Its agent on the node says the machine is going down for a
restart, so you get one line:

> 🔄 pve1 restarted: away from 10:21 to 10:25 (4 min). With it: web1, db1, cache1, app1, app2 and 3 more.

When the node does not come back, one incident says what is down and what went with it:

> 🔴 The host pve1 is down · +2 affected<br>
> no reply to ping<br>
> Also affected: guest-a, guest-b

And when Epiak has seen the problem before, the message brings the answer with it:

> 🟠 The http check of web-01 is failing<br>
> HTTP 503, expected 200-299<br>
> Probable cause: db-01, which it depends on, opened incident #41 2 min earlier (connection refused)<br>
> Last time: restarted nginx

The cause comes from rules, with no AI. The fix is the one a person confirmed the last time.

## Try it in two minutes

One command starts the real server on a made-up homelab with three months of history (Linux, amd64
or arm64):

```sh
curl -fsSL https://epiak-project.rafalab.dev/demo.sh | sh
```

The [script](https://epiak-project.rafalab.dev/demo.sh) downloads the latest release, checks it
against the release's `SHA256SUMS` and runs `epiak demo`, which prints an address on `127.0.0.1` and
a password, once. Nothing is installed: Ctrl+C stops the demo and removes its folder
([details](docs/guide/demo.md)).

## What you get

In the order you will meet it: connect what you run, be told when it breaks, find out why, look
back, and keep it safe.

### It reads what you already run

- **Linux agent** (amd64 and arm64, systemd or OpenRC): metrics, failed services, Docker and Podman
  containers, listening ports and firewall, pending updates and reboots. It only dials out, over
  mutual TLS.
- **Proxmox VE and Coolify**, read natively and read-only. Windows through `windows_exporter`, and
  any Prometheus exporter or remote write.
- **Checks** from the server or from your own agents: ping, TCP, DNS, HTTP(S) with an expectation on
  a JSON value, certificates and internet speed.
- **Network discovery and a map.** Register a range and Epiak scans it without root, names what it
  finds, suggests checks, and draws the network as a tree of dependencies or by subnet.
- **Dependencies it works out by itself.** Guests depend on their node, services on their host, a
  check on the machine its connection lands on.
- **Plugins** in a WebAssembly sandbox for everything else (UniFi ships with every release), and a
  Prometheus-compatible query API, so Grafana connects with no plugin.

<p align="center">
<img src="docs/images/network-map.png" alt="The network map: what depends on what, and the devices found on the network"><br>
<sub>The network map: what depends on what, and what was found on the network</sub>
</p>

### Alerts you can live with

- **One incident per outage**, listing everything the outage took down, in one conversation on
  Telegram, email, ntfy, Discord, Slack or a signed webhook.
- **A restart is one line, not a storm**, when the machine's agent announces it. A machine that is
  meant to be off most of the time (set as On demand) stays silent.
- **Noise folded away.** Flapping becomes one "unstable" incident, and reminders stop when someone
  says "I'm on it".
- **The right person, at the right hour.** Routing rules, on-call rotation, escalation, quiet hours
  and maintenance windows (now, once, weekly, monthly or by cron).

### An answer, not only an alarm

- **A probable cause, from rules** that read the timeline and the dependencies: a change made just
  before, a host it depends on, a metric out of its usual range. When the rules find nothing, Epiak
  says nothing rather than guess.
- **"Last time, this fixed it."** When an incident that mattered ends, Epiak drafts what happened.
  You add the cause and the fix once, and they come back the next time that host or check fails.
- **Runbooks that find their incident.** Notes hang from hosts, labels and dependencies, so the note
  about every `role=db` machine reaches the right outage.
- **Did the fix hold?** Take an incident and Epiak watches the same condition until it has held for
  a while, and tells you if it breaks again first.

<p align="center">
<img src="docs/images/incident.png" alt="An incident: the probable cause by rules, a model's answer with its evidence, and the watch on the fix"><br>
<sub>An incident: the cause by the rules, a model's second opinion with its evidence, and the watch on the fix</sub>
</p>

### History, reports and the wall

- **Five years of history on a small disk.** Detail fades in steps as data ages; minimums, maximums
  and availability counts stay exact, so a report on last year is as exact as one on yesterday.
- **Only what is worth keeping.** A package per kind of machine collects about 100 series for a
  Linux host instead of 350 or more, and shows the disk it will cost before you apply it.
- **Availability and SLA reports** by host or label, as CSV or PDF. The time Epiak itself was away
  is shown as not measured, never as uptime.
- **Insights from your own history**: time to recover, fixes that did not hold, noise avoided, and
  "disk full in about 6 days" only when it is close.
- **Status pages, the phone and the TV.** A public status page with the names you choose, an
  incident flow that installs as a phone app, and a panel mode for a screen on the wall.

### Yours to run

- **Everything is editable on screen**, and the whole configuration is also a YAML file.
- **Encrypted backups** with off-site copies (S3-compatible or SFTP), restore, and moving to another
  machine.
- **Users, roles, two-factor sign-in, API tokens and an audit log.**
- **English and Brazilian Portuguese**, three looks, light and dark.

<p align="center"><a href="https://epiak-project.rafalab.dev/#screens">Every screen, light and dark, on the website</a></p>

## AI, if you want it, and never behind your back

Epiak works with no AI at all. Turn it on and a model of your choice (a local one through Ollama
works) writes summaries and a second probable cause whose claims cite the facts they rest on, an MCP
server lets your assistant read the same context, and the **Epibot** plugin answers questions, looks
into a host and proposes repairs ([Epibot](docs/guide/epibot.md)).

Monitoring reads text that anyone on a monitored machine can write: an error message, a log line, a
label. So the design assumes that a model can be fooled, and puts Epiak's own rules or a person
between the model and anything that changes:

- **What a host says is data.** Failure reasons, check and command output and host labels are fenced
  as data before a model or an MCP client reads them.
- **The model proposes, Epiak decides.** What Epibot would change in your monitoring waits for your
  yes on a card that Epiak builds from the objects themselves. On a host, Epiak's rules classify
  every command: what only reads runs, a repair waits for a person, and what destroys data or locks
  people out never runs, whoever approves.
- **Off until you say so.** AI is off until an administrator chooses a provider, and Epibot enters a
  host only where an administrator gave it an access, host by host.

Two exceptions, both yours to choose: an administrator can let safe repairs (restarting a service,
for example) run alone on a host, which is never the default, and an outside assistant can write
through MCP if you give it a token allowed to write. We planted instructions in a monitored host and
ran four models against them, and none obeyed: [the test and its limits](docs/planted-text-test.md).

## Small on purpose

The server is one static binary with the web interface, the time-series database and the
configuration database inside. It serves HTTPS from the first start.

| Profile | Machine for the server | Disk limit for five years, with backups |
|---|---|---|
| **Small**: 50 hosts | 1 vCPU, 512 MB, 8 GB disk | 6 GB |
| **Standard**: 500 hosts | 2 vCPUs, 2 GB, 40 GB disk | 30 GB |

Both profiles use the Essential package and the defaults: checks every 30 s, collection every 60 s,
raw data for 15 days, five years in total. The limits are in
[ADR-0011](docs/decisions/0011-set-the-resource-budget.md), and a benchmark runs both profiles
against them on every release. The Linux agent is a 17 MB file that uses about 20 MB of memory.

## What it isn't

- **Not a log collector.** It keeps metrics, check results and incidents, not logs.
- **Not a container manager.** It watches Docker and Podman containers (rootful only), and cannot
  start, stop or restart one ([Docker containers](docs/guide/docker.md)).
- **Not a hosted service, and not high availability.** One server that you run, with backups and a
  way to restore or move them.
- **No probes around the world.** Checks run from the server and from the agents you allow: they
  start from your own hosts.
- **The agent is Linux-only and runs as root.** Windows is read through `windows_exporter`, with no
  agent and no actions. An unprivileged agent is planned.

## Install

```sh
# Container: set both passwords (12+ characters). The data lives in the volume.
docker run -d --name epiak --restart unless-stopped -p 8443:8443 \
  -e EPIAK_ADMIN_PASSWORD='choose-a-long-password' \
  -e EPIAK_BACKUP_PASSWORD='another-long-password' \
  -v epiak-data:/var/lib/epiak \
  --sysctl net.ipv4.ping_group_range="0 65534" --cap-drop ALL --cap-add NET_RAW \
  ghcr.io/rbferreira/epiak:latest
```

Then open `https://<this machine>:8443` and sign in as `admin`; at the first sign-in you set up
two-factor. The [installation guide](docs/guide/install.md) covers bare metal, VM, LXC, Docker
Compose and Coolify, running as a service, installing agents and upgrading. To have an AI assistant
do it all, hand it [INSTALL-WITH-AI.md](INSTALL-WITH-AI.md).

<details>
<summary>Binary, or from source</summary>

Prebuilt files are on the [releases page](https://github.com/rbferreira/epiak/releases): the server
and the agents for Linux (amd64 and arm64), with signed `SHA256SUMS`
([verifying a release](docs/guide/verify-release.md)).

```sh
# After downloading the server and the agents for the machine's architecture
chmod +x epiak-linux-amd64
sudo install -d /var/lib/epiak/agents
sudo cp epiak-agent-linux-* /var/lib/epiak/agents/
sudo env EPIAK_ADMIN_PASSWORD='…' EPIAK_BACKUP_PASSWORD='…' ./epiak-linux-amd64 --data-dir /var/lib/epiak
```

That is the quickest start; the [installation guide](docs/guide/install.md) sets it up as a service
with its own user. From source (Go 1.27.5 and Node 22): `make ui && make release VERSION=v0.0.0-local`,
or `docker compose up -d --build` after `cp .env.example .env`.

</details>

## Security in brief

- HTTPS from the first start; agents authenticate with mutual TLS, and only dial out.
- Two-factor sign-in with an authenticator app (required of administrators on a new installation),
  a list of sessions, and the password asked again before sensitive changes.
- Passwords are hashed with Argon2; roles and API tokens; an audit log of sign-ins and changes.
- Secrets (channel passwords, tokens) are stored encrypted and never shown again; backups are
  encrypted.
- Plugins run in a WebAssembly sandbox and need approval for the hosts they reach.
- AI is off until an administrator chooses a provider.
- The agent runs as root in this version.

Report a vulnerability as described in [SECURITY.md](SECURITY.md).

## Documentation

Every guide is in English and Brazilian Portuguese; the [index](docs/README.md) lists them all.

| To do this | Read |
|---|---|
| Install, sign in, upgrade | [Installing and starting](docs/guide/install.md) · [Accounts and two-factor](docs/guide/accounts.md) |
| Find your way on the screens | [The web interface](docs/guide/ui.md) |
| Monitor machines | [The Linux agent](docs/guide/agent.md) · [Packages and Proxmox VE](docs/guide/packages.md) · [Coolify](docs/guide/coolify.md) · [Docker](docs/guide/docker.md) · [Windows](docs/guide/windows.md) |
| Monitor services and the network | [Checks](docs/guide/checks.md) · [Network discovery](docs/guide/discovery.md) · [Plugins](docs/guide/plugins.md) |
| Be told, and only when it matters | [Incidents and notifications](docs/guide/incidents.md) · [Maintenance and availability](docs/guide/maintenance-and-availability.md) |
| Use AI | [Probable cause, AI and MCP](docs/guide/ai.md) · [Epibot](docs/guide/epibot.md) |
| Report and show | [Health report](docs/guide/health-report.md) · [Status pages](docs/guide/status-pages.md) · [Grafana and collecting](docs/guide/collecting.md) |
| Keep it safe | [Backups, restore and moving](docs/guide/backups.md) · [Configuration in a file](docs/guide/configuration-files.md) · [How long data is kept](docs/guide/history.md) |

## How it is built

Nothing is built before it is written down: a [constitution](.specify/memory/constitution.md) of
principles no decision may violate, an [architecture decision record](docs/decisions/) for every
structural choice, and a [specification](specs/) for every feature, written before the code. The
[ideas that set Epiak apart](docs/what-makes-epiak-different.md) and the
[backlog](docs/backlog.md) are in the open.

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

## License

Apache License 2.0. See [LICENSE](LICENSE) and [NOTICE](NOTICE).
