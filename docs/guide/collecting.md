# Collecting metrics and using Grafana

Epiak collects from any exporter that speaks the Prometheus format (text or OpenMetrics), such as
node_exporter. Every operation below is a REST call; an API token for scripts comes from
`POST /api/v1/tokens` and is shown once.

## Adding a target

```sh
curl -X POST https://epiak.example.com:8443/api/v1/targets -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' -d '{
    "name": "web-01",
    "url": "http://192.0.2.10:9100/metrics",
    "interval_s": 60,
    "labels": {"site": "lab"},
    "filter": {"mode": "drop", "patterns": ["node_systemd_*", "node_network_*_drop_total"]}
  }'
```

- `name` identifies the target and cannot change; every series gets `job="<name>"` and
  `instance="<host:port>"`.
- `filter` keeps or drops series by metric name before they are stored; `*` matches anything. A
  default node_exporter produces about ten times the series the essentials need, and the systemd
  collector alone can produce more than everything else.
- `series_limit` caps the series one target may add (10,000 by default); the excess is refused and
  the target's status says so.
- Exporters behind authentication take `"auth": {"kind": "basic", "username": "…", "secret": "…"}`
  or `"auth": {"kind": "bearer", "secret": "…"}`. Secrets are stored encrypted and never returned.

`GET /api/v1/targets` shows each target's health, last collection, series offered and kept, and the
last error. Epiak also collects its own metrics as the built-in target `epiak`.

## Querying

Epiak answers the Prometheus HTTP API under `/prometheus`, with PromQL:

```sh
curl -H "Authorization: Bearer $TOKEN" \
  'https://epiak.example.com:8443/prometheus/api/v1/query?query=up'
```

Queries are bounded by a timeout, a sample limit and a number of concurrent queries (`GET` and
`PATCH /api/v1/settings`); a query over a limit fails with a clear error and does not slow the
others down.

A list answer (`/series`, `/labels` and `/label/<name>/values`) holds at most 10,000 items when the
request sets no `limit`, or `limit=0`. A longer answer is cut to that and carries a `warnings` entry
saying so. A positive `limit` is honoured as given.

Responses add an `epiak.resolutions` field saying which data answered each part of the range: raw
samples, or a rollup level such as `5m` or `1d`.

## Grafana

Add a **Prometheus** data source:

- URL: `https://epiak.example.com:8443/prometheus`
- HTTP header `Authorization` with value `Bearer <read token>`
- with a self-signed certificate, "Skip TLS verify", or add Epiak's certificate as a CA

"Save & test", the metric browser and dashboards work with no plugin.

## Receiving from another Prometheus (remote write)

An existing Prometheus can send its data to Epiak with remote write. It is **off by default**: switch
it on in Settings > Server > Remote write. While it is off, `POST /api/v1/write` answers 404.

1. Create an API token with scope **read and write**, owned by an operator or administrator
   (Settings > Tokens). Its name becomes the *source* of the data. Epiak has no write-only scope
   yet, so use a token of its own for this and nothing else.
2. In the Prometheus configuration:

   ```yaml
   remote_write:
     - url: https://epiak.example.com:8443/api/v1/write
       authorization:
         credentials: <token>
   ```

What Epiak does with it:

- Every series gets the label `remote_source="<token name>"`, so it never collides with Epiak's own
  series. A `host` or `node` label the sender had is kept as `exported_host` / `exported_node`, so
  it is never read as one of Epiak's hosts. `job` and `instance` are kept as sent.
- Each source may keep at most **10,000 active series** (a series is active for ten minutes after
  its last sample); change it in the same section. Samples of new series past the cap are refused
  and counted, the series already there keep being stored, and the answer is `400
  remote_write_capped`, which Prometheus logs and does not retry.
- Settings > Server shows, per source, the active series against the cap, samples per second,
  samples stored and refused, and the time of the last write (counted since Epiak started).
- Only float samples are stored. Native histograms (counted), exemplars and metadata are ignored;
  remote-write 2.0 is answered 415. Samples older than the storage accepts or more than ten
  minutes ahead are dropped.
