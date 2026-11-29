# Quickstart: Knowledge base

How to see the spec work end to end. Field rules: [data-model.md](data-model.md); routes:
[contracts/rest-api.yaml](contracts/rest-api.yaml).

## Prerequisites

- An Epiak built from this branch with the UI (`make ui build`), a fresh data directory, and an
  administrator session or token (`$T` below).
- A host to break: any machine Epiak can ping, or the agent lab.
- Optional: a Telegram channel, and the public address set in the settings, for scenario 2.

## 1. Last time, this fixed it (Story 1, SC-001, SC-002)

1. Add host `web1` (an address you can make unreachable) with labels `role=web`.
2. Make it unreachable for 6 minutes; take the incident ("I'm on it"); bring it back.
3. Within 10 seconds of the recovery: `GET /api/v1/knowledge?status=draft` lists one resolution
   draft whose subject is `host:web1`, with the symptom and a body that names the downtime and who
   took it. The overview shows "1 to review".
4. Break it again for 6 minutes, recover: still **one** draft, now with both incidents.
5. Open the second incident's page: the draft's form is there. Write a fix, confirm.
6. Break it a third time: the incident page shows "Last time" with that fix, and the Telegram
   opening message has the "Last time:" line.
7. Make it fail for 30 seconds without taking it: no new draft.

## 2. What do we know about this? (Story 2)

1. Create, through the UI on `web1`'s page: a runbook for `label:role=web` with a `url`; a known
   issue on `web1` with `until` yesterday; a note on the switch `web1` depends on.
2. `web1`'s page lists the runbook (reason: label role=web) and the note (reason: depends on the
   switch), not the expired known issue. An incident page of `web1` shows the runbook link among
   its first lines.

## 3. Review and search (Story 3)

1. Search "manutencao" for an entry titled "Janela de manutenção": it is found.
2. Open an entry in two tabs, save in one, save in the other: the second is refused and keeps its
   text.
3. With a read-write token: `POST /knowledge` gives a draft even with `"status": "confirmed"`;
   `POST /knowledge/{id}/confirm` with the token answers 403 `knowledge_people_only`.

## 4. Context bundle (Story 4, SC-005)

1. Add an HTTP check on `web1` with header `Authorization: Bearer s3cr3t-value`.
2. `GET /api/v1/context/objects/host:web1` and `?format=markdown`: both start with the schema id,
   hold the same sections, and neither contains `s3cr3t-value`.
3. On an incident page, "Copy context", paste into any text editor: the same Markdown.

## 5. Export and import (Story 5, SC-006)

1. `GET /knowledge/export` → `knowledge.tar`; it holds `knowledge/<type>/<id>-<slug>.md` files with
   front matter.
2. `POST /knowledge/import/preview` with the same file: nothing added, nothing changed.
3. Edit one file's title, preview again: one change. Apply: the title changed; the audit log has
   `knowledge.import`.

## 6. Tests and budget

```sh
go test -race ./internal/knowledge/... ./internal/api/... ./internal/notify/...
cd web/app && npx vitest run && EPIAK_BIN=... npx playwright test knowledge
make bench-standard   # 10 000 entries: search and retrieval p95 under 1 s
```
