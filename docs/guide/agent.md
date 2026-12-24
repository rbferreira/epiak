# The Linux agent

`epiak-agent` runs on a Linux host (amd64 or arm64, with systemd or OpenRC) and sends Epiak what only the host
itself can see: CPU, memory, disks and filesystems, network, load, uptime, pressure, the systemd
units that failed (on OpenRC, the services it marked failed or whose daemon is gone), and the signs of a machine in trouble: programs the kernel stopped for lack of
memory, kernel faults, an unclean restart, an unsynchronised clock, a reboot required and the updates
waiting ([System signals](packages.md#system-signals)). It also runs the [local checks and actions](actions-and-local-checks.md) written
on the host.

The agent only connects out, to Epiak's own HTTPS port. It opens no port on the host, and nothing
on the network can reach it.

## Install

The host must exist in Epiak first. On its page, as an administrator, use **Get the install
command** (`POST /api/v1/hosts/web1/agent/install`; it needs a signed-in session, never an API
token, since the command gives root on the host to whoever runs it). It is one line, valid for one
hour and for one use:

```sh
curl -fsSLk --pinnedpubkey 'sha256//…' https://epiak.example.com:8443/install.sh \
  | EPIAK_URL=https://epiak.example.com:8443 EPIAK_TOKEN=… EPIAK_PIN='sha256//…' sh
```

Run it as root on the host. It needs only `sh`, `curl` and an init system it knows: systemd, or OpenRC
(Alpine Linux: `apk add curl` first, since the line starts with it; BusyBox `ash` is enough and `bash`
is not needed). Without `curl` the line prints `sh: curl: not found` and changes nothing. Any other init
(runit, s6, SysV) is refused with `systemd or OpenRC is required`. It does not use the system's
package manager and needs no SELinux policy: on a Red Hat family host with SELinux enforcing the
service runs unconfined (`unconfined_service_t`) and nothing is denied. In order, it:

1. checks Epiak's certificate against the pin, so the script and the agent come from your Epiak
   even with a self-signed certificate;
2. downloads the agent for the host's architecture and checks it against its checksum;
3. enrolls: the agent makes its own key on the host, which never leaves it, and Epiak signs a
   certificate for it. If Epiak refuses (a used or expired command), the script stops here and
   nothing on the host has changed;
4. installs the files and starts the `epiak-agent` service: a systemd unit, or on OpenRC an init script
   (`/etc/init.d/epiak-agent`, run by `supervise-daemon`, which starts the agent again five seconds after
   it exits) added to the `default` runlevel, so it starts at boot.

A refused enrollment is in the audit log as `agent.enroll_refused`, at most once a minute for each
address, however many attempts it makes.

Within a minute `GET /api/v1/hosts/web1/agent` shows `"connected": true`, and the host's metrics
can be queried with the same names and labels a node_exporter would give them, for example
`node_memory_MemAvailable_bytes{host="web1"}`.

Epiak must be reached on its own TLS port: the agent and Epiak authenticate each other with
certificates, which a reverse proxy that terminates TLS would cut. A proxy that passes TLS through
works.

The command's address is, in order, the **agent address** (`agent_url`), the public address
(`public_url`), or the address you asked from. If people reach Epiak through a proxy that ends
TLS, set the agent address to Epiak's own, in *Settings → Server* or with
`PATCH /api/v1/settings` (`{"agent_url": "https://10.0.0.5:8443"}`). Without it, the command
fails at once with:

```text
curl: (90) SSL: public key does not match pinned public key
```

because the proxy shows its own certificate, not Epiak's. Agents already installed keep the
address they enrolled with; to move one, install it again with a new command.

### Agent binaries on the server

A release of Epiak downloads the agents of its own version from the project's release when it
starts, and keeps them only if they match the checksums built into it. A server without internet
access can get them by hand: put `epiak-agent-linux-amd64` and `epiak-agent-linux-arm64` of the same
release in `<data>/agents/` (`/var/lib/epiak/agents/` by default). They go through the same check.
While one is missing, asking for an install command answers `agent_binaries_missing`, naming the
directory and the files.

## What it sends

| What | How often |
|---|---|
| Metrics of the Essential set | every 60 s |
| Heartbeat (version, clock, buffer) | every 15 s |
| Results of local checks | at each check's interval |
| The files of `/etc/epiak/actions.d/` | at start and whenever they change |
| Identity: `machine-id`, hostname, MAC addresses of its network interfaces | at start and hourly, with the services |
| The host's services: each one's name, state and whether a timer starts it ([details](packages.md#a-hosts-services)) | every 60 s when they changed, and after each connection |

`GET /api/v1/hosts/web1/agent` shows the agent's version, architecture, last contact, certificate
expiry, the difference between its clock and Epiak's, the state of its buffer, the files it read
(and why it ignored any) and the last gaps in its data.

The identity is only used to find the same machine known from another source (a plugin, a host added
by hand): see [One machine, several sources](plugins.md#one-machine-several-sources). It is never
shown as data and an older agent that does not send it works unchanged.

A host's clock more than 10 minutes ahead of Epiak's has its future samples refused rather than
stored at a wrong time; keep hosts on NTP.

## When the server is away

If Epiak cannot be reached, the agent keeps its metrics on disk, in `/var/lib/epiak-agent/buffer/`,
up to 2 hours or 64 MB, and sends them, oldest first, when Epiak is back. Graphs then have no hole.

Past either bound the oldest data is dropped. The agent reports the gap (from, to, how many samples)
and Epiak shows it on the agent and counts it in `epiak_agent_dropped_samples_total`. If the disk is
full, the agent keeps sending live data and reports its buffer as `unavailable`.

## Agent stopped, or host down

Each host with an agent gets an object "agent is not reporting", a child of the host. When nothing
arrives from the agent for 60 s and the host still answers its own check, it opens an incident and
you get one message. When the host itself is down, the host's incident covers it: the agent is
listed among the impacted, and no second message is sent.

### When the machine is shutting down

When the system the agent runs on is shutting down (a restart, a power off), the agent tells Epiak
just before it exits, so a restart is not a storm of alerts. The shutdown is on the host's timeline.
Stopping or restarting the agent's service alone says nothing. There is nothing to configure.

## Updates

`POST /api/v1/hosts/web1/agent/update` updates one agent to Epiak's version.
`POST /api/v1/agents/update` updates every agent that is behind, in two waves: about a tenth of them
first (at least 1, at most 10), the rest only after all of the first came back on the new version.
If any of the first wave fails, or does not come back within 5 minutes, the second wave does not
start. With the `agent_auto_update` setting on, Epiak does this by itself after it is upgraded.
Both routes need an administrator signed in (the **Agents** screen); an API token is refused.

The restart after an update is the service manager's: systemd's `Restart=always`, or `supervise-daemon`
on OpenRC. An update never leaves a host without an agent. The running agent downloads the new binary, checks
its checksum, and starts it as a trial. Only if the trial connects to Epiak within 60 s does it
replace itself and restart. Otherwise the new file is deleted, the old agent keeps running, and the
update shows as failed, with the reason, in `GET /api/v1/agent-updates`. The previous binary stays
as `/usr/local/bin/epiak-agent.prev`.

Epiak accepts agents of its own version and of the previous minor version. An older agent is
refused when it connects; install it again with a new command.

## Repair, remove, uninstall

- **Repair**: ask for a new install command for the same host and run it. The new key replaces the
  old one at once; the host's history stays.
- **Remove**: deleting the host in Epiak revokes its agent at once. The next connection is refused,
  and the agent says so in its log.
- **Remove the agent** from the host's page (administrators; spec 059). Epiak asks the agent to
  uninstall itself over its open connection. When the agent answers that its removal is scheduled,
  Epiak revokes its certificate. The host keeps its history and its own checks. Through the API:
  `POST /api/v1/hosts/web1/agent/uninstall`, with `{"revoke_only": true}` to revoke without asking
  the agent. Epiak waits up to a minute for the answer. If the agent is offline, or older than the
  version that can remove itself, the page says so and shows the command below, with "Revoke only".
- **Uninstall** on the host, as root, by hand. It keeps `/etc/epiak/actions.d/`:

```sh
systemctl disable --now epiak-agent; rm -rf /usr/local/bin/epiak-agent /usr/local/bin/epiak-agent.prev /etc/epiak/agent.yaml /var/lib/epiak-agent /etc/systemd/system/epiak-agent.service; systemctl daemon-reload
```

On OpenRC (Alpine):

```sh
rc-service epiak-agent stop; rc-update del epiak-agent default; rm -rf /usr/local/bin/epiak-agent /usr/local/bin/epiak-agent.prev /etc/epiak/agent.yaml /var/lib/epiak-agent /etc/init.d/epiak-agent
```

## Letting the server run checks from this host

By default an agent runs no check for the server. A host opts in with one file, **written by root on
that host**: `/etc/epiak/vantage.yaml`. Until it exists the agent is not offered as a place to run
checks from, and the server cannot make it connect to anything. Editing a check in Epiak never
edits this file; the screens only show what it says.

Update the agent first: an agent from before this feature never reports the file.

```yaml
# /etc/epiak/vantage.yaml: lets the Epiak server run its checks from this host.
targets:                # required: what may be checked from here
  - 192.0.2.0/24        # an address range (CIDR), or a single address
  - db.example.test     # an exact name: that name, whatever it resolves to
ports: [80, 443, 5432]  # optional: only these ports. Absent: any port
kinds: [ping, tcp, http, tls]   # optional. Absent: ping, tcp, dns, http and tls
allow:                  # every switch is off unless written
  secrets: false        # checks that carry a password or token
  requests: false       # HTTP methods other than GET and HEAD, custom headers, a body
  content: false        # HTTP checks that search the response for a text
  loopback: false       # 127.0.0.0/8 and ::1
  link_local: false     # 169.254.0.0/16 and fe80::/10
  metadata: false       # cloud metadata addresses (169.254.169.254, 169.254.170.2, 192.0.0.192, ...)
runs_per_minute: 30     # optional, 1 to 600 (default 30), over all checks
```

Every key:

| Key | Meaning |
|---|---|
| `targets` | **Required.** Address ranges (CIDR or one address) and exact names. A check's target is allowed when its name is listed, or when the address it resolves to **on this host** is in a range. `0.0.0.0/0` is accepted when you write it (a server that watches public sites needs it). No wildcards, at most 64 entries. |
| `ports` | Only these ports. Absent or empty: any port. |
| `kinds` | Which checks may run: `ping`, `tcp`, `dns`, `http`, `tls`. `speed` is never allowed, even listed: the file is ignored if you write it. |
| `allow.secrets` | Accept a check that carries a password or token. Off: the server refuses to save such a check on this host. |
| `allow.requests` | Accept HTTP methods other than GET and HEAD, custom headers and a body. |
| `allow.content` | Accept HTTP checks that search the response for a text (the body is read, 64 KiB at most). |
| `allow.loopback`, `allow.link_local`, `allow.metadata` | Accept this host's own addresses, link-local addresses and cloud metadata addresses. Leave them off unless you mean it. |
| `runs_per_minute` | At most this many runs a minute over all checks; a run past it is refused, not queued. |

**Permissions.** The file must be a regular file owned by root, not writable by its group or by
others, in a directory root alone can write, and **not a symbolic link**. Otherwise the agent
**ignores** it, exactly as if it were absent, and says why. A file that does not parse (an unknown
key, a bad range, an empty `targets`, `runs_per_minute` outside 1 to 600) is ignored the same way.
The file is read at start and again when it changes; no restart is needed.

```sh
install -m 0644 -o root -g root vantage.yaml /etc/epiak/vantage.yaml
```

**What an agent never does, whatever the file says:** connect to the unspecified address (`0.0.0.0`,
`::`), multicast or broadcast; use a proxy from its environment; follow more than 3 redirects, or
one to a place outside `targets`; run for longer than 30 s; run more than 4 checks at once. It checks
every address it resolves against the file, **connects to the address it checked** (so a name that
changes its answer cannot move the request) and sends back only: up, down or refused, the time it
took, a short reason code and, for a certificate, its expiry. Never a response body, a DNS answer or
the system's error text. A refusal is logged with the check's number and a reason, never with its
parameters or secret.

**How to check that the agent read it.** Open the check editor, or the host's page: the host lists
what it allows ("Allows ping, tcp to 192.0.2.0/24 ...") or says it does not, or that the file is
being ignored and why. On the host, an ignored file is logged:

```sh
journalctl -u epiak-agent | grep -i "vantage file"
```

### Why this lives on the host

ADR-0008's line is that a compromised server must not become a way to make every host act: the
server sends an agent only the name of an action root wrote on the host. Choosing what an agent
**connects to** is a narrower power, but it is the one an attacker wants once inside the server: a
request from inside a network the server cannot reach, a port scan by another name, a read of
`127.0.0.1` or of the cloud metadata address. A switch in Epiak's own screens would be flipped by that
attacker, on every agent at once. So the scope, the kinds and the limits are written on the host, by
root; the server can only choose **within** them, and learns only whether the target answered and how
fast. Even inside the scope a compromised server can probe the listed ports at the listed rate: keep
`targets` narrow. The decision and its alternatives are in
[ADR-0021](../decisions/0021-run-checks-from-agents-that-allow-it-on-the-host.md).

## Files on the host

| Path | Content |
|---|---|
| `/usr/local/bin/epiak-agent` | the binary (`.prev` after an update) |
| `/etc/epiak/agent.yaml` | Epiak's address and the host's name |
| `/var/lib/epiak-agent/` | the key, the certificate and the buffer (root only) |
| `/etc/epiak/actions.d/` | local checks and actions, written by root |
| `/etc/epiak/vantage.yaml` | lets the server run its checks from this host (optional, written by root) |
| `/etc/systemd/system/epiak-agent.service` | the service (systemd) |
| `/etc/init.d/epiak-agent` | the service (OpenRC) |

The agent runs as root in this version. Its logs are in `journalctl -u epiak-agent`, or on OpenRC in the
system log tagged `epiak-agent` (`grep epiak-agent /var/log/messages` on Alpine).

### What differs on OpenRC

The agent, its metrics, updates, reboot and clock items, listening ports, containers and the
firewall's files work as on systemd (the firewall's service state comes from `/run/openrc`). The
**failed services** item and its alert ("A service failed") are fed from `/run/openrc`: a service
OpenRC marked failed, or one it holds as started whose daemon (the pidfile it recorded) is gone, is
reported by its name, with nothing run. The list of the host's **services** has the services OpenRC holds as started or failed, none of them scheduled: OpenRC has no timers. The **top processes** diagnostic runs BusyBox's `top` in one
batch snapshot where `ps` is BusyBox's, which has no `--sort`. The **service status** diagnostic runs `rc-service <name> status`. Pending updates on
Alpine are counted with `apk` from the package lists already on the host (`apk update` is yours to
schedule, the agent never runs it), and do not say how many are security updates, since `apk` does not.

## Containers

The agent runs in a container (a Proxmox LXC, Docker) like on any host. There, `/proc/stat` shows
the host's processors at work, not the container's: two quiet containers on a busy node would report
the node's load. The agent notices it is in a container and takes the CPU from the container's own
cgroup instead, under the same series (`node_cpu_seconds_total`), as a share of the CPUs the
container may use. Memory and filesystems are the container's own; a disk shared with the host shows
the host's use of it.
