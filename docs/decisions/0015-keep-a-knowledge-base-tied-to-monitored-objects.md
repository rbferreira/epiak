---
status: accepted
date: 2026-10-24
decision-makers: maintainer
---

# Keep a knowledge base of typed entries tied to monitored objects, read by AI through one context bundle

## Context and Problem Statement

Epiak knows what failed, when, and what depended on it (ADR-0005, spec 002). It does not know what a
team learned while fixing it: what the cause was, what fixed it, which runbook applies, which
problem is known and has a workaround. That knowledge lives in people's heads, in chat history, or in
a wiki nobody opens at 3 a.m. The next time the same host fails, the person on call starts from zero.

The advanced mode in the backlog (*Advanced mode: insights, knowledge and AI*) depends on this
knowledge: "last time, this fixed it", runbooks on incidents, the incident summary, the probable
cause, the native MCP server. AI features in particular are only as good as what they are given to
read. If each feature assembles its own context, models get different facts in different shapes, and
nothing they learn is kept.

So two things are decided here, before any spec that reads or writes knowledge:

1. **Where and how the knowledge is kept**, so people and models read and write it in one organized,
   standard way.
2. **What a model is given to read**, so every AI feature, inside Epiak or through MCP, gets the same
   facts in the same shape.

The constitution bounds the answer: one binary and no mandatory external service (Principle II);
integrate with tools that already do a job well instead of rebuilding them (Principle IV); simple
outside, deep inside (Principle V); secrets never leave, and anything a model does is opt-in
(Principle VI). ADR-0007 already stores configuration and history in embedded SQLite through the
pure-Go driver `modernc.org/sqlite`.

## Decision Drivers

* Knowledge must work with AI switched off. A model makes it better; it is never required.
* What a model writes is never a fact until a person confirms it.
* Retrieval must answer "what do we know about **this** object and its neighbours?", which is an
  exact question, before "what text looks similar?".
* No new service and no new storage engine (Principle II); stays within ADR-0011.
* People who already keep notes elsewhere (wiki, Obsidian, basic-memory) can link to them and can
  take Epiak's knowledge out as plain files (Principle IV).
* Knowledge has to be captured without asking anyone to remember to write it. A knowledge base
  nobody writes in is empty.
* One standard, versioned shape for everything a model reads.

## Considered Options

* **A. Typed entries in SQLite, linked to the objects Epiak already tracks, searched with SQLite's
  full-text search, and one context bundle for every reader**
* **B. Vector RAG**: entries and incidents embedded with a model, stored as vectors, retrieved by
  similarity
* **C. An external note system as the store** (a wiki, Obsidian, basic-memory): Epiak reads and
  writes through its API
* **D. A separate graph store** (an embedded graph database) for objects, dependencies and knowledge

## Decision Outcome

Chosen option: **A**. The dependency graph Epiak already keeps is the skeleton; knowledge entries
hang from it. Text search covers what the graph does not. Epiak keeps the **operational** knowledge
(what was learned about its objects) and **links** to longer documents that live elsewhere
(maintainer, 2026-10-24).

### Entries

An entry is one piece of knowledge, of one fixed type. v1 has five types. A new type needs an
amendment to this ADR, so that every reader can rely on the set.

| Type | Use | Fields besides the common ones |
|---|---|---|
| `resolution` | What fixed a problem | `symptom` (required), `cause`, `fix` (required) |
| `runbook` | What to do when something happens | `when` (required); then `steps` (Markdown) or `url` (a link to an external document), at least one |
| `known_issue` | A problem that is known and accepted for now | `symptom` (required), `workaround`, `until` (date, optional; after it the entry shows as expired) |
| `postmortem` | The account of one significant incident | `summary` (required), `impact`, `cause`, `fix`, `follow_ups` |
| `note` | Anything else worth knowing about an object | none (`body` only) |

Common fields of every entry:

| Field | Notes |
|---|---|
| `id` | integer, stable, never reused |
| `type` | one of the five |
| `title` | required, at most 200 characters |
| `body` | Markdown, optional, at most 20 000 characters |
| `status` | `draft`, `confirmed`, `archived` |
| `origin` | `person`, `mechanical` (written by Epiak from the timeline) or `ai` |
| `model` | provider and model name when `origin` is `ai`, otherwise empty |
| `subjects` | what the entry is about; see below; at least one |
| `incidents` | ids of the incidents it came from, possibly empty |
| `created_by`, `created_at`, `confirmed_by`, `confirmed_at`, `updated_by`, `updated_at` | |
| `version` | integer for optimistic concurrency: an update with a stale version is refused |

