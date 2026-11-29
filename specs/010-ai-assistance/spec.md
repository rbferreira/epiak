# Feature Specification: AI assistance

**Feature Branch**: `010-ai-assistance`

**Created**: 2026-10-28

**Status**: Draft

**Input**: User description: "The AI spec of ADR-0016 (Epiak's advanced mode): the AI provider in
Settings › AI; the probable cause of an incident, from rules first and with a model on top, rated by
whoever handled it, with its hit rate in Insights and a place in the Telegram message; the incident
summary as a draft postmortem; rewriting a knowledge draft on demand; a native MCP server on the
public API that reads, writes knowledge only as drafts, and may acknowledge incidents and start or
end maintenance with a token allowed to write. The health report's 'Enhanced' button waits for the
health report. Epiak must work fully with AI switched off. Keep it light: homelab to mid-size."

**Decisions this spec builds on**: ADR-0016 (one provider chosen by an administrator, a switch and a
model per feature, only the context bundle sent, "Include raw metrics", failures that never delay a
notification, what is recorded per call; this spec does not repeat those decisions, it makes them
usable), ADR-0015 and spec 009 (the knowledge base, the To review queue, drafts written by tokens with
the model named, the drafter's filter of the incidents that matter, the context bundle
`epiak.context/v1` and its reserved `signals` section), spec 002 (incidents, their timeline,
dependencies and impacts, notification threads and templates), spec 008 (Insights), spec 006 (every
API write has a screen), ADR-0007 (secrets sealed at rest, the audit log), ADR-0011 (resource
budget), ADR-0014 and `docs/design/DESIGN.md` (the look). Backlog items covered: *AI provider in the
UI*, *Rated probable cause*, *Incident summary*, AIOps item 1 (probable cause), *Native MCP server*,
*MCP analytics tools* in part (the context bundle; the Insights aggregates are read through the
same tools as the API).

**What this spec does not add**: the health report and its "Enhanced" text (the report does not exist
yet); a chat screen or free questions to a model; embeddings or vector search; a model acting on
hosts; a spending cap and provider fallback (both in the backlog); anomaly detection as alerts (the
probable cause compares metrics to their recent range as a fact, it never opens an incident).

## Clarifications

### Session 2026-10-28

- Q: What goes into the first AI spec? → A: everything ADR-0016 lists except the health report's
  "Enhanced" text: the provider screen, the probable cause, the incident summary, rewriting drafts and
  the MCP server.
- Q: Does a probable cause exist with no provider? → A: yes. Rules find the candidates (dependencies
  that failed first, configuration changes near the opening, metrics out of their range); with a
  provider, the model writes the cause from the same facts and the bundle.
- Q: What may the MCP server do? → A: read, write knowledge as drafts, and also act (acknowledge an
  incident, start or end maintenance), only with a token allowed to write, each action audited under
  the token.
- Q: Where does it run first? → A: the maintainer switches it on in production with the AI gateway as soon
  as it is merged, automatic features included.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - The probable cause, with no AI (Priority: P1)

At 02:14 the web check of the wiki fails. Two minutes earlier the database host it runs on had its
memory hit 99% and its PostgreSQL unit failed; an hour before, someone changed the wiki's check
timeout. Nobody declared the dependency. The incident page and the Telegram message say: "Probable
cause: db-01 opened an incident 2 minutes earlier (systemd unit failed); also: memory on db-01 at
99%, above its range of the last 7 days; check timeout changed by alex at 01:10." The person on call
goes straight to the database.

