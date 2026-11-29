---
status: accepted
date: 2026-11-29
decision-makers: maintainer
---

# Run network checks from agents that allow it on the host, and combine the vantages with a rule

Decided by the maintainer on 2026-11-29; the design was delegated and is recorded here.

## Context and Problem Statement

Epiak's network checks (ping, TCP, DNS, HTTP(S), certificate expiry, speed) run from the server
only (`internal/probe`, `internal/checks`). Agents run only the local checks that root wrote on
their host (ADR-0008). So when a check fails, Epiak cannot tell **the service is down** from **the
path from the server to the service is down**. Spec 019's `vantage_hosts` softens this for the
server's own uplink: while a host named there fails, what the server probes waits under its
incident. It cannot see a broken route between two sites, a firewall rule that drops only the
server's address, a service that is up for the office and down for the internet, or an internal
service in a segment the server cannot reach at all.

A comparable open-source product (AGPL-3.0, read for ideas only) lets a check run from
several of the servers it monitors and combines their verdicts with a rule (`all` or `any`), and
counts a collector that did not report as unknown, not as down. The maintainer decided to build the
same idea in Epiak. The design study of 2026-11-29 (core comparison, section E.4) wrote the
proposal; this ADR decides it.

It changes a structural decision. ADR-0008 says a compromised Epiak server must not become a way
to make every host act: the server sends an agent only the **name** of an action root wrote on the
host, and an agent's checks are defined on the host. Here the server would choose **what an agent
connects to**. That is a narrower power than running a command, but it is new, and it is exactly
the power an attacker wants once inside the server.

## The threat

The attacker is whoever controls the server: a compromise of its process or its data directory,
or an administrator account taken over. ADR-0008 already accepts that such an attacker owns the
monitoring itself (it can lie about every state). What this feature could add, if unbounded:

