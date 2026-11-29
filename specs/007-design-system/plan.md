# Implementation Plan: Design System

**Branch**: `007-design-system` | **Date**: 2026-10-17 | **Spec**: [spec.md](spec.md)

## Summary

Apply ADR-0014 and `docs/design/DESIGN.md` to the web UI of spec 004: new tokens, bundled fonts,
the L-shaped frame, a go-to list, an overview that puts alerts and numbers first, and an
Appearance section in Settings. The server does not change: every number comes from endpoints
that exist (ADR-0009, Principle III).

## Technical Context

- **UI**: React 19, TypeScript 6, CSS modules and custom properties (ADR-0009). No new runtime
  library; two font packages (Fontsource, OFL-1.1, ADR-0014).
- **Data**:
  - counters and alerts: `GET /api/v1/overview`, already shared by the frame and the overview;
  - timeline: `GET /api/v1/incidents?state=all&since=<24 h ago>`; openings, acknowledgements and
    resolutions are read from each incident's times, so no event endpoint is needed;
  - host numbers: three instant queries on `/prometheus/api/v1/query`, one per metric for every
    host (`by (host)`, `topk by (host) (1, …)` for the fullest filesystem), refreshed every minute;
  - CPU chart: one range query for the five busiest hosts, through the existing `Chart`.
- **Budget**: first load 250 KB of JavaScript (ADR-0009). The gauges and the chart load on demand
  (`Fleet`), so uPlot stays out of the first load.
- **Performance**: the benchmark's browsing users also run the three host-number queries once a
  minute each (`bench/run/browse.py`), checked against 500 ms p95 (SC-004).

## Constitution Check

| Principle | How this plan meets it |
|---|---|
| II. Light | No server change; fonts about 110 KB, cached; JavaScript first load 153 KB of 250 |
| III. API first | Only public endpoints; the timeline and the numbers use what any client can call |
| V. Simple outside | Alerts first, values with their limits, go-to instead of scrolling |
| VI. Secure | No request to another host; fonts bundled |
| IX. Global | Every new text in both catalogs; the lint rule keeps literals out of JSX |

## Decisions

- **Old token names stay as aliases** (`--surface`, `--fg`, …) mapped to the new ones, so every
  screen of spec 004 takes the new palette at once; new code uses the new names.
- **Limits drawn on the table** are the values the draft of spec 005 proposes (90% for CPU,
  memory and disk), until the packages bring real thresholds. They color values, they do not
  alert.
- **The table keeps its filter** (name and label, spec 004 FR) acting on the table only; the
  go-to list in the top bar never filters.
- **Panel mode** keeps its own layout, with the frame's cut on its top band, always solid.
- **Severity of a resolved incident is gray** everywhere (`SeverityBadge resolved`).

## Project Structure

```text
docs/decisions/0014-adopt-the-epiak-visual-language.md
docs/design/DESIGN.md
licenses/OFL-1.1.txt                      # the fonts' license, with their copyright notices
web/app/src/theme/{tokens.css,theme.ts}  # tokens; appearance per device
web/app/src/components/
  Layout.tsx, places.ts, Icon.tsx        # the L-shaped frame
  GoTo.tsx, goto-data.ts                 # Ctrl K
  Gauge.tsx, Segmented.tsx
web/app/src/routes/
  Overview.tsx, Timeline.tsx, Fleet.tsx  # counters, alerts, 24 h, gauges and chart, table
  host-metrics.ts, timeline-data.ts
  Incidents.tsx, MySettings.tsx, Panel.module.css
web/app/src/charts/Chart.tsx             # series colors, limit line, numbers summary
```
