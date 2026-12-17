# Research: AI assistance

Decisions taken while planning spec 010. ADR-0016 already decides the provider model, what leaves the
server, the timeout and retry, what is recorded and the raw metrics window; this file only settles how.

## R1. One client for both kinds of provider

- **Decision**: one small client in `internal/ai` speaking the OpenAI chat-completions protocol with
  `net/http` and `encoding/json`: `POST {base}/chat/completions` with `model`, `messages` (one system
  message with the feature's fixed instructions, one user message with the bundle) and
  `temperature: 0.2`; the answer's `choices[0].message.content` and `usage.prompt_tokens` /
  `usage.completion_tokens`. Ollama is the same client with the base `http://localhost:11434/v1` and
  no `Authorization` header. 60 s timeout per attempt, one retry on a network error, a timeout, 429
  or 5xx, none on other 4xx (a wrong key does not get better by asking twice).
- **Rationale**: ADR-0016 ("one code path, no SDK"); a self-hosted OpenAI-compatible gateway, vLLM, LM Studio and llama.cpp's server
  all speak it. No `response_format` and no tool calls: not every compatible server supports them.
- **Alternatives**: an SDK (a dependency for one request type); Ollama's native `/api/chat` (a second
  code path).

## R2. Structured answers without structured-output support

- **Decision**: features that need fields (the summary's postmortem fields, a rewrite's title, body and
  fields) ask for a single JSON object in the instructions and the server parses it leniently: the
  first `{` to the last `}`, code fences removed. If it does not parse, the summary keeps the whole
  answer as its `summary` field; a rewrite proposal keeps it as the body. The probable cause asks for
  plain text, at most 600 characters, and is cut at a sentence end past that.
- **Rationale**: works with any model, including small local ones; an unparseable answer degrades to
  text instead of failing the feature. How often each model answers valid JSON is recorded in the lab
  run of SC-006.
- **Alternatives**: `response_format: json_object` (refused or ignored by several compatible servers).

## R3. Where the provider and features live

- **Decision**: new tables (migration `0008_ai.sql`): `ai_provider` (one row), `ai_features` (one row
  per feature), `ai_calls`, `incident_causes`, `cause_ratings`, `ai_summary_cursor`. The key is sealed
  with the existing `secrets.Sealer` (associated data `ai/provider`). The MCP switch is a new setting,
  `mcp_enabled`, in the existing settings (spec 006's Server screen keeps showing the other ones; the
  switch shows in Settings › AI). The configuration export carries the provider and features with the
  key as a placeholder, as spec 005 does for Proxmox tokens.
- **Rationale**: one row tables with versions fit spec 006's conflict handling; the sealer and the
  placeholder rule already exist.
- **Alternatives**: everything inside the settings JSON (no per-feature versions; the key would need
  its own sealing path anyway).

## R4. The call queue

- **Decision**: `ai.Runner` holds a bounded queue (50) and two workers. A call a person asked for
  (Test, a rewrite, a preview needs no call) goes to the front; when the queue is full, the oldest
  automatic call is dropped and recorded as `skipped`. A changed provider applies to calls not yet
  started; removing the provider drops the queue. Every call, whatever its end, writes one `ai_calls`
  row.
- **Rationale**: FR-010 and the storm edge case; two workers keep a slow provider from piling up
  goroutines; nothing in the incident engine or the notifier waits on it.

## R5. Probable cause by rules

