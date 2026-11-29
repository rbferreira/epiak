# Feature Specification: Verify After an Action, and Diagnose

**Feature Branch**: `verify-diagnose`

**Created**: 2026-11-15

**Status**: Draft

**Input**: Two issues from the maintainer (2026-10-24, from itops-agent-platform): #117 "Verify
after an action" and #118 "Diagnose button with read-only actions".

**Decisions this spec builds on**: ADR-0008 (the agent only dials out: everything sent to it
travels on the stream it opened), spec 003 (actions: allow-listed, run by people, audited), spec
009 (the context bundle), spec 027 (the incident timeline), spec 034 (host text is fenced as data
for models). Constitution Principle VI (what changes a host is explicit, confirmed and audited).
No new ADR: nothing here changes a decision.

## User Scenarios & Testing

### User Story 1 - Did the action fix it? (P1)

An operator runs an action on a host (restart a service, clear a cache). Today they then wait for
the next check and look. Epiak should answer at once.

**Acceptance Scenarios**:

1. **Given** a host with failing server-side checks and an open incident, **When** an action on
   that host finishes (done or timed out), **Then** Epiak runs those checks again immediately and
   writes on the incident's timeline one entry: "Checked after <action>: all <n> checks pass" or
   "Checked after <action>: still failing: <names>".
2. **Given** a finished action on a host with no failing check, **Then** nothing is written.
3. **Given** the checks all pass again, **Then** the incident closes by the engine's own rules
   (recovery confirmation, spec 014); the timeline entry says the checks passed, not that the
   incident is resolved.
4. **Given** an action that ended in `refused` or `agent_offline`, **Then** nothing runs again:
   nothing was executed on the host.

### User Story 2 - Diagnose from the incident page (P1)

On an open incident whose object is a host (or its agent), an operator sees "Diagnose": choose
disk usage, service status, the last log lines of a unit, or top processes, press Run, and see the
output where they are working. The output also joins the incident's timeline.

**Acceptance Scenarios**:

1. **Given** a connected agent that supports diagnostics, **When** an operator runs "Disk usage",
   **Then** the output appears under the button within seconds, and a timeline entry carries it.
2. **Given** "Service status" or "Last log lines", **Then** a unit name is asked for and checked
   (letters, digits, `. _ : @ -`, 1 to 120 characters, not starting with `-`) on the server and again
   on the agent; anything else is refused with 400.
3. **Given** an agent from before this version, **Then** the button says the agent cannot diagnose
   yet and that updating it adds this; no run is created.
4. **Given** an agent that is not connected, **Then** the run is recorded as `agent_offline`, as an
   action is, and the timeline says so.
5. **Given** the context bundle of that incident (the AI summary, the MCP tool), **Then** the
   output is in it, fenced as host data, inside the bundle's size rule.
6. **Given** a viewer, **Then** the button is not shown and the route answers 403: the permission is
   the one for running actions (operate).

## Requirements

- **FR-001** After an action's run reaches `done` or `timed_out`, the server re-runs the host's
  failing server-side checks (those Epiak itself runs: ping, TCP, HTTP, TLS...) at once, out of
  schedule, and records one `verification` event on each open (or just resolved) incident that
  involves any of them. Detail: `action`, `run_id`, `fixed` (every re-run check passes), `rechecked`
  (count), `failing` (names still failing). Actor: who ran the action.
- **FR-002** Checks run by the agent on the host (local checks, thresholds) are not re-run: they
  report on their own interval. The entry covers server-side checks only.
- **FR-003** `internal/agentproto` carries a fixed catalog of three diagnostics: `disk`
  (`df -P -h`), `service` (`systemctl status --no-pager --lines=0 -- <unit>`, no log lines),
  `processes` (`ps` by CPU, first 15 lines). The request is
  `{"type":"diagnose","run_id":N,"diagnostic":"service","param":"nginx.service"}`; the agent maps the
  name to its fixed argv, with no shell, a 10 s timeout, a 4 KiB output cap and `LC_ALL=C`. An
  unknown name or a bad parameter is refused (`refused`).
- **FR-004** The heartbeat's `diagnostics` lists what the agent can run, sent with `services`.
  `GET /agents/{name}` shows it as `diagnostics`; absent for an older agent, shown as `[]`.
- **FR-005** `POST /hosts/{name}/diagnostics/{diagnostic}/run`, body `{"param": "...", "incident":
  N}` (both optional), permission operate. 202 with the run; 400 `bad_diagnostic` for a bad name
  or parameter; 404 `not_found` for an unknown host or incident; 409 `diagnostics_unsupported` for
  an agent that does not list it; recorded in the audit log as `diagnostic.run`.
- **FR-006** A run keeps `action_runs` as it is, with `action` = `diagnose:<name>` (and the unit
  after a second colon), and a new nullable `incident_id`. When a run with an incident ends
  (any terminal state), one `diagnostic` timeline event is written: `action`, `param`, `state`,
  `exit_code`, `output` (at most 4 KiB), actor = who asked.
- **FR-007** The bundle's timeline carries `action`, `fixed`, `rechecked`, `failing`, `state`,
  `param` and `output` of those events; `output` is fenced (`untrusted.Fence`) in Markdown and in
  the MCP's JSON, and cut to 2 KiB there.
- **FR-008** Everything the user reads is in both catalogs; the guide, in both languages.

## Key Entities

- **Diagnostic**: a name from the fixed catalog, with at most one parameter (a unit name).
- **Verification**: a timeline entry of kind `verification`.

## Assumptions

- "The host's failed checks" means the checks Epiak runs against that host whose last result is
  down, plus the host's own ping. The agent's local checks come back by themselves; forcing them
  would need a new request and is not asked for.
- Verification waits for the re-run to finish, bounded by each check's own timeout, and covers
  actions finishing `done` or `timed_out`. A run that exits non-zero is still verified: the exit code
  says nothing about whether the service came back.
- An incident is "involved" when its root, or an impacted object not yet recovered, is the key of a
  re-run check. A host with none of those gets no entry. An incident that the re-run itself
  resolves counts (it is looked up from just before the re-run).
- The Diagnose button appears on incidents whose root is `host:` or `agent:`; an incident of a
  service check does not name a host without a lookup, and adding one is not worth it here.
- Diagnostics are not audited when they finish, only when requested (`diagnostic.run`); the output
  lives in the run row (pruned with action runs, spec 034) and the timeline entry, never in logs or
  the TSDB.
- Reading service states and process lists needs the agent's privileges (usually root). The operator
  permission already allows running arbitrary host actions; a shipped read-only set does not widen it.
- Local files in `actions.d` are not the mechanism: they define commands on the host. Diagnostics
  ship in the agent binary instead, so they exist without anyone writing a file.
- Three diagnostics, one optional unit parameter. More are a later addition to the catalog.
- Older agents ignore the `diagnose` request; the server never sends it to one that has not listed
  the name, so no run is left waiting.

## Review change (2026-11-15)

The `logs` diagnostic (last 50 journal lines of a unit) was removed before merge: its output is
kept on the timeline, in the run row and in the AI context bundle, and the constitution says Epiak
never stores logs. `service` keeps `--lines=0`, so it shows no log lines either. Reading logs on
demand without storing them is issue #119.
