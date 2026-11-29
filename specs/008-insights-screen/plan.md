# Implementation Plan: Insights

**Branch**: `008-insights-screen` | **Date**: 2026-10-24 | **Spec**: [spec.md](spec.md)

**Input**: Feature specification from `/specs/008-insights-screen/spec.md`

## Summary

A screen that shows how incidents behaved over a period: counts and their change from the previous
period, response and recovery times with median and p90, the objects and label values that fail
most, and the noise Epiak's grouping kept away. On the server, one package computes a report from
the incident tables of spec 002 and one read-only route serves it; nothing new is stored. In the UI,
a route `/insights` with four tabs built from the existing components. Choices are in
[research.md](research.md).

## Technical Context

**Language/Version**: Go 1.27, `CGO_ENABLED=0` (ADR-0002); TypeScript strict (ADR-0009)

**Primary Dependencies**: none new. Server: the existing `internal/db`, `internal/inventory`,
`internal/settings`. UI: React, TanStack Query, uPlot and the existing `Chart`, `Segmented`,
`RangePicker`, `Time` components.

**Storage**: no change. Reads `incidents`, `incident_impacts`, `deliveries` (spec 002) and the
inventory; no migration ([data-model.md](data-model.md)).

**Testing**: `go test -race` with a hand-counted history (quickstart 1) and per-rule table tests;
API tests for parameters, permissions and the panel refusal; Vitest for formatting, CSV and URL
state; Playwright for the screen at desktop and phone width, plus axe.

**Target Platform**: as spec 004.

**Project Type**: the same Go module and the same `web/app` project.

**Performance Goals**: first figures under 2 s, a tab or label key change under 1 s, with five years
of history at 500 hosts (SC-002); measured in the ADR-0011 benchmark (R11).

**Constraints**: only the public API (Principle III); aggregates only in the response (FR-015); no
stored data (SC-005); first-load JavaScript budget of spec 004 unchanged (the route is lazy).

**Scale/Scope**: tens of thousands of incidents over five years; one request per screen view.

## Constitution Check

| Principle | Check | Result |
|---|---|---|
| I. Middle Way | One ready-made screen over data Epiak has; no query builder or custom dashboards | Pass |
| II. Lightweight, Measured | No new storage, dependency or background job; Insights added to the ADR-0011 browsing load (R11) | Pass |
| III. API-First | `GET /insights` is public and versioned; the UI uses only it ([rest-api.yaml](contracts/rest-api.yaml)) | Pass |
| IV. Compatible | Nothing replaced; figures are about Epiak's own incidents | Pass |
| V. Simple Outside | Default period and no setup; every figure says how it is measured; advanced reading (by label, per severity) one tab or click away | Pass |
| VI. Secure by Default | Read-only route under the existing authentication; refused to panel sessions; no secret involved | Pass |
| VII. One Problem, One Notification | An outage counts once (impacted objects only in noise avoided); the noise figures make the principle visible | Pass |
| VIII. Written Before Coded | Spec, clarification, this plan precede code | Pass |
| IX. Global | Every string and definition in both catalogs; the API returns numbers and keys only (R12) | Pass |

**Post-design re-check:** no violations.

## Project Structure

### Documentation (this feature)

```text
specs/008-insights-screen/
├── spec.md
├── plan.md
├── research.md
├── data-model.md
├── quickstart.md
├── contracts/
│   └── rest-api.yaml
├── checklists/
│   └── requirements.md
└── tasks.md
```

### Source Code (new and changed)

```text
internal/
├── insights/               # NEW Compute: load rows, count rules, figures, buckets, objects and labels
└── api/                    # + insights.go: GET /insights, parameters, panel refusal
web/app/src/
├── routes/
│   ├── Insights.tsx        # NEW the screen: period, search, label, tabs
│   ├── Insights.module.css # NEW
│   ├── insights-data.ts    # NEW URL state, formatting, CSV, change words
│   └── insights-data.test.ts
├── App.tsx                 # + lazy route /insights
├── components/Layout.tsx   # + navigation entry
└── locales/{en,pt-BR}.json # + insights.*
web/app/e2e/insights.spec.ts # NEW
bench/                      # + five years of synthetic incidents; Insights in the browsing load
docs/guide/                 # + insights section in ui.md (en, pt-BR)
```

**Structure Decision**: the computation lives in its own package, fed by the database and an
inventory snapshot, so it is tested without HTTP and reused later by the MCP analytics tools of the
backlog. The API handler stays thin, as `availability.go` is.

## Delivery order

1. `internal/insights`: row loading, counting rules (R2), noise (R3), buckets and zones (R4, R8),
   percentiles (R5), previous period (R6), objects and labels (R7, R9); the hand-count test.
2. `GET /insights` with validation, permissions and the panel refusal; API tests. **The figures are
   usable through the API.**
3. UI route, period and filter in the URL, Overview tab with noise avoided. **Stories 1 and 4.**
4. Reliability tab. **Story 2.**
5. By object and By label tabs, CSV. **Story 3.**
6. Search and label filter. **Story 5.**
7. Playwright (desktop, phone, axe), benchmark seeding and browsing load, guide in both languages.

## Complexity Tracking

No violations to justify.
