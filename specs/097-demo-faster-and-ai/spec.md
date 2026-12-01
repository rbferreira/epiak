# Feature Specification: The demo starts sooner, and shows the AI assistance

**Feature Branch**: `demo-ai`

**Created**: 2026-12-01

**Status**: In progress

**Input**: Issue #317. Two gaps of `epiak demo` left by spec 094: `epiak demo --months 3` took about
two and a half minutes before it served, and the demo had no provider, so the cited answer and
"watching the fix" (spec 090) never appeared (spec 094, US5, not built).

**Decisions this spec builds on**: spec 041 (demo mode), spec 086 (the demo seeds data, the product
produces the screens; stores, not tables), spec 094 (this spec extends it), spec 090 (cited
answers, watching the fix), spec 010 (AI assistance), ADR-0003/ADR-0004 (raw blocks and the rollup
ladder). No ADR, no migration, no new dependency, no change to a screen.

## Where the time went (measured on the lab, before)

`Seed` with phase timings (`Stats`), 3 months: history 4.5 s, **head compaction 2 min 20 s**,
rollups 37 s, causes 0.3 s, the rest 0.5 s. 1 month: 29 s, of which 26 s compaction and rollups.

The history was appended to the TSDB head and then `Settle` compacted it: months of samples at
once, cut into two-hour blocks, a thousand of them for three months, each cut walking every series'
chunks and each reload reading every block's metadata. The cost grows with the square of the span.
The data directory also carried the write-ahead log of all of it (311 MB for 3 months).

## Measured after (lab, `demo-time.sh`, seconds to the "Log in" line)

| | before (three runs) | after (three runs) |
|---|---|---|
| `--months 1` | 70.7, 31.7, 36.0 | 6.3, 6.8, 6.0 |
| `--months 3` | 173.9, 156.5, 149.0 | 24.9, 35.5, 30.7 |

Before and after alternated in one session (the lab is shared, so runs vary); the "after" runs
include the AI records of US2 and US3. The data directory of `--months 3` went from 311 MB to
101 MB. Seed phases after, 3 months: history about 7 to 10 s, rollups about 20 s; the rollups are
now the floor, and they are the production `RollupOnce`, unchanged in what it writes.

## What changes

### US1: The demo serves in well under a minute (P1)

- Everything older than the two-hour range the end of the history is in is written as **one raw
  block a day**, straight to disk (`store.RawBlock`, Prometheus' block writer, as `promtool`
  backfills) before the store opens; only the last hours go through the head, as a running server
  holds them. The blocks are the ones a long-running server would have compacted; the store reads
  them the same; the rollups are then built by the same `RollupOnce` as before.
- A day's block is flushed while the next day is generated (the generator carries running totals,
  so the days themselves are made in order).
- The rollup writer builds each rollup series' labels once per series instead of once per sample
  (a production code path: same output, less work).
- While the history is generated the garbage collector runs a quarter as often (`GOGC` 400, unless
  the user set `GOGC`); the server that follows runs with the usual setting.

### US2: An incident with a cited answer (P1)

The open `git1/http` incident (the story's: 503 since a restart, busy for half an hour before, the
check changed shortly before, the same failure twice before with a resolution written then) shows
"Written by demo-canned-answer" beside the rules' cause, with a summary, how sure it says it is,
four claims each followed by the facts it rests on (the opening event, the two past incidents, the
knowledge entry, the chart that moved, the audit entry), and "1 unsupported claim left out". It
also shows the model's proposal "Watch this instead" (passes 20 times in a row).

### US3: A fix being watched, and one that held (P1)

