# Plan: The Time Epiak Itself Was Away

## Where things go

- **`internal/db/migrations/0057_absences.sql`**: `absences (start UNIQUE, end, how CHECK IN
  ('clean','unclean','found'))` and a one-row `absence_lookback (done_at)`, the mark that the look
  back ran. `absences` joins `db.HistoryTables`; the mark is not history (it says this database was
  looked at once, and a restore without history keeps the installation's own absences anyway).
- **`internal/absence`** (new): the absence type and its kinds; `FromStart` (pure: what a
  `lifecycle.Previous` records); `Record`, `List` (overlapping a period, newest first, capped);
  `Gaps` (pure: the stretches longer than a minimum between consecutive timestamps); `LookBack`
  (the one-time walk over the raw check series).
- **`internal/inventory`**: `OwnHost(ctx, machineID)`, one read of `host_identifiers`: the host
  whose agent reports that machine-id, when exactly one host does.
- **`internal/agent/identity`**: `MachineID()` split out of `Collect`, so the server reads its own
  the way the agent does.
- **`internal/sla`**: `Subject.Own`; the report gains `away_s`, `absences` (with `down` on the own
  host's unclean ones) and `epiak_host`. The check's `created_at` bounds the away time.
- **`internal/api`**: `/availability` sets `Own`; `GET /hosts/{name}` says `epiak_runs_here`.
- **`cmd/epiak/main.go`**: after the database opens, record the absence of `lifecycle.Start`; after
  the start, run the look back once in the background (not in a demo).
- **Interface**: `availability-data.ts` (fold kinds, head-line totals, CSV column), `Availability.tsx`
  (mark with details per row, the second fold, the head line, outages from the own host's absences),
  the host page's fact.
- **US5**: the health report's availability says time not measured once.

## The look back

Reads `epiak_check_seconds{type!="local"}` (local checks run on agents, which may send late) through
`query.Engine.Samples`, two hours per query, from the oldest raw sample to now, never over rollups.
The timestamps of each window, all series together, are sorted and handed to `Gaps` with the last
timestamp of the window before, so a stretch crossing windows is one stretch. A stretch is longer
than max(2 min, twice the shortest interval of an enabled non-local check): with only 5-minute
checks the normal spacing is 5 minutes. A found stretch that overlaps an absence already recorded
(the one this start recorded) is skipped. The whole job has 2 minutes; at the deadline it records
what it found. Any other error records nothing. Either way the mark is written.

## Decisions not in the spec

- A stretch starts at the last sample before it and ends at the first after (the last moment known
  alive, as for an unclean stop).
- Two hosts whose agents report the same machine-id (a cloned machine): no own host.
- `away_s` is time not measured: for the own host, the unclean part is in `down_s` instead.
- The screen marks and folds by the same 5 minutes.
