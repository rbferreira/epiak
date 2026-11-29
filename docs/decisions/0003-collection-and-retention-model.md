---
status: accepted
date: 2026-10-13
decision-makers: maintainer
---

# Adopt stepped downsampling and separate check and collection intervals

## Context and Problem Statement

Epiak keeps monitoring data for years: the constitution bounds metric retention at one year as
acceptable, five years as optimal, and nothing beyond five years (Scope and Constraints). It also
requires availability (SLA) reports in v1 and a resource budget at 500 monitored hosts
(Principle II).

Keeping every sample for five years is not viable: at 500 hosts it costs hundreds of gigabytes for
detail nobody reads. Old data is read for trends and for "was there a peak?", not minute by
minute. Detail must fade with age, and the way it fades must be simple to configure (Principle V)
while staying exact for SLA reports.

Measurements taken on the maintainer's environment (18 Linux hosts, `node_exporter` with default
collectors): about 2,265 series per host, of which 29% are systemd unit states and another 27% are
network and disk series, largely from virtual interfaces. A curated set of about 150 series per
host is assumed for the default monitoring package. The package model itself is a separate spec.

Terms used below:

- **Check**: an active probe run by Epiak against a target (ICMP, TCP, DNS, HTTP(S), TLS expiry).
  It produces a result (`up`/`down`) and a latency. Checks drive availability alerts and SLA.
- **Collection**: a scrape of a Prometheus-format endpoint (an exporter). It produces metric
  series. Collected metrics drive trends, capacity and threshold alerts.
- **Raw**: samples as they were checked or collected, at their own interval.
- **Rollup**: a summary of the samples within a fixed time bucket.

## Decision Drivers

* Five years of history within a small, predictable disk budget.
* Peaks must remain visible in old data; averages alone hide them.
* SLA reports must be exact at any age.
* Configuration a user can explain in one sentence.
* Detection of an outage within about one minute by default.

## Considered Options

* Fixed tiers (raw, then 5 min to 90 days, 1 h to 1 year, 1 day to 5 years)
* Stepped downsampling: many small steps of resolution, spaced geometrically by age
* Keep raw data for the whole retention

## Decision Outcome

Chosen option: **stepped downsampling**, with checks and collection as separate concepts that each
have their own default interval.

### Intervals

| Setting | Default | Allowed range | Scope |
|---|---|---|---|
| Check interval | 30 s | 10 s to 1 h | per check |
| Collection interval | 60 s | 10 s to 1 h | per target |

The UI and API present checks and collection as two distinct things, each with its own interval.

### Retention settings

The user configures only two numbers:

| Setting | Default | Allowed range |
|---|---|---|
| Raw retention `D` | 15 days | 1 to 90 days |
| Total retention `R` | 5 years (1825 days) | `D` to 1825 days |

### The ladder

After `D` days, data moves through a fixed ladder of resolutions:

`1 min → 5 min → 15 min → 30 min → 1 h → 2 h → 4 h → 8 h → 1 day`

Each resolution divides the next one and divides one day, so every rollup is built exactly from
the previous level. Buckets are aligned to UTC (Coordinated Universal Time) epoch boundaries. Pure
doubling (1, 2, 4 … 1024 min) cannot be used, because 1440 min (one day) is not a multiple of
1024. The ladder is therefore close to doubling, with steps of ×2 to ×5.

Level `k` (`k` from 0 to 8, with `N = 9` levels) covers ages from `b(k)` to `b(k+1)`:

`b(k) = D × (1825 / D)^(k / N)`

The boundaries depend only on `D`, never on `R`: reducing `R` cuts the curve at age `R` without
changing its shape. With the defaults (`D` = 15):

| Age (days) | Resolution |
|---|---|
| 0 – 15 | raw |
| 15 – 26 | 1 min |
| 26 – 44 | 5 min |
| 44 – 74 | 15 min |
| 74 – 127 | 30 min |
| 127 – 216 | 1 h |
| 216 – 368 | 2 h |
| 368 – 628 | 4 h |
| 628 – 1070 | 8 h |
| 1070 – 1825 | 1 day |

