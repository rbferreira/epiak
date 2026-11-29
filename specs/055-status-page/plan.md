# Plan: Public Status Page

**Input**: [spec.md](spec.md)

## Shape

- `internal/statuspages` (new): `Store` (CRUD over two tables, hash lookup), `Builder` (the public
  answer: state, strip, incidents), a per-address `Limiter`, a one-minute cache keyed by page id.
- `internal/db/migrations/0027_status_pages.sql`: `status_pages`, `status_page_entries`.
- `internal/api/statuspages.go`: admin routes (`/status-pages`, administrator, session or token) and
  public routes (`/public/status/{slug}`, `/public/status`) with `access{public: true}`.
- `internal/configio`: `status_pages` section, planned and applied like the neighbours.
- UI: `routes/settings/StatusPages.tsx` (list, form, link shown once), `routes/StatusPage.tsx` (the
  public screen, outside the shell and the login), strip component, data helpers with tests.
- Reuses: `sla.Compute`-style series query (`checks.MetricSeconds`, maintenance excluded) through
  `query.Engine.Matrix` for 90 daily points; `Incidents.Objects/State` for the state;
  `incident.List` for open incidents.

## Decisions kept out of code

Slug lookup is by SHA-256 of the secret, as panels do; a miss, a revoked page and a malformed secret
are one 404. The builder never sees an incident's reason or root name.

## Verification

Go tests for store, builder (leak test over names, addresses, labels, reasons), API (404 on
revoke with warm cache, 429, audit, no cookie), configio round-trip; vitest for the strip and form
helpers; the orchestrator opens the screens in a running Epiak.
