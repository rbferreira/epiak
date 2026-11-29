# Spec 095: interface polish before going public

Small interface defects found while taking the README screenshots. Each is one commit.

## Requirements

- **FR-001** The overview's "Checks OK" counter counts every check, a host's own among them: `checks_up` of `checks` (contract: `contracts/rest-api.yaml`). Before, it counted only the checks that belong to no host.
- **FR-002** The probable cause rating buttons use line icons in the text colour, not emoji.
- **FR-003** A group heading on the hosts list never writes a count of zero.
- **FR-004** The network map's Fit leaves room for the hint, so every device is fully visible.
- **FR-005** On a phone the incident page's actions use the full width.
- **FR-006** The knowledge screen's counters all have a caption, or none does.
- **FR-007** A host fact's label and value read as one fragment, with no second colon.
- **FR-008** The rail and the screen agree on the name "Containers".

## Tasks

- [x] T001 FR-001: `internal/api/live.go`, `overviewModel.ts`, `Overview.tsx`, tests
- [x] T002 FR-002: thumb icons in `Icon.tsx`, used by `ProbableCause.tsx`
- [x] T003 FR-003: `groupCounts` in `hosts-data.ts`, used by `Hosts.tsx`
- [x] T004 FR-004: `HUD_RESERVE` in `network-map.ts`, used by Fit and the centring in `NetworkMap.tsx`
- [x] T005 FR-005: `Incident.module.css`, the actions grid stretches on a phone
- [x] T006 FR-006: the "All" counter says how many are archived, or "none archived"
- [x] T007 FR-007: the agent fact reads "None (ping and checks only)", "Connected, version", "Not reporting since"
- [x] T008 FR-008: `rail.containers` is "Containers" ("Contêineres"), as the screen is titled; the `G D` shortcut stays
