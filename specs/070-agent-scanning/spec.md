# Feature Specification: Scanning From the Agent

**Feature Branch**: `agent-scan`

**Created**: 2026-11-16

**Status**: Draft

**Input**: Issue #126 (scanning from the agent).

**Decisions this spec builds on**: [ADR-0018](../../docs/decisions/0018-discover-devices-by-unprivileged-scans-of-registered-ranges.md),
section "Agents and controllers" (accepted: an agent scans its own segment with the same unprivileged
techniques, when an administrator starts it or on the range's schedule, and sends results over the
outbound connection it already has), [ADR-0008](../../docs/decisions/0008-ship-an-outbound-only-agent.md)
(the agent stays outbound-only), ADR-0011 and ADR-0013 (the agent's budget: 25 MB of memory), specs
065 and 066 (discovery, parts 1 and 2), spec 045 (the pattern for work the server sends the agent,
offered only to agents that announce it), spec 006 (everything editable in the UI). No new ADR:
nothing here changes a decision.

## What this builds

A registered range can be scanned **by an agent** instead of by the server. A VLAN the server cannot
see the MAC addresses of becomes scannable by an agent that sits on it. The agent runs the same
probes at the same pace and sends what it found over its existing connection; the results enter the
same Found list.

## User Scenarios & Testing

### User Story 1 - Choose who scans a range (P1)

1. **Given** Settings › Discovery, a range's form has **Scan from**: *The server* (default) or an
   agent. The agents offered are those whose host has an address **inside the range**. An agent that
   has an address inside the range but is too old to scan is listed, disabled, with the reason
   ("update the agent"). An agent whose host is outside the range is not listed.
2. **When** an administrator saves a range with an agent, **Then** the range is scanned by that agent
   and **never by the server**, whatever starts the scan. The choice is audited
   (`discovery.range_update` with `scan_from`).
3. A range assigned to an agent whose host was removed is not scanned by anyone; the screen says so.

### User Story 2 - Scan now and on the schedule (P1)

1. **When** an administrator clicks **Scan now** on an agent's range, **Then** the scan is sent to the
   agent, which probes and reports progress; Settings › Discovery shows it running, with the agent's
   name. The schedule queues it exactly as for a server scan.
2. Scans are **queued per agent**: one at a time on each agent, the server's own scan and other
   agents' scans run beside it.
3. **Given** the agent is **offline** when a scan is due or asked for, **Then** the scan is **skipped
   and shown** on the range ("skipped: the agent was offline", with the time), and not kept in a
   queue. The next due time or click tries again. A scan that was running when the agent
   disconnected ends as failed with the reason.

### User Story 3 - The agent probes like the server (P1)

The agent probes each address with an ICMP echo (as the ping check sends it), a TCP connect to each
port of the list, the MAC from its kernel's neighbor table, reverse DNS, mDNS and NetBIOS names. The
pace (probes per second and wait) is the server's setting, **sent with the job**; the agent's own
limits cap what the server may ask (100 probes per second, 5 seconds). The agent opens no port
(ADR-0008) and refuses a range none of its own addresses is in.

### User Story 4 - Results in the Found list (P1)

Devices enter the Found list like any scan's. Each device records the agent that **last scanned it**
(shown as "scanned by <host>"), and has the MAC the agent read, so the vendor (OUI), the rules and
the *New device* entries work as for the server, all server-side.

### User Story 5 - Old agents (P1)

An agent that does not announce the `scan` feature is never sent a scan. The range form says why it
is not offered, and the server refuses the assignment through the API with a clear error.

## Requirements

- **FR-001** `discovery_ranges` gains `scan_from` (`server` or `agent`) and the agent's host. The
  default is `server`: nothing changes for existing ranges.
- **FR-002** A range with `scan_from = agent` is never put in the server's queue and never scanned
  by the server (Scan now, schedule, import).
- **FR-003** `GET /discovery/agents?cidr=` lists the agents with an address in the range, each with
  `eligible` and, when not, a `reason` (`agent_too_old`). Saving a range with an agent that is not
  eligible is refused (`discovery_agent_too_old`, `discovery_agent_outside` when its host has no address in
  the range, `discovery_agent_unknown`, or `discovery_agent_required`).
- **FR-004** Protocol, additive and in its own types: the stream request `scan` (`Request.Scan`), the
  report `Results.Scan`, the feature `scan` in `Epiak-Agent-Features`. An agent without the feature
  is never sent the request.
- **FR-005** The agent never exceeds the pace's rate (tests measure it against a fake network and a
  fake clock) and refuses a job whose range is larger than /16, whose rate or wait is above its caps,
  or that none of its addresses is in.
- **FR-006** Probing code is **shared**: it moves to `internal/netscan`, which both binaries import
  and which imports no server package (`tools/checkdeps` and depguard).
- **FR-007** A scan whose agent is offline is skipped, recorded on the range (`last_skip_at`,
  `last_skip_reason`) and shown; it is never queued for later. One scan at a time per agent.
- **FR-008** Results: at most 2000 devices in one report; progress is reported at most every 5
  seconds. A device keeps `scanned_by` (the agent's host) and the MAC the agent read.
- **FR-009** Audit: the existing `discovery.scan` (with `by: agent:<host>`), and `discovery.range_update`
  with `scan_from`. A skipped scan is logged, not audited.
- **FR-010** Configuration round trip: a range has `scan_from_agent: <host>` in `discovery:`.
- **FR-011** Settings › Discovery and the Found screen in en and pt-BR, following DESIGN.md. Guide in
  both languages.
- **FR-012** Tests use a fake network and a fake clock, RFC 5737 addresses only; nothing real is scanned.

## Success criteria

- A /24 at Normal with the short list, scanned by an agent, keeps the agent under its 25 MB limit
  (measured, reported in the PR).
- A range assigned to an agent produces zero probes on the server.

## Assumptions (made for the maintainer, who could not be asked)

- **"The agent's host has an address inside the range"** is read from the host's address in the
  inventory; an agent whose host has only a name is not offered.
- **Capability, not version**: the agent announces `scan` in `Epiak-Agent-Features` (as for
  uninstall). The server remembers the last announcement in the database, so an agent that is offline
  can still be assigned, and one that never announced it (an old agent) cannot.
- **Scan now** on an agent's range answers `202` with `queued: false` and `skipped: <reason>` when its
  agent cannot take it now; the skip is kept on the range (`last_skip_at`, `last_skip_reason`), and a
  skipped scheduled scan counts as the attempt, so the next try is one interval later.
- **Offline means no open stream** at the moment the scan is due or asked for.
- The agent refuses a range none of its own interface addresses is in: a compromised server cannot
  point agents at arbitrary networks. This is stricter than ADR-0018 asks and costs nothing.
- Progress reports are small separate reports; the devices come once, at the end. A scan that stops
  reporting for 90 seconds is ended as failed.
- A device is "scanned by" the agent that scanned it **last**; a later server scan of the same
  address (for instance after the range is moved back) clears it.
- The pace, port list and extra ports remain the server's global settings; there is no per-agent pace.
- IPv6 neighbors and passive discovery stay on the server (they read the server's own tables).
- Removing an agent's host leaves the range assigned to nobody (not scanned), never silently back to
  the server.

## Not in this spec

Per-agent pace; passive discovery from agents; scanning IPv6; controllers (#127).
