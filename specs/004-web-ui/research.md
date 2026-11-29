# Research: Web UI

Decisions for spec 004. ADR-0009 fixes the stack (React, TypeScript, Vite, uPlot, TanStack Query,
React Router, Radix primitives, CSS modules, i18next); these entries decide what it leaves open.

## R1. Where the UI lives and how it is embedded

- **Decision**: the UI is a Vite project in `web/app/`. Its build writes `internal/webui/dist/`,
  which `internal/webui` embeds with `//go:embed`. The directory is in `.gitignore` except for a
  committed `dist/NOT-BUILT` marker; when `index.html` is missing, the package serves a small
  page in both languages saying the UI was not built (ADR-0009). `make ui` runs `npm ci` and the
  build; `make build` does not need Node.js.
- **Rationale**: one binary, and backend work without Node.js, as ADR-0009 requires. A marker file
  keeps `go:embed` valid without committing built files.
- **Alternatives considered**: a build tag for the embedded UI (two kinds of binary to test); a
  separate `web/dist` read from disk at run time (breaks the single binary).

## R2. Serving: routes, caching, headers

- **Decision**: `GET /assets/*` serves hashed files with `Cache-Control: public, max-age=31536000,
  immutable`. Every other `GET` outside `/api/`, `/agent/`, `/install` and `/metrics` returns
  `index.html` with `Cache-Control: no-store`, so client routes such as `/incidents/42` (the "Open
  in Epiak" link of spec 002) load the app. Headers on every UI response: the CSP of the current
  setup page plus `img-src 'self' data:`, `X-Content-Type-Options`, `Referrer-Policy: no-referrer`,
  `frame-ancestors 'none'`. No inline script: the language and the catalog are fetched, not
  templated in. The setup page of spec 001 (`web/setup`) is removed.
- **Rationale**: client routing needs the fallback; immutable assets make reloads on a phone cheap;
  the CSP keeps the protections the setup page already had.
- **Alternatives considered**: hash routing (`/#/incidents/42`), which would change the link format
  of spec 002 and read badly.

## R3. Session, CSRF and the return path

- **Decision**: the UI uses the session cookie and CSRF header of spec 001 unchanged: `POST
  /auth/login` returns the CSRF token, which the UI keeps in memory and sends as `X-Epiak-CSRF`; on
  a reload it reads it again from `GET /me`, which gains the `csrf_token` field for sessions. A 401
  sends the app to `/login?next=<path>`; `next` is accepted only as a path on the same origin
  starting with a single `/`. A `must_change_password` user is held on the password screen.
- **Rationale**: no new authentication mechanism; the open-redirect rule closes the one risk a
  return path adds.
- **Alternatives considered**: a CSRF cookie read by the page (double submit), which needs a
  readable cookie and adds nothing over the existing header.

## R4. Live updates: an event stream

- **Decision**: `GET /api/v1/events` is a Server-Sent Events stream (ADR-0009), authenticated like
  any GET (session, API token with `read`, or a panel). Event types:
  - `state`: `{key, state, since}` when an object's state changes;
  - `incident`: `{id, root, state, severity, impacted_count, acknowledged_by}` when an incident
    opens, changes or resolves;
  - `config`: `{kind}` when hosts, checks or targets change, so lists refetch;
  - `bye`: `{reason}` before the server closes the stream (session ended, panel revoked, shutdown).
  A comment line every 15 s keeps proxies from closing it. There is no replay: after a reconnect
  the client refetches what it shows, then applies events. The incident engine and the API publish
  into an in-process hub; each subscriber has a bounded buffer of 256 events, and a subscriber that
  falls behind is closed with `bye` (`slow`) and reconnects. At most 64 streams at once; more get 503
  and fall back to polling (FR-008).
- **Rationale**: SSE is one-way, works over HTTP/2 without the six-connection limit, and needs no
  library. Refetch-on-reconnect avoids a server-side event log.
- **Alternatives considered**: WebSocket (two-way, not needed, harder through proxies); an event log
  with `Last-Event-ID` replay (state to keep for little gain, since a refetch is cheap).

## R5. The overview's data at 500 hosts

- **Decision**: `GET /api/v1/overview` returns, in one response, the counts by state, the open
  incidents (as `GET /incidents?state=open`) and a compact row per host and standalone check: key,
  name, kind, state, since, labels, open incident id. About 3,000 rows at the standard profile, a
  few hundred KB uncompressed, sent gzip-compressed when the client accepts it. The UI filters and
  searches in the browser and renders only visible rows (windowing).
- **Rationale**: one request keeps the overview within the 300 ms limit of ADR-0011 and is also
  what a script or the MCP server of the backlog wants. Hosts, checks and incidents separately would
  be three requests and three round trips on a phone.
- **Alternatives considered**: paging and server-side filtering (more requests and state for a list
  this size); reusing `GET /hosts` and `GET /checks` (full objects, many times larger).

## R6. Host and check pages, and the host's series

- **Decision**: the host page reads `GET /hosts/{name}`, `GET /checks?host=`, `GET
  /hosts/{name}/agent`, `GET /incidents?object=` and the charts through `/api/v1/query_range`.
  Series of a scrape target attached to a host now carry a `host` label with the host's name, as an
  agent's series already do (spec 003), so one selector `{host="<name>"}` finds a host's metrics
  however they were collected. A `host` label sent by the exporter is kept as `exported_host`, as
  for `job` and `instance`; `host` becomes a reserved target label.
- **Rationale**: one selector for the UI, Grafana and scripts; without it the UI would have to
  build a `job=~` list from the targets.
- **Alternatives considered**: resolving targets in the UI (a query per page, fragile when targets
  change).

## R7. The fixed charts of a host (FR-021)

- **Decision**: six chart definitions, in `web/app/src/charts/host.ts`, each a PromQL expression
  over `{host="<name>"}` and a unit:
  CPU busy % (`1 - avg by (host) (rate(node_cpu_seconds_total{mode="idle"}[5m]))`), memory used
  (`node_memory_MemTotal_bytes - node_memory_MemAvailable_bytes`), filesystem use % per mountpoint
  (excluding `tmpfs`, `overlay`, `squashfs`), disk read and write bytes/s, network receive and
  transmit bytes/s (excluding `lo`), load 1/5/15. A chart whose query returns nothing is left out;
  if all are empty the page says how to get metrics (US3 scenario 6).
- **Rationale**: the Essential series of spec 003 and node_exporter scrapes have the same names,
  so one set fits both. Spec 005 replaces this file with the packages' charts.

## R8. Charts: drawing, step and resolution

- **Decision**: one `Chart` component wraps uPlot. The step of a range query is the period divided
  by the chart's pixel width, rounded up to a whole multiple of 60 s, so a query never returns more
  points than the chart can draw. The resolution comes from the extra field of ADR-0010 and is
  printed under the chart ("raw", "5 min", "1 h"…), with the approximation warning when the response
  carries it. Drag to zoom re-queries the zoomed range; double-click returns. Periods: 1 h, 6 h,
  24 h, 7 d, 30 d, 1 y, 5 y, and a custom range.
- **Rationale**: points bounded by pixels keep five years as cheap as one hour to draw (SC-007).

## R9. Pinned charts

- **Decision**: a `pinned_charts` table (data-model) and the routes `GET /me/charts`, `POST
  /me/charts`, `PATCH /me/charts/{id}`, `DELETE /me/charts/{id}` and `PUT /me/charts/order` (the
  full list of ids, in order). A pinned chart stores its title, its kind (`host` with the host and
  the chart id of R7, or `query` with a PromQL expression and a unit) and its period. At most 50 per
  user. Pinning from a host page pins the definition, not the data.
- **Rationale**: a definition stays valid as data grows; storing the kind keeps host charts in step
  when spec 005 changes their queries. `/me/...` keeps them strictly per user (ADR-0009).
- **Alternatives considered**: storing the chart in the browser (lost across devices, against
  US7 scenario 3).

## R10. User preferences

- **Decision**: `users` gains `utc` (boolean, default false). `PATCH /users/{id}` already lets a
  user change their own language; it now also takes `utc`. The theme override stays in the
  browser's `localStorage`, since it belongs to the device (a TV and a phone of the same user may
  differ).
