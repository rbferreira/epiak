# Changelog

All notable changes to Epiak are written here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and the project follows
[Semantic Versioning](https://semver.org/); [docs/versioning.md](docs/versioning.md) says what that
promises, before and after 1.0.

## [Unreleased]

## [0.1.1] - 2026-12-01

Corrections found after 0.1.0 by using it: on the demo, and with the agent on three real machines
it had not been tried on (Ubuntu with firewalld, nftables and saved iptables rules; AlmaLinux 9 with
SELinux enforcing and Podman 5).

### Fixed: what the interface says

- A host's health no longer says "Nothing lost." while incidents are open on it: the score still
  counts availability, latency and temperature only, and now says how many open incidents it does
  not count (`open` in `GET /health-score`).
- The probable cause no longer names an incident with no relation to the object: an incident opened
  shortly before counts only on the same host, along a dependency, or behind the same hypervisor or
  network path when one of the two is a host's own incident. An object that has since left the
  inventory (a container that is gone) keeps the host its name carries.
- A host whose incident is still open while it answers (an unstable one) is among what needs
  attention on the hosts list, as it is among the overview's alerts; so is a threshold incident whose
  series came back before the incident closed. After a server restart, an open incident of a package
  threshold is on its host's row at once, not after the next evaluation.
- Containers that Coolify runs are listed by the name of their application or service, with the
  component when one resource has several (`coolify_component` in the containers API); the
  container's own name stays beside it and is matched by search. "Forget" always shows the
  container's own name.
- The incident page's "Open …" link uses the interface font.
- Network map: the stray square on the border of grouped blocks is gone, the minimap and the zoom
  controls no longer overlap, and the colour selector fits a phone.
- *Settings → Server* has one "Save": the two-factor policy is saved with the rest, first, so a
  cancelled confirmation leaves nothing half saved; the fields are locked while saving.

### Fixed: the agent on more kinds of host

- Red Hat family (dnf): pending updates were reported as 0 and the package lists as just refreshed.
  The agent now follows the package database file and the repository metadata, not directories that
  every dnf run touches.
- nftables: rules kept in files that the main configuration loads with `include` are now read and
  counted, wherever they are under `/etc`, so losing them is seen; the sample files a distribution
  ships in `/etc/nftables` are not taken for a firewall when nothing includes them. Included files
  are opened below `/etc` only, never through a link, within fixed bounds of files, depth and time.
  A host that keeps rules in included files shows "Firewall configuration changed" once after the
  agent updates, because those files are new to the report.
- Podman's health checks, which run as short-lived systemd units, are no longer reported as failed
  services of the host.
- A port opened through systemd socket activation is listed under the program that serves it, not
  under systemd.
- The guide says what the firewall item reads (the service's state and the saved configuration,
  never the live ruleset), and what a Red Hat family host needs for containers and pressure charts.

### Demo

- `epiak demo` starts sooner: the history is written as one block a day instead of through the
  write-ahead log, so three months serve in well under a minute, and the data directory is a third
  of the size.
- The demo shows the AI assistance without a provider: the open `git1/http` incident has a cited
  answer (stored by the demo, checked by the same code as a model's, and named
  `demo-canned-answer`), and two fixes are watched, one of which held. Nothing is sent anywhere and
  no AI setting is changed.

### Changed

- Rollups build each series' labels once instead of once a sample; their output is the same.
- Dependencies moved to their current releases: Prometheus 0.316, node_exporter 1.13.1, SQLite
  1.63.0, wazero 1.12.0 (plugins), the `golang.org/x` modules, the web interface's libraries, and
  the GitHub Actions the workflows pin.

## [0.1.0] - 2026-11-29

The first release published as source and as signed files. The versions before it, v0.0.1 to
v0.0.47, were private pre-releases used to build and measure the project; they are not itemised.
Everything below is new to anyone who did not run them.

How to check what you downloaded: [docs/guide/verify-release.md](docs/guide/verify-release.md).

### Server and storage

- One static Linux binary (amd64 and arm64) with the web interface inside, and a container image
  for both architectures. HTTPS from the first start, with a certificate Epiak makes itself or one
  you install, swapped in without a restart.
- Behind a reverse proxy, `X-Forwarded-For` is read only from the proxies listed in
  `EPIAK_TRUSTED_PROXIES`; without it every client appears to be the proxy. *Settings → Server*
  shows the list in use.
- Configuration in an embedded SQLite database; metrics in an embedded time-series store. Five
  years of history in about 17 GB for 500 hosts: detail fades in steps while peaks and totals stay
  exact. The resource budget is measured on every release.
- A Prometheus-compatible query API, so Grafana connects without a plugin, and remote write.
- Password-encrypted backups in the open age format, automatic or manual, optional off-site copy
  to S3-compatible storage or SFTP, restore, and moving to another machine. The database is saved
  before an upgrade changes its structure.
- Configuration export and previewed import as YAML.

### Collection

- Collection from any Prometheus-format exporter, with keep and drop lists by metric name.
- A Linux agent that only connects out, authenticated both ways with certificates, enrolled with a
  single-use command, updated in waves with a trial that cannot leave a host without an agent, and
  able to remove itself. It buffers data while the server is away. Local checks and named actions
  are written in files only root can change.
- Monitoring packages (Linux, Windows through windows_exporter, Coolify, Proxmox VE) that choose
  which series are worth keeping, which charts a host shows and which thresholds open incidents.
- System signals on Linux hosts: kernel faults, processes killed for memory, how the last shutdown
  ended, an unsynchronised clock, swap, a required reboot and pending security updates (each is
  noted as an incident once it has waited a week). They show as one health checks block on the
  host page, on the charts and in the probable cause.

### Docker containers

- The Linux agent reads the host's Docker engine (or rootful Podman) through `GET` requests to
  four paths (five on Podman), and each container's usage from cgroup v2. Rootless engines are not
  read ([Docker containers](docs/guide/docker.md)).
- A **Docker** screen lists every host's containers in views; the host page has a Containers
  section and each container its page and charts (CPU against its limit, memory against its limit,
  network, exits and kills). Container events are on the overview timeline and the charts, and in
  the probable cause. A container can be marked as expected or forgotten, and an MCP tool lists
  containers.
- Rules open incidents for containers that exit by themselves, restart in a loop, are killed for
  memory, are unhealthy or vanish. While the engine is down they hold the incident instead of
  closing it for missing data, a restart of the server included, and an exited container's incident
  recovers as soon as it runs again. A host's first report is a silent baseline.
- `podman stop`, `podman kill`, `pod stop` and stopping a container's systemd unit are not counted
  as crashes on Podman 4.7 or later (the agent asks Podman's own record of who stopped the
  container, a fifth allow-listed `GET`); on an older Podman an exit with 0, 137 or 143 is unknown
  and not counted. With Docker and Podman on one host the engine read is the first that answers and
  has containers, so a stopped Docker does not hide Podman;
  `epiak_container_engine_up{engine}` says what each socket did.

### Listening ports and the firewall

- The agent reports the host's listening sockets (with the owning program's name) and its
  firewall's services and the hashes of its rule files. The server keeps them, tries one TCP
  connect from itself to each new port at the host's own address, and opens *Port exposed*
  (medium), *Firewall reduced* and *Firewall changed*. A port is accepted on the host page or stops
  alerting 15 minutes after it closes; the server's connect can be turned off in *Settings →
  Server*. Each host's first report is a silent baseline.
