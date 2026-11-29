# Implementation Plan: Saved views of the object list and Insights

**Branch**: `saved-views` | **Date**: 2026-11-15 | **Spec**: [spec.md](spec.md)

## Summary

A per-user table `saved_views` (migration 0023) and a store `internal/views` shaped like
`internal/charts` (pinned charts): list, create, rename, delete, with a version for `If-Match`. Four
routes under `/me/views`. In the UI one component, `SavedViews`, renders the "Views" menu on the object
list and on Insights; applying a view writes the two URL parameters the screen already reads (`q`,
`label`). Its logic (name rule, applicable filter, sort) is pure in `saved-views.ts`.

## Constitution Check

| Principle | How this plan meets it |
|---|---|
| III. API first | Every write the menu makes is a route; `screens.json` maps them to `components/SavedViews.tsx` |
| VII. Calm interface | The menu is a neutral button; nothing colored; not rendered when unused |
| VIII. Written first | This spec, plan and tasks before the code |
| IX. Global | Texts in English and Brazilian Portuguese; guide in both |

## Decisions

- **Shape of the store follows pinned charts.** Same ownership rule (`user_id` in every query),
  same version and `If-Match`, same read-scope refusal (`writable`). A reader of the code already knows it.
- **Apply is a URL write, not a server state.** The screen keeps reading `q` and `label` from the
  URL, so a view adds no second source of truth and the link stays shareable (spec 008).
- **Hidden until used.** `SavedViews` returns nothing when there is no filter and no view, so the
  overview is byte-for-byte the same for a person who never saves one (FR-005, SC-001).
- **No configio.** User-scoped data is not exported (charts are not); FR-008.
- **Routes in the spec's own contract**, `specs/047-saved-views/contracts/rest-api.yaml`
  (TestContract).

## Migration numbering (for the orchestrator)

Migration files must be numbered 1..N with no gaps (`internal/db/migrate.go`, `loadMigrations`).
Written as 0025 in parallel with other branches and renumbered to 0023, the next free number, at
merge (2026-11-15), after escalation took 0022.

## Data model

```sql
CREATE TABLE saved_views (
    id         INTEGER PRIMARY KEY,
    user_id    INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    name       TEXT    NOT NULL CHECK (length(name) BETWEEN 1 AND 60),
    search     TEXT    NOT NULL DEFAULT '' CHECK (length(search) <= 200),
    label      TEXT    NOT NULL DEFAULT '' CHECK (length(label) <= 200),
    version    INTEGER NOT NULL DEFAULT 1,
    created_at TEXT    NOT NULL,
    UNIQUE (user_id, name),
    CHECK (search <> '' OR label <> '')
);
CREATE INDEX saved_views_user ON saved_views (user_id, id);
```

## Files

- `internal/db/migrations/0023_saved_views.sql`
- `internal/views/views.go`, `views_test.go`: store, validation (`InvalidError`, as charts)
- `internal/api/views.go`, `views_test.go`: the four routes; registered in `api.go` when the store is set
- `cmd/epiak/main.go`: `Views: views.New(database, clk)`
- `locales/en.json`, `locales/pt-BR.json`: `too_many_views`, `view_name_taken`
- `web/app/src/api/screens.json`: four entries for `components/SavedViews.tsx`
- `web/app/src/components/saved-views.ts` + `.test.ts`: name rule, `applies`, `sorted`
- `web/app/src/components/SavedViews.tsx` + `.module.css`: the menu
- `web/app/src/routes/Hosts.tsx`, `routes/Insights.tsx`: mount the menu
- `web/app/src/locales/en.json`, `pt-BR.json`: `views.*` keys
- `docs/guide/` and `pt-BR/` twin: a section on saved views
- `docs/backlog.md`: move the item to Done ("spec 047", 2026-11-15)