**Why this priority**: it is what Principle VII aspires to ("the notification names the probable
root cause"), it works on day one with nothing to set up and no data leaving the server, and it is
the set of facts every AI feature then reads.

**Independent Test**: in a lab with no AI provider, make a host fail and, two minutes later, a check
on another host that does not declare the dependency; the check's incident shows the host's incident
as its first candidate, on the page and in the Telegram message.

**Acceptance Scenarios**:

1. **Given** an incident opening, **When** Epiak looks for its probable cause, **Then** it gathers
   candidates of four kinds and ranks them in this order: (a) incidents on the object's dependencies,
   direct or through the chain, open or opened in the 30 minutes before; (b) other incidents opened in
   the 10 minutes before on any object, nearest in the dependency graph first; (c) configuration
   changes in the audit log in the 60 minutes before, on the object, its checks, its dependencies,
   or server-wide settings; (d) metrics of the object's host (or the host the object runs on) that
   left the range they had over the previous seven days, in the hour before the opening.
2. **Given** candidates were found, **Then** the first one is the probable cause and the next ones (at
   most four) are listed as "also"; each one says what it is, when it happened and why it was picked,
   with a link to it (the other incident, the audit entry, the chart at that moment).
3. **Given** no candidate was found, **Then** nothing is shown and nothing is added to the message:
   Epiak never writes "unknown cause".
4. **Given** the incident's opening message, **When** it is sent, **Then** it carries the probable
   cause line if one was found within two seconds of the opening; the search never holds the message
   back longer than that.
5. **Given** an incident whose impacted objects are already its own dependents (spec 002), **Then**
   the probable cause is about the incident's root, not about its impacted objects.
6. **Given** the incident page, **When** it is opened later, **Then** the candidates are the ones
   found at the opening, kept with the incident, not recomputed from today's data.

---

### User Story 2 - Set up a provider and see what it will send (Priority: P1)

An administrator opens Settings › AI, picks "OpenAI-compatible", types the address of their proxy, the
key and a default model, and presses Test: the model answers in 1.8 s with 41 tokens. Before switching
on the probable cause, the screen shows the exact request that would be sent for the most recent real
incident: the instructions and the bundle, word for word. They switch it on for the probable cause
and the summary, leave draft rewriting off, and choose a cheaper model for the probable cause.

**Why this priority**: nothing else in this spec calls a model until this exists, and Principle VI
asks that nothing leaves the server before an administrator saw it and chose it.

**Independent Test**: on a fresh installation, check that no request leaves for any model; configure
a provider pointing at a local test model; press Test; open "what would be sent" for one feature and
compare it byte for byte with what the test model receives when the feature runs.

**Acceptance Scenarios**:

1. **Given** a fresh installation, **Then** no provider is set, every AI feature is off, and Epiak
   makes no call to any model.
2. **Given** Settings › AI, **When** an administrator chooses a kind (Ollama, or OpenAI-compatible),
   **Then** the screen asks only for that kind's fields: an address (Ollama prefilled with the local
   default) and, for OpenAI-compatible, a key and a default model.
3. **Given** a saved key, **Then** the screen and the API only say whether a key is set; the key is
   never shown again, never logged and never exported.
4. **Given** Test, **When** pressed, **Then** a fixed harmless prompt is sent and the screen shows the
   model's name, the answer time and the tokens used, or the provider's error in plain words.
5. **Given** a feature (probable cause, incident summary, draft rewriting), **Then** it has its own
   switch, its own model (the default model unless chosen), and its own "Include raw metrics" option,
   off by default, which says it raises the cost.
6. **Given** a feature off, **When** an administrator opens "what would be sent", **Then** the screen
   shows the exact request for the most recent incident the feature would have run on, including the
   raw metrics when that option is on, before the switch can be turned on.
7. **Given** the month so far, **Then** the screen shows, per feature, the calls made, the tokens in
   and out, and the failures; and the provider's last failure with its time, if any.

---

### User Story 3 - The model writes the cause (Priority: P2)

With the probable cause switched on, the wiki incident opens, the Telegram message goes out at once
with the rules' line, and 20 seconds later the same message gains one sentence written by the model:
"The wiki's check timed out because PostgreSQL on db-01 was killed for lack of memory; the timeout
change at 01:10 is unrelated." The person who took the incident marks it 👍 when it closes. A month
later Insights says the model's cause was right 14 times out of 17, and the rules' alone 9 out of 15.