- The host page has a **Ports and firewall** block with an **Accept** for a port that is meant to
  be open; port and firewall events are on the charts and in the probable cause.
  `GET /hosts/{name}/ports`, `PUT /hosts/{name}/ports/{proto}/{port}/accepted`.

### Checks, incidents and notifications

- Ping, TCP, DNS, HTTP(S), certificate and internet speed checks from the server with no agent,
  plus checks that run on a host.
- Checks from several vantages: a network check can run from the server and from agents whose host
  allows it in `/etc/epiak/vantage.yaml` (kinds, targets, ports, and whether secrets, custom
  requests or content may be used), down when all fail (default) or when any fails. One incident
  on the check names the vantages that failed; the check page has a row per vantage, and a host
  page says what its agent allows. Without that file, every check runs from the server alone.
- **Test** in the check editor runs the probe once with the form's values and nothing saved, and
  says "Up in 42 ms" or why it is down. It runs from the server, says so when the check also runs
  from agents, is limited to one at a time and twelve a minute per user, and is written in the
  audit log.
- One incident and one conversation per problem: dependencies between objects, flapping and
  micro-outage handling, confirmation, reminders, escalation, routing and on-call, "I'm on it",
  and maintenance windows. Availability and SLA reports, including by label.
- Notifications to Telegram, signed webhooks, e-mail, ntfy, Discord and Slack, with message
  templates and an external heartbeat that tells you when Epiak itself stops. On Telegram, "I'm on
  it" acknowledges only an incident that was sent to that chat, and a switch (on in a new
  installation) lets only linked operators and administrators press it.
- A probable cause for each incident from rules (what failed first, what changed, what left its
  usual range, what containers, ports and the firewall did), kept with the incident.
- Taking an incident starts a watch, without any model, that tells whether the fix held (a metric
  staying on the right side for a while, a check passing a number of times). It says so on the
  timeline, in the conversation and in the knowledge draft. A metric watch counts stored samples
  only, so a gap in the data breaks the run.

### Discovery and plugins

- Network discovery of registered ranges by unprivileged scans, also from an agent on a remote
  segment, with identification of what answered, and one object for one machine seen by several
  sources.
- A plugin system: sandboxed WebAssembly modules on wazero with approved hosts, limits and
  signatures; a Go kit and a guide to write them; Proxmox VE, Coolify and UniFi readers written as
  plugins.