1. **A pivot (server-side request forgery).** Each agent sits in a network segment the server may
   not reach: a database VLAN, a management network, a home LAN behind NAT. A check of the
   attacker's choosing, run there, is a request from inside that segment. HTTP with methods,
   headers and a body is enough to reach an internal admin API that trusts its network (a router,
   a hypervisor's API with no auth on the LAN, a Docker socket exposed on TCP).
2. **A port scanner by another name.** TCP checks to every port of every address of the segment,
   created through the API, map the network from inside, at the rate the server asks.
3. **Exfiltration through the result.** Whatever comes back is data the attacker can read: an
   HTTP body searched for a string, a DNS TXT answer echoed in a reason ("expected X, got Y"), an
   error message that names a resolved internal address, a JSON value. A regular-expression
   expectation changed between runs leaks a page one bit per run.
4. **The agent's own host.** `127.0.0.1` and `::1` reach services that listen only locally because
   they trust local callers (a database, an admin port, the Docker API on TCP); `0.0.0.0` reaches
   them too on Linux.
5. **Cloud metadata.** `169.254.169.254` (and `169.254.170.2`, `192.0.0.192`, `fd00:ec2::254`, `fd00:ec2::23`, `100.100.100.200` on some clouds)
   hands out the instance's credentials to any local caller.
6. **Secrets.** A check's password or token would travel to every agent chosen, where a log line
   or a crash dump could keep it.
7. **Amplification.** Many agents told to run heavy checks at a short interval against one
   target: a speed test moves hundreds of megabytes; HTTP redirects multiply connections.

## Decision Drivers

* ADR-0008's line holds: **what a host does at the server's word is allowed by root on that host**.
  A compromised server must not be able to widen what any agent does.
* Off by default, everywhere, and nothing changes for an installation upgraded in place.
* One mechanism a homelab owner understands in a minute and a small company can roll out with the
  tool it already uses to place `/etc/epiak/actions.d/` files.
* The result says whether the target answered and how fast, never what it said.
* Unknown is not failing: an agent that is down, too old, or that refuses a job makes its vantage
  unknown, never down.
* The agent's budget (ADR-0011) and binary limits: no SQLite or server code in the agent.

## Considered Options

* **A. Checks run from agents, allowed per agent by a root-owned file on the host that sets the
  scope, the kinds and the limits; the server chooses only within it** (chosen).
* **B. As A, but enabled by a per-agent switch in the server's UI**, audited.
* **C. A second Epiak server as a satellite** in each remote network, reporting to the main one.
* **D. External probes**: a public probe network or a hosted uptime service.
* **E. `vantage_hosts` alone** (spec 019), as today.

## Decision Outcome

Chosen option: **A**, because it is the only option in which a compromised server gains nothing an
owner of the host did not write down, it reuses a mechanism Epiak already has (host files under
`/etc/epiak/`, ignored when not root's), and it adds no component to install.

### Where the line is drawn, and why on the host

ADR-0008 draws the line for actions and local checks on the host. Spec 070 let the server send
scans without a host file, because a scan is confined **structurally** to a range one of the
agent's own addresses is in, at a capped pace, and returns only what discovery returns. A check
has no such natural confinement: its target is any address or name. A switch in the server's UI
(option B) would be flipped by the very attacker this ADR is about, on every agent at once. So the
switch and the scope live on the host, and the server can only narrow them.

### The host file

`/etc/epiak/vantage.yaml`, read at start and when it changes (as `actions.d`). **Absent, the agent
runs no check for the server.** Ignored, and reported as ignored, when anyone but root can write
the file or its directory, or when it does not parse: an ignored file is the same as no file.

```yaml
# Lets the Epiak server run its checks from this host (ADR-0021).
targets:              # required: what may be checked from here
  - 192.0.2.0/24      # an address range: every address in it
  - db.example.test   # an exact name: that name, whatever it resolves to
ports: [80, 443, 5432]          # optional: only these ports; absent: any port
kinds: [ping, tcp, http, tls]   # optional: absent means ping, tcp, dns, http and tls
allow:
  secrets: false      # checks with a password or token
  requests: false     # HTTP methods other than GET and HEAD, custom headers, a body
  content: false      # HTTP checks that search the response for a text
  loopback: false     # 127.0.0.0/8 and ::1
  link_local: false   # 169.254.0.0/16 and fe80::/10
  metadata: false     # cloud metadata addresses
runs_per_minute: 30   # optional, 1 to 600
```

- **Targets** are address ranges (CIDR) and exact host names. A check's target is allowed when its
  name is listed exactly, or when the address it resolves to on the agent lies in a listed range.
  `0.0.0.0/0` is accepted when someone writes it: a VPS that watches public sites needs it.
  No wildcards.
- **The check is made on the address that was checked.** The agent resolves the name itself,
  checks every address against the scope and the refused classes below, and connects to the address
  it checked, so a name that changes its answer between the check and the connection (DNS
  rebinding) cannot move the request. Every connection a check makes goes through that check: an
  HTTP redirect to another host is checked again, and refused when outside the scope.
- **Refused classes, unless the file allows them**: loopback, link-local (which holds
  `169.254.169.254`), the metadata addresses (`169.254.169.254`, `169.254.170.2`, `192.0.0.192`, `fd00:ec2::254`,
  `fd00:ec2::23`, `100.100.100.200`). **Always refused**: the unspecified address (`0.0.0.0`, `::`), multicast and
  broadcast.
- **Kinds**: ping, TCP, DNS, HTTP(S) and certificate expiry. **Never a speed test**, even listed: it
  moves hundreds of megabytes by design, the one kind that turns agents into an amplifier.
- **DNS**: a check that names its DNS server is a connection to that server and must be in scope;
  one that uses the host's resolver asks the resolver the host already uses (which may be on
  loopback, as systemd-resolved is). The answer never leaves the agent.
- **No proxy**: the agent's checks ignore proxy variables in its environment, so the scope is
  checked against the real destination.

### What the server may send, what the agent sends back

- A job is one run: the check's kind and the parameters of that kind, its timeout (capped at 30 s
  by the agent), and its secret only when the file allows secrets **and** the check's owner chose
  that agent (choosing it is the owner's explicit act; the server refuses to save an agent vantage
  that would need a secret the agent does not accept). The agent keeps nothing between runs and
  never writes a job's parameters or secret to its log: a refusal is logged with the check's
  number and the reason code.
- HTTP from an agent is `GET` or `HEAD`, without custom headers or a body, unless `requests` is
  allowed; at most 3 redirects; the response body is read only when `content` is allowed and the
  check has an expectation, and at most 64 KiB of it.
- **The result is a state, a duration and a reason code**: up, down or refused; the time taken; a
  code from a closed list (`timeout`, `refused`, `unreachable`, `dns_not_found`, `http_status` with
  the 3-digit status, `tls_invalid`, `tls_expires` with days and date, …). For a certificate, its
  expiry date. **Nothing the target said travels back**: no body, no DNS answer, no header, no
  error text from the system (it can name a resolved address). The agent maps errors to codes; an
  error it cannot classify is `@error` with no text.
- **Limits on the agent**, whatever the server asks: `runs_per_minute` (default 30, at most 600)
  over all checks, 4 runs at once, 30 s per run. A job past a limit is refused, not queued.
- An agent announces the feature in `Epiak-Agent-Features` and reports what its file allows (the
  targets, ports, kinds, switches and limits, or "off" and why) after it connects and when the file
  changes. The server shows that report and never edits it.

### On the server

- A check gains **vantages**: the server and/or agents, the server alone by default, and a
  **rule**: `all` (down when every vantage that knows fails; the default) or `any` (down when one
  fails). Every check that exists keeps the server alone.
