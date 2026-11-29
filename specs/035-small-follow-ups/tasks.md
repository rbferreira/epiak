# Tasks: Small Follow-ups

**Input**: [spec.md](spec.md), [plan.md](plan.md)

## Phase 1: Removal agrees (#101, US1)

- [x] T001 Test: single `DELETE` of a Proxmox-owned host is 409 `host_proxmox_owned`, the host
  remains, and bulk skips it with `proxmox_owned` (`internal/api/hostremove_test.go`)
- [x] T002 `deleteHost` refuses a host with a Proxmox link before any write (FR-001)
- [x] T003 `host_proxmox_owned` in `locales/en.json` and `locales/pt-BR.json` (FR-001)

## Phase 2: Touch targets (#103a, US2)

- [x] T004 Pin, zoom reset and panel buttons at `--control-h` under `(pointer: coarse)` (FR-003)
- [x] T005 Period group: already at 44 px under the coarse rule in `Segmented.module.css`; checked, unchanged

## Phase 3: The times line (#103b, US3)

- [x] T006 `TimeZoneNote` at the foot of the host and incident pages (FR-004)
- [x] T007 `times.line` in the UI catalog, en and pt-BR

## Phase 4: Docs and backlog

- [x] T008 `docs/guide/ui.md` and `docs/guide/pt-BR/ui.md`: the refusal and the footer
- [x] T009 `docs/backlog.md`: #101 and #103 to Done ("spec 035", 2026-11-14), dropped from the open index
