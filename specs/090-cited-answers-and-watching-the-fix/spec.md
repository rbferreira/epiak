# Feature Specification: Answers that cite their evidence, and watching the fix

**Feature Branch**: `ai-proof`

**Created**: 2026-11-29

**Status**: In progress

**Input**: The maintainer decided to bring two ideas seen in a rival's incident agent into Epiak's AI
assistance: a model's diagnosis that must point at the facts it rests on, and a condition that is
watched, without the model, to tell whether a fix holds. Ideas only: the design below is Epiak's own
(ADR-0015's context document, ADR-0016's single provider, spec 014's recovery confirmation).

**Decisions this spec builds on**: ADR-0005 (the incident engine closes incidents, by its rules),
ADR-0015 (one context document for any AI), ADR-0016 (one provider chosen by the administrator,
"what would be sent" is what is sent), spec 010 (the probable cause by rules, the model's text on
top, the rating), spec 014 (`recover_s`), spec 015 (the monthly cap), spec 034 (the fence around
host text), spec 045 (`internal/verify`: "did that fix it?" after an action). No new ADR: the
document grows ids, two features ask for a structured answer, and one table records watches. This
spec amends research R1 and R2 of spec 010 for the two features that cite (see FR-006).

## What is missing today

1. **The model's cause cannot be checked.** The probable cause feature asks for "at most three
   sentences" of plain text. The page shows it above the rules' candidates, but nothing ties a
   sentence to a fact: a model can say "the disk filled after the 10:02 deploy" when there was no
   deploy, and the page looks just as sure. The post-incident summary is the same.
2. **The context document has no addresses.** It is built from an allow-list and fenced, but a fact
   in it (a timeline event, a dependency's state, an audit change, a metric out of its range, a
   past incident) has no name a model could point at.
3. **The model's cause replaces the rules' on top.** With a model text, the first rule candidate
   moves down to "evidence"; a person reading quickly sees only the model.
4. **One 👍/👎 for two authors.** The rating goes to whichever is shown, so with a model on, the
   rules' cause is never rated again and Insights' rules hit rate stops moving.
5. **Nobody says whether the fix held.** An incident closes at the first good result (or after
   `recover_s` of passing, spec 014). Whether the fix lasted fifteen minutes, or the disk filled
   again at 10:42, is seen only by someone who looks at the chart. The knowledge draft's "fix" field
   is filled only when an agent action ran just before the recovery, and says nothing about how long
   it held.
6. **"Did that fix it?" exists only after an agent action** (spec 045, `internal/verify`): it
   re-runs the failing checks once and writes the answer on the timeline. Nothing watches longer.

## Findings that shaped the design

- **Commands.** No AI function of Epiak suggests commands as such: the probable cause is plain text
  ("say what to check first"), the summary and the rewrite write knowledge fields a person reviews,
  the health summary is prose, the PromQL feature writes a query that is parsed and run read-only.
  Nothing is offered to copy and run. The cited answer has **no command field** and its instructions
  say not to write commands; backticks and code fences are removed from what the model writes
  (FR-009). So no command safety check is added: there is no recommendation to guard.
- **Ratings.** The rating and Insights already split rules from model (spec 010, `insights/causes.go`),
  but per incident, by what was shown. This spec rates each author on its own (FR-012).
- **Recovery.** Every rule Epiak has closes its own incident when it stops failing: a threshold when
  the value moves back past its margin (ADR-0005), a check at the first pass or after `recover_s`
  (spec 014), a PromQL rule when the expression stops returning the series. There is no class of
  incident that stays open "after the fact" waiting for someone to close it.
- **Telegram.** A person can press "I'm on it" there and nothing else; the incident page has no box
  for "what I did"; the knowledge draft asks "how was it fixed" in its `fix` field, after the fact.

## Decision: the watch records, it never resolves

A watch writes **"the fix held"** (or "the watch ended: … again at 10:42") on the incident's
timeline, in the conversation, in the audit log and in the knowledge draft, and **lets the engine
close the incident by its own rules**. Reasons:

1. ADR-0005 makes the engine the one place that opens and closes incidents, with flapping,
   dependencies, maintenance and notifications in the same transaction. A second closer would race
   with the threshold evaluator's in-memory state (a series still "firing" reports failing again at
   the next pass, and the engine would open a new incident a minute after the watcher closed one).
