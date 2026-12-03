# Feature Specification: The Time Epiak Itself Was Away

**Feature Branch**: `own-absences`

**Created**: 2026-12-03

**Status**: Draft

**Input**: Issue #360. The maintainer, 2026-12-03, on the SLA screen of production after several
power cuts: "4 hosts sem nenhuma queda [four of his hosts, Epiak's own among them]. Como nenhuma
queda se caiu a luz várias vezes nos últimos dias? O próprio Epiak sabe quanto tempo ele ficou
fora!"

**Decisions this spec builds on**: spec 002 (availability is a ratio of the seconds each check
run adds to its series, `internal/sla`), FR-032 and spec 101 (`internal/lifecycle`: a marker says
whether the last run ended cleanly and when it was last known alive; the start says how long
Epiak was away), ADR-0007 (history and configuration in a backup), spec 105 and
`docs/design/DESIGN.md` (lines with room, marks, said once), `docs/design/MESSAGES.md`.

## Why

While Epiak is not running it measures nothing. That time is not "up" and not "down": it is
missing. Today the report keeps it as `no_data_s`, and the SLA screen ignores it: a host that
Epiak never saw down is listed under "N hosts with no outage", even when the power was out for
hours and the host was off with everything else. The four hosts in the maintainer's list are the
ones that were already back when Epiak started again, so no check of theirs ever failed.

Epiak does know when it was away: at every start it knows when the previous run ended (a clean
stop) or was last known alive (a crash, a kill, a power cut). It says so once, in the start
message, and forgets it. This spec makes Epiak remember its own absences and tells the truth
with them: time not measured is said to be not measured, and for the machine Epiak runs on, an
absence that was not a clean stop is time down.

## The idea in one paragraph

Every start records one **absence**: from when the previous run ended (or was last known alive)
to now, and whether the stop was clean. An availability report then knows, for its period, how
long Epiak was away. For every object that time is **not measured**: it stays out of the
percentage, as today, but the screen says it, and a row with time not measured is never called
"no outage". For **Epiak's own host** (the host whose agent runs on the same machine as the
server), an absence that did not end with a clean stop counts as **time down**, with an outage in
the list: the machine went off, and Epiak is the witness that came back.

## User Scenarios & Testing

### User Story 1 - Epiak remembers when it was away (P1)

1. **Given** a start after a clean stop, **Then** an absence is recorded from the stop to this
   start, marked clean. **Given** a start after a run that did not stop cleanly, **Then** an
   absence is recorded from the last moment that run was known alive to this start, marked not
   clean. **Given** the first start ever, or a start that cannot tell when the previous run ended,
   **Then** nothing is recorded.
2. An absence shorter than the interval of the alive mark is still recorded: the screen decides
   what is worth showing, not the record.
3. Absences are history (ADR-0007): they are in a backup with history and left out of one
   without, and a restore without history keeps the installation's own.
4. **The past, once.** The absences before this version are not recorded anywhere, but Epiak's
   own series show them: while it runs it writes its checks' series at every interval, so a
   stretch with no sample of any check is a stretch it was away. At the first start with this
   version, once, Epiak looks back over the period it still keeps raw data for and records an
   absence for each stretch longer than 2 minutes, and longer than twice the spacing of the
   samples on either side of it, in which no check of any host has a sample,
   marked "found in the data" (not clean, since nothing says otherwise). If the installation has
   no check, or the look back fails, nothing is recorded and the start goes on. This is what makes
   the maintainer's last days show the power cuts right after upgrading.

### User Story 2 - A report says what was not measured (P1)

