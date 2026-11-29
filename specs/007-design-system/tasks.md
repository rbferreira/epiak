# Tasks: Design System

**Input**: [spec.md](spec.md), [plan.md](plan.md), ADR-0014, `docs/design/DESIGN.md`

## Phase 1: Decisions and rules

- [x] T001 ADR-0014: the visual language and the bundled OFL fonts
- [x] T002 `docs/design/DESIGN.md`: tokens, type, components, layout, do and don't, brief for agents
- [x] T003 Spec, plan and tasks of 007, with the clarifications of the sketch reviews

## Phase 2: Foundation

- [x] T004 Tokens in `tokens.css` for both themes, with spec 004's names as aliases; square corners
- [x] T005 Fonts from Fontsource imported in `main.tsx`; OFL-1.1 accepted for font packages only in
  `scripts/licenses.mjs`; `NOTICE` and `licenses/OFL-1.1.txt`
- [x] T006 Appearance per device in `theme.ts` (theme, bar, background) applied on the root element

## Phase 3: US1 and US2, the overview (P1)

- [x] T007 The L-shaped frame: top bar (name, live, alert button, go-to field) and side bar
  (places, Settings, user menu), the 45-degree cut and stripes, the phone's bottom bar
- [x] T008 Counters by severity, hosts up, checks OK, maintenance
- [x] T009 Alert cards with "I'm on it", most severe first
- [x] T010 Timeline of the last 24 hours from the incident list (`timeline-data.ts`, tested)
- [x] T011 Host numbers from three instant queries (`host-metrics.ts`, tested); table with value,
  bar and limit, problems first; filter on the table only
- [x] T012 Gauges and the CPU chart of the busiest hosts, loaded on demand; `Chart` with series
  colors, a limit line and each series' numbers

## Phase 4: US3, go to (P2)

- [x] T013 Go-to list (`Ctrl K`, `/`, the field): hosts, checks, open incidents, screens
  (`goto-data.ts`, tested); browser test

## Phase 5: US4, appearance (P3)

- [x] T014 Settings › Appearance with the segmented choice (`Segmented`, tested); browser test that
  the choice stays on the device

## Phase 6: Every screen

- [x] T015 Incidents screen with the alert cards; resolved ones in gray
- [x] T016 Forms, login and first start, panel mode, charts and severity badges in the new look
- [x] T017 Catalogs in both languages; guide `docs/guide/ui.md` and its translation

## Phase 7: Proof

- [x] T018 `make ui-check`: lint, unit tests, build, catalogs, budget (153 KB of 250), licenses
- [x] T019 Browser tests on desktop and phone, axe in both themes, no request to another host
- [x] T020 Benchmark on the Pi, small profile, with the host-number queries (SC-004)
- [x] T021 the project status notes, the roadmap page and the knowledge graph after the merge
