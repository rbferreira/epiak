---
status: accepted
date: 2026-10-13
decision-makers: maintainer
---

# Build the UI as a React and TypeScript single-page app, with uPlot for charts

## Context and Problem Statement

Epiak's UI is where Principle V ("simple outside") is won or lost. The constitution also requires:

- the UI uses only the public API, with no UI-only endpoints (Principle III);
- pt-BR and English from day one (Principle IX);
- one binary (Principle II): the UI ships inside the server, through Go's `embed` (ADR-0002).

The UI has two very different moments of use:

- **During an incident**, often on a phone, from the "Open in Epiak" button of a Telegram message
  (ADR-0005), sometimes at 3 a.m.
- **Configuring**, at a desk: monitoring packages, thresholds, message templates, backup.

Charts are the heaviest part. A host page shows several series over periods up to five years, mixing
raw data and rollups (ADR-0003).

## Decision Drivers

* Fast first load and smooth charts on modest hardware and phones.
* The incident flow works one-handed on a phone.
* A large pool of contributors who know the stack.
* Few dependencies, each with a clear job.
* No configuration needed to get useful screens.

## Considered Options

* React and TypeScript single-page app
* Server-rendered HTML with small interactive islands (htmx or similar)
* Svelte single-page app

## Decision Outcome

Chosen option: **a React and TypeScript single-page app**, with **uPlot** for charts.

### Stack

| Job | Choice |
|---|---|
| Language | TypeScript, strict mode |
| UI library | React |
| Build | Vite |
| Charts | uPlot (about 50 KB, draws millions of points on a canvas) |
| Data fetching and caching | TanStack Query |
| Routing | React Router |
| Accessible primitives (dialogs, menus, tabs) | Radix UI primitives, unstyled |
| Styles | CSS modules and CSS custom properties for theme tokens, no CSS framework |
| Translations | i18next, one catalog per language, with a CI check that both catalogs have the same keys |

Every dependency must pass the license check of ADR-0006.

### Build and delivery

- The UI is built by CI before the Go build and embedded into the server binary. Node.js is needed
  to build the UI, never to run Epiak.
- The built files are not committed. A Go build without the UI serves a page saying the UI was not
  built, so backend work does not need Node.js.
- **Size budget**: the first load is at most 250 KB of JavaScript, gzipped. CI fails above it. Pages
  other than the overview load their code on demand.

### Talking to the server

- The UI calls the same public API as any client (Principle III). In the browser it authenticates
  with a session cookie (`HttpOnly`, `Secure`, `SameSite=Strict`), plus CSRF protection on every
  change.
- Live updates (status, incidents) come through Server-Sent Events. If the connection drops, the UI
  falls back to polling and shows that it is not live.

### Screens

v1 ships **ready-made screens only**, plus **pinned charts**:

- Overview: what is up, what is down, open incidents.
- Host, check and incident pages; SLA report; maintenance; configuration screens.
- Every chart has a **"pin"** button. Pinned charts appear on a "My charts" page in a simple grid,
  per user, with the order changed by dragging. There is no dashboard editor.
- Users who need complex dashboards point Grafana at Epiak's Prometheus-compatible query API. The
  query API is its own ADR.

### Phone

- The incident flow is designed for a phone first: overview, incident page, "I'm on it",
  maintenance switch, and the charts of one host.
- Configuration screens are designed for a desktop. On a phone they work, but they are not
  optimized for it.

### Display rules

- Severity is always shown with its name next to the color (ADR-0005), never by color alone.
- Charts show which resolution they are displaying (ADR-0003).
- Times are shown in the browser's time zone, with a switch to UTC.
- Light and dark themes follow the system setting, with a manual switch.
- Contrast meets WCAG 2.2 AA. Every action works with the keyboard.

### Non-goals and backlog

- A dashboard editor (free layout, chosen queries), as in Grafana.
- A public status page.
- An installable mobile app. The phone flow works in the browser.

### Consequences

* Good, because React and TypeScript have the largest pool of contributors, and TypeScript catches
  API mismatches at build time.
* Good, because uPlot keeps charts with long histories smooth, even on phones.
* Good, because the screens are useful with no setup, and pinned charts cover "these four charts
  together" without building a dashboard tool.
* Good, because using only the public API keeps the API complete: whatever the UI does, a script can
  do.
* Bad, because the project now has two toolchains, Go and Node.js, and two dependency trees to keep
  updated.
* Bad, because a single-page app costs more on first load than server-rendered HTML. The size budget
  and on-demand loading contain this.
* Bad, because uPlot is lower-level than chart libraries such as ECharts. Epiak writes its own small
  chart component around it, once, and every screen uses that component.

### Confirmation

- CI fails if the first-load JavaScript exceeds 250 KB gzipped.
- CI fails if the pt-BR and English catalogs do not have the same keys.
- An automated accessibility check (axe) runs on every screen in CI, with no serious violations.
- A browser test on a phone-sized viewport walks the incident flow: open the Telegram link, read the
  incident, press "I'm on it", put the host in maintenance.
- A chart test renders five years of one series, mixing raw and rollups, and stays interactive.
- No API endpoint is used only by the UI: the API reference covers every call the UI makes.

## Pros and Cons of the Options

### React and TypeScript single-page app

* Good, because of the contributor pool, the ecosystem and the type checking.
* Bad, because of the heavier first load and a second toolchain.

### Server-rendered HTML with islands

* Good, because it needs almost no JavaScript, and Go templates render the pages.
* Bad, because interactive charts, live updates and drag-and-drop still need substantial
  JavaScript, ending up as two ways of building screens.
* Bad, because it works against Principle III: a server rendering HTML tends to grow endpoints only
  the UI uses.

### Svelte single-page app

* Good, because it produces smaller bundles than React.
* Bad, because the contributor pool is much smaller, and the maintainer had already chosen React.

## More Information

- Decided in the design interview on 2026-10-13: React and TypeScript, the incident flow designed
  for phones, ready-made screens plus pinned charts.
- Related: ADR-0002 (Go, `embed`), ADR-0003 (resolutions shown on charts), ADR-0005 (severity, the
  "Open in Epiak" button), ADR-0006 (dependency licenses).
- Revisit if users keep asking for a dashboard editor, or if the size budget cannot be held.
