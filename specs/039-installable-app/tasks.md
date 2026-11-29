# Tasks: Installable App

**Input**: [spec.md](spec.md), [plan.md](plan.md)

## Phase 1: Icons and manifest

- [x] T001 `scripts/icons.mjs` draws the four PNGs from `favicon.svg` with Playwright's Chromium (run on the lab)
- [x] T002 `manifest.webmanifest` with the dark tokens and the three icons (FR-001, FR-002)

## Phase 2: Server (US1, US3)

- [x] T003 `rootFile`: the manifest's media type; `sw.js` as JavaScript with `no-cache`; security headers on root files
- [x] T004 CSP gains `worker-src 'self'` and `manifest-src 'self'` (FR-009)
- [x] T005 `TestInstallFiles` in `internal/webui/webui_test.go`

## Phase 3: Worker and registration (US2, US3)

- [x] T006 `public/sw.js`: shell precache by build, network-first page, cache-first assets, exclusions (FR-004 to FR-007)
- [x] T007 `vite.config.ts` plugin fills the build id and the shell list; fails on a leftover placeholder (SC-003)
- [x] T008 `src/pwa/register.ts`: production, secure context, after load (FR-008); `register.test.ts` for dev and non-secure skips
- [x] T009 `index.html` links and theme colours (FR-003); `main.tsx` calls the registration

## Phase 4: Docs and verify

- [x] T010 Guide: "Install on your phone" in `docs/guide/ui.md` and `docs/guide/pt-BR/ui.md` (FR-010)
- [x] T011 `docs/backlog.md`: #88 moved to Done as spec 039
- [x] T012 Lab: go build, go test webui, golangci-lint webui, UI lint, vitest, build, check, full go test
