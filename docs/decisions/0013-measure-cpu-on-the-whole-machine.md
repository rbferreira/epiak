---
status: accepted
date: 2026-10-15
decision-makers: maintainer
---

# Measure the server's CPU against the whole machine, and lower the standard memory limit

## Context and Problem Statement

ADR-0011 limits the server's average CPU to 25% of one vCPU in both profiles, and its peak memory
to 384 MiB (small) and 1.5 GiB (standard). It asks for the limits to be revisited once more of
Epiak is measured.

Spec 003 measured the standard profile with 500 agents, on two machines:

| | Lab container, 2 vCPUs | Raspberry Pi 3B+, 4 cores |
|---|---|---|
| CPU, % of one vCPU or core | 3.0% (3.3% with a 2-hour replay) | 57% (69% with a 2-hour replay) |
| Peak memory | 367 MiB (523 MiB with replay) | 388 MiB (509 MiB with replay) |

Two things follow:

- "25% of one vCPU" ignores the machine's other vCPUs. The standard profile has two, and a slow
  machine such as the Pi passes the limit while most of its CPU is idle.
- Memory uses about a third of the standard limit, or half of it during a replay.

## Decision Drivers

* A limit a user can read against their own machine: "Epiak uses at most half of it".
* A limit that still catches a regression early.

## Considered Options

* CPU against the whole machine, at 50%; standard memory at 1 GiB
* Keep the limits of ADR-0011

## Decision Outcome

Chosen option: **CPU against the whole machine, at 50%; standard memory at 1 GiB**.

These rows replace the ones of ADR-0011; its other limits stay.

| Measure | Small | Standard |
|---|---|---|
| Peak memory (RSS) | 384 MiB (unchanged) | 1 GiB |
| Average CPU, ingestion and checks only | 50% of the profile's CPU (1 vCPU) | 50% of the profile's CPU (2 vCPUs) |

- The CPU is measured against the profile's vCPUs, not the test machine's cores. On a machine with
  more cores than the profile, such as the Pi, this is the stricter reading.
- The agent's limits are unchanged.

With these rules, the measurements of spec 003 read:

| | Lab container | Raspberry Pi 3B+ | Limit |
|---|---|---|---|
| CPU, % of the profile's 2 vCPUs | 1.5% (1.7% with replay) | 29% (34% with replay) | 50% |
| Peak memory | 367 MiB (523 MiB with replay) | 388 MiB (509 MiB with replay) | 1 GiB |

### Consequences

* Good, because the CPU limit now reads against the machine a user buys, and it is met on the Pi.
* Good, because memory now has a regression margin of about half, not two thirds.
* Bad, because the CPU limit is looser than before: on the lab container, CPU could grow thirty
  times before failing. The release results show the trend before that.
* Bad, because a replay of 50 agents already takes half of the memory limit.

### Confirmation

- `bench/run/run.sh` reports CPU as a percentage of the profile's vCPUs and checks it against 50%,
  and checks peak memory against 1 GiB in the standard profiles.

## Pros and Cons of the Options

### CPU against the whole machine, at 50%; standard memory at 1 GiB

* Good, because both limits sit at 1.5 to 2 times the worst run of spec 003.
* Bad, because the CPU limit gives more room than the lab container needs.

### Keep the limits of ADR-0011

* Good, because nothing changes.
* Bad, because the standard profile fails on the Pi while most of its CPU is idle.
* Bad, because the memory limit hides a regression of more than four times.

## More Information

- Decided by the maintainer on 2026-10-15, after the benchmark of spec 003.
- Amends ADR-0011 (CPU and standard memory limits).
