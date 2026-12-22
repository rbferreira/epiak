# Research: Knowledge base

ADR-0015 decides what the knowledge base is. These are the choices left to make it work inside
Epiak as it is today, each with what was weighed.

## R1. Tables and migration

**Decision**: one migration, `0005_knowledge.sql`, with five tables: `knowledge_entries`,
`knowledge_subjects`, `knowledge_incidents`, the FTS5 index `knowledge_fts`, and the one-row
`knowledge_cursor` of the drafter (R3). Details in [data-model.md](data-model.md).

- The type's own fields (`symptom`, `fix`, `when`, `url`, `until`…) are one JSON column, `fields`,
  validated in Go per type; their text is also copied, joined, into `fields_text` for the index. A
  column per field would mean 14 mostly empty columns and a migration for every amended type.
- `until` of a known issue is also kept in its own column, so retrieval filters expired entries in
  SQL.
- `id` is `INTEGER PRIMARY KEY AUTOINCREMENT`, because ADR-0015 says ids are never reused.
- Subjects and incidents are rows of their own, indexed by subject and by incident, as ADR-0015
  says. `knowledge_incidents.incident_id` has **no** foreign key: knowledge outlives the incident.
- The knowledge tables are **not** in `db.HistoryTables`: a backup without history keeps them, and a
  restore without history replaces them with the backup's, like configuration. Knowledge is what the
  team wrote, not what happened.

**Numbering**: *Pacotes de monitoramento* also adds `0005_packages.sql` on its branch, and
migrations must be contiguous (`internal/db/migrate.go`). Nothing is released yet, so whichever
branch merges second renumbers its file to 0006; there is no installed database to migrate twice.

**Alternatives**: a document column with everything as JSON (rejected: subjects must be indexed);
storing knowledge in its own SQLite file (rejected: backups and restores already handle one file).

## R2. Text search

**Decision**: an external-content FTS5 table over `title`, `body` and `fields_text`, kept in step by
three triggers, with `tokenize = 'unicode61 remove_diacritics 2'`. A build test creates such a table
in memory and fails if the driver cannot (ADR-0015, *Confirmation*).

Queries from people are not passed to FTS5 as written: its syntax (`AND`, `NEAR`, quotes, `*`,
`-`) would make an ordinary search fail or mean something else. The words are split on
non-letters, each quoted and marked as a prefix (`"certif"*`), joined with spaces (all words must
match), so "certif rene" finds "certificate renewal" and results follow typing. Results are ordered by `bm25()`. For rank 4 of retrieval (R4), the words of
the incident reason or the object name are joined with `OR` instead, and only the top matches fill
the remaining places.

**Alternatives**: `LIKE '%word%'` (no accents folding, no ranking, a full scan); a trigram tokenizer
(finds substrings but bloats the index about three times).

## R3. Writing drafts: a drafter beside the engine, not inside it

**Decision**: a `knowledge.Drafter` runs in its own goroutine. Every 10 seconds, and at once when the
event hub reports a resolved incident, it reads the incidents resolved after its cursor, ordered by
`(resolved_at, id)`, and for each one writes or groups a draft and moves the cursor **in the same
transaction**. A crash repeats at most the incident in progress, and the write is idempotent (the
incident is already linked to the draft).

- The cursor is an event time, and an incident can be written with a resolution time before one
  already drafted (a result an agent delivered late). So each pass also looks at the hour before the
  cursor, once per incident: what it has seen is kept in memory, and the cursor never goes back.

- The migration sets the cursor to the time of the upgrade, so years of past incidents do not
  flood the queue on the first start.
- The engine is untouched: drafting reads the timeline, impacts and agent actions, and the engine
  holds its lock while it writes; doing it there would slow every check result.

**The filter** is one pure function, `knowledge.Qualifies(incident, threshold)`, also used by the
notification renderer (R6), so the "write down what fixed it" link appears exactly when a draft will
exist. It reads only what the incident row holds: the root kind (`/blips` is a micro-outage), the
`maintenance` and `notified` flags, the resolution (`merged`, `removed`, `no_data` leave it out),
its duration, `acknowledged_at`, and whether an agent action ran on the host meanwhile.

**Grouping**: a partial unique index allows one `draft` per `root`. A new qualifying incident on a
root with a pending draft adds itself to `knowledge_incidents`, and the draft's text is rewritten
from all its incidents, **unless a person has edited it** (`updated_by` is set): then only a line is
appended to the body, so nothing a person typed is overwritten. Either way the version increases,
so a person saving an older copy is told (spec, Edge Cases).

