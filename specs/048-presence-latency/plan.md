# Plan: Presence History and Latency (spec 048)

## Approach

Web only. The data is already in the store: the ping check writes `epiak_check_up` (0 or 1) and
`epiak_check_latency_seconds` for every run (`internal/checks/checks.go`, `write`). The page reads
them through the same range query its charts use (`web/app/src/charts/query.ts`, `queryRange`).

- `web/app/src/charts/presence.ts` (pure): the PromQL of the three series for a host (strip, RTT,
  jitter); the hour window (168 clock hours ending at the current hour); the hour states and the
  return rule; the summary counts. Unit-tested without a DOM.
- `web/app/src/routes/HostPresence.tsx`: the section. Reads the strip with `useQuery` +
  `queryRange` (step 3600), draws the strip and the two `Chart`s (`web/app/src/charts/Chart.tsx`,
  unchanged) with `hostPlotHeight`.
- `web/app/src/routes/HostPresence.module.css`: the strip, tokens only (DESIGN.md §2 and §4).
- `web/app/src/routes/Host.tsx`: one `{view === "charts" && hasPing && <HostPresence .../>}` line
  above the package sections, and the `hasPing` flag from the checks already loaded there.
- Catalog keys in `web/app/src/locales/en.json` and `pt-BR.json` (appended, `presence.*`).
- Guide: the host page section in `docs/guide/` and `docs/guide/pt-BR/`.

No Go code, no migration, no API route, so no `rest-api.yaml`, no `configio`, no `screens.json`
change.

## Shared-file discipline

Another agent works on the charts' event markers and baseline band (`Chart.tsx`, the incident
band). This plan does not touch `Chart.tsx`, `Chart.module.css` or `query.ts`. `Host.tsx` gets
one import and one line, nothing reordered.

## Strip maths

- `end = floor(now / 3600) * 3600`; `start = end - 167 * 3600`; step 3600: 168 points.
- Query: `avg(avg_over_time(epiak_check_up{host="H",type="ping"}[$window]))`. `$window` becomes
  `3600s` by `windowFor(3600)`, so each hour's value is its own mean.
- hour state: no value → none; value >= 0.5 → online; else gone.
- return: online and the last known (non-none) earlier state is gone.

## Verification

- `presence.test.ts`: quoting of the host name; hour states at the 0.5 boundary; a gone run then a
  no-data gap then online is a return; online after online is not; the summary counts; 168 cells.
- `HostPresence` is covered by the build and by the orchestrator's e2e/production check; no new
  Playwright test is written here.
- Lab: `npm run lint`, `npx vitest run src/charts/presence.test.ts src/routes`, `npm run build`,
  `npm run check`. Go is not touched; `go build ./...` on the lab to confirm nothing else moved.
