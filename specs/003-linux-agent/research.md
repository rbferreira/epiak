# Research: Linux Agent

Decisions for [plan.md](plan.md). Each one: what, why, what else was weighed.

## R1. Binary and package layout

- **Decision**: the agent is a second command in the same module, `cmd/epiak-agent`, with its code
  under `internal/agent/…`. The node_exporter collectors are imported only by
  `internal/agent/collect` (depguard, as ADR-0008 requires). Shared wire types live in
  `internal/agentproto`, which imports nothing heavy, so the server does not pull the collectors
  and the agent does not pull the TSDB.
- **Rationale**: one module keeps versions in lockstep (the server serves its own agent version);
  the import boundary keeps each binary lean. The agent's size budget is the stock node_exporter
  of the pinned version (ADR-0011).
- **Alternatives**: a separate module (rejected: two version streams for one release); the agent
  inside the server binary as a subcommand (rejected: the server's 30 MB on every host).

## R2. One connection: mutual TLS on the server's own port

- **Decision**: the agent talks to the server's existing HTTPS listener, over HTTP/2, under
  `/agent/v1/`. The listener asks for a client certificate but does not require one
  (`VerifyClientCertIfGiven` against Epiak's agent CA); the `/agent/v1/` routes, except enrollment
  and downloads, refuse requests without a valid, unrevoked agent certificate. Three streams share
  the one connection:
  - `GET /agent/v1/stream`: a long-lived response through which the server sends requests (run an
    action, update, reload), one JSON object per line; the agent sends a heartbeat every 15 s on
    `POST /agent/v1/heartbeat`;
  - `POST /agent/v1/write`: metrics, Prometheus remote-write 1.0 (protobuf, snappy);
  - `POST /agent/v1/results`: local check results, action results, the files loaded or ignored.
- **Rationale**: one port to open on the server, no port on the host (FR-006); HTTP/2 multiplexes
  the streams on one TCP connection; remote-write is the format ADR-0008 names; plain JSON lines
  need no new library.
- **Alternatives**: WebSocket (rejected: a dependency, and HTTP/2 already gives a bidirectional
  pair of streams); gRPC (rejected: weight in both binaries); a separate agent port (rejected: one
  more port for users to open, against Principle V).

## R3. Enrollment and Epiak's agent certificate authority

- **Decision**:
  - At first start the server creates an ECDSA P-256 CA for agents, 20 years, key sealed with the
    secrets key (spec 001).
  - "Install command" creates a token for the host: 32 random bytes, base64url, single-use,
    1 hour, stored as SHA-256 only (FR-001).
  - On first contact the agent generates its own key (ECDSA P-256) and sends a CSR with the token
    to `POST /agent/v1/enroll`. The server checks the token, marks it used in the same transaction,
    and returns a certificate (CN = host name, 90 days, serial recorded on the host's agent row)
    together with the CA certificate. The private key never leaves the host.
  - The agent renews at two thirds of the lifetime, over mutual TLS (`POST /agent/v1/renew`).
  - Revocation: the server checks every agent certificate's serial against the agent rows in
    memory (refreshed on change); removing the host deletes the row, so the next handshake or
    request is refused (FR-021).
- **Rationale**: a short-lived, host-generated key with a server-side serial check needs no CRL or
  OCSP machinery; one transaction makes the token single-use even under a race (edge case).
- **Alternatives**: long-lived API tokens for agents (rejected: a bearer secret on every host);
  RSA (rejected: larger and slower, no benefit).

## R4. How the agent trusts the server after install

- **Decision**: agents connect with the TLS server name `agents.epiak.invalid`. For that name, the
  server's `GetCertificate` returns a server certificate issued by the agent CA (created next to
  it, renewed by the server). The agent trusts only the agent CA it received at enrollment.
  The `--pinnedpubkey` in the install command pins the server's normal certificate, and only the
  install script and the enrollment call use it.
- **Rationale**: the user's own certificate can change (hot swap from spec 001, a public
  authority, a new self-signed one) without breaking any agent; the pin is needed only once, as the
  edge case in the spec says. `.invalid` is reserved (RFC 2606), so the name never resolves.
- **Alternatives**: pinning the user's certificate forever (rejected: every certificate change
  breaks every agent); trusting the system roots (rejected: self-signed servers are the default).

