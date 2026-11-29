# Research: Foundation and Storage

Decisions taken while planning spec 001. Structural decisions live in the ADRs; this file records
the implementation choices under them. Library facts were checked against the pinned versions on
2026-10-14.

## R1. Toolchain and pinned versions

- **Decision**: Go 1.27 (`go 1.27` in `go.mod`). Prometheus module `v0.315.0`, node_exporter is not
  used in this spec. `modernc.org/sqlite v1.60.1`, `filippo.io/age v1.3.2`, `go.yaml.in/yaml/v3
  v3.0.5`, `golang.org/x/crypto v0.58.0`, `pgregory.net/rapid v1.3.0` (tests only).
- **Rationale**: latest stable at planning time; Prometheus `v0.315.0` was already measured in the
  storage prototype (ADR-0004).
- **Alternatives**: none worth recording; versions move with ordinary upgrade PRs.

## R2. HTTP layer

- **Decision**: standard library `net/http` with the method-and-pattern `ServeMux`. No web
  framework.
- **Rationale**: the routing needs are small, and the standard mux has supported methods and path
  parameters since Go 1.22.
- **Alternatives**: chi, echo, gin: each adds a dependency for no capability this spec needs.

## R3. Prometheus-compatible API

- **Decision**: Epiak's own handlers for the six endpoints of ADR-0010, mounted under
  `/prometheus/api/v1/...`. Grafana's data source URL is `https://<host>/prometheus`. Queries run on
  `promql.NewEngine` with `MaxSamples` and `Timeout` from configuration, and a semaphore for
  concurrency.
- **Rationale**: Prometheus' own `web/api/v1` package pulls in rules, scraping, notifier and
  discovery. The six handlers and the response envelope are a few hundred lines, checked by
  compatibility tests. The `/prometheus` prefix keeps Epiak's REST API free to use `/api/v1`.
- **Alternatives**: importing `web/api/v1` (rejected: dependency weight, endpoints Epiak must not
  expose); serving at the root (rejected: path collision with the REST API).

## R4. Rollup-aware reads

- **Decision**: `internal/query` gives the engine a `storage.Queryable` whose `Select` reads
  `SelectHints.Func`, `Range` and `Step` (all present in `v0.315.0`) and, per time range, returns:
  raw samples from the raw TSDB, or the rollup series of the right level with the `__epiak_stat__`
  value that the function needs (table in ADR-0010). The resolutions used are collected per query
  and returned in an extra `epiak.resolutions` field of the response.
- **Rationale**: this is the Thanos downsampling approach on the same block format; it keeps the
  PromQL engine unmodified.
- **Alternatives**: rewriting PromQL queries before evaluation (rejected: brittle, breaks nested
  expressions).

## R5. Collection

- **Decision**: Epiak's own scrape loop per target, parsing with
  `github.com/prometheus/prometheus/model/textparse` (Prometheus text, OpenMetrics and protobuf
  formats). It writes staleness markers when a series disappears, applies the keep or drop list
  before appending, and enforces the per-target series limit. Targets accept HTTP or HTTPS, basic or
  bearer authentication, a custom CA, or explicit `insecure_skip_verify`.
- **Rationale**: `prometheus/scrape` depends on service discovery and the whole configuration
  package (the 485-package problem of ADR-0004). The scrape loop itself is small; parsing, the hard
  part, is reused.
- **Alternatives**: `prometheus/scrape` (rejected, weight); `prometheus/common/expfmt` (rejected:
  slower, no native OpenMetrics parsing into the TSDB appender types).

## R6. Raw TSDB settings

