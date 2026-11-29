# Implementation Plan: Installable App

**Branch**: `pwa` | **Date**: 2026-11-14 | **Spec**: [spec.md](spec.md)

## Summary

The UI becomes a PWA with no new server route and no native code. Static files under the built UI:
`manifest.webmanifest`, `sw.js` and four PNG icons, all in `web/app/public/` (copied to the build root
by Vite, then embedded by `internal/webui`). The Go handler gives the two new root files their media
type and cache header and widens the CSP. The worker and the registration are plain code in
`public/sw.js` and `src/pwa/register.ts`; the Vite build fills in the build id and the shell list.

## Constitution Check

| Principle | How this plan meets it |
|---|---|
| I. Middle way | Installability with no new runtime, no native client, no store |
| II. Lightweight | No dependency added; icons drawn with the Playwright already in the UI's tree |
| III. API first | No API route changes; the worker excludes the API entirely |
| VI. Secure by default | The CSP gains only `worker-src` and `manifest-src` with `'self'`; no cached monitoring data |
| VIII. Written first | This spec, plan and tasks before the code |
| IX. Global | Guide in English and Portuguese; the install section is user-visible text in both |

## Decisions

- **Shell only, allowlisted by exclusion.** The worker answers a request only if it is a same-origin
  GET outside the reserved prefixes, not an event stream, and either a navigation or a precached
  shell file. Everything else is not answered at all, so the browser's own network path runs.
- **Build-stamped worker.** `sw.js` is a template: the Vite plugin in `vite.config.ts` replaces
  `__EPIAK_BUILD__` with a hash of `index.html` and `__EPIAK_SHELL__` with the shell list, and fails
  the build if a placeholder remains. Dev never registers it, so the template is never served there
  with placeholders in use.
- **Icons generated once, committed.** `scripts/icons.mjs` renders the mark with Chromium on the lab
  (the only rasteriser present; no `rsvg-convert`, `convert` or `inkscape`). The four PNGs are the
  output; the script is kept so the provenance is reproducible.
- **Root files get their headers in one place.** `rootFile` in `webui.go` sets the security headers
  and the two special types, instead of a second handler.

## Files

- `web/app/public/manifest.webmanifest`, `web/app/public/sw.js`, `web/app/public/*.png`
- `web/app/scripts/icons.mjs` (generator)
- `web/app/index.html` (links, theme colours)
- `web/app/src/pwa/register.ts`, `register.test.ts`; `web/app/src/main.tsx` (one call)
- `web/app/vite.config.ts` (`serviceWorker` plugin)
- `internal/webui/webui.go` (`rootFile`, CSP), `internal/webui/webui_test.go` (`TestInstallFiles`)
- `docs/guide/ui.md`, `docs/guide/pt-BR/ui.md`, `docs/backlog.md`
