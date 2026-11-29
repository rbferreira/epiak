---
status: accepted
date: 2026-10-14
decision-makers: maintainer
---

# Set the resource budget with two reference profiles

## Context and Problem Statement

Principle II says Epiak is lightweight, and that "lightweight" is measured, not claimed. Earlier
ADRs deferred the numbers to this one:

- ADR-0004 kept its benchmark within 25% of the prototype until a budget existed, and derived the
  default `GOMEMLIMIT` from it;
- ADR-0007 asked the benchmark to include incident writes;
- ADR-0008 compared the agent with the stock node_exporter.

What has been measured so far:

| Part | Measure |
|---|---|
| Time-series storage, 500 hosts, Essential (~108 k series) | ~150 MiB of memory, 16.5 GB of disk for five years |
| Ingestion | ~0.2 µs per sample: about 1,800 samples per second at 60 s collection, negligible |
| Agent | ~19 MB of memory, 14.7 MB binary |

The query engine, SQLite, the incident engine and the UI are not measured yet. The budget has to
leave room for them.

## Decision Drivers

* A budget a user can read before installing: "this machine is enough".
* Room for what is not measured yet, without hiding a regression.
* Measured on every release, so "lightweight" cannot erode quietly.
* A small profile that shows Epiak fits a modest homelab.

## Considered Options

* Two profiles: 500 hosts on 2 vCPU / 2 GB, and 50 hosts on 1 vCPU / 512 MB
* One generous profile: 500 hosts on 4 vCPU / 4 GB
* One tight profile: 500 hosts on 1 vCPU / 1 GB

## Decision Outcome

Chosen option: **two reference profiles**.

### Profiles

| Profile | Monitored | Machine for the server |
|---|---|---|
| **Small** | 50 hosts, Essential package | 1 vCPU, 512 MB of memory, 8 GB of disk (Raspberry Pi class) |
| **Standard** | 500 hosts, Essential package | 2 vCPUs, 2 GB of memory, 40 GB of disk |

Both profiles use the defaults of ADR-0003: checks every 30 s, collection every 60 s, raw data for
15 days, five years in total. Larger packages cost more, and the UI shows that cost before they are
applied.

### Limits within each profile

The server must stay within these limits, with the benchmark load described below:

| Measure | Small | Standard |
|---|---|---|
| Peak memory (RSS) | 384 MiB | 1.5 GiB |
| Average CPU, ingestion and checks only | 25% of one vCPU | 25% of one vCPU |
| Disk projected for five years, including the automatic backups | 6 GB | 30 GB |
| Host page, 24 h range, 95th percentile | 500 ms | 500 ms |
| Host page, 30 days, 95th percentile | 2 s | 2 s |
| Overview page, 95th percentile | 300 ms | 300 ms |

- Peak memory is held at 75% of the profile's memory, leaving the rest to the operating system and
  its file cache. The file cache keeps recent blocks in memory and is part of why reads stay fast.
- The disk limit leaves a quarter of the profile's disk free.

The agent, on every monitored host:

| Measure | Limit |
|---|---|
| Memory (RSS) | 25 MB, and never more than the stock node_exporter of the pinned version |
| Average CPU at 60 s collection, Essential | 1% of one core |
| Binary | not larger than the stock node_exporter of the pinned version |

### Memory limit at run time

By default, the server sets `GOMEMLIMIT` to 75% of the memory it is allowed to use: the container
or cgroup limit when there is one, the machine's memory otherwise. A configuration value overrides
it.

### The benchmark

- It runs on every release, in a container limited to each profile's CPU and memory.
- The load is synthetic, generated from the anonymized real data of the storage prototype
  (ADR-0004), and includes:
  - the profile's hosts, with the Essential package's series, at 60 s collection;
  - five checks per host, at 30 s;
  - three users browsing the overview, host pages and the SLA report;
  - an incident storm: a node with 50 guests going down and coming back, which writes incidents
    to SQLite (ADR-0007);
  - a rollup cycle running during the load.
- Disk for five years is projected from the measured bytes per sample and per rollup value, not by
  running for five years.
- A release that exceeds a limit is blocked. Raising a limit takes a new ADR, with the reason.

### Consequences

* Good, because users know before installing what machine they need, for both a homelab and a
  medium fleet.
* Good, because the measured parts use a fraction of the budget, which leaves room for the parts
  not measured yet.
* Good, because the benchmark makes a regression visible at the release where it happens.
* Bad, because the benchmark is a real piece of work: a load generator, a containerized run and
  latency measurement, maintained alongside the code.
* Bad, because a synthetic load never matches every real environment. The numbers hold for the
  Essential package at the default intervals, and the docs say so.

### Confirmation

- The benchmark runs for both profiles on every release, and its results are published with the
  release notes.
- A release over any limit fails the release pipeline.
- A test checks that `GOMEMLIMIT` follows the cgroup limit, and that the configuration overrides it.

## Pros and Cons of the Options

### Two profiles

* Good, because they cover the two audiences: a homelab on a small board, and a medium fleet.
* Bad, because there are two benchmark runs to maintain.

### One generous profile, 4 vCPU / 4 GB

* Good, because it is easy to meet.
* Bad, because it is twice what the measurements suggest, so a regression could double memory
  use before anyone notices.

### One tight profile, 1 vCPU / 1 GB

* Good, because it makes the strongest claim.
* Bad, because the query engine and the UI are not measured yet, and query peaks could break it.
  It could be adopted later, once those parts are measured.

## More Information

- Decided in the design interview on 2026-10-14.
- Related: ADR-0003 (defaults), ADR-0004 (storage measurements and benchmark), ADR-0007 (incident
  writes), ADR-0008 (agent measurements).
- An external in-memory cache of recent data, such as Redis, was considered in the same interview
  and rejected: the storage already keeps the most recent hours in memory, the operating system
  caches recent blocks, and an extra service would break Principle II. A cache of query results
  inside the process is on the backlog, if the benchmark shows the need.
- Revisit when the query engine and the UI are measured: if the standard profile uses less than half
  its limits, tighten them.