- **Decision**: `tsdb.Open` with block ranges 2 h, 6 h and 24 h (`MaxBlockDuration` 24 h, aligned
  to UTC days), `OutOfOrderTimeWindow` 30 min, `BlocksToDelete` set to Epiak's deletion rule
  (ADR-0004), write-ahead log on, `RetentionDuration` 0 (Epiak's rule decides).
- **Rationale**: daily raw blocks match the rollup windows; a 30-minute out-of-order window
  absorbs small clock corrections without notable memory cost.
- **Alternatives**: default exponential ranges (rejected: blocks of up to 10% of retention would
  straddle days and delay deletion).

## R7. Rollup archive

- **Decision**: rollup blocks are written with `tsdb.NewBlockWriter`, which writes to a temporary
  directory and renames on flush, so a block appears whole or not at all. Each block directory gets
  a sidecar `epiak.json` with `{level, window_start, window_end, source}`. Window sizes: 1 day for
  levels 0–2, 7 days for levels 3–5, 28 days for levels 6–8, so each window size divides the next
  and windows nest (28 rather than 30 days, found by the ladder test). Blocks are opened with
  `tsdb.OpenBlock` and kept open while the server runs.
- **Rationale**: the library rewrites `meta.json` only in its own compactor, which never touches the
  archive, but a sidecar avoids depending on that. The window sizes keep the archive at about
  160 blocks for the defaults.
- **Alternatives**: one TSDB per level (rejected in ADR-0004 review).

## R8. Configuration database

- **Decision**: `modernc.org/sqlite` through `database/sql`, `journal_mode=WAL`,
  `synchronous=FULL`, `foreign_keys=ON`, `busy_timeout=5000`. One write connection, a read pool of
  4. Migrations are numbered `.sql` files under `internal/db/migrations`, embedded, applied in one
  transaction each, with the version in `schema_version`. Optimistic concurrency: every editable row
  has a `version` integer; updates use `If-Match` and fail with 409 on mismatch.
- **Rationale**: ADR-0007; the `version` column implements the "two administrators" edge case.
- **Alternatives**: a migration library (rejected: an ordered list of files and one table is
  smaller than the dependency).

## R9. Secrets at rest

- **Decision**: a 32-byte key in `<data>/secret.key` (mode 0600, created at first start). Secret
  columns are sealed with XChaCha20-Poly1305 (`golang.org/x/crypto/chacha20poly1305`), with the
  row id as associated data. Backups include the key inside the encrypted archive, so a restore on a
  new machine can open the secrets.
- **Rationale**: Principle VI requires encryption at rest; a separate key file means a copied
  database alone does not reveal secrets.
- **Alternatives**: deriving the key from the admin password (rejected: automatic tasks need
  secrets without anyone logged in).

## R10. Authentication

- **Decision**:
  - Passwords: Argon2id with `m=19 MiB, t=2, p=1` (OWASP minimum), which fits the 512 MB profile.
  - Sessions: random 256-bit id in a cookie (`HttpOnly`, `Secure`, `SameSite=Strict`), stored
    hashed (SHA-256) with idle and absolute expiry (12 h, 7 d).
  - CSRF: every state-changing request with a session cookie must carry the `X-Epiak-CSRF` header
    matching a per-session token; token-authenticated requests are exempt.
  - API tokens: `epk_` prefix plus 256 random bits, stored as SHA-256, scope `read` or
    `read-write`, optional expiry, last-used time.
  - Login throttling: exponential delay per account and per source address after 5 failures,
    capped at 15 minutes, every failure audited.
  - First start: `admin` / `admin` with a `must_change_password` flag that limits the session to the
    password-change endpoint, unless `--admin-password` or `EPIAK_ADMIN_PASSWORD` is given.
- **Rationale**: Principle VI and spec FR-002 to FR-009.
- **Alternatives**: bcrypt (rejected: 72-byte limit, Argon2id is the current recommendation).

## R11. TLS

- **Decision**: at first start, generate an ECDSA P-256 self-signed certificate (valid 825 days,
  SANs: hostname, `localhost`, the machine's addresses) into `<data>/tls/`, and log its SHA-256
  fingerprint and its public-key pin. An administrator uploads a certificate and key through the
  API, or replaces the files; `tls.Config.GetCertificate` serves the current pair and reloads on
  change, keeping the last valid one when a new one is invalid. `--insecure-http` disables TLS and
  logs a warning at every start.
- **Rationale**: clarification of 2026-10-14; the public-key pin is what the agent install command
  (ADR-0008) will use.
- **Alternatives**: ACME/Let's Encrypt (rejected for v1: needs a public name, out of scope for most
  homelabs; backlog candidate).

## R12. Backup format

- **Decision**: a `.tar` stream encrypted with `age` in passphrase (scrypt) mode, file extension
  `.epiak-backup`. Inside: `manifest.json` (Epiak version, schema version, parts, SHA-256 per
  file), `epiak.db` (produced with `VACUUM INTO`), `secret.key`, and, when selected, `tsdb/` (a
  `DB.Snapshot` of the raw TSDB including the head) and `rollups/`. Manual backups run as a
  background job with progress; the file lands in the backup directory and can be downloaded.
  Restore verifies the passphrase and every checksum into a staging directory before swapping it in
  and restarting.
- **Rationale**: ADR-0007; `age` files open with the standard `age` tool.
- **Alternatives**: zip with AES (rejected: no standard tool interoperability guarantee for AES
  zip variants).

## R13. Export format

- **Decision**: YAML via `go.yaml.in/yaml/v3`, top-level `apiVersion: epiak/v1`, `kind:
  Configuration`, objects keyed by name. In this spec the exported kinds are collection targets and
  settings (retention, backup schedule, query limits); later specs add theirs. Secrets are written
  as `{secret: <name>}` placeholders. Import computes a diff (added, changed, removed) returned to
  the caller, and applies it in one transaction only on a second confirmed call carrying the diff's
  hash.
- **Rationale**: ADR-0007, FR-028 to FR-030; the hash stops a stale preview from being applied.
- **Alternatives**: JSON (rejected: worse for hand editing and diffs in git).

## R14. Internationalization

- **Decision**: API errors carry a stable `code`, an English `message` and `params`. The server
  translates `message` using the user's language or `Accept-Language`, from embedded catalogs
  `locales/en.json` and `locales/pt-BR.json`. A test fails when the catalogs' keys differ or a code
  has no entry. Translation of the pt-BR catalog is delegated to a coding model in small blocks.
- **Rationale**: Principle IX; scripts can rely on `code`, people read `message`.

## R15. Observability of Epiak itself

- **Decision**: `log/slog` JSON logs with a redaction handler for known secret attributes; Epiak's
  own metrics via `prometheus/client_golang` on an internal registry, collected as a built-in target
  with the `job="epiak"` label.
- **Rationale**: spec assumption; the same storage and query path then shows Epiak's health.

## R16. Quality gates (CI)

- **Decision**: GitHub Actions on every pull request:
  - `gofmt`, `go vet`, `staticcheck`, `golangci-lint` with `depguard` rules (ADR-0004, 0007, 0010
    import boundaries);
  - `go test -race ./...`;
  - `govulncheck` (also weekly);
  - `go-licenses` against an allow list (Apache-2.0, MIT, BSD-2/3-Clause, ISC, MPL-2.0 for test-only
    modules);
  - SPDX header check;
  - binary size check (40 MB, ADR-0004);
  - static build for linux/amd64 and linux/arm64 with `CGO_ENABLED=0`.
  The resource benchmark (ADR-0011) runs on release tags and manually.
- **Rationale**: ADRs 0002, 0004, 0006, 0010, 0011.

## R17. Benchmark harness

- **Decision**: `bench/` holds a load generator that serves synthetic exporters reproducing the
  series counts and value shapes of the Essential set (about 217 series per host), and a runner
  that starts Epiak in a container limited to each profile, drives collection, queries and a
  backup, and reports RSS, CPU, disk projection and query latencies against ADR-0011. No data from
  the maintainer's environment is used; the generator's parameters are synthetic.
- **Rationale**: ADR-0011; the repository must not contain private data.

## R18. Fake clock

- **Decision**: an `internal/clock` interface (`Now`, `After`, `NewTicker`) used by rollups,
  retention, sessions, throttling and backups; tests use a manual clock. Raw TSDB timestamps come
  from the scrape time, which tests also control.
- **Rationale**: ADR-0003 and ADR-0004 confirmation tests span days and years.
