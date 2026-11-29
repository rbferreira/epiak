# Data model: Knowledge base

Migration `internal/db/migrations/0005_knowledge.sql` (numbering: research R1). Times are text in
the format of `db.FormatTime`. Field meanings are ADR-0015, *Entries*; this file says how they are
stored and checked.

## Tables

```sql
CREATE TABLE knowledge_entries (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,            -- never reused
    type         TEXT    NOT NULL CHECK (type IN ('resolution', 'runbook', 'known_issue', 'postmortem', 'note')),
    title        TEXT    NOT NULL CHECK (length(title) BETWEEN 1 AND 200),
    body         TEXT    NOT NULL DEFAULT '' CHECK (length(body) <= 20000),
    fields       TEXT    NOT NULL DEFAULT '{}',                -- the type's own fields, JSON
    fields_text  TEXT    NOT NULL DEFAULT '',                  -- their text joined, for the index
    until        TEXT,                                         -- known_issue end date, YYYY-MM-DD
    status       TEXT    NOT NULL CHECK (status IN ('draft', 'confirmed', 'archived')),
    origin       TEXT    NOT NULL CHECK (origin IN ('person', 'mechanical', 'ai')),
    model        TEXT    NOT NULL DEFAULT '' CHECK (length(model) <= 200),
    root         TEXT    NOT NULL DEFAULT '',                  -- a queue draft's object; '' otherwise
    created_by   TEXT    NOT NULL,
    created_at   TEXT    NOT NULL,
    confirmed_by TEXT,
    confirmed_at TEXT,
    updated_by   TEXT,                                         -- null until a person edits it
    updated_at   TEXT    NOT NULL,
    version      INTEGER NOT NULL DEFAULT 1,
    CHECK ((origin = 'ai') = (model <> ''))
);
-- At most one pending queue draft per object (ADR-0015, grouping).
CREATE UNIQUE INDEX knowledge_pending_root ON knowledge_entries (root) WHERE status = 'draft' AND root <> '';
CREATE INDEX knowledge_entries_status ON knowledge_entries (status, created_at);

CREATE TABLE knowledge_subjects (
    entry_id INTEGER NOT NULL REFERENCES knowledge_entries (id) ON DELETE CASCADE,
    subject  TEXT    NOT NULL CHECK (length(subject) BETWEEN 3 AND 300),
    PRIMARY KEY (entry_id, subject)
);
CREATE INDEX knowledge_subjects_subject ON knowledge_subjects (subject, entry_id);

-- No foreign key on incident_id: knowledge outlives the incidents it came from.
CREATE TABLE knowledge_incidents (
    entry_id    INTEGER NOT NULL REFERENCES knowledge_entries (id) ON DELETE CASCADE,
    incident_id INTEGER NOT NULL,
    PRIMARY KEY (entry_id, incident_id)
);
CREATE INDEX knowledge_incidents_incident ON knowledge_incidents (incident_id);

CREATE VIRTUAL TABLE knowledge_fts USING fts5 (
    title, body, fields_text,
    content = 'knowledge_entries', content_rowid = 'id',
    tokenize = 'unicode61 remove_diacritics 2'
);
-- three triggers keep it in step: AFTER INSERT, AFTER DELETE, AFTER UPDATE OF title, body, fields_text

-- The drafter's position in the resolved incidents (research R3); starts at the upgrade.
CREATE INDEX incidents_resolved ON incidents (resolved_at, id) WHERE resolved_at IS NOT NULL;
CREATE TABLE knowledge_cursor (
    id          INTEGER PRIMARY KEY CHECK (id = 1),
    resolved_at TEXT    NOT NULL,
    incident_id INTEGER NOT NULL
);
```

The knowledge tables are configuration-like for backups (research R1): not in `db.HistoryTables`.

## Entry

| Field | Stored in | Rules |
|---|---|---|
| `id` | `id` | assigned; kept by import when free (R8) |
| `type` | `type` | one of five |
| `title` | `title` | 1 to 200 characters after trimming |
| `body` | `body` | Markdown, up to 20 000 characters |
| type fields | `fields` (JSON) | per type, below |
| `status` | `status` | `draft`, `confirmed`, `archived` |
| `origin` | `origin` | `person`, `mechanical`, `ai` |
| `model` | `model` | required when origin is `ai`, empty otherwise |
| `subjects` | `knowledge_subjects` | 1 to 20; syntax below |
| `incidents` | `knowledge_incidents` | 0 to 100 ids |
| people and times | `created_*`, `confirmed_*`, `updated_*` | user names; `epiak` for the drafter |
| `version` | `version` | +1 on every change |

