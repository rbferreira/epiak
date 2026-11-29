# Implementation Plan: Designed PDF of the Availability Report

**Spec**: [spec.md](spec.md)

## Approach

Everything is in the web app. The report's data is what the screen already holds (`rows`,
`span`, `counters`, each row's `report.incidents`); the print is a second rendering of it.

- `web/app/src/routes/Availability.tsx`
  - the print-only cover (replaces the `printHead` paragraph): title, period, generated date,
    labels, objects covered (names, worst first);
  - a print-only section after the table: one block per covered object with its availability and
    a plain table of its outages (start, end or "still open", length, reason).
  - `formatTime` for the times, `duration` (from `availability-data.ts`) for lengths, `day` for dates.
- `web/app/src/routes/Availability.module.css`
  - the print-only classes, `display: none` on screen;
  - `@media print`: the existing chrome hiding stays; the cover and outage sections show; table
    header repeat; `break-inside: avoid` on rows and object blocks; the `@page` rule.
- `web/app/src/theme/tokens.css`
  - `@media print` light palette on `:root:root` (the token file is the one place for colours).
- `web/app/src/locales/en.json`, `pt-BR.json`: new keys; `availability.pdf_explain` reworded.

No change to `internal/`, `specs/*/contracts`, migrations or docs/guide (the guide's PDF sentence
is updated in the docs task if it names the old print).

## Verification

- `npm run lint`, `npx vitest run` (the locale parity tests), `npm run build`, `npm run check`
  on the lab.
- The orchestrator's Playwright run prints the report to PDF and checks the page count, the
  numbers on the pages and the screen snapshot against the one before.
