# Feature Specification: Type, Severity Color and Glow

**Feature Branch**: `ui-type`

**Created**: 2026-11-14

**Status**: Implemented

**Input**: Maintainer feedback on v0.0.9 (pt-BR, verbatim): "não gostei da fonte, vc mudou? essa
fonte com bold muito forte é difícil de ler. Parece que estamos usando várias fontes." / "o Glow do
vermelho tá muito forte. Na verdade, parece que vc botou glow numas coisas e não botou em outras...
não tá consistente." / "É difícil distinguir laranja de amarelo. Dá pra chegar num meio termo
entre as cores fortes e o tom meio 'pastel' que tá agora?"

Design reference: [ADR-0014](../../docs/decisions/0014-adopt-the-epiak-visual-language.md),
[DESIGN.md](../../docs/design/DESIGN.md) (updated by this spec).

## User Scenarios

### US1 - One readable typeface
Text reads as one family. Titles and labels are no heavier than semibold, body is regular, values
medium. Chart axes use the same face as the numbers beside them. A plain `<button>` looks like every
other button.

### US2 - Orange and yellow apart
Critical, high and medium are told apart at a glance in both themes, without going back to the
saturated look that was dropped; every severity word passes WCAG AA on the panel.

### US3 - Glow that means something
Glow appears on exactly the open critical and high things, with one softer rule, in the dark theme
only.

## Requirements

- **FR-001** Two families only: IBM Plex Sans (text) and IBM Plex Mono (numbers, times, hosts,
  code), the same type family so they share proportions. Archivo is removed.
- **FR-002** No weight above 600 in the UI; sans titles and labels at most 600, body 400, mono
  values 500 (600 kept only where already imported for the chart's canvas labels).
- **FR-003** uPlot axes set `font` from `--mono`; no canvas or axis text falls back to the system.
- **FR-004** A global `button` rule gives every button the base look (border, height, face, hover,
  disabled); classed buttons refine it.
- **FR-005** `--crit`, `--high`, `--med` and `--crit-fill` as in the table below.
- **FR-006** Glow tokens: `--glow-crit`/`--glow-high` (ring plus halo, a card) and
  `--glow-crit-edge`/`--glow-high-edge` (halo only, the severity bar), plus `--glow-r`/`--glow-a`
  for filters. Dark theme: 1 px ring at 24% and 10 px halo at 12% (card), 8 px halo at 32% (bar).
  Light theme: all `0 0 0 0 transparent`.
- **FR-007** Glow is on: the Overview counters (critical, high; their top bar), open alert rows (their
  left bar), host rows with a problem (their left rule), the open incident's header, the host
  header of a host that is down, and the top-bar alert pill. Nothing else.
- **FR-008** Every transition respects `prefers-reduced-motion` (already global in `tokens.css`;
  the new button transition falls under it).

## Severity colors (before and after)

Contrast is WCAG relative luminance against `--panel` (light `#F3F3F2`, dark `#2A2D30`); ΔE is
OKLab ×100 between the pair. Computed with a script, 2026-11-14.

| Token | Light before | Light after | on panel | Dark before | Dark after | on panel |
|---|---|---|---|---|---|---|
| `--crit` | `#B5352C` | `#BD2631` | 5.43 | `#EC7D74` | `#F87B7E` | 5.36 |
| `--crit-fill` (white text) | `#B5352C` | `#BD2631` | 6.03 | `#C8473C` | `#CF3F46` | 4.72 |
| `--high` | `#9C4C15` | `#B84A00` | 4.71 | `#E39158` | `#F58A38` | 5.65 |
| `--med` | `#7A5C0C` | `#876400` | 4.91 | `#D9AD4B` | `#F2C230` | 8.27 |

On `--raised`: light 5.77 / 5.00 / 5.22; dark 4.56 / 4.81 / 7.03 (crit, high, med). On the canvas
the light values are 3.6 to 4.2 (they are never body text there).

Distance between high and medium (the pair that was confused): before 7.4 light, 7.6 dark; after
10.5 light, 13.6 dark. Hue: critical 355 / 358 deg, high 24 / 26 deg, medium 44 / 45 deg. Critical
to high went from 6.9 / 6.8 to 7.4 / 9.2. Medium moved from a brown/olive to a gold, and critical
from a brick toward a crimson, so the three no longer share a warm brown family.

## Assumptions

- Plex Sans over Inter: it needs no second superfamily decision, pairs with the Plex Mono already
  shipped, and is open (OFL). The new dependency `@fontsource/ibm-plex-sans` (5.3.0, static
  400/500/600) replaces `@fontsource-variable/archivo`; `NOTICE` and `package-lock.json` follow.
  ADR-0014 names Archivo; it is left as the historical record, DESIGN.md is current.
- Mono stays for values, times and host names as DESIGN.md already says; this spec did not change
  where mono is used, only its weight.
- A host that is down (state `down`) gets the critical rule and glow on its header; impacted does
  not (medium never glows).
- Incident rows in the Incidents list and the overview timeline are owned by other work and are not
  changed here; they carry no glow today.
- Light theme has no glow at all (not even a hairline): its borders already carry the edge.
- Weights were lowered by a mechanical pass over `*.module.css`; the stricter hierarchy relies on
  size, case and spacing.

## Success Criteria

- Lint, unit tests, build and `npm run check` pass.
- No CSS rule sets a weight above 600; no `box-shadow` mentions a glow outside the six tokens.
