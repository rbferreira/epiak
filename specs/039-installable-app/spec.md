# Feature Specification: Installable App

**Feature Branch**: `pwa`

**Created**: 2026-11-14

**Status**: Draft

**Input**: Issue #88, "Installable mobile app" (backlog). Make the existing web interface installable
as a Progressive Web App on a phone or a computer, with no native app and no app store.

**Decisions this spec builds on**: ADR-0009 (the UI is React, served by the server), ADR-0014 (the
visual language: the dark frame and the canvas tokens give the app's colours). No new ADR: nothing
here changes a decision, and no native client is added.

## The problem

Epiak is a web interface with its own address. On a phone it opens in the browser, with the address
bar and no icon; the incident screens are made for a phone, but nothing lets a person keep Epiak one
tap away, and nothing lets the app open its shell when the network is away.

## User Scenarios & Testing

### User Story 1 - Install the app (P1)

A person opens Epiak's address on Android (Chrome), iPhone or iPad (Safari) or a computer (Chrome,
Edge), and installs it from the browser's own menu. It opens with its icon, without the address bar,
as "Epiak".

**Acceptance Scenarios**:

1. **Given** Epiak's HTTPS address in Chrome on Android, **Then** the browser offers "Install app"
   and the installed icon is the Epiak mark on the dark canvas.
2. **Given** the same address in Safari on iOS, **Then** "Add to Home Screen" gives the Epiak mark
   on the canvas (iOS fills transparency with black, so the touch icon is opaque).
3. **Given** the installed app, **Then** it opens in standalone mode (no browser chrome), at `/`.

### User Story 2 - The shell opens without the network (P2)

**Acceptance Scenarios**:

1. **Given** the app was opened once online, **When** the server cannot be reached, **Then** the
   app's page and its hashed JavaScript, CSS and fonts still load from the cache, and the screens
   show the connection as lost (their existing behaviour).
2. **Given** a release is deployed, **When** a browser with a page of the old release is next
   online, **Then** the page is fetched from the network (never the cached copy when reachable), and
   the new build's cache replaces the old one when its service worker activates.

### User Story 3 - Monitoring data is never cached (P1, non-negotiable)

**Acceptance Scenarios**:

1. **Given** any request under `/api/`, `/prometheus/`, `/agent/`, `/install.sh` or `/metrics`, or
   any request that asks for `text/event-stream`, **Then** the service worker does not answer it: it
   goes to the network, and nothing from it enters a cache.
2. **Given** a non-GET request, **Then** the service worker does not answer it.
3. **Given** a cross-origin request, **Then** the service worker does not answer it.

## Requirements

- **FR-001** A web app manifest at `/manifest.webmanifest`: `name` and `short_name` "Epiak",
  `start_url` and `scope` "/", `display` "standalone", `theme_color` the dark bar token `#0E0F10`,
  `background_color` the dark canvas token `#1A1C1E`, and icons 192 and 512 PNG plus a 512 maskable.
- **FR-002** The icons are drawn from the UI's mark (`web/app/public/favicon.svg`) by
  `web/app/scripts/icons.mjs`, which uses the Chromium of Playwright already in the UI's dependencies;
  no image dependency is added.
- **FR-003** `index.html` links the manifest and the touch icon, sets `theme-color` for light
  (`#2A2C2F`, the light bar token) and dark (`#0E0F10`) by media query, and sets
  `apple-mobile-web-app-capable`.
- **FR-004** A service worker, `/sw.js` at the root, caches only the app shell: `/`, `/index.html`,
  the favicon, the manifest, the icons and the hashed files under `/assets/`. It precaches them at
  install; a file that fails to come does not stop the install (the page itself must). The cache is
  named by the build (a hash of `index.html`, which names every asset, and of the other shell files),
  and activation deletes the caches of other builds.
- **FR-005** The page (navigations and `/index.html`) is network-first; the cached page is served
  only when the network fails or the answer is a server error (a proxy in front of Epiak that cannot
  reach it).
- **FR-006** Hashed assets are cache-first (they never change under their name).
- **FR-007** The service worker never answers `/api/`, `/prometheus/`, `/agent/`, `/install.sh`,
  `/metrics`, a request for `text/event-stream`, a non-GET request or a cross-origin request.
- **FR-008** The worker is registered only when the build is production (`import.meta.env.PROD`),
  the context is secure (`window.isSecureContext`) and the browser has service workers; after the
  page's load event; at scope `/`.
- **FR-009** The Go server serves `manifest.webmanifest` as `application/manifest+json`, and `sw.js`
  as JavaScript with `Cache-Control: no-cache`, both at the root. Its Content-Security-Policy adds
  `worker-src 'self'` and `manifest-src 'self'`.
- **FR-010** The guide (`docs/guide/ui.md` and its pt-BR twin) has an "Install on your phone"
  section.

## Non-goals

- Push notifications, background sync and offline data. Monitoring data is live or absent, never
  cached.
- A native application or an app store listing.
- Caching API responses, even for offline display of old data.

## Assumptions

- **A1** The theme colours are the design tokens of `docs/design/DESIGN.md` for the dark theme:
  the canvas `--bg` (`#1A1C1E`) is the background, the bar `--bar` (`#0E0F10`) the theme colour. The
  frame is dark in both themes, so the light `theme-color` is the light bar token (`#2A2C2F`).
- **A2** An `apple-touch-icon.png` (180 px, opaque) is added beyond the three icons asked for: iOS
  needs an opaque touch icon. It is the maskable icon at 180 px.
- **A3** The worker is not set to `skipWaiting`. A new build's worker waits until the old tabs close,
  so a page never runs next to assets of another build; the old cache is deleted when the new worker
  activates. The page itself is network-first, so a reload shows the new release at once.
- **A4** The shell includes every file under `assets/` (the fonts too), so the app opens offline with
  its typography. The fonts are small Latin subsets (ADR-0014: fonts ship with Epiak).
- **A5** The service worker is not registered in development or on plain HTTP, as the brief asked:
  an install needs HTTPS, so a LAN address without it gets no offline shell and no install prompt.
- **A6** `manifest.webmanifest` and `sw.js` are served with `Cache-Control: no-cache` only for the
  worker (revalidated each visit); the manifest keeps the default caching of the other root files.
- **A7** Offline, the screens keep their existing behaviour: the top bar says the connection is lost.
  No screen is changed for the installed app.

## Success Criteria

- **SC-001** `go test ./internal/webui/...` checks the manifest and worker types, the worker's
  headers and the CSP.
- **SC-002** `vitest` checks that registration is skipped in development and on a non-secure
  context, and happens in production on a secure context.
- **SC-003** The production build writes `dist/sw.js` with a filled build id and shell list, and no
  placeholder left.
- **SC-004** Manual, on a phone: the install offer and icon as in User Story 1 (the orchestrator).
