# Quickstart: validating spec 001

End-to-end checks that prove the feature works. They run on the lab machine (a Linux VM or
container), never on a workstation, and use only reserved example names and addresses. Contracts:
[rest-api.yaml](contracts/rest-api.yaml), [prometheus-api.md](contracts/prometheus-api.md). Data
layout: [data-model.md](data-model.md).

## Prerequisites

- Linux amd64 or arm64; the `epiak` binary built with `make build` (static, no CGO).
- `curl`, `jq`, `age` (to check that backups open without Epiak).
- A Prometheus-format exporter to collect from, for example a node_exporter on the same machine at
  `http://127.0.0.1:9100/metrics`.
- For the Grafana check: a Grafana instance that can reach Epiak.

## 1. First start is secure (Story 1)

```sh
./epiak --data-dir /tmp/epiak-qs
```

Expected:

- The log shows the listen address, `tls=self-signed` and the certificate's SHA-256 fingerprint.
- `curl -k https://127.0.0.1:8443/api/v1/targets` → 401.
- Logging in as `admin` / `admin` succeeds, and `GET /api/v1/targets` with that session → 403,
  code `password_change_required`.
- `POST /api/v1/auth/password` with a new 12+ character password → 200, with
  `backup_password_once` present; repeating the call later never returns it again.
- `GET /api/v1/targets` → 200.

Unattended variant: `EPIAK_ADMIN_PASSWORD=<12+ chars> ./epiak --data-dir /tmp/epiak-qs2`. Logging in
as `admin` / `admin` fails; the given password works with no forced change.

## 2. Collect and query (Story 2)

```sh
# create a read-write token, then:
curl -k -H "Authorization: Bearer $TOKEN" -X POST https://127.0.0.1:8443/api/v1/targets \
  -d '{"name":"node-local","url":"http://127.0.0.1:9100/metrics","interval_s":15,
       "filter":{"mode":"drop","patterns":["node_systemd_*"]}}'
```

After 30 s:

- `GET /api/v1/targets/node-local` → `health: up`, `series_kept` < `series_offered`.
- `GET /prometheus/api/v1/query?query=node_load1` → one series with a recent timestamp.
- `GET /prometheus/api/v1/query?query=count({__name__=~"node_systemd_.*"})` → empty result.
- Stop the exporter: within one interval the target shows `health: down` and `last_error`; start it
  again and collection resumes.
- In Grafana, add a Prometheus data source with URL `https://<epiak>/prometheus` and the header
  `Authorization: Bearer <read token>`: "Save & test" passes and a `node_load1` panel draws.

## 3. Years of history (Story 3)

Long-range behavior is validated by the automated suite with a fake clock, not by waiting:

```sh
make test-storage     # rollup property tests, deletion rule, crash tests (ADR-0003, ADR-0004)
make bench-small      # ADR-0011 small profile, includes a five-year disk projection
```

Expected: all property tests pass; the bench report shows every ADR-0011 limit met; a query over a
range older than `raw_retention_days` returns `epiak.resolutions` with a rollup resolution.

## 4. Backup, restore, migration (Story 4)

- `GET /api/v1/backups` after the first automatic run (or `make test-backup` with a fake clock) →
  one `automatic` job `done`.
- Start a manual backup with `parts: [config, history, metrics]` and a password; poll until
  `done`; download it.
- `age -d backup.epiak-backup | tar -t` with the same password lists `manifest.json`, `epiak.db`,
  `secret.key`, `tsdb/`, `rollups/`.
- Start a second, empty instance; log in as `admin` / `admin`; `POST /api/v1/restore` with the file
  and password → 202, the instance restarts; log in with the restored account; targets, settings,
  audit entries and `node_load1` history match the first instance.
- The same restore with a wrong password, a truncated file, or a manifest from a newer version →
  400, and nothing changed.

## 5. Configuration as a file (Story 5)

- `GET /api/v1/config/export > cfg.yaml`: contains `node-local`, no users, no audit entries, and
  secrets only as `{secret: ...}` placeholders.
- `POST /api/v1/config/import/preview` with `cfg.yaml` unchanged → empty `added`, `changed`,
  `removed`.
- Change `interval_s` of `node-local` in the file, preview → exactly that change; apply with the
  returned `diff_hash` → the target's interval changed, an audit entry exists.

## 6. Quality gates

```sh
make lint test vuln licenses size   # the same gates CI runs on every pull request
```
