# Feature Specification: Quiet hours for channels, and a value inside a JSON answer

**Feature Branch**: `quiet-json`

**Created**: 2026-11-29

**Status**: In progress

**Input**: The maintainer decided to take two ideas seen in a rival monitoring tool (ideas only, no
code or text): notifications that wait for the morning, and an HTTP check that reads a value
inside a JSON answer.

**Decisions this spec builds on**: spec 002 (the delivery queue, reminders), spec 042 (escalation),
spec 060 (routing: which channels an incident reaches, chosen once), spec 037 (channels), spec 044
(a message already written, `EnqueueText`), spec 006 (every setting has a screen). No ADR: nothing
structural changes; a channel grows one optional block and a delivery two states.

## What is missing today

1. **Every notice goes out at once, at any hour.** A medium incident about a lab host wakes the
   same phone as a down database. The only tools are maintenance windows (which silence an object,
   and the incident is never announced at all) and routing by severity (which decides channels once,
   by severity, not by the hour). Someone who wants "only the serious ones at night, the rest with
   my coffee" has to give up the channel or live with the noise.
2. **An HTTP check can only ask for a status and a piece of text.** `{"status":"degraded"}` answered
   with 200 passes `expected_status`, and a text match on `ok` passes on `"ok": false` too. Health
   endpoints that answer 200 with the truth in the body (`data.db.state`, `queue.depth`) cannot be
   judged, so the check is green while the service is not.

## User stories

### US1: A channel can be quiet at night (P1)

A channel has an optional **quiet hours** block: from and to (HH:MM, may cross midnight), the days
it starts on (none chosen: every day) and the lowest severity that still goes through (`critical`
by default, or `high`). In Epiak's time zone (the `timezone` setting; the
machine's zone when empty, as maintenance windows and the health report already do).

- During the window an incident message of a severity **below** the chosen one is **held**, not
  lost. A message at or above it is sent at once, as today.
- When the window ends the channel gets **one digest**: what is still open (with the severity, how
  long, and the link) and what opened and resolved while it was quiet, then it is back to normal.
- Reminders and the escalation that raises a severity (spec 042) are ordinary messages of an
  incident, so the same rule applies: a held incident's reminders are folded into the digest; an
  escalation that reaches the passing severity is sent at once, as the incident's own message.
- A **resolved** message is held with the rest when its severity is below the line, even when the
  opening message was sent before the window began: nobody is woken to be told it is fine. An
  incident that passes the line (critical) keeps all its messages immediate, recovery included.
- The model's probable-cause edit (spec 010) follows its opening: held with it, and dropped from
  the digest (the digest says what is open now, with its reason).
- Epiak's own messages (started, stopping, the health report and check-up, a test) are not
  incident messages and are never held.

**Why on the channel and not on a routing rule.** A rule chooses channels once, when an incident
first notifies, and keeps the answer; quiet hours is about the hour a *message* is sent, which
changes over the incident's life, and about the person behind a channel (an on-call member reaches
a channel; the person is who sleeps). The channel editor already is the page of "what this
destination wants". A rule can still send a medium incident to a channel with no quiet hours.

**An incident that opens and resolves inside the window** is mentioned **once, in a short line
"resolved while quiet", with its duration**, not as an open item and not left out. Leaving it out
would hide a service that flaps every night (the digest is the only place that would show it);
listing it as open would be false. More than 15 lines are cut with "and N more".

### US2: Quiet hours are seen where they act (P1)

- The incident's timeline already shows each notice with the channels it went to and the state
  of each delivery. Two states join `sent`, `pending` and `failed`: **held** ("held by quiet hours")
  and **in the digest**.
- The audit log gets one entry, `notify.digest`, written by the system when a digest is queued:
  the channel, how many notices were held, how many incidents it covers.
- The channel's page says it in words, live, under the fields: "Quiet from 23:00 to 07:00 every
  day: only critical incidents notify; the rest arrives at 07:00 in one message", and how many
  notices the channel holds now (`status.held`).
- The notifications list (`GET /deliveries`) can be filtered by `held` and `digested`.