**Why this priority**: it is the most useful thing a model adds at 3 a.m., and the ratings say
whether it is worth paying for; it builds on stories 1 and 2.

**Independent Test**: with a test model that answers a known sentence, open an incident; the message
is sent before the model answers, then edited with the sentence; rate it; Insights counts it.

**Acceptance Scenarios**:

1. **Given** the feature on and an incident that matters opening (the drafter's filter of ADR-0015
   applied at opening: not in maintenance, not impacted, not merged), **Then** Epiak asks the model for
   the cause with the incident's bundle, which carries the rules' candidates.
2. **Given** the model answers, **Then** the incident page shows its text as the probable cause,
   marked as written by that model, with the rules' candidates still listed below as the evidence; and
   the opening message is edited to add it, without a new message.
3. **Given** the model fails or is slow, **Then** the message has already gone with the rules' line,
   the incident goes on unchanged, and the failure is recorded (ADR-0016).
4. **Given** an incident with a probable cause shown (rules' or model's), **When** an operator or
   administrator rates it 👍 or 👎, **Then** the rating is stored with the incident, the cause's
   source (rules or which model) and who rated it; a later rating by someone else replaces it, and the
   timeline says so.
5. **Given** Insights over a period, **Then** it shows the probable cause's hit rate (👍 over rated)
   split by source, with the number rated and the number not rated.

---

### User Story 4 - The postmortem writes itself (Priority: P2)

The NAS outage of last night closes. The next morning To review holds the usual resolution draft and,
beside it, a postmortem draft written by the model: what failed, what was impacted, what was done,
what fixed it, with the timeline facts it used. The person on call corrects one sentence and confirms
it. Another draft from the same morning reads badly; they press "Rewrite with AI", compare the
proposal with the original side by side, and take it.

**Why this priority**: it turns the knowledge base from "people have to write" into "people only
have to read and confirm", which is when it really fills up; it builds on spec 009 and story 2.

**Independent Test**: with the summary feature on and a test model, resolve an incident that matters;
a postmortem draft appears in To review, linked to the incident, naming the model; rewrite another
draft and accept the proposal; the draft keeps its status and its subjects.

**Acceptance Scenarios**:

1. **Given** the summary feature on, **When** an incident that matters is resolved (the drafter's
   filter of ADR-0015), **Then** the model is asked for a summary from the incident's bundle and the
   answer becomes a draft entry of type postmortem in To review, with the incident and its objects as
   subjects and the model named.
2. **Given** a summary call fails, **Then** no postmortem draft is written, the resolution draft of
   spec 009 is written as always, and the failure is recorded.
3. **Given** draft rewriting on, **When** someone with the right to edit a draft presses "Rewrite with
   AI", **Then** the model gets the draft's current text and the bundle of its first subject, and the
   proposal is shown beside the current text; nothing changes until the person accepts it.
4. **Given** a proposal accepted, **Then** the draft takes the new text, stays a draft, records the
   model as having written it, and the audit log names the person who accepted.
5. **Given** a feature off, **Then** its button is not shown, and the API refuses the call saying the
   feature is off.

---

### User Story 5 - An assistant reads Epiak and acts with permission (Priority: P3)

The maintainer connects their AI assistant to Epiak with an API token. They ask "what is open right
now and what fixed it last time?" and the assistant reads the open incidents, their bundles and the
knowledge entries. They ask it to acknowledge the NAS incident and put the NAS in maintenance for an
hour; it does, and the audit log shows both actions under the token's name.

**Why this priority**: it opens Epiak to every assistant without Epiak building a chat, but it is the
least needed to get value from the rest; it builds only on the public API.

**Independent Test**: switch the MCP server on, connect a standard MCP client with a read token, list
the tools and read an incident's bundle; try to acknowledge (refused); repeat with a read-write token
of an operator (done, audited under the token).

**Acceptance Scenarios**:

1. **Given** the MCP server off (the default), **When** a client connects, **Then** it is refused with
   a message saying an administrator must switch it on in Settings › AI.
2. **Given** the MCP server on, **When** a client connects with a valid API token, **Then** it can list
   and call the read tools: the overview's status, incidents (list and one, with its bundle), objects,
   a metric query within the query limits, the Insights aggregates, knowledge search and one entry.
3. **Given** a token that may write knowledge through the API (read-write, owner an operator or
   administrator), **When** the client writes a knowledge entry, **Then** it lands as a draft in To
   review, with the token's owner and the model the client names; a read token cannot write it.
4. **Given** a token whose scope is read-write and whose owner may operate, **Then** the client may
   also acknowledge an incident and start or end maintenance; every such action is in the audit log
   under the token, as the same action through the API would be.
5. **Given** a read-only token, or a token of a viewer, **Then** the acting tools are not listed, and
   calling one is refused saying the token may only read.
6. **Given** the MCP server, **Then** it never calls a model itself and costs nothing when unused.

---

### Edge Cases

- **Incident storm**: fifty incidents open in a minute. Rules run for each (cheap); model calls run at
  most two at a time and wait in a queue of at most fifty; past that, the oldest automatic call is
  skipped and recorded as skipped. Impacted and merged incidents never cost a call (spec 002, ADR-0015).
- **Provider down**: every call fails fast after the timeout and one retry (ADR-0016); Settings › AI
  shows the failure and since when; the next incident tries again; notifications never wait.
- **Model answers in the wrong shape**: an empty answer, or one longer than the field allows, is
  discarded and recorded as a failure; a long one is cut at the limit only where the field says so.
- **Model answers something unsafe to show**: the text is shown as plain text, never as markup or
  links that run anything.
- **Key changed while calls are queued**: queued calls use the new key; a call in flight finishes with
  the old one.
- **Provider removed**: every feature switches off, queued calls are dropped, usage history stays.
- **Incident resolved before the model's cause arrives**: the cause is still stored and shown; the
  opening message is still edited, since it is the incident's thread.
- **Telegram message deleted by the chat**: the edit has nothing to do and is not an error.
- **No recent incident for "what would be sent"**: the screen says there is none yet and shows the
  request built for an example incident, as the message templates' preview does (spec 006).
- **Metric missing for the range comparison**: a host with less than one day of history gives no
  metric candidates; a host without an agent or exporter gives none.
- **Rating changed**: the latest rating counts; Insights counts each incident once.
- **The MCP client asks for too much**: metric queries keep the API's query limits; lists are paged
  as in the API; a client cannot read secrets, since the API never returns them.
- **Draft confirmed while a rewrite is in flight**: the proposal arrives for an entry that is no
  longer a draft and is discarded, with a note on the screen.

## Requirements *(mandatory)*

### Functional Requirements

**Provider and features (ADR-0016)**

- **FR-001**: Epiak MUST make no model call until an administrator configures a provider and switches
  a feature on; every feature MUST be off by default.
- **FR-002**: An administrator MUST be able to configure one provider in Settings › AI, the API and
  the configuration file: kind (Ollama or OpenAI-compatible), address, key (OpenAI-compatible only)
  and default model; and remove it.
- **FR-003**: The key MUST be sealed at rest and MUST NOT appear in any API response, log, export,
  bundle or audit entry; the API MUST only say whether it is set.
- **FR-004**: A Test action MUST send a fixed prompt and report the model, the answer time and the
  tokens, or the error.
- **FR-005**: Each of the three model features (probable cause, incident summary, draft rewriting)
  MUST have its own switch, model (defaulting to the provider's) and "Include raw metrics" option (off
  by default, with a cost warning), as ADR-0016 defines the raw metrics.
- **FR-006**: For each feature, the screen MUST show the exact request that would be sent for the most
  recent incident it would have run on, or an example incident when there is none, before and after it
  is switched on.