**What is written**: type `resolution`; title "<object> <event word> · <date>"; `symptom` from the
failure reason, translated as messages do (`Renderer.Reason`); `body`, a short Markdown account
with one line per incident: opened, down for, impacted (up to 5 names, then "+n"), taken by and
when, agent actions with their state, recovered at. An action that finished `done` on the host
within 10 minutes before the recovery becomes the proposed `fix` ("Ran restart-nginx on web-01").
Subject: the root object. Origin `mechanical`.

**Language**: Epiak has no installation language; the drafter writes in the language of the oldest
enabled administrator account, falling back to English.

**Alternatives**: a hook in the engine's transaction (rejected above); writing a draft when an
incident **opens** and filling it on resolve (rejected: every short incident would create work to
discard).

## R4. Retrieval

**Decision**: a `knowledge.Retriever` answers "the entries for this object or incident", ranked as
ADR-0015 says, at most 10, each with its reason and, for neighbours, which neighbour.

- **The object**: for an incident, its root. A check, target, agent or threshold also counts its
  **host** as itself for the "Last time" question: a resolution about the host shows on the
  incidents of its checks and the other way round (spec, Assumptions). Technically the host is rank
  1 for its own objects, and a check's own entries are rank 1 for the check.
- **Labels**: the labels of the object's host, as `label:k=v` subjects.
- **Neighbours**: the parents and direct children in the dependency graph the engine uses, which
  includes targets, agents and thresholds; plus, for an incident, its impacted objects. The engine
  gains one read accessor, `Graph()`, returning a copy of its nodes.
- **Text**: R2, filling what remains of the 10.
- **Filters**: `status = 'confirmed'` and not (`type = 'known_issue'` and `until` < today).
- One SQL query per rank with `IN (...)` over the subjects, then deduplication keeping the best rank.
  With the subject index, this is a handful of indexed lookups (SC-003).

**"Last time"** on an incident page and in messages is the resolution entries among the retrieved
ones whose subject is the object, its host, or one of that host's own checks, targets or agent (so a
host incident shows what fixed its nginx check, which is a rank-3 neighbour), most recently
confirmed first. The runbook line is the first retrieved `runbook`.

## R5. The context bundle

**Decision**: `knowledge.Bundle` builds the JSON form from an allow-list of fields, and
`Bundle.Markdown()` renders it; the size rule is applied on the Markdown, and the dropped parts are
then removed from the JSON too, so both forms always hold the same content.

- **No secret can enter** because the builder never reads check parameters, channel settings, users'
  e-mail or tokens: it reads names, keys, states, labels, the timeline (whose `detail` is reduced to
  the known keys `event`, `resolution`, `from`, `to`), impacts, incidents and entries. The
  confirmation test puts an HTTP check with an `Authorization` header on the object and searches
  both forms for the header's value.
- The `reason` of a check result can quote a server's answer (an HTTP status line). It is already
  shown in messages and on screen; it stays.
- **Sections and order** exactly as ADR-0015. `signals` is an empty object in v1.
- **Size**: build everything, render, measure; while over 32 000 characters drop, in order, the
  `body` of `note` entries, then the lowest-ranked entry, then the oldest history item; each drop is
  listed in `omitted` (JSON) and in a closing "Left out" line (Markdown).