**Subjects** are the links that make the knowledge a graph. A subject is one of:

- an object key, exactly as spec 002 research R2 defines it (`host:web-01`, `check:42`,
  `target:pve`, `epiak:backup`);
- a label, `label:<key>=<value>` (for example `label:role=db`), so one runbook covers every host
  with that label;
- `epiak:any`, for knowledge about the whole installation.

An entry's subjects are stored in their own table, one row per subject, indexed by subject. When an
object is removed, its subjects stay as text; the entry is kept and shows the object as removed.

### Where it is stored

- In the SQLite database of ADR-0007, in new tables behind the `internal/db` boundary. It is part of
  the automatic backup and the manual backup like the rest of the database.
- Text search with **SQLite FTS5** over `title`, `body` and the type's text fields, with the
  `unicode61` tokenizer and `remove_diacritics 2`, so `manutencao` finds `manutenção`. FTS5 is
  compiled into `modernc.org/sqlite`; this was checked on v1.60.1, the version Epiak uses
  (2026-10-24). If an upgrade of the driver drops it, the build fails (see *Confirmation*).
- Knowledge is **not** deleted by the history retention of ADR-0007. It outlives the incidents it
  came from; an incident id whose incident was deleted is kept and shown as "no longer in history".
- No edit history beyond the audit log, which records who created, edited, confirmed, archived or
  discarded each entry and when. Epiak is not a wiki: long, versioned documents belong to the tool
  that already does that, and a runbook links to them with `url`.

### How knowledge is captured: the review queue

When an incident is resolved, Epiak writes a **draft** for it, unless it is filtered out. Drafts wait
in a **To review** list. The list exists with AI switched off (maintainer, 2026-10-24).

1. **Filtered out** (no draft): micro-outage incidents; incidents opened during maintenance and never
   notified; incidents merged into another; incidents ended because their object was removed or its
   data stopped; and incidents shorter than the **draft threshold** (default 5 minutes, adjustable,
   0 to 24 hours) that nobody acknowledged and on which no action was run.
2. **Grouped**: at most one pending draft per root object. A qualifying incident on an object that
   already has a pending draft is added to that draft's `incidents` and its text is rewritten, instead
   of starting a new draft.
3. **Written**:
   - Always, a **mechanical** draft of type `resolution` from the timeline: the object, how long it
     was down, what was impacted, who took it, which actions ran and when, when it recovered. `symptom`
     comes from the failure reason; `cause` and `fix` are left for the person, except that an action
     run just before the recovery is proposed as the `fix`.
   - With an AI provider switched on, the model rewrites that draft from the context bundle (below),
     and the entry records `origin: ai` and the model. If the call fails, the mechanical draft stays.
4. **Reviewed**: an operator or administrator confirms the draft as is, edits and confirms it (and may
   change its type, for example to `postmortem` or `known_issue`), or discards it. Nothing in the
   queue expires; the filter and the grouping keep it short. The overview shows the number of drafts
   waiting, in neutral color, as it is not a problem (ADR-0014).

People can also create any entry directly, from the object page, the incident page or the knowledge
screen, as `confirmed` at once.

### Who can do what

| Role | Read entries | Create, edit, archive | Confirm or discard drafts |
|---|---|---|---|
| viewer | yes | no | no |
| operator | yes | yes | yes |
| administrator | yes | yes | yes |
| an AI (inside Epiak or through MCP) | yes, `confirmed` only | creates **drafts** only | never |

A model can never confirm, edit a confirmed entry, archive or delete. Through the MCP server, a model
creates a draft with the same queue and the same review as any other draft; the audit log records the
API token it used.

### Retrieval

To gather the knowledge for an incident or an object, Epiak ranks `confirmed` entries in this order,
and keeps at most 10:

1. entries whose subject is the object itself (for an incident, its root object);
2. entries whose subject is one of the object's labels;
3. entries whose subject is a direct neighbour in the dependency graph: the objects it depends on, its
   direct dependents, and for an incident its impacted objects;
4. full-text matches against the incident's failure reason or the object's name, filling the
   remaining places.

Within each rank, `known_issue` entries not expired come first, then by most recently confirmed.
`known_issue` entries past their `until` date, drafts and archived entries are never retrieved.
Every retrieved entry carries the reason it was retrieved (`subject`, `label`, `neighbour` or
`text`), so a person and a model both see why it is there.