- **Decision**: a new package `internal/cause` computes the candidates when the engine reports an
  incident opened (the engine's existing observer, outside its lock), in its own goroutine, with a
  1.8 s budget for the metric part; the result is one `incident_causes` row. The four kinds, in rank
  order:
  1. **Dependency**: incidents open, or opened in the 30 minutes before, whose root is an ancestor of
     the incident's root in the engine's graph (`Graph()`), nearest first.
  2. **Nearby incident**: other incidents opened in the 10 minutes before, any object, ordered by
     distance in the dependency graph taken as undirected (unreachable last), then by time.
  3. **Change**: audit entries in the 60 minutes before whose object is the root, one of its checks
     (`check:<id>` on the same host), an ancestor, or whose action starts with `settings.`,
     `threshold.` or `package.`; logins and reads never count.
  4. **Metric**: for the root's host (or the host it runs on), each series of the host's package
     charts (spec 005), evaluated with a 15-minute window at 15-minute steps: the last hour against
     the previous seven days (ending an hour before the opening). A series counts when its last-hour
     maximum is above the seven-day maximum or its minimum is below the seven-day minimum, by more
     than 5% of that range. At most two metric candidates, largest excess first. A host with less than
     a day of data gives none.
  At most five candidates in all, kept as found (FR-015).
- **Rationale**: every input already exists (the graph, the incidents table, the audit log, the
  package charts and the rollups); the 15-minute step keeps a seven-day range query small (672 points
  per series) and reads rollups past the raw retention.
- **Alternatives**: recomputing on every page view (FR-015 says no, and it would change after the
  fact); per-hour-of-week baselines (the backlog's *Baseline band*, a later step).

## R6. The cause in the opening message

- **Decision**: the renderer gains a `Cause` hook beside `Knowledge` that fills `{probable_cause}`. For
  an opening, it waits for the incident's `incident_causes` row until the opening time plus 2 s, then
  renders with what it has (empty: the line is dropped, as the knowledge lines are). The default
  `opened` and `unstable` templates in both languages gain one line with `{probable_cause}`; custom
  templates are left as they are, and the variable is listed in the templates screen. When the model's
  cause arrives, the server queues a new delivery event `cause` for the incident: Telegram edits the
  opening message (keeping the resolved header or acknowledged line it already has); a webhook
  receives an event `cause` with the text. `cause` is an edit, not a template event.
- **Rationale**: messages are already rendered at send time and already edited on acknowledgement and
  resolution (spec 002), so this adds one variable and one edit, and no message of its own
  (Principle VII).

## R7. The model's cause, the summary and rewriting

- **Decision**:
  - **Cause**: after the rules' row is stored, if the feature is on and the incident matters at
    opening (not maintenance, not impacted, not merged, not a micro-outage, severity not Info), the
    runner gets a call with the bundle; its text is stored in `incident_causes` and the `cause` event
    is queued.
  - **Summary**: a summarizer beside the drafter of spec 009, with its own cursor over resolved
    incidents, applies `knowledge.Qualifies` and asks for a postmortem; the answer is written through
    a new `knowledge.Store.CreateByAI` (draft, origin `ai`, the model named, author "Epiak AI"). It
    never touches the resolution draft.
  - **Rewrite**: `POST /knowledge/{id}/rewrite` asks the model (front of the queue) and returns a
    proposal with an id, kept in memory for a day (an hour until #453); `POST /knowledge/{id}/rewrite/accept` with `rewrite`
    (that id) takes the proposal's text, which keeps the entry a draft and sets its model. The audit entry
    names the person.
- **Rationale**: reuses the drafter's cursor pattern, its filter and the store's draft rules; a
  proposal lost to a restart is simply asked again.

## R8. Ratings and Insights

- **Decision**: `POST /incidents/{id}/cause/rating` (`{"verdict": "up"|"down"}`), operators; one row per
  incident replaced by later ratings, with the source rated (`rules` or the model's name), and an
  incident timeline event `cause_rated`. Insights gains `probable_cause`: rated, right, not rated, by
  source (`rules`, `model`), over the period, counted per incident.

## R9. "What would be sent"

- **Decision**: `GET /ai/features/{feature}/preview` builds the exact request body the client would
  POST (instructions, bundle, raw metrics when on, model, temperature) for the most recent incident the
  feature would have run on (for rewriting: the most recent draft), or for the templates' example
  incident when there is none, and returns it as JSON plus the incident or entry it used. The client
  and the preview share one function that builds the body, so SC-005 is a test that compares the
  preview with what a fake provider receives.

## R10. The MCP server

- **Decision**: `POST /api/v1/mcp`, JSON-RPC 2.0 over the Streamable HTTP transport, answering every
  request with `application/json` (no server-sent events, no sessions); `GET` answers 405. Methods:
  `initialize` (protocol versions `2025-11-25`, `2025-06-18` and `2025-03-26`; the client's if supported,
  else the newest), `notifications/initialized`, `ping`, `tools/list`, `tools/call`. Each tool is a row
  of a table: name, description, input schema, and the public API route it calls. A call is executed
  in process against the server's own handler with the client's `Authorization` header, so permissions,
  limits, validation and audit are the API's by construction (FR-027). Bearer tokens only; sessions and
  panels are refused. `tools/list` hides the tools the token may not call. With `mcp_enabled` off,
  every request is refused (HTTP 403, error code `mcp_disabled`).
- **Tools**: `get_status`, `list_incidents`, `get_incident`, `get_incident_context`, `list_hosts`,
  `get_host`, `list_checks`, `query_metrics` (instant and range, through the Prometheus API),
  `get_insights`, `search_knowledge`, `get_knowledge_entry`, `create_knowledge_draft`,
  `acknowledge_incident`, `start_maintenance`, `end_maintenance`.
- **Spec 006's test**: `POST /mcp` is listed as a protocol endpoint, and a new test checks that every
  tool calls a route that exists and, if it writes, has a screen.
- **Rationale**: a dozen tools in a table, no SDK, no second auth path; any MCP client that speaks
  Streamable HTTP connects.
- **Alternatives**: the official Go SDK (a dependency, and sessions the server does not need); stdio
  (needs a process on the client's machine).

## R11. Instructions sent to the model

- **Decision**: fixed English instructions per feature, kept in `internal/ai/prompts.go`, each ending
  with "Answer in {language}." where the language is the installation's (FR-012, FR-033). They are part
  of what the preview shows. Plain text only: no Markdown, no links.

## R12. Screens

- **Decision**: Settings › AI (new section, administrators): provider form with Test, three feature
  rows (switch, model, raw metrics, "What would be sent"), this month's usage table, the MCP switch with
  the endpoint address and a client example. Incident page: a Probable cause block (model text with its
  model, then the candidates with links) and 👍 / 👎. Knowledge entry: "Rewrite with AI" with the
  proposal beside the text and Accept / Discard. Insights: a "Probable cause" figure with hit rate by
  source. All lazy where new; spec 006's form pieces.

## R13. Measurement

- **Decision**: the ADR-0011 benchmark gains a fake provider answering after a delay, every feature on,
  and a storm of 50 incidents; it asserts at most two calls in flight, the opening messages not later
  than 2 s, and memory and CPU within budget on the standard and small profiles. The rules' metric part
  is timed on the Pi profile.