- **Rationale**: the spec keeps language and the UTC switch per user (FR-026, FR-031); a dark room
  is a property of the device, not of the person.

## R11. Panel accesses

- **Decision**:
  - `POST /api/v1/panels {name}` (administrators) creates a panel access and returns, once, a link
    `https://<public address>/panel#<code>`, where `<code>` is 32 random bytes in base64url; only its
    hash is stored, with a 10-minute expiry.
  - The `/panel` route of the UI reads the code from the fragment (never sent to the server in the
    URL, so it is in no log), and `POST /api/v1/panels/claim {code}` exchanges it once for a panel
    session: an `HttpOnly`, `Secure`, `SameSite=Strict` cookie `epiak_panel` with its own random
    token, stored hashed. The claim marks the code used in the same transaction.
  - A panel session is a principal of kind `panel`, with no user and no CSRF token, allowed only
    `GET /overview`, `GET /incidents/{id}` of incidents on the overview, `GET /events` and `GET
    /me` (which says it is a panel). Any other route returns 403; the middleware checks it before
    the permission check.
  - It does not expire. `last_seen_at` is written at most once a minute. `DELETE /panels/{id}`
    revokes it: the token stops working at once, and open event streams of that panel get `bye`
    (`revoked`) and are closed. The UI shows "access revoked" on `bye` or a 401.
  - `GET /panels` lists them. Audit: `panel.create`, `panel.claim`, `panel.revoke`.