2. Spec 014 already is Epiak's "closes only after a steady recovery": a check with `recover_s`
   closes after N seconds of passing, a threshold only past its margin. The watch is the longer,
   human question asked on top of it ("did it stay fixed for 15 minutes after I touched it?"), not a
   second recovery rule. Its default length never shortens what the rule already waits.
3. The Epiak way is rules first: the incident closes the same with or without a watch, with or
   without AI. The watch adds evidence; it never changes the outcome.

So the watch goes on after the incident resolves (an incident usually closes before the fix has
held for 15 minutes), and ends **held**, **broken** (the condition was holding and failed again),
**expired** (24 h without holding) or **stopped** by a person.

## User Scenarios & Testing

### US1 — The model's cause cites the facts it rests on (P1)

With the probable cause feature on, the incident page shows two blocks side by side (stacked at
390 px): **By the rules** (the candidates, unchanged, rated on their own) and **Written by
<model>** with the time, how sure the model said it was, its short summary, and each of its claims
followed by the facts it cites, in Epiak's own words from stored data, each linking to its object,
chart, audit entry, incident or knowledge entry. Below: "1 unsupported claim left out" when some
were dropped.

**Acceptance**:
1. Given a fake provider answering a claim that cites `event:N` (an event of the incident) and one
   that cites `audit:999` (not in the document), the page shows the first with the event's own
   words and "1 unsupported claim left out".
2. Given an answer whose text carries `<b>`, a link to another host, Markdown and a fence marker,
   none of it appears as markup or a link on the page, in the opening message's edit or in the
   context document.
3. Given a model that answers plain prose twice, the prose is kept as the summary, marked "This
   model cited no facts: read it as a guess", with no claims and low confidence; the rules' block is
   unchanged.
4. With no provider, the page shows the rules' block alone, as today.

### US2 — Each author is rated on its own (P1)

👍/👎 under each block. Insights › Reliability counts the rules' hit rate over the incidents with
rule candidates and the model's over the incidents with a model answer; an incident with both is
counted in both.

### US3 — The fix is watched, without the model (P1)

When someone takes an incident ("I'm on it", on the page, from Telegram or through MCP), Epiak
starts watching the condition its rule gives, when it gives one:

- a threshold series: its value stays on the recovery side of the threshold (the threshold minus
  its margin for `>`, plus for `<`) for 15 minutes;