### US3: The channel editor has the three fields (P1)

In the channel page, a section **Quiet hours** with a switch, two time fields, seven day buttons
(none selected means every day), a select "Always notify from" (Critical, High) and the
sentence above. Validation is inline: missing or equal times, an unknown day or severity. The same
block is in the YAML export and import (`quiet_hours` under the channel), and in the API.

### US4: An HTTP check can expect a value in a JSON body (P1)

The HTTP check gets an optional **JSON expectation**: a **path**, a **comparison** (`exists`,
`equals`, `not_equals`, `contains`, `greater_than`, `less_than`) and a **value**.

- Path: keys separated by dots and array indexes in brackets: `status`, `data.items[0].state`,
  `[0].id` for a top-level array. A key with a dot or a bracket is quoted: `"build.number"`,
  `meta."a.b".c`. Quoting uses double quotes with `\"` and `\\` as the only escapes.
- `equals` / `not_equals` compare a string, a number or a boolean with the value as written
  (`ok`, `3`, `true`, `null`); numbers compare as numbers (`3` equals `3.0`). `contains` is a
  substring of a string, an element of an array equal to the value, or a key of an object.
  `greater_than` / `less_than` need a number on both sides. `exists` takes no value.
- It works with the status and the text expectations: **all of them must hold**, checked in that
  order (status, then text, then JSON), the first failure is the reason.
- Standard library only. The body limit of the text match (1 MiB) is the limit here too; a JSON
  document is rejected over 64 levels of depth, and a path over 16 steps or 256 characters is
  refused when saved. A body is decoded once, with `encoding/json`'s decoder (no recursion of our
  own beyond the library's), numbers kept exact with `UseNumber`.
- Failure reasons are codes with parameters, in both languages: the answer is not JSON; the path
  was not found (the path); the value does not match (path, expected comparison and value, found
  value). The found value is cut at 100 characters and the whole reason never carries more than
  that of the body.
- The check editor has the three fields, validated inline (an empty path while a comparison is
  set; a number comparison with a value that is not a number; a path that does not parse).
  There is no "Test" action in the check editor today, and this spec does not add one: it would
  be a new API write with its own screen and permissions, a separate decision.

## Requirements

- **FR-001** A channel has `quiet_hours`: `{"from": "HH:MM", "to": "HH:MM", "days": [0-6], "always_from": "critical|high"}`
  or `null`. `days` are the weekdays (0 = Sunday) **on which the window starts**; empty is every
  day. `from` and `to` must differ. Errors: `invalid_quiet_time`, `invalid_quiet_days`,
  `invalid_choice` (always_from).
- **FR-002** A window is evaluated with calendar dates in Epiak's zone, so a daylight-saving
  change moves the instants and not the wall times: on the night the clock goes back the window
  is an hour longer, on the night it goes forward an hour shorter, and it still ends at `to`.
  Where a wall time is odd on those two days, the rule is: a window is one stretch, from the
  **first** moment the clock reads `from` to the **last** moment it reads `to`. A window that
  touches the hour the clock repeats is therefore never shorter than the clock says (it may run
  that hour twice, without a gap); a `from` the clock skips starts at the jump, and a `to` the
  clock skips ends at the jump. Tested in `TestQuietWindowsAtDaylightSavingEdges`.
- **FR-003** At send time, an incident delivery whose snapshot severity is below `always_from`,
  during an active window, is not sent: its state becomes `held`. Deliveries with no incident are
  never held.
- **FR-004** When the window of a channel is no longer active (it ended, or the quiet hours were
  removed or the channel was edited), its held deliveries become one pending delivery with the
  event `digest`, written in the channel's language, and those held deliveries become `digested`,
  in one transaction. A digest with nothing to say (only cause edits) is not sent.
- **FR-005** The digest lists, by incident, its latest known state: open (severity, object,
  reason, since, link), acknowledged (adds by whom), or resolved while quiet (object, how long).
  Newest opened first, at most 15 lines.
- **FR-006** The channel loop wakes at the end of the window when something is held, so the
  digest leaves on time; after a restart a late digest leaves at once.