## R5. Install script and files on the host

- **Decision**: `GET /install.sh` serves a static POSIX `sh` script (no templating; it reads
  `EPIAK_URL`, `EPIAK_TOKEN`, `EPIAK_PIN` from the environment). It detects `uname -m` (`x86_64` or
  `aarch64`), downloads `/agent/v1/download/linux-<arch>` with the same pin, checks it against
  `/agent/v1/download/linux-<arch>.sha256`, then runs `epiak-agent enroll` from a temporary
  directory, with the token in its environment. Only after the enrollment succeeds does it install
  anything, so a refused token changes nothing on the host (quickstart, section 1):
  - `/usr/local/bin/epiak-agent`;
  - `/etc/epiak/agent.yaml` (server URL and host name; the token is never written to disk);
  - `/var/lib/epiak-agent/` (key, certificate, CA, disk buffer), mode 0700;
  - `/etc/epiak/actions.d/`, created empty if missing, root-owned, mode 0755;
  - `/etc/systemd/system/epiak-agent.service` (`Restart=always`), then `systemctl enable --now`.
  Without `EPIAK_PIN` (a public certificate) curl verifies normally.
- **Rationale**: one paste, only `sh` and `curl` (FR-002); the checksum check catches a truncated
  download; the token never lands in the shell history when passed through the environment of
  the pipe as ADR-0008 shows.
- **Alternatives**: distribution packages (rejected for v1: per-distribution work; the script
  works everywhere systemd does).

## R6. Where the server gets agent binaries (clarified)

- **Decision**:
  - Release builds embed a `checksums.txt` for their own version's agent binaries (generated by the
    release workflow, `go:embed` in `internal/agentdist`).
  - On the first install command, or at start when missing, the server downloads
    `https://github.com/rbferreira/epiak/releases/download/v<version>/epiak-agent-linux-<arch>` into
    `<data>/agents/`, and keeps a file only if its SHA-256 matches the embedded list.
  - Files placed there by hand go through the same check (servers without internet).
  - When a binary is missing, the install-command response says so and names the directory and the
    file names, instead of giving a command that would fail.
  - A development build (`version` "dev") has no embedded list: it serves whatever agent builds are
    in the directory, with their computed checksum, and says so in its log.
- **Rationale**: the clarified answer; the server binary stays within ADR-0004's 40 MB; checksums
  carried by the server make a tampered release asset or a wrong file harmless.
- **Alternatives**: embedding the agents (rejected in the clarification: 30 + 2 × ~15 MB).

## R7. Collectors: the Essential set (clarified)

- **Decision**: the agent runs node_exporter's `cpu`, `meminfo`, `filesystem`, `diskstats`,
  `netdev`, `loadavg`, `stat` (boot time, for uptime) and `pressure` collectors, with
  node_exporter's default exclusions (virtual filesystems and devices), plus Epiak's failed-units
  collector (R8). The collectors are configured through node_exporter's flag set, parsed once from a
  fixed argument list (`--collector.disable-defaults` and one `--collector.<name>` per collector),
  because that is how the library takes its settings.
- **Rationale**: the clarified answer; this is the set ADR-0008 measured at about 0.7 ms per gather.
  Spec 005 replaces the fixed list with the host's package.
- **Alternatives**: all default collectors (rejected in the clarification).

## R8. Failed systemd units

- **Decision**: a collector of Epiak's own asks systemd over D-Bus for units in state `failed`
  (`ListUnitsFiltered`) and emits `epiak_systemd_unit_failed{unit="…"} 1` per failed unit, nothing
  when none fails; `epiak_systemd_up 0` when systemd cannot be asked. It uses the D-Bus library that
  the node_exporter dependency tree already brings.
- **Rationale**: ADR-0008: one series per failed unit, not five per unit; zero series in the
  normal case.
- **Alternatives**: the stock systemd collector with a filter (rejected: it still lists every unit
  on each gather); parsing `systemctl` output (rejected: fragile, a process per gather).

## R9. Series identity