### The context bundle

One document that says everything Epiak knows about an incident or an object. **Every** AI feature
reads it, and the MCP server serves it; no feature builds its own context.

- **Endpoints** (public, versioned API; Principle III):
  `GET /api/v1/context/incidents/{id}` and `GET /api/v1/context/objects/{key}`. Readable by every
  signed-in role and by API tokens.
- **Formats**: JSON (`application/json`) and Markdown (`?format=markdown`), with the same content.
  The Markdown form is what is sent to models; the JSON form is for programs.
- **Schema id**: every bundle starts with `"schema": "epiak.context/v1"`. A field is never removed or
  renamed within `v1`; a breaking change makes `v2`, served alongside `v1` for at least one minor
  release.
- **Sections**, in this order:

  | Section | Content |
  |---|---|
  | `subject` | the object (key, kind, name, state, labels, package) or the incident (id, severity, state, reason, opened, acknowledged by and when, resolved) |
  | `dependencies` | the objects it depends on and its direct dependents, with their states |
  | `timeline` | for an incident: its events and impacted objects |
  | `history` | the last 5 incidents of the same object within 90 days, each with its duration and the resolution entries linked to it |
  | `knowledge` | the retrieved entries, ranked, each with its retrieval reason |
  | `signals` | facts other features add later (events on charts, metrics that moved, read-only diagnostics). Empty in the first implementation; each later spec adds its own sub-section without changing the others |

- **Size**: at most 32 000 characters in the Markdown form. When over, Epiak drops, in order: the
  `body` of `note` entries, then the lowest-ranked entries, then the oldest `history` items, and says
  in the bundle what was left out.
- **Never in a bundle**: secrets of any kind (Principle VI), check parameters that can carry them
  (HTTP headers, authentication, bodies), API tokens, users' e-mail addresses. A bundle names people
  only by their Epiak user name, as the timeline already does.
- **Language**: field names in English; text as written by whoever wrote it; Epiak's own sentences in
  the installation's language.

### Export and import as files

- **Export** writes a `.tar` of Markdown files, one per entry, at
  `knowledge/<type>/<id>-<slug>.md`. The front matter (YAML) carries every common and type field
  except `body`, which is the file's text. Confirmed entries by default; drafts and archived ones if
  ticked. This is what someone takes to Obsidian, basic-memory or Git.
- **Import** reads such a file and first shows the difference, as the configuration import of
  ADR-0007 does: what is added and what is changed. Entries are matched by `id`; a file without `id`
  is a new entry. Imported entries keep their `status`, so an import never turns a draft into a
  confirmed entry. Applied in one transaction, all or nothing. Administrators only; recorded in the
  audit log.
- Export and import are API endpoints, and the UI uses them.

### Non-goals

- **Vector embeddings.** Not in this decision. If the ranking above proves too weak, a later ADR may
  add opt-in embeddings computed by the user's chosen provider. They would be an extra signal in rank
  4, never a replacement for the graph.
- **A wiki**: attachments, page hierarchy, version history and diffs, rich editing. A runbook links to
  the wiki instead.
- **Reading an external note system** (option C). Links only.
- **Automatic confirmation** of anything a model writes, at any confidence.
- **Per-entry permissions.** Every signed-in role reads all knowledge; there is no multi-tenancy.

### Consequences

* Good, because the knowledge base works for someone who never switches AI on: mechanical drafts and
  the queue capture what happened, and people add the why.
* Good, because every model, inside Epiak or through MCP, reads the same bundle in the same shape,
  and what a model writes enters the same queue as everything else. This is what keeps AI use
  organized and standard.
* Good, because the dependency graph and the knowledge graph are one thing: no second store to keep
  in step, and retrieval for an incident is a few indexed lookups.
* Good, because FTS5 is already in the driver: no new dependency and no new license.
* Good, because the knowledge leaves Epiak as plain Markdown files whenever someone wants it to.
* Bad, because the queue needs someone to review it. Mitigation: the filter and the grouping keep it
  short, and the overview shows the count. If it still grows, the backlog has the answer the
  maintainer set aside: expiring drafts (2026-10-24).
* Bad, because text search finds words, not meaning: a note that says "disk full" is not found by "no
  space left". Accepted: graph links carry most of the retrieval; embeddings stay possible later
  without changing the bundle.
* Bad, because a fixed set of five types will not fit every team. Accepted for one standard shape that
  models and people can rely on; `note` takes what does not fit, and a new type needs an amendment.