1. **Given** a period in which Epiak was away, **Then** the availability report of any host or
   check carries, apart from what it has today: the seconds of the period Epiak was away (counted
   only from when the object's check existed), and the absences themselves that overlap the period
   (start, end, clean or not), newest first, at most 100.
2. The percentage is computed as today, over the time measured. Nothing that was not measured is
   counted as up.
3. `no_data_s` keeps its meaning (the period minus what was observed). The new number is the part
   of it that Epiak can explain.

### User Story 3 - Epiak's own machine was down when Epiak was (P1)

1. **Given** a host whose agent reports the same machine as the server (the machine identifier
   the agent sends, `agentproto.Identity.MachineID`, equal to the server's own), **Then** that host
   is Epiak's own host. With no such agent there is none, and this story does not apply. It is
   worked out, never configured, and the host's page says it in one fact ("Epiak runs here").
2. **Given** the report of Epiak's own host, **Then** an absence in the period counts as time
   down when Epiak did not stop cleanly, or when it lasted 2 minutes or more however it stopped
   (the absences found in the data of before this version say nothing about how Epiak stopped,
   and while Epiak is off the service that host is there for is off): it is added to the down
   seconds and to the percentage's denominator, taken out of the time with no data, and listed
   among the outages with the reason "Epiak itself was off". A clean stop of under 2 minutes (an
   upgrade, a restart by a person) is time not measured, as for everyone else.
3. Nothing else is inferred: the hypervisor under Epiak, or the hosts beside it, were probably off
   too in a power cut, but Epiak did not see it. They get "not measured", never "down".

### User Story 4 - The SLA screen stops saying "no outage" for what it did not see (P1)

1. **Given** the SLA screen, **Then** a row whose period has time not measured shows it in the
   row, as a quiet mark with the length ("not measured for 3 h 12 min"), with the absences behind
   it on hover and in the row's detail (when, how long, whether Epiak stopped cleanly or went off).
2. **Given** the fold "N hosts with no outage", **Then** only rows with no time down **and** no
   time not measured longer than 5 minutes in the period are folded there. A row with no time
   down but with time not measured goes to a second fold: "N hosts with no outage seen, not
   measured for part of the period", which opens to the same rows with their marks.
3. **Given** the page's head, **Then** one line says it once for the whole period when Epiak was
   away at all: "Epiak was away for 5 h 40 min in this period, in 4 stretches: that time is not
   measured." with a way to see the stretches. Said once there, not repeated in every row's words.
4. The printed report and the CSV carry the same numbers (a column for the seconds not measured
   because Epiak was away).
5. A host's and a check's own page, where they show availability, say the same in one line.
6. Follows `docs/design/DESIGN.md` as it is (marks from `components/Mark`, times from
   `components/When`, the three looks, 390 px), English and Brazilian Portuguese.

### User Story 5 - The same truth elsewhere (P2)

1. The health report (`internal/healthreport`) and the MCP tools that give availability say time
   not measured the same way, in one sentence, and never "no outage" over it.
2. The health score is not changed by this spec.

## Requirements

- **FR-001** A table of absences (the next free migration): start, end, how it ended (`clean`,
  `unclean`, `found`), unique by start. Written by the start (`cmd/epiak/main.go`, where
  `lifecycle.Start` is read). Listed in `db.HistoryTables`.
- **FR-002** The look back of User Story 1.4 runs once (a mark in the database says it ran), in the
  background, after the start is done, bounded: it reads the check series in steps, never loads a
  month of samples at once, and gives up after 2 minutes with what it found.
- **FR-003** `internal/sla`: the report gains `away_s` and `absences`, and for Epiak's own host
  the unclean absences as down time and as outages. The function that says which host is Epiak's
  own lives where the agents' identities are known, and costs one read.
- **FR-004** `GET /availability` carries the new fields; the contract documents and the OpenAPI
  file say them; the configuration export does not carry absences.
- **FR-005** The screens of User Story 4; `docs/guide/maintenance-and-availability.md` and its
  Portuguese twin explain "not measured" in the words of the screen; a changelog entry.
- **FR-006** Nothing here opens, closes or changes an incident, and no message is sent.

## Success criteria

- **SC-001** Go tests: an absence is recorded for a clean stop, an unclean one, none for the first
  start; the report of a period with absences gives `away_s` only from the check's creation; for
  Epiak's own host an unclean absence is down time and an outage, a clean one is not; a host with
  no agent on the server's machine is never Epiak's own; the look back finds the gaps of a
  prepared series, ignores gaps under 2 minutes, runs once; backup with and without history.
- **SC-002** Unit and browser tests: a row with time not measured is not in "no outage"; the two
  folds; the head's line; the detail lists the absences; the three looks and 390 px.
- **SC-003** On a copy of real data (the maintainer's production, read only, never started as a
  server): the look back, run by a test command or a Go test fed with the copied series folder, finds
  the power cuts of the last days, and the SLA of the four hosts of the issue no longer reads
  "no outage".
