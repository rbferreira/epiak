# Feature Specification: Uninstall the Agent From the UI

**Feature Branch**: `agent-uninstall`

**Created**: 2026-11-15

**Status**: Draft

**Input**: GitHub issue #82, "Uninstall the agent from the UI". v1 documents a one-line uninstall
on the host; the administrator asks for it from the host's page.

**Decisions this spec builds on**: ADR-0008 (outbound-only agent: the server sends requests over
the open stream, names only, and the agent runs what its own host defines), spec 003 (enrolment,
certificates, revocation on host removal, the documented one-line uninstall), spec 036 (rename),
the audit log of spec 002. No new ADR: the request is a new message type on the
existing stream, and ADR-0008's non-goal list is amended by this spec (see Assumptions).

## User Scenarios & Testing

### User Story 1 - Remove the agent from the host's page (P1)

An administrator opens a host that has an agent and chooses to remove the agent. A dialog names
the host and says what will happen. Confirmed, Epiak asks the agent to remove itself over the
connection it already has. The agent stops its service, removes what the documented uninstall
removes, and reports back. Epiak then revokes the agent's certificate. The host stays in Epiak with
its history and its own checks; it has no agent until a new install command is run.

**Acceptance Scenarios**:

1. **Given** a host whose agent is connected and new enough, **When** the administrator confirms
   "Uninstall agent", **Then** the agent is asked to uninstall; when it answers that it is removing
   itself, the agent's certificate is revoked, the stream is closed, the host's agent is gone from
   every list, and the screen says the agent was uninstalled.
2. **Given** the agent answered, **Then** on the host (within about 10 s of the answer) the service
   is stopped and disabled, and the binary (and `.prev`), `/etc/epiak/agent.yaml`,
   `/var/lib/epiak-agent/` and `/etc/systemd/system/epiak-agent.service` are removed.
   `/etc/epiak/actions.d/` is kept, as the documented uninstall keeps it. The host runs
   `systemctl daemon-reload`.
3. **Given** the agent answers that it could not start the removal, **Then** nothing is revoked,
   the agent keeps running, and the screen shows the reason.
4. **Given** the agent does not answer within 60 s, **Then** nothing is revoked yet and the screen
   says the agent did not answer, shows the one-line manual uninstall, and offers "Revoke only".
   A late answer that says the removal was done still revokes the certificate.

### User Story 2 - The agent is offline or too old (P1)

1. **Given** the host's agent is not connected, **Then** the dialog says so, shows the one-line
   manual uninstall (copyable), and offers "Revoke only". "Uninstall agent" is not offered.
2. **Given** the host's agent is connected but runs a version that does not understand the request
   (it does not announce the `uninstall` feature), **Then** the dialog says the agent is too old to
   remove itself, shows the manual uninstall and "Revoke only". "Uninstall agent" is not offered.

### User Story 3 - Revoke only (P2)

"Revoke only" revokes the agent's certificate now without asking the agent anything. The agent's
next connection is refused and it logs that. The host keeps its history. The agent, if still
installed, keeps its files on the host until someone runs the manual uninstall.

### User Story 4 - Audited (P1)

Every request (uninstall, revoke only, refused, failed, no answer) is recorded in the audit log with
who asked, the host, and the outcome. A revocation the agent confirms later is recorded as well.

## Requirements

- **FR-001** The request is sent only on an open stream whose agent announced the `uninstall`
  feature in the stream's request headers. Older agents never receive it. The protocol is
  otherwise unchanged; old agents that somehow receive an unknown type already ignore it.
- **FR-002** The request carries an id and nothing else: no path, no command. The agent builds the
  removal itself from constants it compiles in.
- **FR-003** The agent launches the removal as a transient systemd unit, so that stopping
  `epiak-agent` does not stop the removal. The removal waits about 10 s before it stops the service,
  so the agent's answer goes out first. The agent refuses a second request while one is running.
- **FR-004** The agent reports `done` once the removal is scheduled, or `failed` with a reason when
  it is not (for example, no `systemd-run`). Only `done` leads to revocation.
- **FR-005** Revocation deletes the host's enrolment (the `agents` row, with the host's actions and
  local checks defined by its files, as an empty file list would), re-reads the certificate
  registry, closes the stream, and tells the incident engine the agent object is gone, the same
  way removing a host does. The host itself is kept.
- **FR-006** Epiak accepts a `done` only for a request it sent, still pending on the server.
  The pending request is kept in memory for one hour. A server restart forgets it: the
  administrator then uses "Revoke only".
- **FR-007** The HTTP request waits at most 60 s for the answer. A timeout is not a failure of
  the removal; the answer, when it comes, still counts.
- **FR-008** Revoke only needs no agent. It is refused for a host without an agent.
- **FR-009** The screen names the host in the confirmation and in the result.

## Non-goals

- Removing the agent from the host without a connection (the manual command stays the way).
- Removing `/etc/epiak/actions.d/` (the documented uninstall keeps it; so does this).
- Uninstalling a Windows or macOS agent (none exists).
- Persisting pending uninstall requests across a server restart.

## Assumptions

- **Permission**: admin only, like installing and updating an agent.
- **Removal mechanism**: a transient unit (`systemd-run --unit=epiak-agent-uninstall --collect`)
  runs the documented commands, in this order: sleep 10 s, `systemctl disable --now epiak-agent`,
  remove the files listed above, `systemctl daemon-reload`. Chosen because the agent cannot run
  `systemctl disable --now epiak-agent` itself without being killed before it reports.
- **Feature announcement** is a request header (`Epiak-Agent-Features: uninstall`) rather than the
  version number: the release that ships this is not known yet, and the header is exact.
- **Wait** is 60 s, the same order as the agent's own confirmation waits (update trial 60 s).
- **Revocation** deletes the `agents` row instead of adding a "removed" state, so no migration is
  needed. The host's page then shows "no agent", as after a host removal. The audit log is the record
  that it was removed by request.
- **ADR-0008** lists "Uninstall from the UI" among its backlog non-goals. This spec lifts that item
  within the ADR's own model (the server sends a name-only request; the agent runs its fixed
  command). The ADR text is not edited here; the maintainer may amend its non-goals line.
- **Local checks and actions** of the host are removed with the enrolment; a re-install brings them
  back from the files on the host, which are kept.
- The manual command shown is the documented one (`docs/guide/agent.md`), unchanged.
- The UI puts the agent section's action beside "Repair" and offers it only to administrators.

## Success Criteria

- **SC-001** A connected agent of this version: from the confirmation to "uninstalled" in under
  15 s on the lab; afterwards the unit, binary, config and state are gone on the host.
- **SC-002** An agent of the previous version, or an offline one: the dialog offers no uninstall,
  only the manual command and "Revoke only".
- **SC-003** A revoked agent is refused on its next connection (existing behaviour, FR-005).
- **SC-004** Old agents see no change: they never receive the request.
