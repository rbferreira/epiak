# Security

Epiak watches the machines you run, so it holds a map of them and, optionally, a way to act on
them. This page says what each part can reach, what is stored and how it is protected, what leaves
the machine, and where the limits are. It describes what the code does; where it falls short, it
says so.

## Reporting a vulnerability

Please report it privately, not in a public issue or discussion.

1. Open <https://github.com/rbferreira/epiak/security/advisories/new> (on the repository: **Security**,
   then **Report a vulnerability**).
2. Say what you found, which version, how to reproduce it and what an attacker gains. A short proof
   is enough; please do not test on an installation that is not yours.

You will get an answer through the advisory. A confirmed problem is fixed in private, released, and
then published as an advisory that credits you, unless you prefer otherwise. Please give us a
reasonable time to release a fix before you disclose it.

There is no e-mail address for reports, on purpose: the advisory keeps the report, the discussion
and the fix in one private place.

## Supported versions

Epiak is at 0.1. Until 1.0, only the **latest release** receives security fixes; upgrade to
receive them. After 1.0 this table will list the supported lines. The rules for what a version
number promises are in [docs/versioning.md](docs/versioning.md).

| Version | Fixes |
|---|---|
| Latest release | yes |
| Any earlier release | no, upgrade |

## What each component can touch

| Component | Runs as | Reaches | Notes |
|---|---|---|---|
| Server (`epiak`) | the user you start it as; the container image runs as an unprivileged user (uid 65532) in a distroless image with no shell | its data directory; the network addresses of the checks, exporters, readers, plugins and notification channels an administrator configures | One static binary. It listens on `:8443` (all interfaces) unless `EPIAK_LISTEN` says otherwise. The container's binary holds `CAP_NET_RAW` as permitted only, for ping. |
| Agent (`epiak-agent`) | **root**, as a systemd service, with no systemd sandboxing | the host: `/proc`, `/sys`, systemd over D-Bus, the actions directory, and whatever root's commands reach | Details below. It opens no port. |
| Plugins | inside the server process, in a WebAssembly sandbox | only the hosts an administrator approved, through Epiak's own HTTP function | Details below. |
| Web interface | the browser | Epiak's own origin only | A strict Content-Security-Policy; no third-party script, style, font or connection. |
| Status pages and panels | served by the server, without a sign-in | what an administrator chose to show | See "Surfaces without a sign-in". |

### The agent

The agent is the most privileged thing Epiak installs, so this is its whole behavior.

It **only connects out**, to Epiak's own HTTPS port, and listens on nothing. The one other place it
connects to is the target of a network check the server asks it to run, and only when the host's
`/etc/epiak/vantage.yaml` allows it (below).

It **reads**:

- the system's counters through node_exporter's collectors, embedded as a library: CPU, memory,
  filesystems, disk I/O, network interfaces, load, pressure (`/proc`, `/sys`), plus hardware
  sensors and `.prom` files in `/var/lib/node_exporter/textfile_collector` when a monitoring
  package asks for them;
- the names of the systemd units in the failed state, over D-Bus;
- the names of processes (`/proc/<pid>/comm`), only to recognize a fixed short list of services
  (for example `dockerd`, `postgres`, `pveproxy`); nothing else about processes is sent;
- the host's established outbound TCP connections (`/proc/net/tcp` and `tcp6`), reported as an
  aggregate by remote address and port, to suggest dependencies between hosts. A suggestion is
  applied only when an administrator confirms it;
- the identity of the machine: `machine-id`, host name and the MAC addresses of its interfaces,
  sent to tell the same machine apart when several sources describe it;
