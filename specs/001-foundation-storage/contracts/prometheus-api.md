# Contract: Prometheus-compatible query API

Base path: `/prometheus`. A Grafana Prometheus data source uses `https://<host>/prometheus` as its
URL and an API token as a custom `Authorization: Bearer epk_...` header (ADR-0010).

## Endpoints

Same methods, parameters and JSON envelope as the Prometheus HTTP API v1
(`{"status": "success"|"error", "data": ..., "errorType", "error", "warnings", "infos"}`):

| Method | Path | Parameters |
|---|---|---|
| GET, POST | `/api/v1/query` | `query`, `time`, `timeout`, `limit` |
| GET, POST | `/api/v1/query_range` | `query`, `start`, `end`, `step`, `timeout`, `limit` |
| GET, POST | `/api/v1/series` | `match[]`, `start`, `end`, `limit` |
| GET, POST | `/api/v1/labels` | `match[]`, `start`, `end`, `limit` |
| GET | `/api/v1/label/<name>/values` | `match[]`, `start`, `end`, `limit` |
| GET | `/api/v1/metadata` | `metric`, `limit` |
| GET | `/api/v1/status/buildinfo` | none |

Every other path under `/prometheus/api/v1/` answers 404 with `errorType: "not_supported"`.

## Epiak extension

Query responses add one top-level field, ignored by standard clients:

```json
"epiak": {
  "resolutions": [
    { "start": "2024-01-01T00:00:00Z", "end": "2026-09-29T00:00:00Z", "resolution": "1h" },
    { "start": "2026-09-29T00:00:00Z", "end": "2026-10-14T00:00:00Z", "resolution": "raw" }
  ]
}
```

When a function that needs raw samples (`irate`, `resets`, `changes`, `quantile_over_time`) ran
over rollups, `warnings` contains `"approximate over rolled-up data: <function>"`.

## Errors and limits

| Situation | HTTP | `errorType` |
|---|---|---|
| Missing, invalid or expired credentials | 401 | `unauthorized` |
| Bad PromQL | 400 | `bad_data` |
| Over `query_timeout_s` | 503 | `timeout` |
| Over `query_max_samples` | 422 | `execution` |
| Queue full for longer than the timeout | 503 | `unavailable` |

A list answer (`series`, `labels`, `label/<name>/values`) with no `limit`, or `limit=0`, holds at most
10,000 items (spec 033). A longer one is cut and its `warnings` says `results truncated due to limit <n>`.

## Compatibility checks

- Over raw data, the results of a fixed query set equal those of Prometheus `v3` over the same
  samples (values, timestamps, labels, envelope).
- Grafana's "Save & test" passes, and Grafana's metric browser lists metrics and labels.
