# Quickstart: validating Insights

How to prove each user story works. Field meanings are in [data-model.md](data-model.md); counting
rules in [research.md](research.md) R2 and R3.

## Prerequisites

- A build of this branch: `make build` (server with the UI embedded).
- The unit tests: `go test -race ./internal/insights/... ./internal/api/...` and, in `web/app/`,
  `npm test`.

## 1. Every figure against a hand count (SC-001, User Stories 1, 2, 4)

`internal/insights` has a table test built on a fixed history written straight into a test database:
two objects over 60 days, with a merged incident, an incident ended by removal, one ended by missing
data, an unstable incident with 6 changes, a micro-outage incident with reason `@blips|15|1800`, an
incident opened and resolved inside maintenance, one that outlived its maintenance window, an
acknowledged Critical, an unacknowledged Medium, and a re-opening 3 hours after a resolution. The
expected value of every figure is written in the test next to the arithmetic that produces it.

```bash
go test -race -run TestComputeHandCount ./internal/insights/
```

Expected: every figure equals the hand count, including "no comparison" for a previous period before
the first incident.

## 2. The API

With the server running and a session or token:

```bash
curl -s -H "Authorization: Bearer $TOKEN" \
  "https://epiak.example.com/api/v1/insights?from=2026-09-24T00:00:00Z&to=2026-10-24T00:00:00Z" | jq .range
```

Expected: `granularity` is `day`, `previous_from` is 2026-08-25, `filtered` is false. Adding
`&label=role=db` sets `filtered` to true and every count shrinks to the matching objects; adding
`&label_key=site` adds `by_label`. A panel session gets `403 panel_read_only`.

## 3. The screen (User Stories 1 to 5)

Open `/insights`:

1. The period is the last 30 days; opened, resolved and open now show their change in muted text.
2. Reliability shows mean, median and p90 of time to recover and time to take, each with its
   definition sentence; a day without a measurement breaks the trend line.
3. By object: sort each column; a row opens the object's page; "CSV" downloads the same rows.
4. By label: choose `site`; the "no label" row and the carrying share appear.
5. Type a search or pick a label: the URL changes; open it in another tab and the same view appears.
6. Switch the user's UTC preference: hour-of-day bars shift by the zone's offset.
7. Phone width (390 px): tabs, charts and tables stack with no horizontal page scroll.
8. Only the open-now count may be in a severity color, and only when something is open.

Playwright covers 1, 3, 5 and 7 against the real binary: `cd web/app && npx playwright test insights`.

## 4. Budget (SC-002, FR-020)

```bash
make bench-small      # and make bench-standard, on the lab machine (root, systemd)
```

Expected: the run seeds five years of synthetic incidents; the browsing load's Insights requests
(30 days, 12 months, five years) answer in under 2 s at p95, and the run stays within ADR-0011.

## 5. Nothing stored (SC-005)

Record the database file's table row counts and the TSDB's series count, open Insights for every
period, compare: identical.
