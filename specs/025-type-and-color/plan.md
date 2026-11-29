# Implementation Plan: Type, Severity Color and Glow

**Branch**: `ui-type` | **Date**: 2026-11-14 | **Spec**: [spec.md](spec.md)

## Summary

Tokens first (`web/app/src/theme/tokens.css`: families, severity hexes, glow tokens, base button),
then the one place each glow lives, then a weight pass over the CSS modules.

## Changes

- `theme/tokens.css`: `--font` to IBM Plex Sans; new severity values; glow tokens (light none);
  global `button`.
- `main.tsx`, `package.json`, `package-lock.json`, `NOTICE`: Plex Sans replaces Archivo.
- `charts/Chart.tsx`: only the two axis `font` lines.
- `routes/Overview.module.css`, `routes/Incident.module.css`, `routes/HostHeader.(tsx|module.css)`,
  `components/Layout.module.css`: glow through the tokens.
- All `*.module.css`: weights above 600 to 600 (sans), mono values to 500.
- `docs/design/DESIGN.md`: severity table, typography, glow.

## Verification

`npm run lint`, `npx vitest run`, `npm run build`, `npm run check` on the lab. Screenshots are the
orchestrator's (Playwright).
