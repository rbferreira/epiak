# Feature Specification: Public Status Page

**Feature Branch**: `status-page`

**Created**: 2026-11-15

**Status**: Draft

**Input**: Issue #85, "Public status page", with no detail. The maintainer cannot be asked; the scope
below is what was decided, and every choice is listed under Assumptions.

**Decisions this spec builds on**: the constitution (Principle VI: anything exposed is the
administrator's explicit choice, and audited), spec 004 (panel accesses: a read-only, link-based way
to show a screen without a login; this feature reuses the idea, a secret link that is stored only as
a hash and revoked at once), spec 023 (availability per host, per label), spec 006 (every write has a
screen, configuration round-trips through the file), spec 033 (limits on what a public route may
cost). No new ADR: nothing here changes a decision.

## The problem

There is no way to show anyone outside Epiak "is it up?". The overview needs a login and shows
everything: host names, addresses, labels. An administrator who wants to tell a family, a team or a
customer how a few services are doing has to take screenshots.

## User Scenarios & Testing

### User Story 1 - Publish a page for chosen objects (P1)

An administrator opens **Settings > Status pages**, presses "New status page", names it, picks the
objects to show (hosts, checks, or a label that stands for a group), types the name each is shown
under, and saves. The screen shows, **once**, the page's link
(`<public address>/status/<secret>`) with a Copy button.

**Acceptance Scenarios**:

1. **Given** no status page, **Then** nothing is reachable without a login: the feature is off by
   default.
2. **Given** a saved page, **When** anyone opens its link, **Then** they see the page without a
   login: for each chosen object only its display name, its current state (operational, degraded,
   down, in maintenance, or unknown), its uptime over the last 90 days as a strip of daily blocks
   with the percentage, and the title and start time of each of its open incidents.
3. **Given** the page's data, **Then** it carries no host name, address, label, check name, incident
   reason, cause or anything else that was not chosen; an object appears only under the display
   name the administrator typed.
4. **Given** the secret in the link is altered or unknown, **Then** the answer is a plain 404, the
   same as for a revoked page.

### User Story 2 - Change, rotate and revoke (P1)

1. **Given** a page, **When** the administrator edits its name or objects, **Then** the change is
   live at once and audited.
2. **Given** a page, **When** the administrator presses "New link", **Then** the old link stops
   working at once and a new one is shown once.
3. **Given** a page, **When** the administrator revokes it, **Then** its link stops working at once
   (the next request is a 404), and the page stays listed, revoked, until it is pruned after 90 days.
4. Publishing, changing, rotating, revoking and turning "open" on or off each write an audit entry.

### User Story 3 - Reachable without the secret, only when chosen (P2)

A page has a switch "Also open at /status, with no secret", off by default. Only one page may have it
on. When it is on, the same page is served at `<public address>/status`, and the screen says plainly
that anyone who can reach Epiak can read it. Turning it off, or revoking the page, ends it at once.

### User Story 4 - The public route is cheap and limited (P1)

The public route answers each address at most 30 requests per minute (more get 429 with
`Retry-After`), reads no more than the chosen objects, and a page's data is computed at most once per
minute however many people look.

## Requirements

- **FR-001**: Status pages MUST be off by default and exist only by an administrator's explicit
  action; creating, changing, rotating, revoking and the "open" switch MUST be audited
  (`status_page.create`, `.update`, `.rotate`, `.revoke`).
- **FR-002**: A page's link secret MUST be 256 random bits, shown once, stored only as a hash; a
  revoked or rotated secret MUST stop working on the next request.
- **FR-003**: An entry is a host (by name), a check (by id) or a label (`key=value`), with a
  display name of 1 to 60 characters, required. A label is shown as one row: its state is the worst
  of the hosts that carry it (some down: degraded; all down: down), its strip and percentage are
  over those hosts together; the hosts are never named. A page holds 1 to 30 entries; there are at
  most 20 live pages.
- **FR-004**: The public answer MUST be exactly: page name, generation time, and per entry
  `{name, state, uptime_percent, days[90], incidents[{title, opened_at}]}`. An incident's title is
  built from the entry's display name, never from the incident's own words (its root may be another
  object).
- **FR-005**: State rules: down when the object is down or impacted; degraded when it is up but has
  an open incident (a threshold alert, an unstable check) or, for a label, only some members are
  down; in maintenance and unknown as the engine says; a disabled object counts as unknown. Time in
  maintenance is left out of the percentage, as in the availability report.
- **FR-006**: Rate limit 30 requests per minute per source address on the public routes; the page's
  data is cached 60 seconds.
- **FR-007**: The public routes MUST send `Cache-Control: no-store`, `X-Robots-Tag: noindex`, and set
  no cookie, and a panel or user session MUST NOT change what they answer.
- **FR-008**: The pages and their entries MUST round-trip through the configuration file
  (`status_pages`); the link secret is not in the file: a page created by an import has no link
  until an administrator presses "New link"; an import that changes a page keeps its link. A check
  entry is written `check:<host>/<name>`, since ids differ between installations; a file with a
  check's id, as older versions wrote it, is still read.
- **FR-009**: A screen, Settings > Status pages, covers every write; and a public screen at
  `/status/<secret>` and `/status`, readable on a phone, in the design system, in `en` and `pt-BR`.

## Success Criteria

- **SC-001**: A test loads a page over hosts that carry names, addresses and labels and fails if any
  of those appears anywhere in the public answer.
- **SC-002**: A revoked page's link answers 404 on the very next request, with the cache warm.
- **SC-003**: 31 requests inside a minute from one address: the 31st is 429.

## Assumptions

1. **The link is the secret**, a path (`/status/<secret>`), not a one-time code in a fragment like a
   panel's: a status page is meant to be pasted into chats and bookmarks, so the link works for
   anyone who has it, as often as they like, until it is rotated or revoked. Panels need a claim
   because a device keeps a session; a status page has no session. The secret appears in access logs
   of any proxy in front; "New link" is the remedy.
2. **The link is shown once** (only its hash is kept, like panels). Losing it means "New link".
3. **"Open without the secret" is one page at most**, at the fixed address `/status`, so the choice
   of what is public by default is a single, visible thing.
4. **Entries are hosts, checks or one label as a single row**; a label never lists its hosts, so
   nothing is leaked by it. A host with no host check has no uptime and shows "unknown".
5. **Five states** instead of three: "in maintenance" and "unknown" are honest and cost nothing; the
   page would otherwise show a maintained host as down or up.
6. **Strip buckets are UTC days**, the last being today so far; a day with no observation is grey.
   Colours follow the design system (only what is open is coloured).
7. **No history of incidents, no subscriptions, no custom domain, no logo or text** in this first
   version; the public address of Epiak (setting) is what builds the link.
8. **Revoke is a soft delete**, as for panels, so the audit log keeps naming it.
9. The per-address limit counts the connection's address (forwarded headers are not trusted, as in
   the rest of the API); behind a reverse proxy all visitors share one budget, which is why the
   page is cached and the budget is generous.