### Type fields

Text fields are trimmed; each is at most 4 000 characters; `url` at most 2 000.

| Type | Field | Rule |
|---|---|---|
| `resolution` | `symptom` | required |
| | `cause` | optional |
| | `fix` | required to **confirm**; a draft may lack it |
| `runbook` | `when` | required |
| | `steps` | Markdown; `steps` or `url` required |
| | `url` | `http` or `https` only |
| `known_issue` | `symptom` | required |
| | `workaround` | optional |
| | `until` | optional date `YYYY-MM-DD`; copied to the `until` column |
| `postmortem` | `summary` | required |
| | `impact`, `cause`, `fix`, `follow_ups` | optional |
| `note` | — | none; an unknown field is refused for every type |

`fields_text` is the type's text fields joined with newlines, in the order above, so search finds a
fix or a symptom.

### Subjects

| Form | Example | Checked |
|---|---|---|
| object key | `host:web-01`, `check:42`, `check:42/notice`, `target:pve`, `agent:web-01`, `threshold:7/…`, `epiak:backup` | prefix is one of `host`, `check`, `target`, `agent`, `threshold`, `epiak`; the rest non-empty |
| label | `label:role=db` | `label:` then a label key and a value as hosts allow them |
| installation | `epiak:any` | literal |

The object need not exist: a removed object's entries are kept (spec, FR-006).

### States

```text
            create (person, UI)                 create (token / drafter)
                   │                                   │
                   ▼                                   ▼
             ┌───────────┐   confirm (person)    ┌─────────┐
             │ confirmed │ ◄──────────────────── │  draft  │ ── discard (person) ──► deleted
             └───────────┘                       └─────────┘
               │      ▲
       archive │      │ restore
               ▼      │
             ┌───────────┐
             │ archived  │
             └───────────┘
```

- A person may also create a `draft` on purpose; it joins the queue but not the per-object grouping
  (`root` stays empty).
- Confirming sets `confirmed_by`, `confirmed_at`, clears `root`, and may change `type`, fields and
  subjects in the same request.
- Only drafts are deleted (discard). Confirmed entries are archived, never deleted.
- A token may create drafts and edit drafts; every other transition is for people (research R7).

## Retrieved entry (not stored)

`{entry, rank: 1..4, reason: subject | label | neighbour | text, via: <subject or neighbour key>}`

## Context bundle (not stored)

```json
{
  "schema": "epiak.context/v1",
  "generated_at": "2026-10-24T18:00:00Z",
  "language": "pt-BR",
  "subject": { "kind": "incident", "incident": { "id": 42, "...": "..." }, "object": { "key": "host:web-01", "name": "web-01", "kind": "host", "state": "down", "labels": {"role": "web"} } },
  "dependencies": { "depends_on": [{"key": "host:sw-2", "name": "sw-2", "state": "up"}], "dependents": [] },
  "timeline": { "events": [{"at": "…", "kind": "opened", "actor": ""}], "impacted": [{"key": "…", "name": "…", "since": "…", "recovered_at": null}] },
  "history": [{ "id": 31, "opened_at": "…", "resolved_at": "…", "duration_s": 840, "reason": "…", "resolutions": [7] }],
  "knowledge": [{ "rank": 1, "reason": "subject", "via": "host:web-01", "entry": { "id": 7, "type": "resolution", "title": "…", "fields": {}, "body": "…", "confirmed_at": "…" } }],
  "signals": {},
  "omitted": ["body of note 12"]
}
```

For an object, `subject.kind` is `object`, there is no `incident`, and `timeline` is the open
incident's, or empty. History: up to 5 incidents of the same root within 90 days, newest first,
not counting the incident itself.

## Settings

| Setting | Default | Range |
|---|---|---|
| `knowledge_draft_threshold_s` | 300 | 0 to 86 400 |
