# Quickstart: validating spec 004

End-to-end checks with the real binary on the lab: the server with the UI built in, the lab VM and
the Raspberry Pi as monitored hosts, a desktop browser, and the maintainer's phone for the incident
flow. Reserved example names only in what is committed. Contracts:
[rest-api.yaml](contracts/rest-api.yaml), [ui-routes.md](contracts/ui-routes.md). The browser tests
(`web/app/e2e`) automate most of it on a phone-sized viewport; this walk-through is the real one.

## Prerequisites

- A server built with `make ui build`, from spec 003's quickstart state: hosts `lab-vm` (agent) and
  `lab-pi` (agent), a few checks, a Telegram channel, and Epiak's public address set.
- An operator and a viewer user.

## 1. First start, without documentation (Story 4)

- Start a fresh server on an empty data directory and open it in a browser.
- Log in with the default password: only the password screen is offered.
- The overview shows the first steps. Add a host with ping; add another and copy the agent's
  install command; add a Telegram channel and send a test.
- Expected: the whole run, by a person who has not used Epiak, under 5 minutes (SC-004), with no
  page of the docs opened.

## 2. The overview (Story 2)

- Open the overview with the lab inventory.
- Stop the agent on the VM: within 5 s of the incident opening, the overview lists it first, with
  no reload (SC-003). Start it again: it goes away.
- Search for `pi`, filter by a label: the list narrows.
- Block the event stream (browser devtools, request blocking on `/api/v1/events`): the page says it
  is not live and keeps refreshing at least every 30 s; unblock: live again.

## 3. An incident from the phone (Story 1)

- Stop the agent on the VM. On the phone, tap "Open in Epiak" in the Telegram message.
- With no session: the login screen, then the incident page, not the overview.
- Read what failed, the severity by name, the impacted objects and the timeline. Tap "I'm on it":
  the Telegram message shows who took it. Open the host's charts for 1 h. Put the host in
  maintenance for 30 minutes: the page says until when.
- Time from the tap on "Open in Epiak" to "I'm on it", logged in: under 30 s (SC-001).
- As the viewer: the same page, with no "I'm on it" or maintenance offered.
- Start the agent: the open incident page turns resolved without a reload.

## 4. A host and its charts (Story 3)

- Open `lab-vm`: state, checks, agent, incidents, and the six charts for 24 h.
- Switch through 1 h, 7 d, 30 d, 1 y and 5 y: each chart names its resolution; drag to zoom.
- Open a host with ping only: the chart area says how to get metrics.
- On the phone, open the 5-year range of one chart and pan and zoom: it stays responsive (SC-007).

## 5. My charts and Explore (Story 7)

- Pin the memory chart of `lab-vm` and the CPU chart of `lab-pi`.
- In Explore, type `node_load1{` and pick a host from the suggestions; pin the chart.
- Reorder the three by dragging; log in from another browser: same charts, same order.
- Run a query over the sample limit: the error names the limit; the rest of the UI keeps working.

## 6. Panel mode (Story 5)

- As an administrator, create a panel access "lab panel" and copy its link.
- Open it in a browser on another machine: the overview full screen, live. Open the same link in a
  third browser: refused.
- Leave it 24 hours while the VM's agent is stopped and started once: the panel follows both, with
  no login.
- From that browser, call `GET /api/v1/hosts` with the panel's cookie: 403.
- Revoke the access: within a minute the panel says it was revoked. The audit log has the
  creation, the claim and the revocation.

## 7. Availability report (Story 6)

- Report of the last 7 days for `lab-vm`: the outages of sections 2 and 3, the maintenance of
  section 3 excluded. The CSV holds the same numbers as `GET /availability`.

## 8. Languages, display, accessibility

- Switch the language to pt-BR in "My settings": every screen in Portuguese; back to English.
- Turn on UTC: times change; turn it off.
- Switch the system theme: the UI follows; the manual switch overrides it.
- Walk the incident flow with the keyboard only.
- `make ui-check`: catalogs with the same keys, first load within 250 KB, licenses allowed.
- The browser tests pass, with no serious axe violation on any screen.

## 9. Budget (FR-033)

- `make bench-standard` and `make bench-standard-agents` on the lab CT, and both on the Pi: within
  ADR-0011 and ADR-0013, with the overview's p95 under 300 ms, the 24 h host page under 500 ms and
  the 30-day host page under 2 s, while three users browse and three event streams stay open.
