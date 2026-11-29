# Implementation Plan: Configuration Screens

**Branch**: `006-configuration-screens` | **Date**: 2026-10-26 | **Spec**: [spec.md](spec.md)

**Input**: Feature specification from `/specs/006-configuration-screens/spec.md`

## Summary

Screens for every write the API has and the UI lacks, so that nothing in Epiak needs the API or a
file (Principle III). On the server, two read-only checks the screens need before a save
(maintenance next runs, a TLS certificate) and a test that fails when a write has no screen. In the
UI, a Settings area with one lazy route per section, edit forms on the host and check pages, bulk
labels and maintenance on the lists, and a few shared form pieces. Built on the design system
(ADR-0014). Choices are in [research.md](research.md).

## Technical Context

**Language/Version**: Go 1.27, `CGO_ENABLED=0` (ADR-0002); TypeScript strict (ADR-0009)

**Primary Dependencies**: none new. Server: the existing `internal/api`, `internal/inventory`,
`internal/tlscert`. UI: React, React Router (moved to a data router for `useBlocker`, R4), TanStack
Query, Radix dialog and menu, the design system's tokens and components.

**Storage**: no change, no migration ([data-model.md](data-model.md)).

**Testing**: Go: the screen coverage test (R2) and API tests for the two new routes. Vitest: the
form hook, error placement, conflict diff, bulk runner, retention consequence. Playwright: each
story's flow at desktop and phone width, with axe on every new screen (SC-003).

**Target Platform**: as spec 004.

**Project Type**: the same Go module and the same `web/app` project.

**Performance Goals**: a section opens in under 1 s on the lab; bulk changes on 100 hosts finish in
under 30 s (four calls at a time, R7).

**Constraints**: only the public API (Principle III); secrets never read back (Principle VI); the
first-load JavaScript budget of spec 004 unchanged (every section is a lazy route).

**Scale/Scope**: about 15 sections and 2 object forms; lists up to 500 hosts and their checks.

## Constitution Check

| Principle | Check | Result |
|---|---|---|
| I. Middle Way | Screens for configuration that already exists; no new feature | Pass |
| II. Lightweight, Measured | No dependency, storage or background job; lazy routes keep first load | Pass |
| III. API-First | The UI uses only public routes; the two new ones are public and versioned ([rest-api.yaml](contracts/rest-api.yaml)); R2's test makes "everything in the UI" checked by the build | Pass |
| IV. Compatible | Export and import stay the file formats of ADR-0007 | Pass |
| V. Simple Outside | Defaults filled in, examples in each form; advanced fields (timeouts, flapping, cron) behind "More" | Pass |
| VI. Secure by Default | Secrets shown as set or not; generated ones once; admin-only sections hidden and refused by the API for others | Pass |
| VII. One Problem, One Notification | Not affected | Pass |
| VIII. Written Before Coded | Spec, clarification, this plan precede code | Pass |
| IX. Global | Every label, hint and example in both catalogs; error messages are the API's, already in the session's language | Pass |

**Post-design re-check:** no violations.

## Project Structure

### Documentation (this feature)

```text
specs/006-configuration-screens/
├── spec.md
├── plan.md
├── research.md
├── data-model.md
├── quickstart.md
├── contracts/
│   └── rest-api.yaml
└── tasks.md
```

### Source Code (new and changed)

```text
internal/api/
├── monitoring.go           # + POST /maintenance/preview (R9)
├── settings.go             # + POST /tls/check (R10)
└── screens_test.go         # NEW every write has a screen (R2)
web/app/src/
├── App.tsx                 # data router (R4); lazy /settings/* routes
├── api/screens.json        # NEW write → screen file (R2)
├── forms/                  # NEW useForm, useUnsaved, Conflict, SecretField, LabelsField,
│                           #     DurationField, Select, Toggle, BulkBar, runBulk
├── routes/
│   ├── Host.tsx, Check.tsx # + edit, remove, add check, per-host thresholds
│   ├── Hosts.tsx           # + selection and bulk bar
│   ├── CheckForm.tsx       # NEW per type (ping, TCP, DNS, HTTP(S), TLS)
│   └── settings/           # NEW Index, Users, Tokens, Channels, Channel (templates), Maintenance,
│                           #     Thresholds, Clusters, Targets, Agents, Backups, ConfigFile,
│                           #     Server (settings, TLS), Audit
├── components/places.ts    # rail: Settings → /settings
└── locales/{en,pt-BR}.json # + settings.*, form.*
web/app/e2e/settings.spec.ts # NEW
docs/guide/                 # + configuration screens in ui.md (en, pt-BR)
```

**Structure Decision**: shared form pieces in `forms/` so each section is a short file of fields;
sections under `routes/settings/`, one lazy chunk each. Existing "new" screens (`NewHost`,
`NewCluster`, `NewChannel`) become the create mode of their forms instead of being duplicated.

## Delivery order

1. Data router and `useUnsaved`; `forms/` (hook, fields, conflict, secret); the coverage test with
   `screens.json` listing today's writes, failing on the missing ones.
2. Host and check editing: edit, remove with what it takes, check form per type, dependencies,
   labels, per-host thresholds. **Story 1.**
3. Channels (list, edit, test, remove, template editor with live preview) and package thresholds.
   **Story 2.**
4. Maintenance screen with `POST /maintenance/preview`, the calendar, ending early; bulk bar on the
   lists. **Story 3 and FR-008.**
5. Users, API tokens, server settings with consequences, TLS with `POST /tls/check`. **Story 4.**
6. Backups, restore, configuration export and import with preview. **Story 5.**
7. Agents with live waves, the audit log; clusters and collection targets edit and remove.
   **Story 6; the coverage test passes (SC-001).**
8. Playwright at both widths with axe, the guide in both languages, SC-002 timed with someone new.

## Complexity Tracking

No violations to justify.
