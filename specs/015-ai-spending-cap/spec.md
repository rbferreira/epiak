# Feature Specification: AI Spending Cap

**Feature Branch**: `015-ai-spending-cap`

**Created**: 2026-11-13

**Status**: Draft

**Input**: Backlog item "AI spending cap": a monthly token cap set in Settings › AI; past it the
automatic features stop and the manual buttons keep working; a warning at 80%. Left out of
ADR-0016 to keep the first version simple.

**Decisions this spec builds on**: ADR-0016 (one provider, every call recorded with its tokens, the
automatic features and the ones a person triggers). Spec 010 gives the runner, `ai_calls` and
Settings › AI; spec 006 requires a screen for every write. No new ADR: this adds a limit on top of
the record ADR-0016 already keeps; it does not change a decision.

## The problem

The model's features run on their own: the cause when an incident opens, the summary when one
closes. A storm of incidents, or a paid provider, can spend far more tokens than the administrator
meant, and nothing stops it. Settings › AI shows the month's tokens after the fact.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - The automatic features stop at the cap (Priority: P1)

An administrator sets 2,000,000 tokens a month. When the month's use reaches it, the cause is no
longer asked of the model and no summary is written, and the cause says so where the model's text
would have been. Rewriting a draft, the Test button and the MCP server keep working. On the first
of the next month everything runs again.

**Independent Test**: with a cap of 1,000 and calls of 120 tokens, the ninth automatic call is not
sent to the model and ends skipped with reason `cap_reached`, while a person's call is sent.

**Acceptance Scenarios**:

1. **Given** use under the cap, **When** an automatic call runs, **Then** it behaves as without a cap.
2. **Given** use at or over the cap, **When** an automatic call is about to run, **Then** no request
   leaves Epiak, a `skipped` record with reason `cap_reached` is written, and, for the probable
   cause, the incident's cause carries `model_skipped: cap_reached` and the incident panel says
   the model was not asked because of the cap.
3. **Given** use over the cap, **When** a person rewrites a draft or presses Test, **Then** it is
   sent and answered as before (and its tokens count).
4. **Given** use over the cap, **When** an incident opens, **Then** it opens, notifies and shows the
   rules' probable cause exactly as before; the cap never opens, delays or fails an incident.
5. **Given** the month rolls over, **When** the next automatic call runs, **Then** it is sent.
6. **Given** the cap is raised above the use, lowered under it or removed, **When** the next
   automatic call runs, **Then** the new state applies at once; no cap is today's behaviour.

---

### User Story 2 - Set the cap and see where the month stands (Priority: P1)

In Settings › AI a **Monthly cap** section holds one number (empty or 0: no cap), a plain meter of
the month's tokens against it with a tick at 80%, the figures in words ("1,240,000 of 2,000,000
tokens (62%)"), and when counting starts again. At 80% and over, the meter and a sentence say so.
The cap is saved, refused and audited like every setting, and travels in the configuration export
and import.

**Acceptance Scenarios**:

1. **Given** no cap, **When** the section opens, **Then** it shows the month's tokens and "no cap set".
2. **Given** a cap, **When** use is at 80% or over but under it, **Then** a warning sentence says
   how much is used and that the automatic features stop at 100% until the reset date; **When** at
   or over it, **Then** it says they are paused until the reset date and that Rewrite, Test and
   MCP keep working.
3. **Given** a negative number or one over 10^12, **When** saved, **Then** it is refused naming the
   range and nothing changes.
4. **Given** a configuration export, **When** a cap is set, **Then** the file carries
   `ai.monthly_token_cap`; importing a file with another value sets it; a partial file without it
   leaves it, a full one (the file as the whole truth) removes it.

---

### User Story 3 - One notice per level per month (Priority: P2)

When use first reaches 80% in a month, and when it first reaches 100%, Epiak writes one audit-log
entry (`ai.cap.warning`, `ai.cap.reached`, by the system) and a log line. They are never repeated
by later calls in the same month, and start again in the next month.

**Acceptance Scenarios**:

1. **Given** calls crossing 80% then 100%, **Then** exactly one of each is recorded.
2. **Given** a later call in the same month, manual or automatic, **Then** nothing more is recorded.
3. **Given** the month rolls over and use crosses again, **Then** the notices are recorded again.
4. **Given** the cap is changed, **Then** what is announced afterwards is only what use crosses
   after the change; the change itself is audited as `ai.cap.update`.

### Edge Cases

- **The cap is soft by at most two calls.** Two calls run at once; both may start just under the
  cap. The check is made when each automatic call is about to start, not mid-call.
- **Queued automatic calls** past the cap when their turn comes are skipped with the same reason.
- **Summaries are not made up later.** An incident that closes while the cap is reached gets no
  summary, now or next month (the summarizer's position moves on, as when the feature is off).
- **A failing provider** that reports no tokens spends nothing toward the cap.
- **A call that crosses the cap** completes and counts; only the next one is stopped.
- **The month is calculated at the time of each call**, so a change of time zone moves the
  boundary from then on without rewriting the record.

## Requirements *(mandatory)*

### Functional Requirements

- **FR-001**: Epiak MUST keep one monthly token cap, 0 meaning none, default 0, between 0 and 10^12.
- **FR-002**: Use for the month MUST be the sum of tokens in and out of every call recorded in
  `ai_calls` in the calendar month of the installation's time zone, UTC when it has none, whatever
  the call's feature, trigger or outcome.
- **FR-003**: An automatic call MUST, when it is about to start with use at or over the cap, not
  reach the model and be recorded `skipped` with reason `cap_reached`. A call a person triggers
  (rewrite, Test) MUST NOT be affected; the same call made by an agent's plan (spec 109), with or
  without a card, is an agent's and stops at the cap. The rules' probable cause, the MCP server
  and every non-model function MUST NOT be affected.
- **FR-004**: The probable cause skipped for the cap MUST say so in the incident's cause
  (`model_skipped`) and on its panel. The cap MUST NOT open, change or delay an incident or its
  messages.
- **FR-005**: The API MUST serve the cap with this month's use, percent, state (`none`, `ok`,
  `warning` from 80%, `reached` from 100%), month and reset instant; and accept a new cap with
  `If-Match`, administrators only, audited `ai.cap.update`.
- **FR-006**: Settings › AI MUST show the meter, the figures, the warning and reached sentences, the
  reset date and the field, in English and Brazilian Portuguese.
- **FR-007**: The first crossing of 80% and of 100% in a month MUST be recorded once each in the
  audit log by the system and in the server log; changing the cap MUST re-arm them silently.
- **FR-008**: The cap MUST be in the configuration export and import.
- **FR-009**: The guide (English and Brazilian Portuguese) MUST explain the cap, what stops, what
  does not, and how the month is counted.

### Key Entities

- **AI cap**: one row: the cap, its version, and the last level announced this month.
- **Incident cause**: gains `model_skipped`, the reason the model was not asked.

## Success Criteria *(mandatory)*

- **SC-001**: With the cap reached, zero requests leave for the model from automatic features, and
  every person's request still does.
- **SC-002**: With no cap set, behaviour is identical to before this spec (no skipped call, no notice).
- **SC-003**: Each level is announced exactly once per month however many calls follow.

## Assumptions

- **Tokens, not money.** Providers price differently; the record already has tokens, so the cap is
  in tokens, in and out added together.
- **Manual calls and the Test count toward the use but are never stopped.** They are what the
  person chose to spend; hiding them would understate the month.
- **Epiak's own notices are incidents of an object that goes up and down** (the backup, a channel).
  A cap that stays reached until the first of the month is a state, not a failure, and an incident
  for it would sit open for weeks and count in Insights. The brief allowed the fallback, so the
  notice is the audit-log entry plus the screen; no new notification path is built.
- **The skip is shown on the incident's cause, not as a draft.** A summary has no incident-side
  place to say it was skipped; the sentence on Settings › AI, the Skipped column of the usage
  table and the record carry it.
- **The warning shows on Settings › AI and the incident's cause.** Those are the places Epiak
  already surfaces AI state (the usage table, "the provider has been failing"); the knowledge
  screen's buttons are manual and unaffected, so they say nothing.
- **Time zone**: the installation's configured one (the one Insights and the usage table use), UTC
  if none is set.
- Out of scope: money, per-feature caps, per-user caps, and spending forecasts.