- `git1/http` (open): taken by `admin` minutes after it opened; a watch started by `admin` with what
  was done ("Restarted the git service after the update; waiting for its database migration to
  finish."): "0 of 15 so far" while the check fails, evaluated live by the server's watcher.
- `db1/postgres` (resolved last week): taken by `admin`, watched with "Restarted PostgreSQL and moved
  the nightly vacuum out of the busy hours.", and **held** fifteen minutes after the database
  answered again: `fix_held` on its timeline, `incident.watch_held` in the audit log, and the
  knowledge draft the server writes for it at start says the fix held.

## Decision: pre-seeded records, not a canned provider

A canned provider would have to be a provider: an address and a model in Settings › AI, features
switched on, calls recorded against the monthly cap, and an answer for every feature any new demo
incident triggers. That is what "must not show nonsense" rules out, and it would be code in the
server that answers instead of a model. Instead the demo writes, at seed time, what the features
would have stored, through the product's own code:

- The context document of the incident is built by `knowledge.Builder.ForIncident` and its facts by
  `Builder.Facts`, exactly as for a model. The canned answer is the JSON the probable cause feature
  asks for, citing fact ids found in that document; it goes through `ai.ReadCited` (parser,
  validation, cleaning, the unsupported claim dropped) and `cause.Store.SetModelAnswer`, as the
  feature's answer does. Its watch proposal goes through `watch.Service.Propose`.
- The watches go through `watch.Service.Start` and `Step` with a fake clock; the watcher's reads of
  check results are answered from the scenario, a result a minute, as the scheduler stores them.

So: no provider is configured, no feature is on, no call is recorded (the cap shows nothing spent,
which is true), nothing could ever leave the machine, and none of it exists outside a directory
`epiak demo` made (Seed refuses a directory that already holds a database). The answer is stored
under the name `demo-canned-answer`, so the page says plainly that no model wrote it.

**Languages.** The facts the claims cite that are the rules' candidates are shown in the reader's
language (the page renders them from the candidate); the summary, the claims and the other facts'
words are stored text, in English, as a model's answer in an English installation would be. The
watch's sentences are rendered in the reader's language from the stored watch.

## Requirements

- **FR-001** The history before `headFrom(Now)` (the start of the current two-hour range) is written
  as raw blocks of at most a day, aligned to UTC days, before the store opens; the rest through the
  head. Same samples as before (same generator, same instants).
- **FR-002** `store.RawBlock` never hands a series reference back, so a reference kept by the
  generator can never name another series in another block or in the head.
- **FR-003** The rollup writer's output is unchanged (existing rollup tests).
- **FR-004** The seed sets `GOGC` 400 only when the user set none, and restores it before the server
  starts.
- **FR-005** The cited answer and the proposal are stored as in US2, only through
  `ai.ReadCited`, `cause.Store.SetModelAnswer` and `watch.Service.Propose`; the claims cite only
  facts of the incident's document; one invented claim is dropped and counted.
- **FR-006** The watches of US3 are started and evaluated by `watch.Service`; taking an incident is
  written as the engine writes it (`acknowledged_by`, `acknowledged_at`, an `acknowledged` event)
  with the audit entries the API writes.
- **FR-007** No AI provider, no feature on, no `ai_calls` row in the demo.
- **FR-008** Deterministic for the same moment and span; tests in `internal/demo` and
  `internal/store`.

## Success criteria

- **SC-001** `--months 3` serves in well under a minute on the lab, `--months 1` not slower than
  before (three runs each, before and after, in the report).
- **SC-002** Tests: blocks read back as the head's data with no reference leaked; the canned answer
  against a full, an empty and a partial document; the scenario's answers to the watcher; the cited
  answer, the proposal and both watches in a seeded fortnight; no provider, no call.
- **SC-003** Screenshots (light, desktop) of the git incident with its cited answer and watch, and
  of the database incident whose fix held.

## Review round

Three leads from an independent review, each checked:

1. **Facts picked by the order of their ids: real (latent).** `cannedCause` took the
   lexicographically first "opened" event and audit fact, so with `event:10` and `event:9` (or
   `audit:10`, `audit:9`) in the document it cited the wrong one; a test on a document built that
   way failed on the old code (it cited `event:10` and `audit:10`). The answer is now anchored by
   what the facts are (`refsOf`): this incident's own `opened` event and the last `check.update`
   audit entry of its check before it opened; each is cited only if the document holds it. Tests:
   the two-candidate document, and the default three months (`TestDefaultSpanAnswerAndProposal`,
   skipped with `-short`).
2. **The invented claim cited a fact that could exist: real (latent).** It cited
   `host_event:proxy1/1`, a possible id; with that fact in the document the old code kept the claim
   (`Dropped` 0). It now cites `host_event:proxy1/0` (row ids start at 1, so no document can hold
   it); `Dropped == 1` is asserted on the built document and at three months.
3. **The proposal cannot be accepted or cannot hold: not real.** `watch.Service.Propose` strips
   `object:`, so the proposal targets `check:N`, the incident's own check, with 20 passes; `minutes`
   is unused for a check condition (its window is the passes plus two intervals plus five minutes).
   Accepting it, as "Watch this instead" does, stops the person's watch and starts the model's; a
   test steps it to `held` after twenty passes a minute apart, and in a running demo (`--months 3`) the button
   creates watch `check:N`, `check_passes`, 20 times, source `model`, "0 of 20 so far", and the
   proposal is gone. Nothing changed.

## Integration round (with specs 096 and 098)

- `cannedClaim.Text` carries the words of the answer it stands for, a model's: `i18n:"external"`.
- Spec 096 narrowed the nearby rule to related objects. The story said the media server keeps its
  library on the file server, but nothing declared it: `media1/jellyfin` and `nas1/smb` were two
  checks of two hosts sharing only a parent host, so the past incident lost its cause. The check
  `media1/jellyfin` now depends on the check `nas1/smb` (spec 051), and the pair is retimed so the
  engine would still open both: the share refuses for four minutes, and the media server answers 502
  from a minute after it is back, for 22 minutes (a check whose parent is down is impacted, not
  opened; one failing after the parent recovered opens its own). The rules now name the share as a
  **dependency** (stronger than "nearby"): "nas1/smb, which it depends on, opened incident #4 5 min
  earlier". The resolution "a scan held the database" is linked only to the other, scan-caused
  failure of the media server. Hosts, their dependencies, the map and the open incidents are
  unchanged.

## Out of scope

A canned provider; answers in more than one language; the summary feature's drafts (the server's
own drafter writes the drafts, and the held watch shows in them); the AI settings screen and the
cap (left empty, which is what they are).

## Tasks

- [x] T001 This spec.
- [x] T002 Measure the seed by phase on the lab (`Stats.Settle` added).
- [x] T003 `store.RawBlock`; the history written as a block a day, flushed while the next is made.
- [x] T004 Rollup writer: labels once per series.
- [x] T005 `GOGC` while seeding.
- [x] T006 `internal/demo/ai.go`: the cited answer, the proposal, the two watches.
- [x] T007 Tests.
- [x] T008 Lab: gofmt, vet, golangci-lint, tests of the packages touched; timings before and after.
- [x] T009 Screenshots.
- [x] T010 Docs (both languages) and CHANGELOG.
- [x] T011 Review round: anchored facts, an impossible invented fact, the proposal accepted and held.