* Bad, because the knowledge outlives the history retention and can grow without bound. At about
  20 KB per entry at most, 10 000 entries are under 200 MB; the budget benchmark of ADR-0011 includes
  a knowledge base of that size.
* Follow-up work:
  - A spec for the knowledge base: the tables, the queue, the knowledge screen, the entries on object
    and incident pages, "last time, this fixed it" in Telegram messages, export and import.
  - The context bundle endpoints and their Markdown rendering, in that same spec.
  - An ADR on AI providers (Ollama and a custom OpenAI-compatible endpoint, from the backlog), before
    any spec that calls a model.
  - The MCP server spec serves the bundle and the knowledge search, and creates drafts only.
  - `docs/what-makes-epiak-different.md`: add the knowledge base once its spec is accepted.

### Confirmation

- A build test fails if `modernc.org/sqlite` cannot create an FTS5 table with the `unicode61
  remove_diacritics 2` tokenizer.
- A test resolves incidents of every kind and checks the filter: no draft for micro-outages,
  maintenance, merged, removed, no data, or short unattended incidents; a draft otherwise; one draft
  per object while one is pending.
- With no AI provider configured, every qualifying incident still produces a mechanical draft.
- A test with a fake provider that returns an error keeps the mechanical draft and records nothing as
  `ai`.
- Requests with an API token or an AI origin can create drafts and are refused when they try to
  confirm, edit a confirmed entry, archive or delete.
- A retrieval test with entries at each rank returns them in the documented order with their
  reasons, never returns drafts, archived or expired entries, and stops at 10.
- A bundle test builds a bundle for an object whose checks carry HTTP authentication headers and
  finds no secret in either format; another checks the `schema` field and the 32 000-character limit
  with the documented drop order.
- Export followed by import of the same file shows no difference; an import that fails halfway
  changes nothing; an imported draft stays a draft.
- The ADR-0011 benchmark runs with 10 000 entries and stays within the budget.

## Pros and Cons of the Options

### A. Typed entries in SQLite, linked to objects, FTS5, one context bundle

* Good, because it adds nothing to install and reuses the database, the backup, the audit log and the
  object keys Epiak already has.
* Good, because retrieval follows the dependency graph, which answers the exact question an incident
  asks, and explains why each entry was chosen.
* Good, because it works fully without AI.
* Bad, because text search misses synonyms; graph links and later embeddings cover that.
* Bad, because fixed types are a constraint on teams; it is also what makes the knowledge standard.

### B. Vector RAG

* Good, because it finds entries by meaning, not words.
* Bad, because it needs an embedding model available at all times, which makes AI a requirement for
  the knowledge base itself, against the opt-in rule of the backlog and Principle VI.
* Bad, because similarity is the wrong first question for an incident: the knowledge about **this**
  host matters more than knowledge about a similar sentence, and similarity does not explain why an
  entry was chosen.
* Bad, because changing the embedding model means recomputing every vector, and vectors add storage
  that ADR-0011 would have to absorb.
* Kept as a possible later signal (see *Non-goals*), not as the base.

### C. An external note system as the store

* Good, because people keep using the tool they already like, and Epiak stores nothing new.
* Bad, because each tool has its own API: Epiak would need one adapter per tool, and someone with no
  such tool would have no knowledge base at all, against "the basics work with defaults" (Principle
  V).
* Bad, because the knowledge would not be tied to object keys, so retrieval by object and neighbour
  would depend on naming conventions in someone else's tool.
* Rejected by the maintainer (2026-10-24). Its good part is kept: runbooks can link out, and export
  produces files those tools read.

### D. A separate graph store

* Good, because graph queries of any depth are natural in a graph database.
* Bad, because the dependency graph already lives in SQLite (spec 002); a second store would duplicate
  it and need keeping in step.
* Bad, because it adds an engine to the binary and to the budget of ADR-0011 for queries that stop at
  one hop.

## More Information

- Interview with the maintainer, 2026-10-24: Epiak keeps operational knowledge and links to the rest
  (not a wiki, not an external store); knowledge is captured by a review queue of drafts written when
  incidents resolve; the queue is kept short by filtering and grouping, not by expiry; the queue and
  its mechanical drafts exist with AI switched off.
- Backlog: *Advanced mode: insights, knowledge and AI* in `docs/backlog.md`.
- Related: ADR-0005 (incidents and dependencies), ADR-0007 (SQLite, backup, import and export),
  ADR-0011 (budget), ADR-0014 (visual language), spec 002 research R2 (object keys).