- **Decision**: the agent's series carry `job="node"`, `instance="<host name>"` and
  `host="<host name>"`. The server sets these from the certificate's host, replacing any the agent
  sent, so an agent cannot write series for another host. They count toward the same per-target
  series limit as a scrape target (spec 001), with the host's agent as the target.
- **Rationale**: the same shape a node_exporter scrape of that host would have, so queries and the
  thresholds of spec 005 work for both paths; identity from the certificate, not from the payload.
- **Alternatives**: `job="agent"` (rejected: queries would differ by collection path).

## R10. Disk buffer and late data

- **Decision**:
  - The agent writes each batch it cannot send to `/var/lib/epiak-agent/buffer/` as one
    length-prefixed, snappy-compressed remote-write request per record, in segment files that close
    at 4 MB or after 10 minutes of data (two hours of a host's metrics fit in one 4 MB file, so a
    size-only segment would make the age bound drop everything at once).
    While the server is unreachable, new batches go to the buffer too, so order is preserved.
  - On reconnect it sends the buffer oldest first, then live data.
  - Bounds: 2 hours of data or 64 MB, whichever comes first. Past either, whole oldest segments are
    deleted, and the agent reports the gap (first and last timestamp dropped, sample count) through
    `POST /agent/v1/results`; the server records it on the host and counts it in
    `epiak_agent_dropped_samples_total`.
  - If the buffer cannot be written (disk full), the agent keeps sending live data when it can,
    reports `buffer_unavailable`, and does not crash.
  - Server side: the TSDB out-of-order window grows from 30 minutes (spec 001, research R6) to
    2 hours 10 minutes, so a buffered sample two hours old is accepted while other hosts advance
    the head. Its memory cost is measured by the benchmark (R15).
- **Rationale**: FR-008 and SC-003; segment files make deleting the oldest data cheap.
- **Alternatives**: keep the buffer in memory (rejected: lost on agent restart, 64 MB of RAM on
  small hosts); send the buffer newest first (rejected: FR-008 says oldest first).

## R11. Liveness

- **Decision**: each host with an enrolled agent gets an engine node `agent:<host>` ("agent is not
  reporting"), parent `host:<host>`, severity High, no confirmation of its own: the 60 s of
  silence are the confirmation, so the incident opens at 60 s and is notified within the 90 s of
  SC-004. The server looks for silence every 5 s, reports the agent failing when no heartbeat or
  write arrived for 60 s, and recovered at the next contact. An agent not heard from since the
  server started counts its silence from the start. Being a child of the host, it is impacted, not notified, when the host itself is
  down (FR-011, User Story 3).
- **Rationale**: the dependency rules of spec 002 already give "agent stopped" versus "host down"
  with no new logic.
- **Alternatives**: a threshold on `up` of the agent's series (rejected: one more moving part for
  the same answer).

## R12. Local checks on the server

- **Decision**: local checks are rows of the `checks` table with type `local` (migration 0003
  rebuilds the table to extend its `type` constraint). Their params are what the agent reports:
  `run`, `every`, `timeout`, `file`, read-only through the API. Severity, confirmation time,
  flapping, micro-outages, reminders and dependencies are set on the server like any check
  (assumption of the spec), so the incident engine, maintenance and availability need no change.
  - The agent reports the checks it loaded on connect and on file changes; the server creates,
    updates or removes the rows (a removal closes an open incident as "object removed"). A file the
    agent reports but did not load (ignored, for an error or its permissions) keeps its checks, with
    their settings, until the file loads again or is gone from the report: only a file that is absent
    or loaded without a check removes it.
  - Results go to the engine as `check:<id>` and to the same `epiak_check_*` series with
    `type="local"`; a numeric output becomes `epiak_local_check_value{host,check}`.
  - The first line of output (up to 200 characters) is the reason; the first 4 KiB is kept with the
    latest result.
- **Rationale**: one model for every check; the UI of spec 004 shows them together.
- **Alternatives**: a separate table (rejected: the engine, the API and the reports would each need
  a second path).

## R13. Actions on the server

