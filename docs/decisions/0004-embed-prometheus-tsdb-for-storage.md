---
status: accepted
date: 2026-10-13
decision-makers: maintainer
---

# Embed the Prometheus TSDB library for time-series storage

## Context and Problem Statement

ADR-0003 fixed the data model: raw samples for `D` days, then a nine-level ladder of rollups up to
five years. This ADR decides how those samples are stored on disk. The constitution sets the
constraints:

- one binary, no mandatory external service (Principle II);
- a measured resource budget (Principle II);
- open formats where they exist (Principle IV).

A throwaway prototype answered the measurable part. Its code and full results are on the branch
`prototype/storage-engine` (`prototypes/storage-engine/README.md`). It used real, anonymized data
from 18 Linux hosts, replicated to 500 hosts with about 217 series each:

| Measure | Result |
|---|---|
| Raw samples | 2.06 bytes per sample on disk |
| Rollup values | 1.0 to 1.5 bytes per value |
| Five years at 500 hosts (Essential) | 16.5 GB |
| Memory | about 1.25 KiB per active series: ~150 MiB for 108 k series, ~1.15 GiB for 1.08 M |
| CPU | ingest at about 0.2 µs per sample, negligible at 60 s collection |
| Cost of the library | importing `tsdb` pulls 485 packages (Kubernetes client, cloud SDKs, gRPC) through 3 files that use a few configuration types; the compression package alone pulls 40 |

The format is not in doubt. The question is how to adopt it.

Terms used below:

- **Block**: a directory holding the samples of a fixed time range, in the Prometheus block
  format. Once written, a block never changes.
- **Window**: the fixed UTC time range that one rollup block covers.

## Decision Drivers

* Correctness of the hardest part (index, blocks, compaction, crash recovery) from day one.
* Lightness at run time, within the budget measured above.
* A contained blast radius for the library's unstable Go API (v0.x).
* A cheap way out if the dependency weight becomes a real problem.

## Considered Options

* Import `github.com/prometheus/prometheus/tsdb` as is, behind an internal interface
* Write Epiak's own storage on top of `tsdb/chunkenc` only
* Keep a trimmed copy of `tsdb` inside the repository, without the configuration imports

## Decision Outcome

Chosen option: **import `tsdb` as is, behind an internal interface**.

### Rules

- **Isolation.** Only the package `internal/store` imports `github.com/prometheus/prometheus/...`.
  Every other package uses the `internal/store` interface. A lint rule (`depguard` or an
  equivalent test) enforces this boundary in CI.
- **Pinned version.** The library version is pinned in `go.mod`. Upgrades are their own change,
  with the storage tests and the budget benchmark run before merge.
- **Attribution.** The library is Apache-2.0. Its license and NOTICE ship with every Epiak release.

### Layout

Storage has two parts under the data directory:

| Part | What it holds | Written by | Deleted by |
|---|---|---|---|
| `raw/` | One TSDB instance with the raw samples | ingestion, through the library's write-ahead log | the deletion rule below |
| `rollups/` | Rollup blocks of all nine levels, side by side | the rollup job, through `tsdb.BlockWriter` | the deletion rule below |

- **Raw part.** The library runs as usual: in-memory head, write-ahead log, compaction of its own
  blocks. Its block ranges top out at one UTC day, so a raw block never straddles two days.
- **Rollup part.** It is not a TSDB instance, only a directory of blocks. Nothing compacts or
  rewrites them.
  - Each block records its level and its window in the block's metadata.
  - Windows are aligned to UTC, and their size grows with the level so that the total stays at a
    few hundred blocks. The exact sizes are a plan detail.
  - Rollups are series carrying the original labels plus `__epiak_stat__`:
    - for gauges: `min`, `max`, `sum`, `count`;
    - for counters: `increase`, `last`;
    - for checks: `up`, `down`, plus the latency statistics.
- **Rollup job.** A background job builds the level `k+1` block of a window from the level `k`
  data of that window, once the window's age crosses the level boundary (ADR-0003). Level 0 is
  built from raw.
  - It works window by window and never holds more than one window in memory.
  - It is idempotent: a block is identified by its level and window, and a rebuilt block replaces
    the old one.
  - The approach mirrors the Thanos compactor's downsampling on the same block format.
- **Deletion rule, one for both parts.** A block is deleted when two things are true:
  - its window is older than the upper age boundary of its level (`D` for raw);
  - the next level's block for that window exists. The last level has no next level and is
    deleted past `R`.

  This rule makes deletion wait for the rollup, so a late rollup job delays deletion instead of
  losing data. For the raw part, the rule is plugged into the library through its block-deletion
  hook (`Options.BlocksToDelete`); for the rollup part, Epiak removes the block directory itself.
- **Queries.** A query reads the raw instance and the rollup blocks it needs (`tsdb.OpenBlock`),
  and returns, for each part of its time range, the finest resolution available (ADR-0003).
- **Memory.** The server sets `GOMEMLIMIT` from its configuration. The default is derived from the
  resource-budget ADR.
- **Crash safety.** Raw samples are protected by the write-ahead log. A rollup block is written to
  a temporary directory and renamed into place when complete, so a crash leaves either the whole
  block or nothing, and the job builds it again.

Non-goals: storage of configuration, users, incidents and audit records. That is relational data
with different needs, decided in its own ADR. This ADR does not decide the query API exposed to the
UI either.