- a check (or a host's host check): it passes N times in a row, N covering at least 15 minutes and
  at least the check's `recover_s`, and never fewer than 3.

The incident page shows it in words: "Watching the fix: it holds once *disk used on nas1* stays
under 83% for 15 min. Held for 9 of 15 min." A person may change the condition (value, minutes,
passes, or another check of the incident's context), write what they did ("Cleared the old
snapshots"), or stop it. The Telegram conversation gets a reply when the watch starts and when it
ends. When it holds, the timeline says "The fix held: … for 15 min", and the knowledge draft of the
incident says what was done and that it held for how long.

**Acceptance**:
1. A threshold incident taken by someone shows "Held for 0 of 15 min" while the value is over; once
   it stays under for 15 minutes (the watcher's clock), the timeline has `fix_held`, the audit log
   `incident.watch_held`, and the draft's body a line "The fix held …".
2. A value back over the limit after 9 minutes of holding ends the watch as broken, with the time
   and value, and says so on the page and in Telegram.
3. Data older than five minutes never advances the count: with the series silent, the page says
   "No recent data since 10:12" and the watch does not hold.
4. With no AI configured, all of this works the same.

### US4 — The model may propose a condition, a person accepts it (P2)

With the probable cause feature on, the model's answer may propose a condition. Epiak validates it
(a metric or check present in the incident's context, sane value, at least 5 minutes) and shows it
as "Proposed by <model>: …" with **Watch this instead**. It is never applied by itself.

### Edge cases

- **Merged incident**: its watch ends as expired with the merge; the incident it was merged into is
  watched by its own.
- **Restart**: the watch is stored; the watcher picks it up at the next round. The held run is
  computed from stored data each round, so a restart loses nothing.
- **Rules written in PromQL** (`threshold:r…`), agents, targets, micro-outage roots: no default
  condition; a person can still watch a check of the incident's context.
- **Renamed host** (spec 036): a threshold series under the host's first name is matched as the
  evaluator matches it.
- **A watch started on a resolved incident** (up to 24 h after it closed): allowed, for "it came
  back by itself, did it stay?".

## Requirements

### Facts with ids (A)

- **FR-001** Every fact in the context document (`epiak.context/v1`) carries a `fact` id, in the
  JSON form (a new field, so v1 stays compatible) and in the Markdown form (a `[id]` before the
  line). Ids say what the fact is and are stable — the same fact always has the same id:
  `incident:<n>` (the incident itself, a past incident, or the incident a dependency or nearby
  candidate points at), `event:<n>` (a timeline event, its row id), `object:<key>` (a dependency or
  dependent and its state, or the incident's object), `impact:<key>` (an object it impacted),
  `audit:<n>` (a configuration change found by the rules), `chart:<host>/<chart>@<unix>` (a metric
  out of its seven-day range), `host_event:<host>/<n>` (a reboot, an OOM kill or a container event
  on the machine, spec 087 and 081), `knowledge:<n>` (a knowledge entry). Rule candidates keep the `ref`
  they already had, which is their fact id. The model's own earlier text is never a fact.
- **FR-002** `knowledge.Facts(bundle)` lists every fact id with its kind, time and words, in the
  document's language: the index answers are checked against and the page shows.
- **FR-003** "What would be sent" stays byte for byte what is sent (existing test kept, extended to
  the structured request).

### The cited answer (A)

- **FR-004** The probable cause asks for one JSON object: `summary` (at most three sentences),
  `confidence` (`high`, `medium`, `low`), `claims` (each `text` and `facts`, a list of fact ids) and
  `watch` (a proposal or `{"condition": "none"}`). The summary feature asks for its postmortem fields
  and `claims` the same way.
- **FR-005** The parser is tolerant: text around the object and code fences are ignored; `facts`
  may be a list or one string of ids; ids may carry brackets, quotes or `#`; case of the kind is
  ignored; `evidence` and `cites` are read as `facts`; an unknown confidence is `low`.
- **FR-006** The request carries `response_format` (JSON schema, strict) for these two features.
  A provider that refuses it (HTTP 400 or another 4xx that is not 401, 403, 404 or 429) is asked the
  same request once without it at once, and the runner remembers, for that address and model, until
  Epiak restarts (a new address or model is asked again); the preview shows the request as it would
  go now.
- **FR-007** An answer that does not parse is asked for once more, in the same conversation: the same
  request plus the model's answer (cut to 2,000 characters) and one line saying what was wrong. Both
  calls are recorded and count toward the monthly cap. A second failure keeps plain prose as an
  unstructured summary (US1.3); an empty or JSON-shaped failure records `bad_answer` and the page says
  the model's answer could not be read.
- **FR-008** Before anyone sees it, a claim citing no fact of the document, or only ids that do not
  exist, is dropped and counted; at most 6 claims, 300 characters each, are kept; with no claim left
  the confidence is `low`.
- **FR-009** What the model writes (summary, claims, proposal) is cleaned before it is stored:
  control, bidirectional and invisible characters removed, HTML tags and Markdown markers removed,
  backticks removed, any `http(s)://` or `www.` link removed, fence markers broken
  (`untrusted.Neutralise`), whitespace collapsed to one line. The page renders it as text.
- **FR-010** The page shows each cited fact's own words (stored with the answer, from the document
  the model was given, never from the model), linked by its id; the model, the time and the
  confidence; the rules' block is never replaced.
- **FR-011** No provider, or the feature off: nothing of A appears and nothing leaves the machine
  (tested).

### Ratings (A)

- **FR-012** `POST /incidents/{id}/cause/rating` takes `of` (`rules` or `model`; default as before:
  the model when it wrote a cause, else the rules). Each author has its own rating per incident.
  Insights' hit rate counts each author over the incidents where it said something.

### Watching the fix (B)

- **FR-013** A watch is one row: kind (`metric_below`, `metric_above`, `check_passes`; the kind is
  text, so `container_running` can be added without a table change), target (the object key),
  value, minutes or passes, source (`rule`, `person`, `model`), state (`proposed`, `watching`,
  `held`, `broken`, `expired`, `stopped`), what was done (a note, at most 500 characters), who
  started it and when, the held run and the time of the newest data.
- **FR-014** At most one watch per incident is `watching`, and at most one `proposed`.
- **FR-015** Taking an incident starts the default watch (US3) when its rule gives one and the
  incident never had a watch. Nothing starts without a rule condition.
- **FR-016** Every minute the watcher evaluates the watching rows against stored data, without the
  model: for metrics the threshold's expression over the last minutes, the incident's own series
  only; for checks the stored results (`epiak_check_up`) of that check. The held run is the unbroken
  run of good values ending at the newest data; data older than 5 minutes never counts, and no
  newer data means no progress.
- **FR-017** Held (the run reaches the length): state `held`, timeline `fix_held`, audit
  `incident.watch_held`, a `watch` notification, and the knowledge draft of the incident refreshed
  (FR-020). Broken (the condition was holding, the newest data fails it): state `broken`, timeline
  `watch_broken` with the time and value, audit, notification. 24 h without holding: `expired`,
  timeline and audit, no notification.
- **FR-018** `PUT /incidents/{id}/watch` (operator) starts or replaces the watch with a condition a
  person chose: a target of the incident's context (its own threshold series or check, or a check
  among its impacted objects and dependencies), a value for metrics, 5 to 1440 minutes, 3 to 1000
  passes covering at least 5 minutes, and a note. `DELETE` stops it; `POST …/watch/accept` turns the
  model's proposal into the watch. All audited (`incident.watch_start`, `incident.watch_stop`,
  `incident.watch_accept`).
- **FR-019** The model's proposal is validated as FR-018, and kept only as `proposed`.
- **FR-020** The knowledge draft of an incident whose watch held says, in its body line for that
  incident, what was done and that it held for how long; its `fix` field takes the note (what the
  person did, which the watch showed held) while no person edited the draft; an edited draft gets a
  line and nothing it says is rewritten.
- **FR-021** `GET /incidents/{id}` carries `watch` (current, proposal, the targets a person may
  choose, in words) and `probable_cause.model_answer`; the MCP `get_incident` tool returns them
  read-only.
- **FR-022** A notification event `watch` (a reply to the opening where the channel threads, a
  message otherwise) with the variable `{watch}`; default templates in both languages; editable as
  the others.
- **FR-023** Strings in en and pt-BR (UI and server catalog); the screens work at 390 px.

## Success criteria

- **SC-001** With the fake provider, a hostile answer (markup, a foreign link, an invented id, a
  fence marker) shows nothing of it on the page or in the notification (Go and e2e tests).
- **SC-002** A good, a sloppy (prose around the JSON, ids in one string, brackets) and a hostile
  answer each end as specified (table test); a prose-only answer degrades to an unstructured summary
  after exactly two calls, both counted against the cap.
- **SC-003** "What would be sent" equals what is sent, byte for byte, with and without
  `response_format`.
- **SC-004** With no provider, an incident taken by someone gets its watch, the watch holds against a
  fake query engine, and nothing leaves the machine.
- **SC-005** A watch held on a threshold incident pre-fills the knowledge draft with the note and the
  time it held.

## Tasks

- [x] T001 Spec and `contracts/rest-api.yaml`.
- [x] T002 Migration `0049_cited_watch.sql`: `incident_causes.model_answer`, `cause_ratings` per
  author, `incident_watches`.
- [x] T003 Facts: ids in the context document (JSON and Markdown), `knowledge.Facts`, event ids in
  `incident.Detail`; tests.
- [x] T004 `internal/ai`: the cited answer (schema, tolerant parser, validation, cleaning),
  `response_format` with the remembered fallback, the one retry, the preview; tests with good,
  sloppy and hostile answers and the cap.
- [x] T005 `internal/cause`: the model answer and ratings per author; `internal/insights` hit rates;
  tests.
- [x] T006 `internal/watch`: store, default conditions, evaluation (metrics, checks), the loop, the
  ack hook, timeline, audit, notification and draft; tests with a fake clock and query engine.
- [x] T007 API (incident view, watch endpoints, rating `of`), catalog codes, notify `watch` event and
  templates, MCP description; tests.
- [x] T008 UI: the two cause blocks with cited facts, the watch panel; `causeModel.ts`,
  `watchModel.ts` with vitest; strings; e2e `cited-answer.spec.ts`, `watch.spec.ts`.
- [x] T009 Docs: `docs/guide/ai.md`, `docs/guide/` watch section.
- [x] T010 Lab: targeted tests, lint, vet, UI checks, then the full `go test` once (the Playwright specs are left to the orchestrator).
