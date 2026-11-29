# Feature Specification: Rollups that one window cannot stop

**Feature Branch**: `rollup-fix`

**Created**: 2026-11-29

**Status**: Implemented, waiting for release

**Input**: Issue #303. Production's journal shows, on every rollup run since 2026-11-29 00:08 UTC
(44 times by 07:30, six an hour, before and after the upgrade to v0.0.43):
`rollup run failed … store: level 0 window 2026-11-13T00:00:00Z: store: rollup append: out of bounds`.

**Decisions this spec builds on**: ADR-0003 (the ladder of resolutions), ADR-0004 (one TSDB for
raw data, rollup blocks beside it, Epiak decides what is deleted), spec 001 (FR-019, the status),
spec 002 (Epiak's own objects, `epiak:rollups`) and spec 018 (Epiak from the inside). No ADR: no
structure changes, no migration.

## What failed

**When.** With the default raw retention of 15 days, the level-0 window of a day becomes due 16
days after the day starts. The window of 2026-11-12 was built at 2026-11-28 00:00:27 (3,626 series,
under a second to write). The window of 2026-11-13 became due at 2026-11-29 00:00 and has failed on
every run since. It is the only one: a run stops at its first failure, so nothing after it was
tried.

**Why.** A rollup block is written through the library's block writer, whose in-memory head was
opened with a block size of one window. Such a head refuses any sample older than *its first
sample minus half its block size*: `ErrOutOfBounds`, "out of bounds", the library's error, not a
check of Epiak's. The rollup writes one series at a time in label order, so its first sample is the
first sample of the series that sorts first. When that series starts more than half a window into
the window (12 hours for a one-day window), any later series with data from the start of the window
is refused.

The day of 2026-11-13 has that shape: v0.0.6 was released at 16:45 UTC that day (the Coolify
reader of spec 012 and agents updated to v0.0.6), so series that did not exist that morning appeared
in the afternoon; one of them most likely sorts first (the series names were not read from
production, only the journal and the archive's sidecars). On every other day, the series that sorts first had
data from the window's first minutes. The shape will come back with any new series that sorts first
and starts after noon UTC, at every level (half a week for the weekly windows).

**What it costs.** Nothing is lost:

- Raw data is deleted only once its level-0 window exists (ADR-0004), or past the total retention
  (production keeps data from 2026-10-15 at levels 1 and 2, so it is well over 45 days; five years by
  default). The raw data of 2026-11-13 onward stays, and charts read it: there is no gap.
- Every later window waits behind the failing one: the level-0 window of each new day, and the
  level-1 and level-2 windows that become due (the first ones on 2026-11-29 around 14:30 and 17:00
  UTC). The pruning of the archive, which runs after the windows, does not run either.
- The disk grows by one day of raw data a day (about 18 MB in production: 282 MB of raw data for 16
  days; 12 GB free), instead of being summarized.

## Requirements

- **FR-001** A rollup window builds whatever series start where in it: the block writer's head
  accepts any sample of its window (a block size of twice the window). The block written still spans
  only the samples written.
- **FR-002** A window that fails is recorded (level, resolution, start, error, attempts, first
  failure, next try), logged as a warning, and skipped: the windows after it, at its level and the
  coarser ones, are still built in the same run.
- **FR-003** A coarser window that would read a failing window (or one waiting for it) waits too:
  building it without it would lose that window's data for good once the finer data is deleted.
  The raw data and the finer blocks under a failing window are kept, by the deletion rules already
  in place, since the window does not exist.
- **FR-004** A failed window is tried again an hour after its first failure, then after twice the
  previous wait, up to a day. A restart tries it at once (the record lives in memory).
- **FR-005** The run's error names the failing windows; the status (`GET /status`,
  `storage.rollups.failing`) lists them; `backlog` counts every due window left unbuilt.
- **FR-006** Epiak's own object `epiak:rollups` (spec 002) is failing while any window fails, even
  though the runs around it succeed, and its reason names the window: `@rollups_window|<resolution>|
  <window start>|<error>`, worded in `locales/en.json` and `locales/pt-BR.json`.
- **FR-007** Epiak exports `epiak_rollup_backlog_windows` and `epiak_rollup_failing_windows`, and
  Settings › Epiak itself (spec 018) shows "Rollup windows failing" with a budget of zero, in colour
  when over it; text in both languages.
- **FR-008** No repair step: the fixed version builds the stuck window, and the ones behind it, on
  its first run, a few seconds after it starts.

## Success criteria

- **SC-001** The production shape (the first series starting at 13:00, another from midnight)
  rolls up without error; before the fix the test got exactly
  `store: level 0 window 2026-11-13T00:00:00Z: store: rollup append: out of bounds`.
- **SC-002** With one window made to fail, every other window of a 40-day history is built, the
  coarser window over it is not, no raw block is deletable, the retry waits for its time, and once
  the cause is gone the window and the one over it are built and the status is clean.
- **SC-003** In production, after the release: the journal shows no `rollup run failed`, the
  archive gains the level-0 window of 2026-11-13 (and of every day since that is due), and the next
  raw reload drops the raw blocks of those days.

## Catch-up

Measured on the lab with production's shape (3,600 output series a day: 800 gauges every 15 s, 400
series every 60 s and one that sorts first starting at 16:45 on the first day), four days of level-0
windows to build: 11 to 14 s in all, one window at a time, 42 MB of rollup blocks. The heap peaks at
about 750 MB during a window with or without this change (the same with a block size of one window):
it is the cost of every nightly window today, not of the catch-up, which builds the windows one
after another. In production the backlog at release is one level-0 window per day since 2026-11-13
was due (one on 2026-11-29) plus the level-1 and level-2 windows that came due meanwhile: seconds.

## Tasks

- [x] T001 Test reproducing the exact production error (`internal/store/rollup_robust_test.go`).
- [x] T002 Block writer sized to two windows (`internal/store/archive.go`).
- [x] T003 Failing windows recorded, skipped, retried with a backoff; coarser windows wait; status
  and metrics (`internal/store/store.go`), with tests.
- [x] T004 `epiak:rollups` raised while a window fails, with its reason in both locales
  (`cmd/epiak/monitoring.go`), with a test; the reasons render in both languages.
- [x] T005 Measure "Rollup windows failing" on Settings › Epiak itself (`internal/selfmon`), strings
  in both languages.
- [x] T006 Guide (`docs/guide/history.md`) and the status contract.
- [ ] T007 Lab gate, release, check SC-003 in production, close #303.
