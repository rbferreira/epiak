# Feature Specification: Faster Screens on Small Machines

**Feature Branch**: `faster-screens`

**Created**: 2026-11-16

**Status**: Draft

**Input**: Issue #91. Measured on a Raspberry Pi, small profile (50 hosts, one core, the Insights
load, a knowledge base of 10,000 entries), two screens passed ADR-0011's limits: knowledge search
(4.6 to 7.1 s at p95 against 1 s) and a host's page over 24 hours (650 to 870 ms against 500 ms).

**Decisions this spec builds on**: ADR-0011 (the limits and the benchmark), ADR-0015 and spec 009
(the knowledge base and its search). No new ADR: no limit changes and no structure changes.

## What was measured first (lab, one core, before any change)

The benchmark's own data (`bench/run/run.sh small`: 50 hosts, 10,000 entries), the server pinned to
one core (`taskset -c 7`, `GOMAXPROCS=1`), `bench/run/screens.py`, requests one at a time:

- Knowledge search with a common word: ~90 ms at p50. Almost every entry holds "disk", so the page
  asks FTS5 to rank ~10,000 matches **and** joins every one of them to `knowledge_entries` (to test
  `status`, which sits after the body in the row, so SQLite reads the body's pages) **twice**: once
  to count exactly, once to order and cut the page. The join costs ~40 of the ~50 ms of each query.
- A host's page: eleven requests (host, checks, agent, incidents, knowledge, six charts), 1.3 to
  2 ms each alone, **except** `GET /knowledge/retrieve` at 5 ms. All eleven together: ~11 ms.
  The page itself is cheap here; on the Pi it is slow because it shares the one core with whatever
  else is running, above all the knowledge search that three users trigger a minute.

## Measured after (lab, server pinned to one core: `taskset -c 7`, `GOMAXPROCS=1`)

Requests one at a time, 30 rounds, `bench/run/screens.py` (p50 / p95 ms):

| Request | Before | After |
|---|---|---|
| Knowledge search, "disk" (about 10,000 matches) | 85 / 92 | 34 / 49 |
| Knowledge search, "certificate rotation" | 97 / 107 | 39 / 46 |
| Knowledge search, "packet loss gateway" | 99 / 114 | 46 / 50 |
| Knowledge search, "disk", third page | 92 / 102 | 31 / 35 |
| Host page 24 h, all 11 requests at once (slowest) | 10.6 / 16.2 | 8.4 / 11.7 |

Under the benchmark's load (`bench/run/run.sh small 7`, three users, same pinned core; three runs
each, alternated before/after; p95 per run, ms; the lab got quieter as the runs went on, so compare
within a pair):

| Screen | Before (run 1, 2, 3) | After (run 1, 2, 3) |
|---|---|---|
| Knowledge search, 10,000 entries | 594, 668, 286 | 150, 67, 64 |
| Host page, 24 h | 97, 70, 34 | 63, 40, 21 |
| Knowledge of a host page | 38, 49, 17 | 24, 7, 13 |
| Host page, 30 days | 136, 129, 56 | 33, 54, 48 |

The host page is faster mostly because the search no longer holds the core for as long; its own
requests cost about the same (the one-host `checks` read and the lighter retrieval save rows, not
statements; statements per request are bounded by `TestHostPageQueries`). Not measured: a real Pi,
and a time-series store holding 24 hours of samples.

## User Scenarios & Testing

### US1 - Searching the knowledge base stays fast (P1)

**Acceptance**:
1. Given a knowledge base of 10,000 entries on one core, when a person searches a word almost every
   entry holds, then the page answers in well under a third of what it did, and the order is the
   same as before (best match first, ties newest first).
2. Given a search matching more than 1,000 entries, then the total is "1,000+" (en) and "1.000+"
   (pt-BR); the list is still paged through every match.
3. Given a search matching 1,000 entries or fewer, then the total is exact and shown as before.
4. Given any filter (type, status, subject) with a search, then results and total follow the filter
   exactly as before.

### US2 - A host's page asks for less (P2)

**Acceptance**:
1. Given a host page, `GET /knowledge/retrieve` reads the few entries it returns, not every
   candidate's body.
2. Given `GET /checks?host=`, it reads one host, not all of them.
3. The endpoints behind a host page make no more than a stated number of database queries
   (a regression test).

## Requirements

- **FR-001** `GET /knowledge?q=` ranks with FTS5 `bm25` over the index alone and tests the filters
  only for the ids it needs: the page, and up to 1,001 passing matches for the total.
- **FR-002** The response of `GET /knowledge` carries `total_capped: true` when `total` is a lower
  bound (a search with more than 1,000 matches); `total` is then 1000. Absent (false) otherwise. A
  list without `q` keeps its exact total.
- **FR-003** The UI shows a capped total as "1,000+" in the reader's number format, en and pt-BR.
- **FR-004** `bySubjects` selects ids and ordering columns first and reads full entries only for
  the ones it keeps.
- **FR-005** `GET /checks?host=NAME` reads that host only.
- **FR-006** No behavior change other than speed and FR-002/FR-003. No migration, no cache.

## Assumptions

- **A cache is not used.** The remaining cost of a host page is small once the search stops
  competing for the core; a cache would need invalidation on every write (hosts, checks, incidents,
  knowledge) for a few milliseconds. Decided against, and written here for the maintainer.
- **The cap is 1,000**, as the issue suggests, and only for text search; a plain list counts
  exactly (an indexed count, under a millisecond).
- **Pages beyond the first 1,000 matches stay reachable**: the ranking covers every match, only the
  count stops.
- **No index migration.** A covering index (status, type, id) was tried on a copy of the benchmark
  database: no gain with the file cache warm. On a Pi with a cold cache it could help; that was not
  measurable here, so it is not added.
- **The lab is not a Pi.** Numbers are from the lab's one pinned core, before and after, several
  runs each; the Pi's absolute times are higher and its own re-measurement is the maintainer's.
- The benchmark's TSDB holds minutes, not 24 hours, of samples, so its chart queries are cheaper
  than production's; this spec does not touch the chart path.