- **FR-007**: Every call MUST be recorded with feature, model, trigger (automatic, or the person), the
  object or incident, tokens in and out, duration and outcome (done, failed with reason, skipped); not
  the prompt or the answer text.
- **FR-008**: Settings › AI MUST show this month's calls, tokens and failures per feature, and the
  provider's last failure with its time.
- **FR-009**: A call MUST time out after 60 seconds, be retried once, and never delay or block a
  notification or the incident engine.
- **FR-010**: Automatic calls MUST run at most two at a time with a queue of at most fifty; when the
  queue is full, the oldest automatic call is skipped and recorded as skipped. Calls a person asked
  for go before automatic ones.
- **FR-011**: Only the context bundle (plus raw metrics when that option is on) and the feature's
  fixed instructions MUST leave the server.
- **FR-012**: A model MUST answer in the installation's language for stored text, as drafts are
  written (ADR-0015).
- **FR-013**: Text written by a model MUST be marked everywhere it shows with the model that wrote
  it, and shown as plain text.

**Probable cause**

- **FR-014**: When an incident opens, Epiak MUST search for probable cause candidates of the four
  kinds and in the order of User Story 1, scenario 1, with no provider needed.
- **FR-015**: The candidates MUST be stored with the incident when found, at most five, each with its
  kind, a short description, its time and a link to its evidence; they MUST NOT be recomputed later.
- **FR-016**: A metric candidate MUST name the series, its value in the hour before the opening and
  the range it had over the previous seven days, both read as 15-minute values; it MUST use only the
  series of the host's charts in its monitoring package (spec 005: CPU, memory, swap, load, disk,
  network for Linux).
- **FR-017**: The candidates MUST join the context bundle in its `signals` section, under a new
  `probable_cause` sub-section, without changing the bundle's other sections.
- **FR-018**: The opening message MUST carry the first candidate when found within two seconds of
  the opening, through a new template variable for the cause that is empty when there is none; the
  default opening templates MUST show it only when it is not empty.
- **FR-019**: With the probable cause feature on and an incident that matters, Epiak MUST ask the
  model for the cause; its answer MUST be stored with the incident, shown as the probable cause with
  the rules' candidates below it, and added to the opening message by editing it.
- **FR-020**: Operators and administrators MUST be able to rate the probable cause shown 👍 or 👎;
  the rating MUST store the source (rules, or the model), the person and the time; the latest rating
  replaces the previous one and both are in the incident's timeline.
- **FR-021**: Insights MUST show the probable cause's hit rate over its period, split by source, with
  the numbers rated and not rated.

**Incident summary and rewriting**

- **FR-022**: With the summary feature on, when an incident that matters is resolved, Epiak MUST ask
  the model for a summary and store the answer as a draft entry of type postmortem in To review, with
  the incident and its objects as subjects and the model named.
- **FR-023**: A failed summary MUST leave no partial draft; the resolution draft of spec 009 MUST be
  written as always.
- **FR-024**: With draft rewriting on, anyone allowed to edit a draft MUST be able to ask for a
  rewrite and see the proposal beside the current text; the draft MUST change only when they accept.
- **FR-025**: An accepted rewrite MUST keep the entry a draft, keep its subjects and type, record the
  model, and audit the person who accepted.

**MCP server**

- **FR-026**: Epiak MUST serve a Model Context Protocol endpoint on its own address, off by default,
  switched by an administrator in Settings › AI; when off, it MUST refuse clients with a message
  saying so.
- **FR-027**: The MCP endpoint MUST authenticate with the API tokens of the public API and MUST offer
  only what the public API already offers, with the same permissions, limits and audit.
- **FR-028**: The read tools MUST cover the overview's status, incidents (list and one, with its
  bundle), objects, metric queries within the query limits, the Insights aggregates, knowledge search
  and one entry.
- **FR-029**: Writing a knowledge entry through MCP MUST always create a draft, with the token's owner
  and the model the client names, and needs the same permission as writing one through the API.
