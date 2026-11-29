# Installing and starting Epiak

Epiak is one static binary for Linux (amd64 or arm64). It needs no database server, no broker and
no cache: everything lives in its data directory, and it listens on port 8443 with HTTPS from the
first start (a self-signed certificate until you give it another).

Pick the scenario that matches your machine:

| Scenario | Go to |
|---|---|
| A physical Linux machine or a virtual machine | [Bare metal or VM](#bare-metal-or-vm) |
| A Linux container, for example a Proxmox CT | [LXC](#lxc) |
| Docker | [Docker and Compose](#docker-and-compose) |
| A Coolify you already run, to try Epiak | [Coolify](#coolify) |

Whichever you pick, [first login](#first-login) and
[installing the first agent](#installing-agents) are the same. Want an AI assistant to do all of
this for you? Hand it [INSTALL-WITH-AI.md](../../INSTALL-WITH-AI.md).

## Getting the binary

Each release publishes the server and the agents for Linux (amd64 and arm64), with a `SHA256SUMS`
file, at <https://github.com/rbferreira/epiak/releases>. Download the server for your machine and
check it against `SHA256SUMS`. To build from source instead, you need Go 1.27.4 and Node 22, on any
machine (the build does not have to run where Epiak will):

```sh
git clone https://github.com/rbferreira/epiak.git && cd epiak
make ui
make release VERSION=v0.1.0
```

`make ui` builds the web interface into the server; `make release` builds, for amd64 and arm64,
the server (`bin/epiak-linux-amd64`, `bin/epiak-linux-arm64`) and the agents
(`bin/epiak-agent-linux-amd64`, `bin/epiak-agent-linux-arm64`), and embeds the agents' checksums in
the server, so a server serves only the agents of its own version. Use the `VERSION` you like.

The server hands the agent to your hosts from its **agents directory**, `<data-dir>/agents` by
default (`--agents-dir` changes it). A release build tries to download missing agents from the
project's GitHub releases, which do not exist yet, so for a from-source install **copy the two
agent files into the agents directory** (the steps below do). While one is missing, asking for an
install command answers `agent_binaries_missing`. Docker does this for you: the image carries the
agents.

## Bare metal or VM

The same on a physical machine and in a virtual machine: the binary plus a systemd service. Run as
root, or with `sudo`:

```sh
# the binary for this machine's architecture (amd64 shown), copied from where you built it
install -m 0755 bin/epiak-linux-amd64 /usr/local/bin/epiak

useradd --system --home-dir /var/lib/epiak --shell /usr/sbin/nologin epiak
install -d -o epiak -g epiak /var/lib/epiak /var/lib/epiak/agents
install -m 0755 bin/epiak-agent-linux-amd64 bin/epiak-agent-linux-arm64 /var/lib/epiak/agents/

install -m 0600 /dev/null /etc/epiak.env
cat > /etc/epiak.env <<'EOF'
EPIAK_ADMIN_PASSWORD=choose-at-least-12-characters
EPIAK_BACKUP_PASSWORD=another-at-least-12-characters
EOF
```

Edit `/etc/epiak.env` and set both passwords (see [unattended install](#unattended-install)), then
the unit:

```ini
# /etc/systemd/system/epiak.service
[Unit]
Description=Epiak monitoring
After=network-online.target
Wants=network-online.target

[Service]
ExecStart=/usr/local/bin/epiak --data-dir /var/lib/epiak
EnvironmentFile=/etc/epiak.env
Restart=on-failure
User=epiak
# Lets ping checks open ICMP sockets (see the LXC notes)
AmbientCapabilities=CAP_NET_RAW

[Install]
WantedBy=multi-user.target
```

```sh
systemctl daemon-reload
systemctl enable --now epiak
journalctl -u epiak -n 20          # the log shows the certificate fingerprint
curl -sk -o /dev/null -w '%{http_code}\n' https://localhost:8443/   # 200
```

Epiak stops cleanly on `SIGTERM`, and records whether the previous stop was clean; `GET
/api/v1/status` reports it. Open port 8443 on the machine's firewall to the people and the hosts
that need it.

## LXC

A container (a Proxmox CT, LXD...) runs the same binary and the same unit as a virtual machine:
follow [Bare metal or VM](#bare-metal-or-vm) inside the container. A small CT is enough; give it
the disk the history needs (see [history.md](history.md)). Notes:

- **Ping checks.** Epiak uses unprivileged ICMP sockets, which need the container's group in the
  kernel's `net.ipv4.ping_group_range`, or a raw socket (root, or `CAP_NET_RAW` as in the unit
  above). Most container templates allow one of them. If ping checks answer "ping is not allowed
  for this user", set `sysctl -w net.ipv4.ping_group_range="0 65534"` inside the container
  (privileged or not: the value belongs to the container's network namespace) and persist it in
  `/etc/sysctl.d/`. A Proxmox CT often starts with `65534 65534`, which allows nobody.
- **The agent in an LXC sees the container**, not the host: its CPU, memory and disk are the
  container's view. To watch the Proxmox host and its guests, use the [Proxmox reader](packages.md)
  instead of an agent inside each CT.
- Back up the CT as usual, in addition to Epiak's own [backups](backups.md).
- Other hosts reach Epiak at the CT's address on port 8443; the CT's firewall and the network must
  allow it.

## Docker and Compose

The repository has a `Dockerfile` and a `docker-compose.yaml`. The image builds the web interface, the
server and both agents from source and runs the server as a non-root user, with no shell inside.

```sh
git clone https://github.com/rbferreira/epiak.git && cd epiak
cp .env.example .env        # set EPIAK_ADMIN_PASSWORD and EPIAK_BACKUP_PASSWORD, 12+ characters each
docker compose up -d --build
docker compose logs epiak   # the certificate fingerprint
```

Open `https://<this machine>:8443/` and log in as `admin` with `EPIAK_ADMIN_PASSWORD`. Without `.env`
values, Compose refuses to start: there is no default password.

- The data lives in the named volume `epiak-data` (at `/var/lib/epiak` in the container). Back it
  up like any volume, and keep Epiak's own [backups](backups.md) too. If you bind-mount a directory
  instead, it must be writable by user id 65532.
- The image carries the agents at `/usr/share/epiak/agents` (`EPIAK_AGENTS_DIR`), so install
  commands work at once.
- `docker-compose.yaml` publishes 8443 and sets `net.ipv4.ping_group_range` so ping checks work without
  extra privileges.
- To pass a version: `docker build --build-arg VERSION=v0.1.0 -t epiak:v0.1.0 .`
- The image has no shell, `curl` or `wget`; its health check is the binary itself
  (`epiak healthcheck`, declared in the Dockerfile and the compose file), and `docker ps` shows the
  result. It asks `GET /healthz`, which answers `200 ok` only while the incident engine runs and the
  database reads, and `503` with the reason otherwise (`docker inspect` shows it). Any other probe
  can ask the same path, without logging in: `curl -sk https://<host>:8443/healthz` prints `ok`.
- Ping works through the compose file's `sysctls` or `cap_add: NET_RAW`; either one is enough.
- The compose file caps the container's log at three files of 10 MB (`logging`); without it Docker
  keeps every line until the container is removed.
- The container keeps only `NET_RAW` of Docker's default capabilities (`cap_drop: ALL`) and its image
  is read-only (`read_only: true`): Epiak writes to its volume, and to `/tmp`, in memory, where SQLite
  puts what no longer fits in its cache. Remove that `tmpfs` and a backup without history fails with
  `db: vacuum: disk I/O error`.
- Docker's network sits between Epiak and your hosts: the agents reach the published port 8443 on
  the Docker host, so use that host's address for the [agent address](#installing-agents). The
  checks Epiak runs from the server (ping, TCP, HTTP) start from inside the container's network,
  which reaches your LAN through the host's NAT.

## Coolify

> **For trying Epiak.** This recipe is written from Coolify's documented behavior and has not been
> run end to end yet: if a step differs on your version, trust Coolify's screens over this text.

Epiak needs its port 8443 reachable **directly**: hosts running the agent speak mutual TLS to it,
with a pinned key, and Coolify's proxy (Traefik) ends TLS, which would cut the agent's certificate.
So for a test, do not give the service a domain: publish the port and use the Coolify server's
address.

1. In Coolify, **Project → New resource → Public/Private Repository** (a private repository needs
   a GitHub App or a deploy key). Choose branch `main`, and the build pack **Docker Compose** with
   the compose file `/docker-compose.yaml` (Coolify's default).
2. In **Environment variables**, set `EPIAK_ADMIN_PASSWORD` and `EPIAK_BACKUP_PASSWORD` (12+
   characters each; mark them as secrets).
3. Leave the **domain** of the `epiak` service empty. The `ports: "8443:8443"` of `docker-compose.yaml`
   publishes the port on the Coolify server.
4. The compose file declares the **health check** (`epiak healthcheck`), and Coolify shows it.
   Leave Coolify's own HTTP health check off: it needs `curl` in the image, which there is none of.
5. Allow port 8443 on the Coolify server's firewall, deploy, and open
   `https://<coolify server address>:8443/`. Accept the self-signed certificate once.
6. In **Settings → Server**, set the agent address to `https://<coolify server address>:8443` before
   [installing agents](#installing-agents).

The data lives in the compose volume `epiak-data`; keep Coolify's volume backups, and Epiak's own
[backups](backups.md), if you keep this install. A custom domain with a certificate from Coolify
would need TLS passthrough to port 8443 in Traefik (so the agent's certificate arrives); the
simpler `EPIAK_INSECURE_HTTP=true` behind the proxy serves the web interface only and leaves
agents without a port, so it does not fit this recipe. Neither was verified.

## First login

Open `https://<server>:8443/`. The browser warns once about the self-signed certificate; compare
the fingerprint it shows with the one in the log, then continue. The log shows the certificate in
use:

```json
{"msg":"serving HTTPS","listen":":8443","self_signed":true,"fingerprint_sha256":"3F:A1:…","public_key_pin":"sha256//…"}
```

Without the passwords of the [unattended install](#unattended-install), Epiak makes a random
**one-time password** for `admin` and writes it once to its log, in a line like
`first start: log in as admin with the one-time password XXXXXXXXXXXXXXXXXXXXXXXXXX and choose your own`
(`journalctl -u epiak`, or `docker compose logs epiak`). There is no default password: nobody who
reaches the port before you can claim the installation. Log in with it; Epiak allows nothing else,
not even restoring a backup, until you choose a new password, of at least 12 characters. If the log
is lost, restart Epiak: until the password is changed, every start writes a new one-time password
and the old one stops working. It then shows the **automatic backup password once**: save it somewhere outside this
server. Without it, automatic backups cannot be opened if the server is lost. See
[backups.md](backups.md).

The one-time password is written to Epiak's own log on purpose (in Docker and Coolify that is the
only place you can read it), so until you change it, **whoever can read that log can claim the
installation**: the `adm` or `systemd-journal` group for journald, the `docker` group, or a log
shipper that copies the log elsewhere. If the log leaves the machine, or people you do not trust
can read it, use the [unattended install](#unattended-install) instead, or log in and change the
password before the log is shipped anywhere.

**Two-factor sign-in.** A new installation requires it for administrators: right after the
password (and its change), Epiak asks you to set it up with an authenticator app on your phone, and
shows recovery codes once. Have the phone at hand. Unattended installs ask the same at the first
sign-in in the browser. To start without the requirement (a scripted test install), set
`EPIAK_TWO_FACTOR=off` before the first start; it is read only when the database is created. See
[accounts.md](accounts.md), which also says how to recover a lost phone
(`epiak reset-two-factor`).

## Unattended install

Pass the passwords in the environment; no forced change applies and no one-time password is ever
made:

```sh
EPIAK_ADMIN_PASSWORD='…' EPIAK_BACKUP_PASSWORD='…' ./epiak --data-dir /var/lib/epiak
```

Both need at least 12 characters. Prefer the environment to the `--admin-password` and
`--backup-password` flags: other users of the machine can read a process's flags. Keep the backup
password outside the machine.

## Installing agents

On the host page, **Get the install command** gives a one-line command to paste on the monitored host
(see [agent.md](agent.md)). The agent talks to Epiak's port 8443 directly, with mutual TLS, so the
address in that command must be one the host can reach and that shows Epiak's own certificate:

- If people open Epiak at that same address (`https://<server>:8443`), nothing to do.
- If Epiak is behind a proxy that ends TLS, or Docker or Coolify hide its real address, set the
  **agent address** (`agent_url`) in *Settings → Server*, or:

  ```sh
  curl -k -X PATCH https://<server>:8443/api/v1/settings \
    -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
    -d '{"agent_url": "https://<address agents reach>:8443"}'
  ```

  The public address (`public_url`) is only for links in notifications. See
  [agent.md](agent.md) for the `curl: (90)` symptom.

## Upgrading

1. Copy the data directory (or take a [manual backup](backups.md)) before you start. For Docker:
   `docker run --rm -v epiak_epiak-data:/d -v "$PWD":/b busybox tar czf /b/epiak-data.tgz -C /d .`
   (the volume is named after the Compose project; `docker volume ls` shows it).
2. Replace the binary (or rebuild the image: `git pull && docker compose up -d --build`; for the
   binary, build the new version, replace `/usr/local/bin/epiak` and the files in
   `<data-dir>/agents`) and restart.
3. At the first start on a newer version Epiak migrates the database and, first, keeps a copy of it
   (`epiak-pre-migration-…` in `backups/`, encrypted with the backup password). A binary started on
   a database from a newer version refuses to start; go back to the copy you made.
4. Agents already installed keep working; update one by installing it again with a new command.

## Running as a service

The systemd unit is in [Bare metal or VM](#bare-metal-or-vm). Stopping the service sends
`SIGTERM`; Epiak finishes what it is writing and exits.

## Settings at start

These are the only settings outside the database (everything else is in the API):

| Flag | Environment | Default |
|---|---|---|
| `--data-dir` | `EPIAK_DATA_DIR` | `/var/lib/epiak` |
| `--listen` | `EPIAK_LISTEN` | `:8443` |
| `--admin-password` | `EPIAK_ADMIN_PASSWORD` | none: a one-time password in the log, to be changed at the first login |
| `--backup-password` | `EPIAK_BACKUP_PASSWORD` | generated, shown once |
| `--insecure-http` | `EPIAK_INSECURE_HTTP=true` | off |
| `--agents-dir` | `EPIAK_AGENTS_DIR` | `<data-dir>/agents` |
| `--trusted-proxies` | `EPIAK_TRUSTED_PROXIES` | none: see [Behind a reverse proxy](#behind-a-reverse-proxy) |
| `--two-factor` | `EPIAK_TWO_FACTOR` | `admins`; `everyone` or `off`, read only when the database is created ([accounts.md](accounts.md)) |
| `--reauth-window` | `EPIAK_REAUTH_WINDOW` | `10m`; shorter only, at least `10s` ([accounts.md](accounts.md)) |

## Certificates

To use your own certificate, upload it under **Settings → TLS certificate**, signed in as an
administrator; it takes effect without a restart. An invalid, expired or mismatched pair is refused
and the current one stays in use. An API token cannot replace the certificate: that would be enough
to impersonate the server.

While Epiak serves a certificate you installed, its answers carry
`Strict-Transport-Security: max-age=604800` (7 days, renewed at every answer): browsers then
refuse plain HTTP and certificate warnings for that name. With the self-signed certificate the
header is never sent, so a browser can still be told to accept it.

If that name goes back to a self-signed certificate (a new data directory, the server moved), a
browser that used it in the last 7 days refuses it with no way to click through. Install a trusted
certificate again under *Settings → TLS* from a browser that has not noted it (or with
`curl -k`), or remove the name from the browser's list: in Chrome and Edge,
`chrome://net-internals/#hsts` › *Delete domain security policies*; in Firefox, *History* ›
right-click the site › *Forget About This Site*. Otherwise it passes by itself after 7 days.

## Behind a reverse proxy

Behind a reverse proxy that terminates TLS, start Epiak with `--insecure-http`. It logs a warning
at every start while it serves plain HTTP; never expose that port directly. Agents cannot use that
port: set the [agent address](#installing-agents) to a port where Epiak serves HTTPS.

Set `EPIAK_TRUSTED_PROXIES` to the proxy's address (or addresses and CIDRs, comma-separated). Only a
request that comes from one of them has its client read from `X-Forwarded-For`; the audit log,
sign-in throttling and the status page limit then see each client apart. Without it every request
comes from the proxy, and a stranger's failed logins slow everyone down. *Settings → Server* shows
the list in use.

## The data directory

| Path | What |
|---|---|
| `epiak.db` | configuration and history (SQLite) |
| `secret.key` | the key that encrypts stored secrets; keep it with the database |
| `tsdb/` | recent samples |
| `rollups/` | older samples, summarized (see [history.md](history.md)) |
| `tls/` | the certificate in use |
| `backups/` | automatic backups, unless configured elsewhere |
| `agents/` | the agent binaries served to hosts, unless `--agents-dir` points elsewhere |