### Exit plan

The exit is the trimmed copy (option 3). The copy would live under `internal/third_party/tsdb`,
with its Apache-2.0 license and NOTICE. The three files that import the configuration package
(`db.go`, `head.go`, `exemplar.go`) would be changed to take plain options instead. The isolation
rule above keeps that switch inside `internal/store`.

**The triggers are project criteria, checked during development. A running Epiak installation
does not check them, and nothing switches code automatically.** When a trigger fires, the
response is a new ADR proposing the switch, which the maintainer accepts or rejects like any
other.

| Trigger | How it is checked | Who sees it |
|---|---|---|
| The server binary grows past 50 MB (40 MB until 2026-11-16) | A CI step measures the built binary and fails above the limit | The maintainer, as a failed check on the pull request |
| More than two forced updates in a quarter, caused by vulnerabilities that `govulncheck` reports as reachable from Epiak's code, in packages that only the configuration imports bring in | `govulncheck` runs in CI on every pull request and on a weekly schedule, and fails on a reachable vulnerability | The maintainer, as a failed check and GitHub's e-mail notification |
| A library upgrade costs more than one day of adaptation inside `internal/store` | Judgment of whoever does the upgrade, recorded in its pull request | The person doing the upgrade, at the end of it |

- Only reachable vulnerabilities count. An advisory in code Epiak never calls forces nothing and
  is not a trigger.
- Only packages brought in by the configuration imports count, because those are the ones the
  trimmed copy would remove. A vulnerability elsewhere would have to be fixed under any option.
- The release checklist includes a review of the three triggers since the previous release.

### Consequences

* Good, because the hardest storage problems (index, compaction, write-ahead log, crash recovery)
  come from the code Prometheus has run in production for years.
* Good, because the measured footprint (16.5 GB for five years, ~150 MiB of memory at 500 hosts)
  fits comfortably in a "lightweight" budget.
* Good, because the on-disk format is the open Prometheus block format, readable by standard tools
  such as `promtool tsdb`.
* Good, because there is a single TSDB instance to supervise, and rollup blocks are plain files
  that never change after they are written.
* Bad, because the build pulls 485 packages that Epiak never executes. This raises build time,
  binary size (~19 MB stripped) and the number of advisories a dependency scanner will raise.
* Bad, because the library's Go API is unstable between releases. The interface boundary and the
  pinned version contain this.
* Bad, because Epiak owns the rollup part's lifecycle: building, deleting and querying loose
  blocks. It is a small amount of code, but it is Epiak's own and must be tested as such.

### Confirmation

- CI fails if any package outside `internal/store` imports `github.com/prometheus/prometheus`.
- CI fails if the server binary is larger than 50 MB (40 MB until 2026-11-16; see More Information).
- CI fails if `govulncheck` reports a reachable vulnerability.
- The property tests of ADR-0003 run against `internal/store`, so both are tested together:
  - rollup level by level equals rollup from raw;
  - an idempotent rerun changes nothing;
  - SLA computed across levels is exact.
- A test stops the rollup job and advances the clock past a level boundary: nothing is deleted
  until the job runs again.
- A test kills the process while a rollup block is being written: after restart there is no
  partial block, and the job rebuilds it.
- A benchmark reproduces the prototype's method at 500 hosts, Essential, and must stay within the
  resource budget once that ADR sets it. Until then, it must stay within 25% of the prototype's
  figures.
- The release artifact contains the Apache-2.0 license and NOTICE of the library.

## Pros and Cons of the Options

### Import `tsdb` behind an interface

* Good, because it gives proven storage with no storage engine to write.
* Good, because the interface keeps the dependency replaceable.
* Bad, because it adds the build-time dependency weight and API churn described above.

### Own storage on `chunkenc`

* Good, because the dependency tree is small (40 packages), and the design is fully under Epiak's
  control.
* Bad, because Epiak would have to write and maintain its own index, block layout, compaction and
  crash recovery. That is the most delicate part of a time-series database, and it is exactly what
  Principle IV says not to reinvent.

### Trimmed copy of `tsdb`

* Good, because it gives the proven code without the heavy imports.
* Bad, because it means about 40,000 lines of copied code to maintain, with upstream fixes ported
  by hand. That cost is not worth paying before the dependency weight causes a measured problem.
  It is the exit plan, not the starting point.

## More Information

- Prototype: branch `prototype/storage-engine`, `prototypes/storage-engine/README.md`.
- Related: ADR-0002 (Go), ADR-0003 (collection and retention model), ADR-0006 (license).
- The resource-budget ADR will use this ADR's benchmark.
- An earlier draft used one TSDB instance per ladder level. It was dropped in review: ten instances
  to supervise, and each instance's own compaction would merge and rewrite rollup blocks for no
  benefit.
- **2026-11-16, the size trigger raised from 40 MB to 50 MB** by the maintainer ("com o tanto de
  feature nova, não tem como manter tão pequeno, e 50 MB ainda é ridículo pro que ele faz"). The
  server had reached 40.2 MB on amd64 through features, not storage, and the WebAssembly runtime of
  ADR-0017 (wazero) adds about 3 MB more. The trigger still exists to make growth a visible
  decision; crossing it does not by itself call the storage choice into question. The check now
  runs in the lab gate (`make size`), which replaced GitHub Actions on the same day.