- Each vantage has its own state, from its own last run: up, down, or **unknown** (its agent is not
  connected, too old, refused the job, or did not answer in time). The check's state is the rule
  applied to the vantages that know; when none knows, the check is unknown and an open incident
  stays open: silence never resolves anything.
- **One incident, on the check**, as today; its reason names the vantages that fail ("down from
  Epiak and web1, 2 of 3"). Confirmation, recovery hold, flapping, reminders, maintenance and the
  availability figures apply to the check's combined state, the object that opens and closes the
  incident. Each vantage's runs are kept as their own series for the check's page.
- Spec 019's wait for the network applies to the server's vantage: a check that includes the server
  keeps waiting for the vantage hosts' verdict, a check run only from agents does not.
- Choosing a vantage is an edit of the check: it is audited as one, with the vantages in the
  change. Editing a check never edits what an agent allows.

### Consequences

* Good, because a compromised server can make an agent connect only to what root listed on that
  agent's host, at the rate root set, with the kinds root allowed, and learns only up, down, timing
  and a code: it gains no pivot, no scanner and no channel the owner did not open.
* Good, because "the service is down" and "the path from the server is down" become different
  answers, an internal service is checked from inside its segment, and a public site from more than
  one place, with nothing new to install.
* Good, because nothing changes for an installation upgraded in place: no file, no vantage, the
  server alone.
* Bad, because using it means writing a file on each agent's host, as for actions. The guide gives
  a minimal file; fleets place it with their own tool.
* Bad, because inside the scope an attacker who owns the server can still probe: TCP checks over
  the listed ports of the listed ranges at `runs_per_minute`, and, with `content` allowed, read a
  response one bit per run through changed expectations. The file's comments say so, and a narrow
  scope is the answer.
* Bad, because a check from an agent costs a round trip over the stream and a result report per
  run; at the default limits that is at most 30 small messages a minute per agent.
* Bad, because the agent gains the probe code (TLS, HTTP and DNS clients were already in the binary
  for the connection to the server; the increase is measured in spec 092).

### Confirmation

- The probe's input types live in a package with no database import; `go list -deps
  ./cmd/epiak-agent` contains no `modernc.org/sqlite` and no `internal/inventory`, and
  `tools/checkdeps` fails if one appears.
- Tests of the host file: absent, writable by a group, a symbolic link to a writable file, a
  speed kind, a malformed range, an unknown key: each is "off" with its reason.
- Tests of the agent's runner: a target outside the scope, a name that resolves outside it, a
  redirect outside it, loopback, link-local, metadata and `0.0.0.0` are refused without a
  connection; the address connected to is the one checked; a secret, a method, a header, a body
  or an expectation not allowed is refused; the result carries no response text; the rate and
  concurrency limits hold against a fake clock.
- Protocol tests both ways: an agent without the feature is never sent a job; a server from before
  ignores the new results; an agent ignores a job it cannot read.
- Engine tests: `all` and `any` over known vantages; an agent that disconnects makes its vantage
  unknown and the check keeps its state; one incident whose reason names the failing vantages.

## Pros and Cons of the Options

### A. Agents, allowed by a host file

* Good, because the host's owner bounds it, exactly as for actions, and the server cannot widen it.
* Bad, because it is a file on each host.

### B. Agents, enabled from the server's UI

* Good, because one click per agent, and the audit records it.
* Bad, because the switch is in the hands of the attacker the decision is about: one taken-over
  administrator account enables it on every agent, with whatever scope the UI allows.

### C. A satellite server

* Good, because a remote network gets a full Epiak of its own, with its own checks.
* Bad, because a second server to install, update, back up and secure per network, with its own
  database and a federation protocol Epiak does not have; heavy for a homelab and a small company,
  against Principle V.

### D. External probes

* Good, because nothing to run, and a truly outside view.
* Bad, because a mandatory external service (the constitution forbids one), checks of internal
  services impossible, and the targets and timings handed to a third party.

### E. `vantage_hosts` alone

* Good, because it exists and costs nothing.
* Bad, because it only tells whether the server's own uplink is down. It sees neither a route
  broken further away nor a service down for one site and up for another, and nothing inside a
  segment the server cannot reach.

## More Information

- Design input: the core comparison study of 2026-11-29, section E.4 (with sections B and F),
  against Epiak's code. The rival's availability module (rules, unknown collectors, stale results)
  and `collector.py` (collectors polling for checks) were read for ideas only; Epiak's stream
  pushes jobs instead of being polled, and its incidents are on the check, not on the first server.
- Related: ADR-0005 (incidents), ADR-0008 (the agent and the host-side line, which this extends
  without changing it for actions), ADR-0011 (budget), ADR-0018 and spec 070 (scans from agents,
  confined by segment), spec 019 (`vantage_hosts`). Spec 092 builds this.
- Revisit if hosts ask for a scope narrower per check than per agent, or if a fleet needs the file
  distributed by Epiak itself (that would need its own ADR: it moves the line).