- **FR-007** `GET /deliveries?state=` accepts `held` and `digested`; the incident detail's
  notifications carry both states.
- **FR-008** An HTTP check has `json_path`, `json_op` and `json_value` in `params`. Setting
  `json_path` without `json_op` means `exists`. Saving validates the path, the operator, and the
  value for the operator (`invalid_json_path`, `invalid_choice`, `invalid_json_value`).
- **FR-009** The prober fails with `@http_json_invalid`, `@http_json_missing|<path>` or
  `@http_json_value|<path>|<expectation>|<found>`; each has a catalog message in both locales.
- **FR-010** Every user-facing string is in `en.json` and `pt-BR.json` (web and server); the
  parity checks pass. Every colour a token; colour only on what needs someone (a held state is
  `--text-2`, never red).
- **FR-011** The YAML export and import carry `quiet_hours` and the three JSON fields; an
  export imported again is no change.

## Success criteria

- **SC-001** Window tests: a window crossing midnight, a single weekday, the day a window starts
  versus the day it ends, the two daylight-saving days of a zone, a zone other than the machine's.
- **SC-002** A table test: a high incident opened inside the window is held, a critical one is
  not; reminders held; opened-and-resolved inside the window is one "resolved while quiet" line;
  at the end of the window exactly one digest is queued for the channel, whose held deliveries are
  `digested`.
- **SC-003** The probe tests: a path that exists, equals, not equals, contains, greater, less,
  indexes, quoted keys, a body that is not JSON, a missing path, a mismatch with the found value
  cut, depth bomb refused, combined with a status mismatch and a text mismatch.
- **SC-004** At 390 px neither editor scrolls sideways; a Playwright test saves quiet hours on a
  channel and a JSON expectation on a check and sees them again after a reload.

## Decisions taken without the maintainer (conservative, and reversible)

- Quiet hours on the channel, not on a rule (above).
- Held at *send* time, not at queue time: a delivery backing off through the start of the window
  is judged when it is next tried, and no change to the queue's insert is needed.
- `info` incidents are never announced by Epiak, so a line at `medium` would hold nothing: the line is `critical` or `high`.
- The held and digest messages are plain text built from the catalog, not channel templates (like
  the health report): a template per digest is more surface than the feature is worth.
- Recovery of an incident sent before the window is held (above).
- Numbers in a JSON expectation are compared exactly (as fractions), not as floating point:
  `9007199254740993` is not `9007199254740992`; an exponent beyond 1000 is not comparable. `equals`
  on an object or array reads the written text as JSON, so key order and `2.50` against `2.5` do
  not matter. A number is written with digits, an optional sign, fraction and exponent: no hex, no
  blank. The path and the value are limited in characters (code points), in the editor and on the server.
- A digest is audited (`notify.digest`) only when one was queued: held notices that said nothing
  (the model's edits of an opening) are marked digested and not mentioned.

## Left out

- A "Test" for the JSON expectation in the editor, and MCP tools to edit checks (the MCP server has
  no check-writing tools today, so there was nothing to cover).
- Quiet hours for a person across channels, or for an incident's label; one rule per channel.
- JSONPath filters, wildcards, and regular expressions in the value.

## Tasks

- [x] T001 `internal/notify/quiet.go`: window maths, with tests.
- [x] T002 Migration 0043: deliveries gain `held` and `digested`.
- [x] T003 Channel field `quiet_hours`: validate, store (in `params`), API, YAML, with tests.
- [x] T004 Queue: hold at send time, the digest, the wake-up, the audit entry, with tests.
- [x] T005 `internal/inventory` and `internal/probe`: the JSON expectation (path parser, comparison), reasons, catalog, with tests.
- [x] T006 UI: channel Quiet hours section and model; timeline states; check form fields and model; strings in both locales; vitest.
- [x] T007 Docs: `checks.md`, `incidents.md` and their pt-BR twins; contract; Playwright test.
- [x] T008 Lab: tests of the packages touched, gofmt, vet, golangci-lint, checkheaders, vitest, lint, check, tsc.