- **Rationale**: the fragment keeps the one-time code out of server and proxy logs; a separate
  cookie and principal kind make "read the overview only" a rule of the server, not of the UI
  (FR-019).
- **Alternatives considered**: a read-scoped API token typed into the TV (long secret, typed on a
  remote control, and full read access); a never-expiring user session (a person's session sitting on
  a wall, with that person's rights).

## R12. Languages in the UI

- **Decision**: catalogs in `web/app/src/locales/en.json` and `pt-BR.json`, loaded by i18next; the
  first-load chunk holds only the active language. API errors keep using the server catalog
  (`Accept-Language` is the user's language). `make ui-check` fails when the two catalogs have
  different keys, or when a `.tsx` file has visible text outside `t()` (an ESLint rule on JSX text).
  Translations go through a language model in small blocks, at most two at a time (constitution).
- **Rationale**: Principle IX and the CI check of ADR-0009.

## R13. Size budget and licenses of the UI

- **Decision**: `web/app/scripts/budget.mjs` reads Vite's manifest, sums the gzip size of the
  JavaScript the entry loads before any dynamic import, and fails above 250 KB (ADR-0009). Every
  route but the overview and login is a lazy chunk. `web/app/scripts/licenses.mjs` lists the
  licenses of the production dependencies from `package-lock.json` and fails on one outside the
  allow list of ADR-0006 and ADR-0012. Both run in `make ui-check` and CI.
- **Rationale**: the two CI gates ADR-0009 and ADR-0006 require for the frontend.

## R14. Tests

- **Decision**:
  - unit and component tests with Vitest and Testing Library (chart step, filters, the `next` rule,
    catalog parity);
  - Go tests for the new routes (events hub, overview, pinned charts, panels, the panel's route
    allow list, the `host` label on scraped series);
  - browser tests with Playwright against a real server binary with the UI, seeded through the
    API: the incident flow on a phone viewport (390×844) and by keyboard, the panel claim and
    revocation, a five-year chart, and axe on every screen (no serious violation).
  Playwright runs in CI. Built and tested locally only on the lab CT, as every other gate.
- **Rationale**: the confirmations of ADR-0009 and the success criteria SC-001, SC-006 and SC-007.

## R15. Benchmark: three users browsing

- **Decision**: `bench/run/run.sh` gains a browsing load during collection: three loops, each
  every 10 s requesting `GET /overview`, the host page of a random host (its API calls and six
  range queries over 24 h), and once a minute the availability report and a 30-day host page. It
  reports the p95 of the overview, of the 24 h host page and of the 30-day host page against 300 ms,
  500 ms and 2 s (ADR-0011), and keeps three event streams open.
- **Rationale**: ADR-0011 sets these limits but nothing measured them until the screens existed.
- **Note**: the load generators run on the same machine as the server. On the lab machine that
  costs nothing that matters; on the Raspberry Pi they compete with the server for its 4 slow cores
  and 905 MB, so the standard profile there measures headroom, not the profile (whose machine has 2
  vCPUs and 2 GB to itself). Data directories go on disk (`WORK=/var/tmp/...`): `/tmp` is a RAM
  disk on the Pi.

## R16. Lab and toolchain

- **Decision**: Node.js 22 LTS on the lab CT for `make ui`, Playwright's Chromium for the browser
  tests. CI uses the same Node version (`.nvmrc`). The UI is checked on a real phone by the
  maintainer as part of the quickstart, from the lab, through the "Open in Epiak" link of a real
  Telegram message.
- **Rationale**: code is built and tested only on the lab machines; the phone is the target of
  the incident flow and cannot be fully simulated.
