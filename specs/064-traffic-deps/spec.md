# Feature Specification: Dependencies Suggested From Traffic

**Feature Branch**: `traffic-deps`

**Created**: 2026-11-15

**Status**: Draft

**Input**: Issue #116 (maintainer, 2026-10-24, from SkyWalking): the agent reads the host's
established TCP connections and suggests dependencies ("web-01 talks to db-01 on 5432: add the
dependency?"). Never applied without confirmation.

**Decisions this spec builds on**: ADR-0008 (the agent only reports, outbound; the server decides),
spec 003 (agent, results), spec 002 (a host's `depends_on`, cycle refusal), spec 059-style audit.
No new ADR: the agent gains one more thing to report and nothing to listen to or run.

## The problem

Dependencies between hosts are typed by hand, so they are rarely complete, and an incident on a
database does not group the incidents of the hosts that use it. The agents already see who talks to
whom.

## User Scenarios & Testing

### User Story 1 - Epiak suggests, the maintainer decides (P1)

**Acceptance Scenarios**:

1. **Given** web-01 (with an agent) holds connections to db-01's address on port 5432, **When** the
   agent has reported them, **Then** web-01's page shows "web-01 talks to db-01 (port 5432): add
   the dependency?" with **Add** and **Dismiss**.
2. **Given** a suggestion, **When** an admin accepts, **Then** `depends_on` of web-01 gains db-01
   (the same change as editing the host), the suggestion goes away, and the audit log has a
   `host.update` entry with `source: traffic`.
3. **Given** a suggestion, **When** an admin dismisses it, **Then** that pair is not suggested
   again (it survives restarts) and the audit log has `host.dependency_dismiss`.
4. Nothing is ever added without the click. A read-only user sees the suggestion without buttons.
5. No suggestion for: a target the host already depends on (directly), the host itself, a target
   that already depends on the host (it would be a cycle), an address no host has.
6. An agent that does not send connections (older release, or non-Linux) simply produces none.

## Requirements

- **FR-001** The agent reads `/proc/net/tcp` and `tcp6` (no privilege beyond what it has), keeps the
  ESTABLISHED connections whose local port is not one this host listens on (outbound only: the
  host opened them), skips loopback, link-local and unspecified peers, and aggregates by remote
  address and remote port.
- **FR-002** It samples every minute and reports the window every 10 minutes (and once soon after
  start) as `Results.Connections`: `{remote, port, max}` where `max` is the most connections to
  that pair seen at one sample; at most 200 entries, biggest first. Nothing to report: nothing sent.
- **FR-003** The server keeps the last 24 hours of reported pairs per host in memory (a restart
  empties them; the next report refills them) and maps remote addresses to hosts by the host's
  `address` when that is an IP address. An address held by two hosts maps to none.
- **FR-004** `GET /hosts/{name}/dependency-suggestions` (read), `POST .../accept` and `.../dismiss`
  with `{"target": "<host>"}` (admin, like editing a host).
- **FR-005** Dismissals are stored (`traffic_dep_dismissals`, by host id, cascade on removal).
- **FR-006** Texts in English and Brazilian Portuguese; the guide in both.

## Assumptions (made for the maintainer)

- Host-to-host only; spec 051 (any object) is not relied on. One suggestion per target host, listing
  its ports; dismiss hides the pair host→target, not one port.
- Only hosts whose `address` is an IP literal can be matched. Hostnames are not resolved (a lookup
  on a page load would be slow and the server's resolver may differ from the host's).
- Outbound is decided by "local port is not listening": ports are all that `/proc` gives without
  privilege. A service that connects out from the port it listens on (rare) is missed.
- Short-lived connections between two samples are missed; a pair must be seen at a minute's sample
  to count. 24 h of memory is long enough to cover cron-like traffic without a table.
- Dismissals are page state, not monitoring configuration: not in export/import (backups carry the
  database). A host renamed keeps them (id based).
- The sampler is always on in the agent; it costs reading two small files a minute.