If a level's resolution is not coarser than a series' own interval, that series keeps its raw
samples through that level. For example, a series collected every 60 s stays raw through the 1 min
level.

### Rollup contents

Each rollup point is computed from the previous level, never re-read from raw. It holds:

| Data type | Stored per bucket | Merged as |
|---|---|---|
| Gauge, and untyped metrics | `min`, `max`, `sum`, `count` | min of mins, max of maxes, sum of sums, sum of counts |
| Counter, including histogram buckets | `increase` (counter resets handled) and `last` | sum of increases, last of lasts |
| Check | count per result (`up`, `down`), plus latency `min`, `max`, `sum`, `count` | sums for the counts; latency as for gauges |

- The average is derived as `sum / count`; it is never stored, so merges stay exact.
- SLA is computed from the result counts, so it is exact at every age.
- Summary quantiles are rolled up as gauges and are approximate. This is accepted.

### Behavior

- A bucket is rolled up only when it is complete and its age has crossed the level boundary. The
  rollup is idempotent: running it twice produces the same result.
- Data past `R` is deleted.
- Changing `D` recomputes the boundaries for data rolled up afterward. Data already coarser stays
  coarser; it is never upsampled.
- A query returns, for each part of its time range, the finest resolution available there.
- Graphs show which resolution they are displaying.

### Non-goals

This ADR does not decide:

- the storage engine and the on-disk format (ADR-0004);
- the monitoring packages and which series they collect (a spec);
- log retention: Epiak never stores logs (Scope and Constraints).

### Consequences

* Good, because five years cost little more than one: about 17 GB for one year against 21 GB for
  five, at 500 hosts with about 150 series each. Most of the space goes to the first months.
* Good, because detail fades smoothly, with no cliff where a graph suddenly jumps from minutes to
  hours.
* Good, because users configure two numbers and the system derives the rest.
* Good, because SLA stays exact and peaks remain visible (`max`) at every age.
* Bad, because there are nine compaction levels instead of three. This is accepted: each level
  processes far less data than the previous one, so the total work stays small.
* Bad, because the resolution at a given age is not obvious to a user. The UI must show it.
* Bad, because rollups of summary quantiles are approximate.

### Confirmation

- A test computes the boundaries for `D` = 15 and matches the table above, to the day.
- A property test shows that rolling up level by level gives the same `min`, `max`, `sum`,
  `count`, `increase` and result counts as rolling up the raw samples directly.
- A test runs the rollup twice and checks that the second run changes nothing.
- An SLA test computes availability over a range spanning raw data and several levels, and
  compares it with the value computed from the raw results.
- The resource-budget ADR uses these defaults for its disk figures.

## Pros and Cons of the Options

### Fixed tiers

* Good, because they are the most common approach (Zabbix history and trends, RRDtool archives)
  and the easiest to reason about.
* Good, because in an earlier simulation they used about 25% less disk than doubling steps with the
  same endpoints.
* Bad, because a graph crossing a tier boundary jumps abruptly in resolution.
* Bad, because the user must reason about a table of tiers rather than two numbers.

### Stepped downsampling

* Good, because detail fades smoothly, and configuration is two numbers.
* Good, because the long tail is almost free.
* Bad, because there are more compaction levels, and the resolution at a given age is less
  obvious.

### Keep raw for the whole retention

* Good, because it is the simplest to build and loses nothing.
* Bad, because at 500 hosts five years of raw data reach hundreds of gigabytes, outside any
  reasonable budget for "lightweight" (Principle II).

## More Information

- Disk estimates assume about 1.5 bytes per compressed raw sample and about 12 bytes per rollup
  point. They are estimates, not measurements; ADR-0004 replaces them with measured values.
- The stepped-downsampling idea came from the maintainer during the design interview on
  2026-10-13.
- Revisit if measured disk use at 500 hosts exceeds twice these estimates, or if users need a
  resolution at some age that the ladder cannot give.