- the files of `/etc/epiak/actions.d/`;
- the **Docker engine**, when the host has one, through its socket (`/var/run/docker.sock`, or
  rootful Podman's): `GET` requests to four paths only (the version, the container list, a
  container's details, the events), and on Podman 4.7 or later a fifth, Podman's own record of one
  container (`/v…/libpod/containers/{id}/json`, decoded to the single flag that says whether a
  person stopped it, asked only for a container that just stopped), through a client that cannot
  send anything else. What is kept
  of a container is its name, image, state, health, restarts, exits, ports and an allow-list of
  labels (the Compose project and service, the Coolify resource); never its environment variables,
  mounts, other labels, logs or command. Its usage is read from the kernel's cgroup v2 files;
- the machine's **system signals**: the kernel log (`/dev/kmsg`), only to recognise faults and
  processes killed for memory, whose names are sent; the reboot-required marker; how the last
  shutdown ended; and the pending and security updates the package manager already knows of;
- the host's **listening sockets** (`/proc/net/tcp`, `tcp6`, `udp`, `udp6`): protocol, bound
  address and port, and the command name of the process that owns each (looked up once through
  `/proc/<pid>/fd`), within fixed bounds; never a connection's peer or data;
- the host's **firewall**, as facts, not contents: whether `ufw`, `nftables`, `firewalld` and
  `pve-firewall` are active (asked of systemd), and, for a fixed list of rule files
  (`/etc/ufw/ufw.conf` and `*.rules`, `/etc/nftables.conf`, `/etc/sysconfig/nftables.conf` and the files their `include` lines name (under `/etc`, regular files only, at most 64), `/etc/iptables/rules.v4` and
  `rules.v6`, `/etc/firewalld/zones/*.xml`, `/etc/pve/firewall/*.fw`), each file's SHA-256 and how
  many of its lines look like rules. A file is opened without following a symbolic link, read up to
  a bound, never executed, and its text never leaves the host. The live ruleset is not read.

It **can execute**, and only these:

1. **Local checks and actions** written in `/etc/epiak/actions.d/`. The commands are the ones in
   the file, run as root through `/bin/sh -c`, in `/`, with a minimal environment, in a process
   group killed at the timeout. Epiak can ask the agent to run an action **by its name**, never
   to run a command: a request carries a name and nothing else, and the agent refuses a name its
   files do not declare. A file is used only if it is a regular file (not a symbolic link), if it
   and every directory above it up to `/etc` is owned by root, and if neither group nor others
   can write to it. A file that breaks a rule is ignored as a whole. So the people who decide what
   runs on a host are the people who are root on it. See
   [Local checks and actions](docs/guide/actions-and-local-checks.md).
2. **Fixed diagnostics** inside the agent (disk usage, the status of a unit you name, the busiest
   processes). The programs and arguments are constants, run without a shell; the one thing a
   request can supply is a unit name, which must match a narrow pattern.
3. **Its own update**: it downloads the new binary from the server it is enrolled with, checks its
   SHA-256 against the value the server sent, starts it as a trial and replaces itself only if
   the trial connects back within 60 seconds. There is no signature checked on the host: the
   checksum comes from the same server as the binary.
4. **Its own removal**, when an administrator asks for it: a fixed script, run in a transient
   systemd unit.
5. **The package manager, read-only**, to count pending and security updates: `apt-get -s upgrade`
   (a simulation, without its lock), `dnf` or `yum --cacheonly check-update` (with `--security` for
   the second count), or `apk version -l '<'`. Fixed arguments, no shell, a fixed environment, the
   lowest priority, a time limit that kills the whole process group, and only a program found in
   `/usr/sbin`, `/usr/bin`, `/sbin` or `/bin` that is owned by root and writable by nobody else
   (never the agent's own `PATH`). Nothing is installed, downloaded or refreshed.
6. **A scan of its own network segment**, when an administrator asks for it (network discovery):
   an ICMP echo, TCP connects to a short port list and name lookups, with limits fixed in the
   protocol. The agent refuses a range that none of its own addresses is in, so a server cannot
   aim an agent at a network of its choice.
7. **Network checks for the server** (spec 092, ADR-0021), only when the host has
   `/etc/epiak/vantage.yaml`: a ping, TCP, DNS, HTTP or TLS check of a target the file covers. The
   file lives on the host, owned by root and writable by nobody else (as `actions.d`), because it is
   the host's owner, not whoever controls the server, who decides which networks this machine may
   be used to reach: a server that could choose would turn every agent into a way into the
   segment it sits in. The file names the kinds, the target ranges or names and the ports, and
   whether a check may carry a secret, a custom request (another method, headers, a body) or a
   content expectation; it is parsed strictly, and anything it does not understand makes the agent
   refuse every run. Before connecting, the agent checks every address a name resolves to and
   connects only to the one it checked; loopback, link-local and cloud metadata addresses are
   refused unless the file allows them, the unspecified, multicast and broadcast addresses always;
   proxies are ignored, redirects are capped at 3 and a secret's `Authorization` is dropped on a
   redirect to another endpoint; runs are limited per minute and at once, and a timeout is cut to
   30 s. What goes back is up or down, the time, and a reason code whose parameters are the
   check's own values or numbers: never a response, a DNS answer or a system message. The server
   holds a check's secret back from an agent whose file does not allow secrets. Without the file,
   the agent runs nothing for the server.

What an action or a local check **sends back**: the exit code and the first 4 KiB of output.
The `run` text of a local **check** is sent to the server and shown; the command of an **action**
stays on the host.

A consequence worth stating plainly: **whoever controls the Epiak server can make every agent
replace itself** with a binary the server serves, which then runs as root. The agent checks the
checksum it is given, but the server gives it. Treat the server as the most sensitive machine in
the installation, and keep administrator access and the data directory tight.

### Plugins

A plugin is one WebAssembly module run by the server on wazero (pure Go). It is a way to read
other systems (a hypervisor, a controller) and turn them into hosts; it never acts on what it
reads.

- **No files, no environment variables, no arguments, no sockets.** The module is given none of
  these. Its only way out is Epiak's HTTP function.
- **HTTP only to approved hosts.** A plugin declares the hosts it will contact; an administrator
  approves them when activating it. A request to any other host is refused before a connection is
  opened, and a redirect is followed only to an approved host. Requests go direct (the proxy
  environment is not used); the answer is capped (4 MiB by default, 16 MiB at most). Approved
  hosts may be on your private network: that is what a plugin is for, so approve only what the
  plugin needs.
- **Limits per plugin**, set by the administrator within bounds: memory (64 MiB by default, 256 MiB
  at most), time per call (30 s by default, 300 s at most), discovery interval. A call past its
  time limit is stopped.
- **Who may load one**: only an administrator, by uploading it or by placing it in the `plugins/`
  directory of the data directory. Installing, activating, configuring and removing are audited.
  A plugin's secrets are sealed like every other secret.
- **Signatures.** A plugin signed with the project's Ed25519 key is "official"; any other is
  "unofficial", and before an unofficial plugin is activated Epiak says it is someone else's code
  that the project did not review. **In this release no project key is embedded in the binary, so
  every plugin, including the ones in this repository, is shown as unofficial.** The sandbox and
  the approval of hosts apply either way. The signature says who built the module; it is not what
  confines it.

### The MCP endpoint

Epiak can serve the Model Context Protocol at `/api/v1/mcp` for AI assistants. It is **off by
default** and calls no model itself. A client signs in with an API token; each tool calls the
public API with that token, so a tool can do exactly what the token's owner may do and no more,
and the audit log names the token. A read-scope token is never offered the acting tools
(acknowledge an incident, start or end maintenance, write a knowledge draft). Text a monitored host
wrote (a failure reason, a label) is wrapped in a marked block so a model can tell data from
instructions. This lowers the risk of prompt injection; it is not a guarantee, so give an assistant
a read token unless it must act.

## Trust boundaries

**Browser to server.** HTTPS only. A session cookie is `HttpOnly`, `Secure` and
`SameSite=Strict`; every request that changes something also needs a CSRF token in a header, which
a script from another site cannot read. The interface is served with
`Content-Security-Policy: default-src 'self'` (no inline or third-party script), `frame-ancestors
'none'`, `X-Content-Type-Options: nosniff` and `Referrer-Policy: no-referrer`. TLS 1.2 is the
minimum. Once Epiak serves a certificate browsers trust, it also sends
`Strict-Transport-Security` for 7 days (never with its self-signed one); the install guide says how
to back out of it. The sign-in endpoints take only a same-site JSON request, so a form on another
site cannot post to them.

**Agent to server.** The agent and the server authenticate each other with certificates, over
TLS 1.2 or later.

- An administrator asks for an install command for a host that already exists. It carries a
  **single-use enrollment token**, valid for one hour, stored only as a hash. The command also
  carries the **pin** of the server's public key, so the script, the agent binary and the enrollment
  all go to your Epiak even when its certificate is self-signed.
- The agent creates its own key on the host (it never leaves it); the server's own certificate
  authority signs a certificate for it, valid for 90 days and renewed over the connection. The CA
  and its keys are stored sealed in the database.
- The server accepts only the **one certificate currently recorded** for a host: a renewed or
  repaired agent's old certificate stops working, and deleting a host revokes its agent at once.
- A refused enrollment (an unknown, used or expired token) gets one answer for all three cases, and
  is written to the audit log at most once a minute for each address.
- The agent binaries a server serves are checked against checksums built into it. The
  server accepts agents of its own version and of the previous minor version.

**Server to the things it watches.** The server connects to the addresses an administrator
configures: checks, exporters, readers, plugin hosts, notification channels, the heartbeat
address. These addresses are the administrator's choice and are **not** restricted to public
addresses, because a homelab's services are on private ones. The consequence is that an
administrator can make the server send requests to any host it can reach; there is no separate
protection against that, since administrators can already do far more. Operators and viewers
cannot configure any of it.

The server also makes **one kind of connection nobody configured**: when a host's agent reports a
new listening port, the server tries one TCP connect to it, at the address Epiak already has for
that host and never any other, to learn whether another machine could reach it (spec 087, part 2).
It tries again when the host's firewall report changes and once a day while nobody has accepted
the port; an accepted port is not tried again. At most four at once, 64 a pass, 8 for one host,
2 seconds each, and never a disabled host. Nothing is sent on the connection. *Settings → Server* turns
it off; then no port is called reachable.

**Roles.** Three fixed roles: viewer (read), operator (acknowledge incidents, run actions and
diagnostics, manage maintenance) and administrator (everything, including users, tokens,
backups, plugins and settings). An API token never exceeds its owner's role, and a read-scope
token cannot change anything. **An API token never reaches an account or whole-installation
route** (users, passwords, two-factor, sessions, tokens, backups' download and restore, the
configuration file, agent installation and removal and the like): those answer only a browser
session, and every route is classified so in a list the tests check. The system refuses to remove
or demote the last enabled administrator.

**What viewers read.** A viewer sees that a check or a target has headers, a body or a query
string, never their values; error messages never carry an address. The heartbeat address is a
secret, sealed like the others. A stored password or token (of a check, a target, an e-mail or
ntfy channel, the off-site copy) is sent only to the endpoint it was given for: moving that
endpoint (another host, port or scheme) needs it typed again, while another path on the same
endpoint keeps it.

## What is stored, and how it is protected

Everything is in the data directory: one SQLite database, the metrics storage, and a key file.

| What | How it is stored |
|---|---|
| User passwords | Argon2id (19 MiB, 2 iterations, random salt, PHC format), at least 12 characters. A login for an unknown user spends the same time as a known one. |
| Sessions | A random value in the cookie; only its SHA-256 is stored. Idle limit 12 hours, absolute limit 7 days; a disabled user's sessions stop working. Each person sees and ends their sessions; an administrator ends anyone's. An ended session's live updates stop within 5 seconds. A password change or reset, or turning two-factor on or off, ends the user's other sessions. |
| Two-factor | The TOTP secret is sealed (below). Ten recovery codes of 80 random bits each, single-use, only their SHA-256 stored. A sign-in waiting for its code is not a session: it lasts 5 minutes and takes 5 codes. |
| Device cookies | A browser that signed in gets a random value, only its SHA-256 stored, for 90 days, used only to throttle its sign-ins apart from others'. A password change forgets them. |
| API tokens | 256-bit random, shown once, only the SHA-256 stored; they can expire and can be revoked. |
| Enrollment tokens, panel codes and panel tokens, status-page links | Random, only the hash stored. A panel's one-time code lasts 10 minutes. A status page's link carries 256 random bits. |
| Secrets Epiak must use again (exporter and webhook credentials, notification tokens, the heartbeat address, the AI provider's key, off-site backup credentials, the automatic backup password, the agent CA's keys, plugin secrets, users' TOTP secrets) | **Sealed** with XChaCha20-Poly1305 under a 256-bit key in `secret.key` in the data directory, created at first start with mode 0600; Epiak refuses a key file that group or others can read. Each secret is bound to its own place, so one cannot be swapped for another. A copy of the database without the key file reveals none of them. Secrets are never returned by the API or written to logs or to configuration exports. |
| Backups | Encrypted with a password you choose, in [age](https://age-encryption.org) passphrase mode (scrypt), so the standard `age` tool opens them. A backup **contains the database and `secret.key`**: the password protects everything in it, so choose a long one and keep it apart from the backup. |
| The audit log | Who did what and when: sign-ins, failed sign-ins, configuration changes, actions run, enrollments, backups. It is part of the database and of backups. |

**Two-factor sign-in.** Accounts can sign in with a second factor: a TOTP code (RFC 6238,
six digits, 30-second steps, one step of clock drift either way) from any authenticator app, after
the password, or one of ten single-use recovery codes. A code is accepted once. Administrators
choose who must have it (nobody, administrators, everyone); a new installation requires it of
administrators, an upgraded one keeps signing in as before until an administrator decides. The
actions that could take over an account or the installation (passwords, users and roles, tokens,
two-factor, backups and restore, the configuration import, plugins, the AI provider, the
certificate, agent removal) ask for the password, and the code, again when the sign-in is more
than 10 minutes old. `epiak reset-two-factor <user>`, run on the server by someone who can write
the data directory, removes a user's two-factor when the last administrator lost the phone.

**Sign-in throttling.** Every attempt is counted before anything is checked, so a burst cannot
slip through. After five failures for a user name, or from an address, each further one doubles the
wait, up to 15 minutes; the right password clears the password's count. The second step has a
count of its own, which only a complete sign-in clears, never the password alone, so re-entering
the password does not buy more codes; re-authentication counts the same way. A browser that signed
in to the account before has counts of its own, so a stranger's failures do not lock its owner out.
The address is the connection's own, unless the request comes from a proxy listed in
`EPIAK_TRUSTED_PROXIES`, whose `X-Forwarded-For` then names the client: **behind a reverse proxy,
without that setting, every client appears to come from the proxy** and shares its count.

**Surfaces without a sign-in.** Three things answer without an account, each by choice:

- the sign-in page and its endpoint;
- a **status page**, only after an administrator publishes it. It shows names the administrator
  typed, states, 90 days of uptime and the titles of open incidents; never host names, addresses,
  labels, check names or failure reasons. It is reached by a secret link (or, if enabled, at
  `/status`), answers 30 requests a minute per address, and sets no cookie;
- a **panel** (a read-only overview for a wall display) is claimed once with a one-time code and
  then holds a session token that does not expire until an administrator revokes the panel. Anyone
  who has the device has the overview.

Also public by necessity, so a new host can install its agent: the agent install script and the
agent binaries (with their checksums), at `/install.sh` and `/agent/v1/download/`. They contain no
secret.

## What leaves the machine

Epiak does not phone home, has no telemetry and makes no request you did not configure. The
outgoing traffic is:

- **Checks and collection** to the addresses you set. An internet speed check, if you create one, uses `speed.cloudflare.com` unless you give another address.
- **Notifications** to the channels you set (Telegram, webhooks, e-mail, ntfy, Discord, Slack;
  Telegram goes to `api.telegram.org`, and ntfy to `ntfy.sh` unless you name your own server):
  the incident's text, the object's name and its state. Webhooks are signed with HMAC-SHA-256.
- **The heartbeat**, if you turn it on: a plain request to the address you chose, at an interval.
- **Off-site backups**, if you turn them on: the encrypted backup file to your S3-compatible
  bucket or SFTP server (SFTP pins the host key).
- **The agent binaries**: a server running a release downloads the agents of its own version from
  this project's GitHub release when it starts, and keeps them only if they match the checksums
  built into it. An air-gapped server can be given the files by hand.
- **The vendor list of network devices (OUI)**, only if an administrator asks for it.
- **A model**, only if an administrator chose a provider and switched a feature on. Before a
  feature can be switched on, Epiak shows the exact request it would send, word for word. What is
  sent is the instructions and a bundle about the incident (its facts, timeline and the knowledge
  entries about the object), and for the question-to-PromQL feature, a question and the names of
  metrics and labels, never their values. With no provider configured, nothing is ever sent to any
  model. Every call is recorded (feature, model, tokens, outcome), never its text. The
  provider's key is sealed.
- **Plugins**, only to the hosts approved for them.

The container image and the release binaries are built in public from this repository. How to
check them is in [docs/guide/verify-release.md](docs/guide/verify-release.md).

## Known limits

Stated plainly, so you can decide what to put around Epiak.

- **No single sign-on, and a second factor that can be phished.** Two-factor sign-in uses TOTP
  codes, which a convincing fake sign-in page can relay; there are no security keys (WebAuthn) yet.
  An upgraded installation has two-factor off until an administrator requires it. API tokens, and
  so the MCP endpoint, have no second factor; they are refused on every account and
  whole-installation route instead. If Epiak faces the internet, put it behind a VPN or an
  authenticating proxy. Throttling slows guessing; it does not stop a patient attacker.
- **First start.** There is no default password. If you do not give an administrator password at
  install, Epiak makes a random one-time password for `admin`, writes it to its log, and forces a
  change at first sign-in; until then each start replaces it. Anyone who can read the log in that
  window can take the account: pass `EPIAK_ADMIN_PASSWORD` at install, or sign in at once.
- **Behind a reverse proxy, set `EPIAK_TRUSTED_PROXIES`.** Without it, sign-in throttling, the audit
  log and the status page's limit see one client, the proxy.
- **The agent runs as root and its unit has no sandbox.** It was written to do little, and what it
  runs is fixed as described above, but it is a root process on every monitored host.
- **Agent updates are not signature-checked on the host.** An agent checks the new binary against
  the checksum its server sends, so it trusts that server (see "The server is a trust anchor").
- **A self-signed certificate by default.** HTTPS works from the first start with a certificate
  Epiak makes itself; browsers warn about it until you install your own (Settings, or the TLS
  endpoint) or put a proxy in front. Agents are not affected: they pin the key.
- **The server is a trust anchor.** It signs the agents' certificates and tells them which binary to
  run. Protect it as you would a configuration-management server.
- **Administrators can reach any address the server can.** See "Server to the things it watches".
- **Releases and plugins.** Release files and the container image are signed with keyless cosign
  from the project's release workflow, and the signature is checked as described in
  [docs/guide/verify-release.md](docs/guide/verify-release.md). The binaries themselves are not
  yet bit-for-bit reproducible. No plugin is "official" in this release (see Plugins).
- **Single node.** There is no cluster and no replication; a backup is the way to recover.
- **A backup is the whole installation.** It holds the database and `secret.key`, so a backup and
  its password open every secret in it.

## Hardening checklist

- Keep the server behind a VPN or a reverse proxy that passes TLS through to port 8443 (agents need
  Epiak's own TLS port). Behind a proxy, set `EPIAK_TRUSTED_PROXIES` to its address.
- Require two-factor sign-in at least of administrators (*Settings → Server*), after setting it up
  on your own account.
- On Telegram, once your people linked their accounts, turn on "Only linked operators and
  administrators can press I'm on it" (on for a new installation).
- Set `EPIAK_ADMIN_PASSWORD` and `EPIAK_BACKUP_PASSWORD` at install; keep the backup password
  outside the machine.
- Create API tokens with the shortest expiry and the lowest scope that work. Give an AI assistant a
  read token.
- Keep `/etc/epiak/actions.d/` owned by root and short; review every `run` line like a cron job.
- Turn on the off-site backup copy. Keep `secret.key` and the database out of other backups that
  are not encrypted.
- Publish a status page only for what you want the world to know.
- Upgrade: fixes go to the latest release only.