- **Decision**:
  - `agent_actions` holds what each host declared (name, timeout, file), refreshed like local
    checks.
  - `POST /hosts/{name}/actions/{action}/run` (operator, administrator) records an `action_runs`
    row in state `sent`, sends the request on the agent's stream, and answers 202 with the run id;
    `GET /action-runs/{id}` gives its state: `sent`, `running`, `done`, `timed_out`, `refused`,
    `agent_offline`.
  - The agent checks the name against its loaded files and runs `/bin/sh -c '<run>'` in its own
    process group, killing the group at the timeout, and returns the exit code and the first 4 KiB
    of combined output.
  - An unknown name is refused by the agent, and the server records the refusal; a request carries
    only the name and the run id (FR-014). Both sides audit.
- **Rationale**: name-only requests and a host-side check of every name are the security model of
  ADR-0008; asynchronous runs keep a slow action from holding an HTTP request open.
- **Alternatives**: synchronous runs (rejected: actions may take their whole timeout).

## R14. Updates with a trial run

- **Decision**:
  - The server sends `update` with the version and SHA-256. The running agent downloads the binary
    for its architecture to `/usr/local/bin/epiak-agent.new` and verifies it.
  - It then starts the new binary as a child, in trial mode, with the same state directory. It
    waits up to 60 s for the child to report "connected" on a pipe. Before it connects, the child
    goes through the agent's own set-up and one collection, in a directory of its own so the
    running agent's buffer and state files are not touched: a binary that fails later in its start
    than the hello fails its trial too.
  - On success it renames: current to `.prev`, `.new` to current. It then exits, and systemd starts
    the new one.
  - On failure or timeout it kills the child, deletes `.new`, keeps running, and reports the failed
    update (FR-018, SC-006).
  - Waves (FR-019): the first wave is 10% of the hosts with agents (at least 1, at most 10). The rest
    goes only after every agent of the first wave reconnected with the new version within 5 minutes
    and none failed.
  - Compatibility (FR-020): the agent announces its version in its hello; the server accepts the
    same and the previous minor version.
- **Rationale**: the old binary, which is known to work, decides; a new binary that crashes at
  start cannot leave the host without an agent.
- **Alternatives**: a systemd `ExecStartPre` rollback check (rejected: it runs in the binary under
  test); an external updater process (rejected: a second binary to ship).

## R15. Benchmark with 500 agents

- **Decision**: `bench/agentsim` simulates N agents: it enrolls each with a token from the API,
  keeps its mutual-TLS stream, heartbeats, and sends Essential-shaped series every 60 s by
  remote-write (the series of the existing load generator). `bench/run/run.sh` gains a profile
  `standard-agents`: 500 simulated agents instead of 500 scrape targets, with the same checks and
  incident storm. It reports, as before, CPU, memory, query latency, writes on time, and the cost of
  the larger out-of-order window. A real agent is measured against the stock node_exporter on the lab
  VM (ADR-0008: memory, binary size).
- **Rationale**: SC-007 and SC-008; the agent path must stay in the ADR-0011 budget like the scrape
  path.

## R16. Clock skew

- **Decision**: the agent sends its clock in every heartbeat; the server records the difference on
  the host and rejects samples more than 10 minutes in the future. Past data older than the
  out-of-order window is refused by the storage and counted as dropped.
- **Rationale**: the edge case of the spec: data stored at a wrong time is worse than data refused
  and shown.

## R17. Files on the host: permission rule

- **Decision**: a file in `/etc/epiak/actions.d/` is loaded only if it and every directory up to
  `/etc` are owned by root (uid 0) and not writable by group or others (`mode & 022 == 0`), and it
  is a regular file, not a symbolic link. Names match `^[a-z0-9][a-z0-9_.-]{0,62}$`. A file with a
  syntax error, a bad name or a duplicate name is ignored as a whole, and reported with the reason.
  The directory is watched with inotify, with a full re-read every 5 minutes as a safety net.
- **Rationale**: FR-012 and ADR-0008; refusing symlinks closes the "root-owned link to a writable
  file" hole.

## R18. Uninstall

- **Decision**: the guide gives one line:
  `systemctl disable --now epiak-agent; rm -rf /usr/local/bin/epiak-agent /usr/local/bin/epiak-agent.prev /etc/epiak/agent.yaml /var/lib/epiak-agent /etc/systemd/system/epiak-agent.service; systemctl daemon-reload`.
  It keeps `/etc/epiak/actions.d/`, as User Story 7 says.
