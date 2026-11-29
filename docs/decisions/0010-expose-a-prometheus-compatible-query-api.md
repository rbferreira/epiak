---
status: accepted
date: 2026-10-14
decision-makers: maintainer
---

# Expose a Prometheus-compatible query API

## Context and Problem Statement

Epiak's metrics live in the Prometheus block format (ADR-0004). Something has to read them back:

- Epiak's own UI, for every chart (ADR-0009);
- external tools, above all Grafana, for users who need dashboards Epiak does not build;
- scripts and, later, a native MCP server (backlog).

Principle III requires one public API for all of them. Principle IV prefers an existing standard
over a new one. The Prometheus HTTP API and its query language, PromQL, are that standard: Grafana
and most of the ecosystem speak them.

One difficulty is specific to Epiak: old data exists only as rollups (`min`, `max`, `sum`, `count`,
`increase`, `last`; ADR-0003). A PromQL function asked over years of data must give the right
answer from those rollups, not a wrong one or none.

## Decision Drivers

* Grafana connects to Epiak with its standard Prometheus data source and no plugin.
* Correct answers over rollups: a peak five years ago is still the peak.
* No language for normal use of the UI (Principle V).
* A query cannot exhaust the server's resources.

## Considered Options

* The Prometheus HTTP API and PromQL
* An Epiak-specific JSON query API
* SQL over the time series

## Decision Outcome

Chosen option: **the Prometheus HTTP API, with PromQL**, for reading metrics.

### Endpoints

Supported, with the same paths, parameters and response format as Prometheus:

| Endpoint | Use |
|---|---|
| `/api/v1/query` | instant query |
| `/api/v1/query_range` | range query, used by every chart |
| `/api/v1/series` | series matching a selector |
| `/api/v1/labels`, `/api/v1/label/<name>/values` | label names and values, for autocompletion |
| `/api/v1/metadata` | metric type and help text |
| `/api/v1/status/buildinfo` | version, used by Grafana to detect features |

Not supported: rules, alerts and targets endpoints (Epiak has its own incidents and objects),
remote read, remote write, and the admin endpoints.

The rest of the public API (hosts, checks, incidents, configuration, backup) is a JSON REST API
described by an OpenAPI document. Its resources are designed in the specs, not here.

### Engine

- Queries run on the PromQL engine of `github.com/prometheus/prometheus/promql`.
- The isolation rule of ADR-0004 is extended: `internal/store` and `internal/query` are the only
  packages allowed to import `github.com/prometheus/prometheus/...`. CI enforces it.

### Queries over rollups

The storage layer receives, with each read, the PromQL function and the range being evaluated, and
chooses which rollup value to return. This is the approach of the Thanos project, which uses the
same block format.

| PromQL function | Rollup value used |
|---|---|
| `max_over_time` | `max` |
| `min_over_time` | `min` |
| `sum_over_time` | `sum` |
| `count_over_time` | `count` |
| `avg_over_time`, and plain reads of a gauge | `sum / count` |
| `rate`, `increase`, and plain reads of a counter | `increase`, and `last` |

- For each part of the time range, a query uses the finest resolution available there (ADR-0003).
  For a range query, it may use a coarser level when the step is at least five times that level's
  resolution, since finer detail could not be drawn anyway.
- Functions that need individual raw samples (`irate`, `resets`, `changes`, `quantile_over_time`)
  are exact over raw data and approximate over rollups. The response says so with a warning.
- The response carries, besides the standard fields, the resolutions used. The UI shows them on the
  chart (ADR-0003). Standard clients, Grafana included, ignore the extra field.

### Access

- Every request is authenticated. There is no anonymous read.
- Scripts and Grafana use **API tokens**, sent as `Authorization: Bearer <token>`. A token belongs to
  a user, has a scope (`read` or `read-write`) and an optional expiry. Epiak stores only its hash
  and shows it once, at creation.
- The UI uses its session cookie (ADR-0009).

### Limits

| Limit | Default |
|---|---|
| Query timeout | 30 s |
| Samples loaded per query | 10 million |
| Concurrent queries | 4; more wait in a queue |

All three are configurable. A query over a limit fails with a clear error, never by slowing the
server down for everyone.

### The "Explore" page

The UI has an **Explore** page, under an advanced menu. A user can type PromQL, with autocompletion
of metric and label names, see the chart, and pin it to "My charts" (ADR-0009). No other screen
shows or requires PromQL: thresholds are chosen from lists (ADR-0005).

### Non-goals and backlog

- **Receiving data by remote write** from an existing Prometheus: opt-in, with a visible series
  count and a cap.
- **Alert rules written in PromQL**, alongside the package thresholds.
- Remote read, and the Prometheus rules, alerts and admin endpoints.

### Consequences

* Good, because Grafana, scripts and the ecosystem's tools work with Epiak as if it were Prometheus,
  with no plugin.
* Good, because the UI and every external tool use the same queries, so what the UI shows can be
  reproduced outside it.
* Good, because peaks and totals stay correct over rollups, at any age.
* Good, because normal use never requires PromQL, while users who know it have the Explore page.
* Bad, because `promql` adds to the Prometheus dependency weight of ADR-0004, and to its API churn.
* Bad, because functions that need raw samples are only approximate over rollups. The warning makes
  this visible instead of hiding it.
* Bad, because PromQL lets a user write an expensive query. The limits contain this.

### Confirmation

- CI fails if any package outside `internal/store` and `internal/query` imports
  `github.com/prometheus/prometheus`.
- Grafana's Prometheus data source, pointed at Epiak with an API token, passes "Save & test" and
  renders a dashboard of host metrics.
- Over raw data, a set of PromQL queries returns the same results on Epiak as on Prometheus over the
  same samples.
- Over rollups, `max_over_time`, `min_over_time`, `sum_over_time`, `count_over_time`,
  `avg_over_time` and `increase` return the same values as over the raw data they came from.
- An approximate function over rollups returns a warning.
- Requests without a token, with an expired token, or writing with a `read` token are refused.
- A query over the sample limit fails with an error, and a query past the timeout is cancelled,
  while other queries keep running.

## Pros and Cons of the Options

### Prometheus HTTP API and PromQL

* Good, because it is the standard that Grafana and the ecosystem already speak.
* Good, because its engine is proven, and comes from the same project as the storage.
* Bad, because PromQL is hard for beginners. It is kept out of normal use of the UI.

### Epiak-specific JSON query API

* Good, because it could be designed around rollups and be simpler to learn.
* Bad, because Grafana and every other tool would need a plugin, against Principle IV.

### SQL over the time series

* Good, because many people know SQL.
* Bad, because the storage is not relational, and SQL over time series needs an engine Epiak does
  not have and would have to write or embed.

## More Information

- Decided in the design interview on 2026-10-14: an Explore page with PromQL in the UI; PromQL alert
  rules and remote-write ingestion on the backlog.
- Thanos is an open-source project that extends Prometheus with long-term storage and downsampling,
  on the same block format. Epiak takes from it the way of answering PromQL over rollups. It does
  not use Thanos.
- Related: ADR-0003 (rollups, resolution), ADR-0004 (storage, isolation rule), ADR-0005 (thresholds),
  ADR-0009 (UI, pinned charts).