- **FR-030**: Acknowledging an incident and starting or ending maintenance MUST be offered only to
  tokens whose scope is read-write and whose owner may operate, and MUST be audited under the token.
- **FR-031**: The MCP server MUST NOT call a model itself.

**Everywhere**

- **FR-032**: Every screen of this spec MUST follow `docs/design/DESIGN.md`; every new write in the
  API MUST have its screen (spec 006's test); the MCP endpoint's acting tools MUST each map to an
  action that already has a screen.
- **FR-033**: Every new user-facing string MUST exist in English and Brazilian Portuguese; the
  instructions sent to a model MUST ask for the installation's language.
- **FR-034**: Changes to the provider, the features and the MCP switch MUST be audited, without the
  key.
- **FR-035**: The guide MUST explain, in both languages, how to set up a provider (Ollama and an
  OpenAI-compatible one), what each feature sends and costs, how the probable cause is found without
  AI, and how to connect an MCP client.

### Key Entities

- **AI provider**: kind, address, sealed key, default model; at most one.
- **AI feature setting**: one per model feature: switch, model, raw metrics option.
- **AI call record**: feature, model, trigger, incident or entry, tokens in and out, duration, outcome
  and reason, time. Kept as long as incidents' history.
- **Probable cause**: belongs to an incident: up to five rule candidates (kind, description, time,
  evidence link), the model's text and model when there is one.
- **Cause rating**: belongs to an incident: 👍 or 👎, the source rated, who, when.
- **MCP switch**: on or off, with who changed it.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: With AI switched off, an installation behaves as before this spec, except for the
  probable cause, and makes zero requests to any model, checked by a test that fails on any outgoing
  model request.
- **SC-002**: In a lab scenario where a host fails and a check on another host fails two minutes
  later, the check's incident names the host's incident as its probable cause, with no provider.
- **SC-003**: With a provider that never answers, opening messages are sent as fast as with AI off:
  never more than two seconds later than without the probable cause.
- **SC-004**: An administrator sets up a provider, tests it and switches on the probable cause in
  under 3 minutes, having seen the exact request it will send.
- **SC-005**: The request "what would be sent" shows is identical, byte for byte, to what the
  provider receives for the same incident.
- **SC-006**: On the lab's real incidents, with the AI gateway and with a local model, the model's cause and
  summary are rated useful by the maintainer for at least two thirds of the incidents tried; the
  result is recorded in the spec's pull request.
- **SC-007**: A standard MCP client connects with an API token, reads an incident's bundle, and,
  with a read-write token of an operator, acknowledges it; with a read token it cannot.
- **SC-008**: The server stays within the resource budget of ADR-0011 with every feature on, on the
  standard and small profiles; an incident storm of 50 incidents never holds more than two calls in
  flight.

## Assumptions

- "Incidents that matter" are the drafter's filter of ADR-0015, applied at the opening for the cause
  (only what is known then: not in maintenance, not impacted, not merged) and at the resolution for
  the summary (the full filter).
- The range comparison of metric candidates (seven days of the series' own minimum and maximum, from
  the rollups) is a fact attached to an incident, not anomaly detection: it never opens an incident or
  alerts, so the constitution's "anomaly detection, maybe later" stays untouched.
- The rules' windows (30 minutes for dependencies, 10 minutes for other incidents, 60 minutes for
  configuration changes, one hour for metrics, two seconds for the opening message) are defaults fixed
  in this version, not settings; they are revisited if the ratings show they miss.
- A postmortem draft sits beside the resolution draft of spec 009 for the same incident; To review
  already groups by incident.
- AI call records are kept as long as the history of incidents (ADR-0007).
- The MCP endpoint speaks the current stable version of the Model Context Protocol over HTTP on the
  server's own address and TLS; no separate port, process or binary (Principle II).
- After merge, the maintainer switches the features on in production with the AI gateway (`qwen3-max`);
  the lab runs of SC-006 use the AI gateway and a local model.
