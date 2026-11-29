# Implementation Plan: Web UI

**Branch**: `004-web-ui` | **Date**: 2026-10-16 | **Spec**: [spec.md](spec.md)

**Input**: Feature specification from `/specs/004-web-ui/spec.md`

## Summary

Build the daily screens of ADR-0009 as a React and TypeScript single-page app in `web/app/`,
embedded in the server binary: login and first start, the overview, the incident flow designed for a
phone, host and check pages with uPlot charts, the availability report, "My charts", Explore and a
panel mode for a wall screen. On the server: an event stream for live updates, an overview
endpoint sized for 500 hosts, pinned charts per user, the UTC preference, panel accesses with their
own read-only session, a `host` label on scraped series of a host's targets, and the browsing load
in the benchmark. Configuration screens are spec 006. Implementation choices are in
[research.md](research.md).

## Technical Context

**Language/Version**: Go 1.27, `CGO_ENABLED=0` (ADR-0002); TypeScript in strict mode, Node.js 22 LTS
to build only (ADR-0009)

**Primary Dependencies**: server as spec 003, no new Go dependency. UI: React, React Router,
TanStack Query, Radix UI primitives, uPlot, i18next (ADR-0009); Vite, Vitest, Testing Library,
Playwright and axe-core for build and tests only.

**Storage**: SQLite gains `pinned_charts`, `panels` and `users.utc` (migration `0004_ui.sql`,
[data-model.md](data-model.md)). The TSDB is unchanged; scraped series of a host's targets gain the
`host` label.

**Testing**: `go test -race` for the new routes, the event hub, the panel's route allow list and the
`host` label; Vitest for UI logic; Playwright against the real binary for the incident flow on a
phone viewport and by keyboard, the panel claim and revocation, a five-year chart, and axe on every
screen.

**Target Platform**: the server as before; browsers: current and previous Chrome, Edge, Firefox and
Safari, desktop and mobile.

**Project Type**: the same Go module, plus one npm project in `web/app/`.

**Performance Goals**: first load at most 250 KB of JavaScript, gzipped; overview p95 300 ms, host
page 24 h p95 500 ms, 30 days p95 2 s at 500 hosts (ADR-0011); a state change on screen within 5 s.

**Constraints**: only the public API (Principle III); no inline script (CSP); the server binary
under 40 MB with the UI embedded (ADR-0004); Node.js never needed to run Epiak.

**Scale/Scope**: 500 hosts and about 2,500 checks on the overview; a handful of users and panels; 64
event streams at most.

## Constitution Check

| Principle | Check | Result |
|---|---|---|
| I. Middle Way | Ready-made screens and pinned charts; no dashboard editor, status page or app (ADR-0009) | Pass |
| II. Lightweight, Measured | UI inside the binary; 250 KB first-load gate; the three browsing users added to the ADR-0011 benchmark (R15) | Pass |
| III. API-First, Everything in the UI | Every call in [rest-api.yaml](contracts/rest-api.yaml); `/overview` and `/events` are public routes, usable by any client. **Not yet "everything in the UI"**: configuration screens are spec 006 (see Complexity Tracking) | Justified |
| IV. Compatible | Explore speaks PromQL; the `host` label makes a host's series findable the same way in Grafana | Pass |
| V. Simple Outside | First steps on the empty overview; PromQL only in Explore; phone-first incident flow | Pass |
| VI. Secure by Default | Session cookie and CSRF unchanged; strict CSP; same-origin return path; panel code in the URL fragment, single use, hashed; panel sessions limited to reading the overview by the server; revocation closes streams; audit | Pass |
| VII. One Problem, One Notification | The UI shows incidents as the engine groups them; no notification of its own | Pass |
| VIII. Written Before Coded | Spec, clarifications and this plan precede code | Pass |
| IX. Global From Day One | Catalogs in both languages with a key-parity check and a lint rule against text outside `t()` | Pass |

**Post-design re-check:** no new violations.

## Project Structure

### Documentation (this feature)

```text
specs/004-web-ui/
├── plan.md
├── research.md
├── data-model.md
├── quickstart.md
├── contracts/
│   ├── rest-api.yaml
│   └── ui-routes.md
└── tasks.md
```

### Source Code (new and changed)

```text
web/app/                    # NEW the UI (Vite, React, TypeScript)
├── src/
│   ├── api/                #   typed client of the public API, CSRF, 401 handling, events
│   ├── charts/             #   Chart component around uPlot; host chart definitions (R7)
│   ├── routes/             #   one module per route of ui-routes.md, lazy except overview and login
│   ├── components/         #   severity badge, state, time, layout, empty states
│   ├── locales/            #   en.json, pt-BR.json
│   └── theme/              #   tokens, light and dark
├── e2e/                    #   Playwright: phone flow, keyboard, panel, five years, axe
└── scripts/                #   budget.mjs, licenses.mjs, catalog parity
web/setup/                  # REMOVED (the spec 001 page)
internal/
├── webui/                  # NEW embeds dist/, serves assets and the client-route fallback, headers
├── events/                 # NEW in-process hub: publish, subscribe with bounded buffers, bye
├── panels/                 # NEW panel accesses: create, claim, session lookup, revoke
├── charts/                 # NEW pinned charts per user
├── api/                    # + /overview, /events, /me/charts, /panels; GET /me csrf_token and kind
├── auth/                   # + panel principal; users.utc
├── incident/               # + publishes state and incident changes to the hub
├── collect/                # + host label on a host's targets
└── db/                     # + migration 0004
cmd/epiak/                  # + wiring of the hub, panels, charts, webui
bench/run/                  # + browsing load and its p95 checks (R15)
docs/guide/                 # + ui.md (en, pt-BR): the screens, panel mode
```

**Structure Decision**: the UI is a client of the public API like any other; `internal/webui` only
serves files and knows nothing about the API. The event hub sits between the incident engine and
the API so the engine does not know about HTTP.

## Delivery order

1. `web/app` skeleton: Vite, TypeScript strict, routing, i18n, theme tokens, API client with CSRF
   and 401 handling; `internal/webui` with the not-built page; `make ui`, `make ui-check` (budget,
   licenses, catalogs); CI job. Login, password change, `next` rule. Remove `web/setup`.
2. Server: event hub, `/events`, incident engine publishing; `/overview`. UI: overview with live
   updates and the not-live fallback. **First usable increment: Story 2.**
3. Incident page, "I'm on it", maintenance from the incident, phone layout. **Story 1.**
4. `host` label on scraped series; Chart component; host and check pages; host actions. **Story 3.**
5. First steps on the empty overview; add host (ping, agent command, target); add Telegram channel
   with test. **Story 4.**
6. Panels: table, routes, panel principal and allow list, revocation closing streams; `/panel` and
   `/panels` screens. **Story 5.**
7. Availability report with CSV. **Story 6.**
8. Pinned charts (table, routes), "My charts" with drag to reorder; Explore with suggestions.
   **Story 7.**
9. Browser tests (phone flow, keyboard, panel, five years, axe), benchmark browsing load, guides in
   both languages, quickstart on the lab and the maintainer's phone.

Code is written and reviewed here, built and tested only on the lab machines.

## Complexity Tracking

| Violation | Why needed | Simpler alternative rejected because |
|---|---|---|
| Principle III, "every configuration MUST be editable in the UI", is not met by this spec alone | The maintainer split the UI in two (clarification 2026-10-16) so the daily screens ship first; spec 006 adds the configuration screens before v0.1, and the repository stays private until then | One spec for every screen delays the incident flow and the overview behind about twenty configuration screens |
