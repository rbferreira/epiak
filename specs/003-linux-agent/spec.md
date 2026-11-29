# Feature Specification: Linux Agent

**Feature Branch**: `003-linux-agent`

**Created**: 2026-10-15

**Status**: Draft

**Input**: User description: "The Linux agent of ADR-0008: one command installs it on a host, it
sends the host's metrics to Epiak over an outbound connection only, runs local checks and actions
defined on the host, and is updated from the server."

**Decisions this spec builds on**: ADR-0008 (the agent: embedded collectors, outbound-only
connection, enrollment, host-defined actions and local checks, root in v1, updates with rollback),
ADR-0002 (Go, static binaries for amd64 and arm64), ADR-0004 (dependency isolation, binary size),
ADR-0005 (incidents, which local checks and the agent's liveness feed), ADR-0010 (metrics in the
Prometheus remote-write format), ADR-0011 (the agent's memory and binary budget). Spec 002 provides
hosts, checks, incidents and notifications; this spec adds what only an agent can do. The monitoring
packages (spec 005) later decide which collectors run and which series are kept; the UI (spec 004)
shows everything this spec exposes through the API.

## Clarifications

### Session 2026-10-15

- Q: Do incidents trigger actions automatically in this spec? → A: No. In this spec actions are run
  by people, from the API (and the UI of spec 004). Automatic remediation, a rule that runs an action
  when an object fails, comes in a later spec and is on the backlog.
- Q: Where does the server get the agent binaries? → A: From the project's release that matches the
  server's version, downloaded once and kept in the data directory, verified against checksums the
  server binary carries. A server without internet takes the files placed there by hand. The server
  binary stays within ADR-0004's size limit.
- Q: Which collectors run before the monitoring packages exist? → A: A fixed Essential set: CPU,
  memory, filesystems, disks, network, load, uptime, pressure, and Epiak's own failed-units
  collector. Spec 005 makes the set follow the host's package.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Install the agent with one command and see the host's metrics (Priority: P1)

An administrator adds a host and asks Epiak for an install command. They paste it on the host as
root. A minute later the host's CPU, memory, disk and network metrics are in Epiak, queryable like
any other series, and the host shows "agent connected". Nothing else was installed on the host, and
the host opened no port.

**Why this priority**: host metrics without a separate exporter are the main reason for the agent
(ADR-0008), and the install is the first impression of the whole product (Principle V).

**Independent Test**: on a lab VM, run the command from the API, wait one minute, query the host's
memory series, and list the VM's listening sockets: the agent has none.

**Acceptance Scenarios**:

1. **Given** a host in Epiak, **When** the administrator asks for an install command, **Then** they
   get one command that contains the server address, a single-use token valid for 1 hour, and the
   server's key fingerprint.
2. **Given** that command, **When** it runs as root on a Linux amd64 or arm64 host, **Then** the
   agent is downloaded from the server, verified, installed as a service, started, and connected
   within 60 s.
3. **Given** a connected agent, **When** a minute passes, **Then** the host's metrics are stored with
   the host's name, and queries return them like scraped series.
4. **Given** the same command, **When** it runs a second time or after 1 hour, **Then** the token is
   refused, and nothing is installed.
5. **Given** a command whose key fingerprint does not match the server, **When** it runs, **Then** it
   stops before downloading anything and says why.

---

### User Story 2 - Hosts behind NAT or a firewall, and short outages of the server (Priority: P1)

A host sits behind NAT in a remote site. Its agent reaches Epiak, so it is monitored like the others.
When Epiak restarts for an update, or the link drops for an hour, no metric is lost: the agent keeps
them and sends them when the connection returns, oldest first.

**Why this priority**: reaching hosts the server cannot reach is the second reason for the agent, and
a gap in the history after every restart of the server would make the history untrustworthy.

**Independent Test**: block the server for 1 hour (firewall rule on the lab VM), unblock it, and see
the hour's series arrive in full; block it past the bound and see the oldest data dropped and the
gap reported.

**Acceptance Scenarios**:

1. **Given** a host that the server cannot reach, **When** its agent can reach the server, **Then**
   the host is monitored with no inbound port opened on it.
2. **Given** the server unreachable for up to 2 hours, **When** it returns, **Then** every sample of
   that time is stored, sent oldest first.
3. **Given** the server unreachable longer than 2 hours, or more than 64 MB of data waiting,
   **When** it returns, **Then** the oldest data past the bound has been dropped, and the gap is
   recorded and visible.

---

### User Story 3 - Tell "agent stopped" from "host down" (Priority: P2)

The agent stops sending. If the host still answers ping, Epiak opens an incident "agent not
reporting" on the host; if the host does not answer either, the host's own incident covers it, and
no second message is sent.

**Why this priority**: a silent agent means blind monitoring, but it must not add noise on top of a
host outage (Principle VII).

**Independent Test**: stop the agent service on the lab VM: one incident on the agent within 90 s;
start it: resolved. Shut the VM down: only the host's incident.

**Acceptance Scenarios**:

1. **Given** a connected agent, **When** it sends nothing for 60 s and the host answers ping,
   **Then** an incident "agent not reporting" opens on the host.
2. **Given** the same, **When** the host does not answer ping either, **Then** the agent's failure is
   impacted by the host's incident, and only the host's incident is notified.
3. **Given** an agent incident, **When** the agent connects again, **Then** the incident resolves.

---

### User Story 4 - Local checks defined on the host (Priority: P2)

An administrator drops a file into `/etc/epiak/actions.d/` with a command to run every minute, such
as counting the mail queue. The check appears in Epiak under the host, opens and resolves incidents
like any other check, and, when the command prints a number, that number is kept as a metric.

**Why this priority**: local checks cover what no server-side check can see (Zabbix
`UserParameter`), with the safety rule that only root on the host decides what runs.

**Independent Test**: on the lab VM, add a check whose command fails while a file exists; create and
delete the file; see the incident open and resolve, and the printed values as a series.

**Acceptance Scenarios**:

1. **Given** a file with a local check, owned by root and writable only by root, **When** the agent
   reads it, **Then** the check appears under the host within its interval.
2. **Given** a local check, **When** its command exits non-zero for its confirmation time, **Then**
   an incident opens, with the first line of its output as the reason; exit 0 resolves it.
3. **Given** a command that prints a number, **When** it runs, **Then** the number is stored as a
   series of that check.
4. **Given** a file that a non-root user or group can write (or in a directory they can write),
   **When** the agent reads the directory, **Then** the file is ignored, and the server shows the
   ignored file and why.

---

### User Story 5 - Run an action on the host, by name (Priority: P2)

An incident says nginx is down on a host. An operator runs the host's action "restart-nginx" from
Epiak. The agent runs exactly the command written in the host's file, with its timeout, and the
exit code and the start of the output come back, recorded in the audit log with who asked.

**Why this priority**: remediation is in scope for v1 (ADR-0005), and doing it by name only is what
keeps a compromised server from becoming root on every host (ADR-0008).

**Independent Test**: define an action on the lab VM, run it through the API, check its output and
the audit entry; ask for an unknown name and see the refusal recorded.

**Acceptance Scenarios**:

1. **Given** an action defined on the host, **When** an operator or administrator runs it by name,
   **Then** the agent runs the command of the file, and the exit code and the first 4 KiB of output
   are returned and audited with the user.
2. **Given** an action that runs past its timeout, **When** the timeout ends, **Then** it is stopped
   and reported as timed out.
3. **Given** a request for a name the host does not define, **When** it arrives, **Then** it is
   refused and the refusal is recorded on both sides.
4. **Given** any request, **When** it carries anything besides a name, **Then** the command that runs
   is still exactly the file's.
5. **Given** an incident, **When** it opens, **Then** no action runs by itself: actions are run by
   people in this spec (automatic remediation comes later).

---

### User Story 6 - Update the agents from the server (Priority: P3)

After Epiak is updated, the hosts whose agent is older are listed. The administrator updates one
host, or all of them. An agent that does not come back within 60 s returns to its previous version
by itself. A switch makes updates automatic, in two waves.

**Why this priority**: agents left behind become a security problem; an update that can break a host
must undo itself.

**Independent Test**: publish a newer agent on the lab server, update one VM, see it reconnect with
the new version; publish a broken one, see it roll back within 60 s and the failure shown.

**Acceptance Scenarios**:

1. **Given** agents older than the server, **When** the administrator lists hosts, **Then** each one
   shows its agent version and whether it is behind.
2. **Given** an update requested for a host, **When** the agent receives it, **Then** it downloads
   and verifies the new binary, keeps the current one, restarts, and reconnects with the new version.
3. **Given** a new binary that does not connect within 60 s, **When** the time passes, **Then** the
   agent returns to the previous binary, and the failure is shown on the host.
4. **Given** automatic updates switched on (off by default), **When** the server is updated,
   **Then** a small first wave of agents updates, and the rest only after that wave is healthy.
5. **Given** an agent of the previous minor version, **When** it connects to a newer server,
   **Then** it is accepted.

---

### User Story 7 - Remove a host, and its agent's access (Priority: P3)

The administrator removes a host. Its agent can no longer connect or send anything, even if the host
keeps running it. The documentation gives the one line that uninstalls the agent from the host.

**Why this priority**: an agent credential that outlives its host is a standing door into Epiak.

**Independent Test**: remove the lab VM's host in Epiak and see its agent refused at the next
connection; run the documented line and see the service and files gone.

**Acceptance Scenarios**:

1. **Given** a host with an agent, **When** the host is removed, **Then** the agent's credential is
   revoked, and its next connection is refused.
2. **Given** the documented uninstall line, **When** it runs as root, **Then** the service, binary and
   configuration are gone, and `/etc/epiak/actions.d/` is kept unless asked otherwise.

---

### Edge Cases

- The host's clock is wrong by minutes: samples carry the agent's time, and the server rejects or
  flags data too far in the future or past instead of storing it at the wrong time.
- The agent loses its credential file: it cannot reconnect, and the host shows it; a new install
  command repairs it without losing the host's history.
- Two hosts are installed with the same token in a race: only the first exchange succeeds.
- The server's TLS key changes (a new certificate): agents keep the CA-issued credential, and the
  pin only matters at install time; a change of the agents' certificate authority itself needs a
  re-install, which is documented.
- A local check's command hangs: it is stopped at its timeout (by default its interval) and counts as
  a failure.
- A local check prints a large output: only the first 4 KiB is kept, and only the first line is the
  reason.
- An actions file has a syntax error: it is ignored as a whole, and the error is shown on the host;
  the other files still load.
- The disk buffer cannot be written (disk full): the agent keeps sending live data, reports that it
  cannot buffer, and does not crash.
- The agent runs in a container that sees the host's `/sys` partly (a Proxmox LXC): metrics are
  collected, and the documentation says which ones are not meaningful there.
- The agent is installed on a host that also runs node_exporter, which Epiak scrapes: both work; the
  documentation recommends removing the scrape target to avoid double series.

## Requirements *(mandatory)*

### Functional Requirements

**Install and enrollment**

- **FR-001**: Administrators MUST be able to get, for an existing host, one install command with the
  server address, a token and the server key's fingerprint. The token MUST be single-use, expire
  after 1 hour, and be stored only as a hash.
- **FR-002**: The install MUST work as root on Linux amd64 and arm64 with only a shell and `curl`,
  detect the architecture, download the agent from the server, verify its checksum, install a
  service and start it.
- **FR-003**: The install MUST stop before downloading anything when the server's key does not match
  the fingerprint in the command, unless the server has a certificate from a public authority.
- **FR-004**: On first contact the agent MUST exchange the token for a client credential issued by
  Epiak, after which the token is dead and the agent authenticates with the credential only. The
  credential MUST renew itself before it expires.
- **FR-005**: The agent binaries MUST be available from the server for both architectures, for its
  own version. The server MUST get them from the project's release of its own version, once, and
  keep them in its data directory, accepting them only when they match checksums the server binary
  carries. A server without internet MUST accept the files placed in that directory by hand, under
  the same check, and MUST say clearly, when asked for an install command, that the binaries are
  missing and where to put them.

**Connection**

- **FR-006**: The agent MUST open no listening socket. It MUST connect to the server over TLS 1.3,
  keep one connection open, and receive the server's requests through it.
- **FR-007**: The agent MUST send metrics in the Prometheus remote-write format, labelled with the
  host's name, and the server MUST store them like collected series, subject to the same series
  limits.
- **FR-008**: When the server cannot be reached, the agent MUST keep the data on its disk, bounded to
  2 hours or 64 MB, whichever comes first, and send the oldest data first when the connection
  returns. Data past the bound MUST be dropped oldest first, and the gap MUST be reported.

**Collection**

- **FR-009**: The agent MUST collect host metrics with embedded collectors, no separate exporter.
  Until the monitoring packages exist (spec 005), it MUST run a fixed Essential set: CPU, memory,
  filesystems, disks, network, load, uptime, pressure, and Epiak's own failed-units collector.
- **FR-010**: The stock systemd collector MUST NOT run by default. Epiak's own collector MUST report
  only failed units: one series per failed unit, none when all are fine.

**Liveness**

- **FR-011**: Each host with an agent MUST have an agent liveness object: no contact for 60 s fails
  it. It MUST depend on the host's ping check, so a host outage covers it (spec 002, dependencies).

**Local checks and actions**

- **FR-012**: The agent MUST read local checks and actions from YAML files in `/etc/epiak/actions.d/`
  at start and when a file changes, and MUST ignore, and report to the server, any file or directory
  that a user other than root can write, and any file with a syntax error.
- **FR-013**: A local check MUST run its command at its own interval, with a timeout; exit 0 is up,
  anything else is down; a numeric output MUST be stored as a series of that check. Local checks MUST
  feed the incident engine like the checks of spec 002 (confirmation time, flapping, micro-outages,
  reminders, maintenance, dependencies on the host).
- **FR-014**: The server MUST be able to ask the agent to run an action by its name only, when a
  person asks; no action runs by itself in this spec. The agent
  MUST refuse unknown names, run exactly the file's command with its timeout, and return the exit
  code and the first 4 KiB of output. Every run and every refusal MUST be recorded in the audit log
  with who asked.
- **FR-015**: Running an action MUST require the operator or administrator role.
- **FR-016**: Actions and local checks MUST NOT be created or changed from the server.

**Updates and removal**

- **FR-017**: Each host MUST show its agent's version and whether it is older than the server.
  Administrators MUST be able to update one host or all of them.
- **FR-018**: An update MUST verify the new binary, keep the current one, restart, and roll back by
  itself to the previous binary if the new one does not connect within 60 s; the failure MUST be
  shown.
- **FR-019**: An automatic-update switch, off by default, MUST roll out a server update to agents in
  two waves: a small first wave, then the rest once the first is healthy.
- **FR-020**: The server MUST accept agents of its own version and of the previous minor version.
- **FR-021**: Removing a host MUST revoke its agent's credential at once.

**Lightness**

- **FR-022**: The agent MUST NOT use more memory or a larger binary than the stock node_exporter of
  the pinned version (ADR-0011), measured by the release benchmark.

### Key Entities

- **Agent**: the agent of one host: version, architecture, credential (fingerprint and expiry),
  connected or not, last contact, and the files it loaded or ignored.
- **Enrollment token**: single-use, 1-hour token for one host, stored as a hash.
- **Local check**: a check whose definition lives on the host; on the server it has a name, the
  host, its latest result and the incident settings of spec 002.
- **Action**: a named command defined on the host; on the server, only its name and timeout.
- **Action run**: one run of an action: who asked, when, exit code, output (first 4 KiB), or the
  refusal.
- **Agent update**: a requested or automatic update of one agent, with its wave and outcome.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: From "Add host" to the first metrics in Epiak takes under 2 minutes on a fresh Linux
  host, with one pasted command.
- **SC-002**: The agent opens no listening socket on the host.
- **SC-003**: With the server unreachable for 1 hour, no sample is lost.
- **SC-004**: An agent that stops is reported within 90 s, and a host outage produces no second
  message for its agent.
- **SC-005**: A request can never make the agent run anything but the commands root wrote on the
  host: unknown names, extra fields and changed files written by non-root are all refused or
  ignored, and recorded.
- **SC-006**: A broken update returns the host to its previous agent within 60 s, with no manual
  step.
- **SC-007**: On the reference host of ADR-0008, the agent uses no more memory and no larger binary
  than the stock node_exporter of the pinned version.
- **SC-008**: 500 agents connected to one server stay within the server's budget of ADR-0011.

## Assumptions

- A host must exist in Epiak before its agent is installed: the install command is asked for an
  existing host, and the token belongs to it. Hosts discovered automatically are out of scope.
- The settings that decide how a local check alerts (severity, confirmation time, flapping, micro-
  outages, reminders) are set on the server, like any check of spec 002; the file on the host
  defines only what runs and how often. Default severity: high, as for other checks.
- The agent's own metrics (version, buffer size, last send) are sent with the host's metrics.
- The install command uses `sh` and `curl`; a host without `curl` is documented, not supported by
  another path.
- In v1 the agent runs as root (ADR-0008); the unprivileged agent is on the backlog.
- Windows and macOS agents, arguments for actions, uninstall from the UI and automatic remediation
  are out of scope (ADR-0008, clarification, backlog).
- Releases publish the agent binaries for amd64 and arm64 with their checksums; a development build
  of the server takes local agent builds placed in the data directory.
- Measurements of the agent run on a VM or a physical host, not in a container (ADR-0008).
