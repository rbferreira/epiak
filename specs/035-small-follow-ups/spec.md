# Feature Specification: Small Follow-ups

**Feature Branch**: `ui-followups`

**Created**: 2026-11-14

**Status**: Draft

**Input**: Two open issues from the code reviews and the UI audit of 2026-11-13: removing a host
that a Proxmox VE cluster reads was refused by bulk removal and allowed by the single removal
(#101); the touch targets on charts were too small and the times had no line saying in which time
zone they were shown (#103).

**Decisions this spec builds on**: spec 017 (bulk disable and remove: a host the Proxmox reader owns
is skipped), spec 020 (disable a host from its page), spec 005 (Proxmox VE readers), spec 012
(Coolify reader), spec 030 (My settings), `docs/design/DESIGN.md` §8 (density follows the pointer).
No new ADR: nothing here changes a decision.

## User Scenarios & Testing

### User Story 1 - The single removal agrees with the bulk removal (#101) (P1)

An administrator removes a host from its page. A host a Proxmox VE cluster reads comes back at the
next read, so removing it changes nothing that lasts. Bulk removal already skips it (spec 017,
`proxmox_owned`); the single removal must say the same.

**Acceptance Scenarios**:

1. **Given** a host a Proxmox VE cluster reads, **When** an administrator sends `DELETE
   /api/v1/hosts/{name}`, **Then** the answer is `409 host_proxmox_owned` with a translated message
   that says the host is read from a Proxmox VE cluster and is removed by removing the cluster or the
   machine there, **And** the host, its checks and its history remain.
2. **Given** the same host, **When** a bulk removal names it, **Then** it is skipped with reason
   `proxmox_owned` (unchanged).
3. **Given** a host no reader owns, **Then** the single removal works as before.
4. **Given** a host a Coolify instance reads, **Then** both removals work as before: bulk removal does
   not skip Coolify hosts today, and this spec does not change that.
5. **Given** the host page's *Remove host* on such a host, **Then** the button is disabled, with
   the reason beside it (`hostform.remove_owned`); the server's 409 remains the guard for any other caller.

### User Story 2 - Touch targets on a phone (#103a) (P2)

On a touch screen the chart's controls are at least 44 px high and wide, so a finger can hit them.
On a desk, density stays as it is.

**Acceptance Scenarios**:

1. **Given** a touch screen (`pointer: coarse`), **Then** the period group beside a host's charts
   (1 h to 1 year), the chart's *Pin* button, the zoom *Reset* button and *Show on a panel* are at
   least 44 px high and wide.
2. **Given** a desk with a mouse, **Then** those controls keep their current size.

**Not found and not changed**: the issue names an "Availability" button on charts. No such control
exists in the chart code; the availability report is reached from the Availability page and the
Insights screen. Nothing was invented for it; the orchestrator should confirm the item is closed.

### User Story 3 - A line says which time zone the times are in (#103b) (P2)

A person reading a host page or an incident page sees, at its foot, a small muted line: "Times in
*zone* · change", where *change* opens My settings. The zone is the browser's (for example
`America/Sao_Paulo`) or `UTC`, whichever the person chose.

**Acceptance Scenarios**:

1. **Given** a person with the local time zone, **Then** the line names the browser's zone and
   *change* goes to `/settings/me`.
2. **Given** a person who chose UTC, **Then** the line says `UTC`.
3. **Given** the English or Brazilian Portuguese UI, **Then** the line is translated ("Horários em
   … · alterar").

## Requirements

- **FR-001** `DELETE /api/v1/hosts/{name}` refuses a host with a Proxmox VE cluster link with `409
  host_proxmox_owned`, before anything is changed. The message is in `locales/en.json` and
  `locales/pt-BR.json` and reuses the wording of the bulk skip reason.
- **FR-002** On the host page, *Remove host* is disabled for a host with a Proxmox link, with the
  reason beside it. The server's 409 is unchanged.
- **FR-003** Under `@media (pointer: coarse)` only, the chart's Pin, zoom reset and panel buttons
  have `min-height` and `min-width` of `--control-h` (44 px on a touch screen). The period group
  already has the same rule (`Segmented`, dense form).
- **FR-004** A `TimeZoneNote` at the foot of the host page and the incident page shows the zone
  (`Intl` resolved zone, or `UTC`) and links *change* to `/settings/me`. Text is in the UI catalogs
  (`times.line`, en and pt-BR), in the muted meta style of DESIGN.md §3.

## Success Criteria

- A single `DELETE` of a Proxmox-owned host returns 409 and the host stays (server test).
- On a `pointer: coarse` viewport the chart controls measure 44 px; on a desk, unchanged (manual
  check in Playwright or the browser by the orchestrator).
- The footer appears on the host and incident pages in both languages.

## Assumptions

- **Message key.** The server key is `host_proxmox_owned`, with the wording of the existing bulk
  skip (`bulk.skip.proxmox_owned`). It is a new key, not a rename, so no existing message changes.
- **Coolify.** Bulk removal does not refuse Coolify hosts today, so the single removal does not
  either. Making both refuse would change behaviour in production and is left to a later decision.
- **Availability control.** Not present on charts; not invented. Recorded here, to be closed or
  re-opened by the maintainer.
- **Footer placement.** One shared component on two pages (host and incident), the two pages where
  times dominate. The app has no global footer, so it was not added there.
- **Touch size.** Uses the existing token `--control-h` under the coarse media query, not a literal
  44 px, following DESIGN.md §8.
- **Desk density.** Unchanged: all new rules sit under `(pointer: coarse)`.
- **Disabled, not hidden, for a Proxmox host.** The page's *Remove host* is disabled with the
  reason beside it (`hostform.remove_owned`), the way other unavailable actions say why. The
  server's 409 stays as the guard for any other caller.
