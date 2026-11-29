# Data model: AI assistance

Migration `internal/db/migrations/0008_ai.sql`. Times are stored as the existing tables store them
(`db.FormatTime`). Every table here is in backups; `ai_calls` and the cause tables are pruned with the
incidents' history (ADR-0007).

## ai_provider (at most one row, id = 1)

| Field | Rule |
|---|---|
| kind | `ollama` or `openai`; required |
| base_url | `http` or `https` URL, at most 500 characters; Ollama defaults to `http://localhost:11434/v1` |
| model | default model, 1 to 200 characters; required for both kinds (Ollama needs a model name too, such as `llama3.2`) |
| key_sealed | sealed key or NULL; required for `openai` when created; never returned (the API says `key_set`) |
| version | spec 006 optimistic version |
| updated_at, updated_by | |

Removing the provider deletes the row and switches every feature off; `ai_calls` stays.

## ai_features (one row per feature)

| Field | Rule |
|---|---|
| feature | `probable_cause`, `incident_summary` or `draft_rewrite` |
| enabled | default false; cannot be true without a provider |
| model | empty: the provider's default; else 1 to 200 characters |
| raw_metrics | default false |
| version, updated_at, updated_by | |

## settings: mcp_enabled

New boolean in the existing settings, default false, audited as `settings.update` with the field name.

## ai_calls

| Field | Rule |
|---|---|
| id | |
| at | when the call ended (or was skipped) |
| feature | the three above, or `test` |
| model | as sent |
| trigger | `auto`, or the username who asked |
| incident_id, entry_id | the subject, when there is one |
| tokens_in, tokens_out | from `usage`; 0 when absent |
| duration_ms | both attempts included |
| outcome | `done`, `failed`, `skipped` |
| reason | failure or skip reason code (`timeout`, `http_401`, `http_429`, `http_5xx`, `network`, `bad_answer`, `queue_full`, `provider_removed`); empty when done |

Index on `at`; the month's usage is a grouped query over it.

## incident_causes (one row per incident)

| Field | Rule |
|---|---|
| incident_id | primary key |
| found_at | when the rules finished |
| candidates | JSON array, at most 5, in rank order; each: `kind` (`dependency`, `nearby`, `change`, `metric`), `at` (time of the evidence), `params` (the facts the sentence is made of: names, ids, the reason code, who, the action; never a sentence, so each reader gets it in their own language: the API in the caller's, Telegram in the channel's, the bundle in the installation's), `ref` (`incident:<id>`, `audit:<id>`, or `chart:<host>/<chart>@<unix>`), and for metrics `series`, `value`, `low`, `high` |
| model_text | the model's cause, at most 600 characters, or NULL |
| model | the model that wrote it |
| model_at | |

Never recomputed (FR-015). In the bundle: `signals.probable_cause = {candidates, model_text?, model?}`;
the model's own call sees the candidates only.

## cause_ratings (one row per incident)

| Field | Rule |
|---|---|
| incident_id | primary key |
| verdict | `up` or `down` |
| source | `rules`, or the model's name |
| rated_by, rated_at | replaced by a later rating; each rating also writes the incident event `cause_rated` (`verdict`, `source`, `by`) |

## ai_summary_cursor

The last resolved incident the summarizer looked at, as `knowledge_cursor` does for the drafter. Set
to the newest resolved incident when the feature is first switched on, so switching it on never
summarizes the past.

## Knowledge entries (spec 009, unchanged schema)

- A summary is an entry of type `postmortem`, status `draft`, origin `ai`, `model` set, author
  `Epiak AI`, subjects: the incident's root and its impacted objects (at most 20), linked incident: the
  incident. Fields: `summary` (required), `impact`, `cause`, `fix`, `follow_ups`.
- An accepted rewrite updates title, body and fields, keeps status `draft`, sets `model` and origin
  `ai`, bumps the version; the person's name goes in the audit entry `knowledge.rewrite`.

## Rewrite proposals (memory only)

`id` (random), entry id and version, title, body, fields, model, created; dropped after one hour, on
restart, or when the entry's version changes.

## State: an incident's probable cause

```text
opened ──rules (≤1.8 s)──▶ candidates stored ──(feature on, matters)──▶ model asked
                                │                                         │
                                ▼                                         ▼
                     opening message sent                      model_text stored ──▶ "cause" edit
                     (waits ≤ 2 s for the row)
```
