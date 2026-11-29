# Feature Specification: PromQL Written From a Plain-Language Question

**Feature Branch**: `promql-ai`

**Created**: 2026-11-16

**Status**: Draft

**Input**: Issue #66 (AIOps item 4): a person asks in plain language ("how full is the NAS disk
over a week?") and Epiak proposes the PromQL query, which the person runs, edits or discards.

**Decisions this spec builds on**: ADR-0016 (one provider chosen by an administrator, one switch
and one model per feature, nothing sent before the administrator saw it, a model proposes and a
person confirms, every call recorded, ratings with the hit rate in Insights), spec 010 (the AI
runner, `ai_calls`, Settings › AI, the preview of what would be sent, the rating of a probable
cause, the rewrite proposals kept in memory), spec 015 (the monthly token cap: people's calls are
counted and never stopped), spec 062 (PromQL alert rules: the expression is checked with the
engine's limits), ADR-0010 (the PromQL engine). No new ADR: a fifth feature under ADR-0016's rules
does not change a decision.

## The problem

Epiak's query screen (Explore, spec 031 and the advanced menu) runs any PromQL, but writing PromQL
is the part people do not remember. The model is asked for one query from the question and the
names of the metrics that exist; Epiak checks it, runs it once and shows the result. The model
never sees a value.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Ask, review, run (Priority: P1)

An operator opens Explore, types "how full is the disk of nas-01 over the last week?" in the box
"Ask in plain language" and presses **Review what is sent**. The screen shows the exact request
that would leave: the fixed instructions, the question, and the metric names and label names that
exist in Epiak. The operator presses **Send**. The answer appears as a proposal:
`100 * (1 - node_filesystem_avail_bytes{host="nas-01"} / node_filesystem_size_bytes{host="nas-01"})`,
checked and run once, with "3 series, the first ten below". The operator presses **Use it**; the
query fills Explore's query field, and nothing is run or saved until they press Run or Pin.

**Why this priority**: it is the whole feature; each step is one the person can stop.

**Independent Test**: with the feature on and the fake model answering a known JSON object, ask a
question; the query fills the field after Use; nothing is pinned or saved until the person does it.

**Acceptance Scenarios**:

1. **Given** no provider, or the feature switched off, **Then** the box is not shown; the API
   refuses the question with `ai_feature_off` or `ai_no_provider` and no request reaches any model.
2. **Given** the feature on, **When** the person presses **Review what is sent**, **Then** the
   screen shows the request word for word (instructions and user message) and sends nothing.
3. **Given** the review shown, **When** the person presses **Send**, **Then** the request is sent
   once, and the proposal is shown with its checked result.
4. **Given** a proposal, **Then** the person may **Use it** (fills the query field), **Edit** it
   (the field is editable) or **Discard** it (the proposal disappears). Nothing is pinned, saved or
   run by Epiak on its own.

---

### User Story 2 - An answer that does not parse is a failure (Priority: P1)

The model answers with text that is not a PromQL query, or with an object without a query. Epiak
shows "the model's answer is not a PromQL query" with the parser's words, offers nothing to use,
and records the call as it is recorded (spec 010, the answer was received).

**Acceptance Scenarios**:

1. **Given** an answer whose query does not parse, **Then** no query is offered, the parser's
   message is shown as the failure, and the review of the next question is unaffected.
2. **Given** an answer that is an object without a `promql` string, or an empty one, **Then** it is
   refused the same way.
3. **Given** a query that parses but fails when run (unknown function, too many samples), **Then**
   the proposal is offered with the engine's message as its result; the person may edit it.

---

### User Story 3 - Rate the suggestion; Insights counts it (Priority: P2)

After a proposal, the person rates it 👍 or 👎, as a probable cause is rated (spec 010). The rating
keeps the verdict, the model, the query and who rated it. A later rating of the same proposal
replaces the first. Insights shows, for the period, how many suggestions were rated, how many were
right (hit rate), and how many answers were not rated.

**Acceptance Scenarios**:

1. **Given** a proposal, **When** an operator rates it, **Then** the rating is stored; the audit log
   records `promql.rating` (verdict, who), without the query text.
2. **Given** a proposal rated again, **Then** the latest rating counts once.
3. **Given** a proposal older than an hour or never shown, **Then** rating it is refused
   (`suggestion_expired`).
4. **Given** Insights over a period, **Then** it shows the hit rate of the suggestions with the
   numbers rated, right and not rated.

---

### User Story 4 - The month and the cap (Priority: P2)

Each person's question is a call like any other: it appears in Settings › AI's usage for the month
under "PromQL from a question", counts toward the monthly cap, and is never stopped by it (spec
015: a person's request is always sent).

**Acceptance Scenarios**:

1. **Given** the cap reached, **When** a person sends a question, **Then** it is sent and counted.
2. **Given** the month's usage, **Then** Settings › AI lists the feature with its calls and tokens.

---

### Edge Cases

- **Catalog is empty** (a new installation with no series): the request says there are no metrics
  yet; the model is still asked, and the answer is checked as any other.
- **Question too long**: more than 1,000 characters is refused (`ai_too_long`) before any call.
- **Model answers in the wrong language**: the instructions ask for the installation's language for
  any text; the query itself is language-neutral.
- **Key changed or provider removed while the proposal waits**: the proposal stays (it is text in
  memory); rating it still works; a new question needs the provider.
- **Two questions at once**: each is a call of the runner, at most two run at a time.
- **The engine is busy or refuses the run**: the proposal is shown with the engine's words; the
  call itself is not an error of the model.

## Requirements *(mandatory)*

### Functional Requirements

**The feature**

- **FR-001**: The feature is `promql_assist`, the fifth model feature. It has its own switch and
  model (defaulting to the provider's), is off by default, and needs a provider to be switched on
  (ADR-0016). It has no "Include raw metrics" option: a question is not an incident.
- **FR-002**: No call is made unless the provider is set and the feature is on; every refusal of
  that kind is the existing one (`ai_no_provider`, `ai_feature_off`).
- **FR-003**: A question is always a call a person triggers: it is never automatic, is recorded in
  `ai_calls` with the person as trigger, and is never stopped by the monthly cap (spec 015, FR-003).

**What is sent**

- **FR-004**: The user message carries the question (at most 1,000 characters) and a catalog of what
  exists in Epiak's TSDB over the last seven days: up to 300 metric names (`__name__` values) and up
  to 50 label names (label names across the series, not per metric).
- **FR-005**: The catalog carries no label values and no sample values, and no series identity
  beyond the names listed. A test fails if a sample value of a seeded series appears in the request.
- **FR-006**: The request is built by one function that both the review and the send use, so what
  the screen shows is what leaves (spec 010, SC-005). The review returns that request word for word.
- **FR-007**: The fixed instructions ask for one JSON object `{"promql": "..."}` with nothing else,
  using only the metric and label names given, and for the installation's language for any text.

**What comes back**

- **FR-008**: The answer's query is parsed with the PromQL parser (`query.Parse`) before it is
  offered. One that does not parse, or is empty, is refused as a failure and not offered.
- **FR-009**: A parsed query is run once with the query limits (ADR-0010) at the current time; the
  result is the number of series and up to ten of their label sets, or the engine's error.
- **FR-010**: A proposal is kept in memory for one hour under a random token, as rewrite proposals
  are (spec 010); nothing about it is stored until it is rated.
- **FR-011**: Nothing is pinned, saved as a rule or run on the person's behalf: Use fills the query
  field only.

**Rating and Insights**

- **FR-012**: Operators and administrators may rate a proposal 👍 or 👎 (`up`, `down`). The rating
  is stored in `promql_ratings` with the token, the verdict, the model, the query, who and when; a
  later rating of the same token replaces it.
- **FR-013**: The audit log records each rating as `promql.rating` with the verdict and the actor.
- **FR-014**: Insights shows `promql` hit rate: rated, right and not rated, where not rated is the
  calls answered in the period minus those rated (the calls are the `done` records of the feature).

**Permissions and API**

- **FR-015**: Review, ask and rate need operate permission, since they spend tokens and judge
  answers; the box is shown to operators and administrators only.
- **FR-016**: Routes: `POST /ai/promql/preview`, `POST /ai/promql`, `POST /ai/promql/rating`, all in
  `contracts/rest-api.yaml`.
- **FR-017**: Every new user-facing string exists in English and Brazilian Portuguese; server
  messages are in `locales/*.json`; the UI catalog carries the rest. The guide in both languages
  explains the feature, what is sent, and what it costs.

## Key Entities

- **Suggestion (memory only)**: token, query, model, the question's review text not kept; one hour.
- **PromQL rating**: token (unique), verdict, model, query, rated by, rated at. Kept with the
  history of the calls (as the cause ratings are).

## Success Criteria *(mandatory)*

- **SC-001**: With AI off, or no provider, zero requests leave for any model from this feature, and
  the box is not shown (test: the fake model counts zero requests).
- **SC-002**: An unparseable answer is never offered (test: four kinds of bad answer, each refused).
- **SC-003**: The request contains metric names and label names and no sample value (test: a seeded
  value's digits are absent from the request).
- **SC-004**: The review and the sent request are byte-identical for the same question and catalog.

## Assumptions

- **Explore, not Charts.** The query field lives on Explore (`/explore`, the advanced menu); the
  Charts screen holds only pinned charts. The box is placed above Explore's query field.
- **The rule form is not changed.** The brief allowed it "if it fits naturally"; the rule form is an
  administrator's screen with its own check (spec 062), and a second box there would be a second
  place for the same feature. Deferred to a follow-up.
- **Names, not values, and a global catalog.** One query lists the names and label names instead of
  one lookup per metric: it is cheap and it lets the model name the right metric; the model does not
  learn which host has which value.
- **Operate, not read.** Asking spends tokens; viewers do not see the box and the API refuses them.
- **A fifth feature in `ai_features`.** Its switch is a row like the others; the table is rebuilt
  with the new name in the same migration (as spec 044 did).
- **Ratings keep the query, not the question.** The question is only sent, never stored; the
  rating needs the query to be meaningful later.
- **A parse failure counts as a call answered.** The call record is written when the model answers
  (spec 010); the refusal is shown to the person and is not a second record.
- **Hit rate is approximate in "not rated".** Calls answered include refused answers, which cannot
  be rated; the not-rated figure may be a little high, and the document says so.
- **Migration `0037`** only; no other migration.