- **Language**: the field names are English; Epiak's own words (states, section titles, durations)
  follow the language of the caller (their account, or the token owner's). ADR-0015 says "the
  installation's language"; there is no such setting (R3), and a person pasting the bundle into a
  chat wants it in their language.
- **Schema id**: `"schema": "epiak.context/v1"` first in the JSON; the Markdown starts with a comment
  line carrying it.

## R6. Messages: three new template variables

**Decision**: the renderer gains an optional hook that fills three variables at send time:

| Variable | Text | Used by default in |
|---|---|---|
| `{last_fix}` | "Last time: <fix>" (the first "Last time" entry; its title when it has no fix) | `opened`, `reminder` |
| `{runbook}` | "Runbook: <title> <url>" (the runbook's `url`, or its address in Epiak with a public address) | `opened`, `reminder` |
| `{knowledge_link}` | "What fixed it? <public address>/incidents/<id>#knowledge" | `resolved` |

- Each line is cut at 200 characters. Telegram allows 4 096 characters per message; the existing
  lines are short, so the new ones never push the incident's own lines out.
- An empty variable drops its line, as today, so channels with edited templates are unaffected
  (spec, Assumptions), and an installation without knowledge sends the same messages as before.
- `{knowledge_link}` is filled when `Qualifies` (R3) is true and a public address is set; it does not
  wait for the drafter.
- The variables are added to `contracts/templates.md` of spec 002 and to the template editor's list
  of allowed variables.

## R7. API

**Decision**: routes under `/knowledge` and `/context` ([contracts/rest-api.yaml](contracts/rest-api.yaml)),
registered by a new `internal/api/knowledge.go`. Reads need `PermRead`, writes `PermOperate`,
import `PermAdmin`, export `PermOperate`.

- **Tokens**: a request with an API token (`TokenID != 0`) may create entries only as drafts (the
  status in the body is ignored and forced to `draft`), may edit drafts, and is refused with
  `403 knowledge_people_only` on confirm, archive, restore, discard, and on editing a confirmed or
  archived entry (ADR-0015, *Who can do what*). Origin is `ai` when the body names a `model`,
  otherwise `person`; a session can never claim `ai`.
- **Versions**: every write takes the entry's `version`; a stale one answers `409
  version_conflict`, as other resources do.
- **Validation errors** use the field error shape the UI already shows (`field`, code, params).
- **Live**: the API publishes a `knowledge` event on the hub after each change, and the drafter after
  each draft, so open screens refetch the queue and its count.
- **Audit**: `knowledge.create`, `.update`, `.confirm`, `.archive`, `.restore`, `.discard`,
  `.import`, with the entry id; drafts written by Epiak are recorded with actor `epiak`.

## R8. Export and import

**Decision**: export streams a `.tar` (stdlib `archive/tar`) of `knowledge/<type>/<id>-<slug>.md`,
front matter in YAML with `go.yaml.in/yaml/v3` (already a dependency of the configuration export).
Import mirrors the configuration import: `POST /knowledge/import/preview` returns the difference and
a hash of the file and of the entries it touches; `POST /knowledge/import/apply` with the same file
and the hash applies it in one transaction, or answers `409 stale_preview` if anything changed.

- Matching by `id`: an id that exists is a change (only if some field differs); an id that does not
  exist is added **with that id**, so moving a base between installations keeps its ids; a file
  without `id` is added with a new one.
- The slug is the title lowercased, accents removed, non-alphanumerics as `-`, at most 60 characters.
- Limits: 64 MB per file and 20 000 entries, both well above the 10 000 entries of ADR-0011.
- Unknown front-matter keys are refused, naming the file and the key, so a typo is not silently
  dropped. Files outside `knowledge/` in the archive are ignored and counted in the preview.

## R9. The screens

**Decision**:

- A lazy route `/knowledge` with two tabs, *To review* and *All*, and `/knowledge/:id` for one
  entry (read, edit, confirm, archive). A navigation entry after Incidents.
- A `KnowledgeSection` component used by the host, check and incident pages: the retrieved entries
  with their reasons, "Add" (operators, administrators), and "Copy context". On a resolved incident
  with a pending draft it shows that draft's form first, with cause and fix, so writing what fixed
  it takes one screen (SC-004).
- **Markdown is shown as text** (`white-space: pre-wrap`), with `url` fields as links. No Markdown
  renderer is added: bodies are short, people read them fine as text, and a renderer is a new
  dependency and an injection surface. The export keeps the Markdown for tools that render it.
- The overview shows "N to review" as a neutral link for operators and administrators, from
  `GET /knowledge/summary`, refreshed by the `knowledge` event.
- "Copy context" uses `navigator.clipboard.writeText`, available because Epiak is always served over
  HTTPS; the screen says "Copied" or, if the browser refuses, opens the Markdown in a dialog to copy
  by hand.

## R10. Draft threshold setting

**Decision**: `knowledge_draft_threshold_s` in the settings (default 300, range 0 to 86 400), through
`PATCH /settings` and carried by the configuration export and import like the other settings. The
incident settings (flapping, reminders, micro-outages) have no screen yet; *Telas de configuração*
adds them, and this one goes beside them there.

## R11. Budget

**Decision**: the ADR-0011 benchmark seeds 10 000 entries (a mix of every type, 1 to 20 KB, subjects
over its 500 hosts and their labels) and adds two timed checks: a word search and the retrieval of a
host page, both under 1 second at p95 (SC-003). The drafter's 10-second poll is one indexed query
when nothing resolved.

## Checked with a model (2026-10-24)

Two real bundles from a running Epiak, handed to `qwen3-max` (through the AI gateway) with a short
instruction to use only the document and cite the entry it relies on:

- An incident of the same check as a confirmed resolution: the model named the cause and the fix
  of entry #1 and cited it. About 1 100 prompt tokens.
- An incident of the host itself (its ping failed), with the same resolution retrieved as a
  neighbour's: the model said the entry described a different failure and declined to use it.

Both are the behaviour the bundle is for: it carries why each entry is there, so a model can tell
when knowledge applies. The check also led to three fixes before any screen was built: derived
objects (`/blips`, `/notice`) no longer show as dependents, the timeline keeps the impacted object's
key, and the mechanical draft writes its zone next to the opening time, since bundles use UTC.