### Web interface

- A live overview, an incident flow designed for a phone, host pages with charts up to five years,
  pinned charts, saved views, PromQL in Explore, a tree and a network map of dependencies, an
  Insights screen, a health score and a health report, and a panel mode for a wall display.
- One button language (primary, secondary, quiet, danger and icon), a square sliding switch for
  every boolean, menus and dialogs that arrive and leave, a highlight that slides between items,
  sentence case for buttons, headings and labels, and a deep dark theme. Durations come from four
  tokens and stop under reduced motion.
- English and Brazilian Portuguese, a visual language of its own, installable as an app, and
  every API write has a screen that uses it. Settings lists keep the view they opened on.
- Public status pages that show only what an administrator chose, and a demo mode with generated
  data (`epiak demo`) that shows a Proxmox cluster, Coolify, discovery, the probable cause, drafts,
  forecasts, Docker containers, listening ports and the firewall, the health list and a check run
  from two places.

### Knowledge and AI

- A knowledge base tied to monitored objects: resolutions, runbooks, known issues and post-mortems,
  drafted from incidents and confirmed by a person.
- Optional AI assistance through one provider the administrator chooses (a local Ollama or any
  OpenAI-compatible server): a probable cause in a sentence, incident summaries, rewriting drafts,
  PromQL from a question and a health report summary. Nothing is sent without a provider and a
  feature switched on, after the exact request is shown; a monthly token cap is available, and no
  fallback or second try goes past it.
- The model's probable cause is a set of claims, each with the facts of the incident it rests on,
  shown in Epiak's own words beside the rules' cause, with ratings for the rules and the model
  apart. Structured output is given up only when the request without it is answered.
- An MCP server for assistants, with tools bound to the caller's API token.

### Sign-in and accounts

- Two-factor sign-in with TOTP codes from any authenticator app and ten single-use recovery codes,
  required of nobody, administrators or everyone (administrators by default on a new installation;
  set it up on your own account first in *My settings → Security*, then require it in *Settings →
  Server*). `epiak reset-two-factor <user>` is for the last administrator who lost the phone.
- A list of your sessions, each of which you can end; a session ended elsewhere loses its live
  updates within 5 seconds. A password change or reset signs out the user's known browsers and
  ends any sign-in waiting for its code.
- The password (and the code, with two-factor) is asked again before a change that could take over
  an account or the installation: a password, a user (creating, disabling, enabling, removing), a
  token, a backup download or restore, the AI provider, removing an agent and the like. The window
  then lasts 10 minutes, or less with `EPIAK_REAUTH_WINDOW`.
- An API token reaches monitoring reads and writes, and no account or whole-installation route
  (users, passwords, two-factor, sessions, tokens, backups' download and restore, the configuration
  file, agent installation and removal): those answer `403 session_required`.

### Security

- Argon2id passwords, hashed sessions and tokens, secrets sealed with a key kept apart from the
  database, an audit log, roles, throttled sign-in and CSRF protection. See
  [SECURITY.md](SECURITY.md) for what each part can reach and what is not covered yet, including
  what the agent reads (the Docker socket and, on Podman, one container's stop record; the kernel
  log; listening sockets and firewall file hashes) and runs (the package manager, read-only;
  network checks for the server, only as its host's `vantage.yaml` allows), and the server's own
  TCP connects to new ports of the hosts it monitors.
- No default password: without `EPIAK_ADMIN_PASSWORD`, the first start writes a one-time random
  password for `admin` to the log.
- Viewers do not read a check's headers, body or query string, nor a target's or a webhook's query
  string; error messages carry no addresses. The heartbeat address is sealed and never shown again.
  A stored password or token is sent only to the endpoint it was given for: moving that endpoint
  needs it typed again, while another path on the same endpoint keeps it (saving, testing and
  following a redirect agree on this).
- Every sign-in attempt is counted before anything is checked; a browser that signed in before keeps
  its own count, and the password's wrong tries and the code's are counted apart. HSTS is sent for
  7 days once a trusted certificate is in place.
- Checks run by an agent: a refused connection is always unknown, never down, whatever the reason
  code; a redirect to another endpoint drops the check's own Authorization, Proxy-Authorization and
  Cookie headers; the metadata blocklist also covers 169.254.170.2, fd00:ec2::23 and 192.0.0.192;
  and a host named `server` cannot be chosen as a vantage, as its name is the server's own.

### Project

- Apache License 2.0. Built from specifications and architecture decision records kept in the
  repository ([docs/decisions/](docs/decisions/), [specs/](specs/)).

[Unreleased]: https://github.com/rbferreira/epiak/compare/v0.1.1...HEAD
[0.1.1]: https://github.com/rbferreira/epiak/releases/tag/v0.1.1
[0.1.0]: https://github.com/rbferreira/epiak/releases/tag/v0.1.0
