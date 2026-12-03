# Feature Specification: Themes

**Feature Branch**: `themes`

**Created**: 2026-12-03

**Status**: Draft

**Input**: Issue #348. The maintainer, 2026-12-03, after seeing the overview drawn solid, as
"Glass A" (square corners, light blur) and as "Glass B" (liquid: rounded, floating, stronger
light): "Glass: Vidro B (líquido, arredondado). […] Sobre o glass, foi por isso que te pedi
skins/temas […]. Era sobre isso, sobre mudar completamente o tema do Epiak mesmo. […] gostei muito
do glass B e estou pensando se não vale adotar como padrão, mas penso sobre isso depois. Em todo
caso, quero A e B."

**Decisions this spec builds on**: ADR-0014 and `docs/design/DESIGN.md`, which this spec revises
by the maintainer's choice: the look of Epiak is a theme, and "square corners, no glow, solid
panels" is the theme called Instrument, not a law of the product. What does not change in any
theme: saturated colour only on what is open, marks, lines and blocks with room, the faces, the
sentences, the contrast of text.

## What a theme is

A theme decides three things, each through tokens only: **colour** (already tokens, in light and
dark), **shape** (how round a corner is, whether the frame is cut or round, whether the bars touch
the edges or float) and **surface** (what a panel is made of: solid, or glass over the canvas).
Light and dark stay a separate choice: every theme has both.

The drawing the maintainer approved (kept outside the repository; its section 1, and its
stylesheet for the two glass looks) is the reference for the two new themes.

## User Scenarios & Testing

### User Story 1 - Choose the look (P1)

1. **Given** My settings › Appearance, **Then** there is a choice "Look" with three options, each
   with a small live preview: **Instrument** (today's look, the default), **Glass A** (the same
   square shapes and the cut of the frame; panels and bars are glass with a light blur) and
   **Glass B** (liquid: rounded panels that float, round bars with a margin around them, marks and
   the alert button as pills, stronger light on the edges).
2. **Given** a choice, **Then** it applies at once on this device and is remembered on it, as the
   theme (light, dark, system), the bar and the background are today; it is a device preference,
   so it does not go through the save bar.
3. **Given** the existing choices "bar: glass or solid" and "background", **Then** they stay and
   apply to Instrument; in the two glass looks the bars are glass by definition and the choice is
   shown as not applying, with one sentence saying why.

### User Story 2 - Every screen in every look (P1)

1. **Given** any screen, in any of the three looks, in light and in dark, **Then** nothing is
   clipped, nothing overlaps, focus is visible, and text has at least 4.5:1 against what is really
   behind it (for glass: the worst place of the canvas behind it).
2. **Given** Glass A or B, **Then** the canvas behind the glass is Epiak's own: soft, slow shapes
   of colour made from the series tokens, fixed while the page scrolls. Never an image, and never a
   severity colour: red and orange stay only on what is open.
3. **Given** a row, a mark, an input, a button, a counter, a card, a dialog, a menu, a tooltip, a
   chart's panel, **Then** its corners, its border and its ground come from the theme: no
   component writes a radius, a blur, a panel's ground or a shadow of its own.

### User Story 3 - It never costs the reading or the machine (P1)

1. **Given** a system that asks for less transparency (`prefers-reduced-transparency: reduce`) or
   a browser without `backdrop-filter`, **Then** the surfaces are solid in the theme's own colours
   and shapes.
2. **Given** panel mode (the wall, a television), **Then** the look is always Instrument, solid, as
   the design guide already says.
3. **Given** a long list, **Then** blur is on the surfaces (panels, bars, dialogs, menus), never on
   each row: a row is drawn on its panel.
4. **Given** reduced motion, **Then** the canvas does not move.

## Requirements

- **FR-001 Tokens.** `web/app/src/theme/tokens.css` gains the shape and surface tokens and defines
  them for each look under `:root[data-look="instrument" | "glass-a" | "glass-b"]` (absent means
  instrument), each in light and dark: radii for small things (marks, inputs, buttons), for panels
  and for bars, and a pill radius; the surface's ground, its border, its inner light, its shadow
  and its filter; the canvas' image; whether the frame's bars float (their margin and radius) and
  whether the frame's cut is drawn. Instrument's values reproduce today's pixels exactly.
- **FR-002 No literals.** Every CSS module takes radius, blur, panel ground and shadow from tokens.
  A test in the style of the existing ones for buttons fails when a module writes `border-radius`
  with a literal (a round dot, `50%`, is the one exception), `backdrop-filter`, or a `clip-path`
  for the frame's cut outside the shared place.
- **FR-003 Frozen files.** In `IncidentTimeline.module.css` and the alert card's styles the only
  change allowed is replacing a literal by the token whose Instrument value is that literal;
  their structure and their look in Instrument do not change by a pixel.
- **FR-004 Marks, the alert button, the frame.** A mark is a pill in Glass B and square in the
  other two; the alert button keeps its cut in Instrument and Glass A and is a pill in Glass B;
  the top bar and the rail float with a margin in Glass B.
- **FR-005 Contrast is measured, not hoped.** The glass tokens are chosen so that body text, muted
  text, marks of every tone and the severity words reach 4.5:1 over the brightest and the darkest
  place of the canvas behind the glass, in light and dark; the measured values go in the spec's
  `contrast.md`, as spec 025 did.
- **FR-006 The guide.** `docs/design/DESIGN.md` gains a section "Themes" (what a theme may change
  and what it may not; the three looks with their tokens) and stops stating square corners and
  solid panels as rules of the product: they are Instrument's. ADR-0014 gets a dated note of the
  revision, as the earlier ones.
- **FR-007 Sentences** in English and Brazilian Portuguese (`docs/design/MESSAGES.md`): the choice
  is "Look" / "Aparência", the options "Instrument" / "Instrumento", "Glass A" / "Vidro A",
  "Glass B" / "Vidro B", each with one sentence saying what it is.
- **FR-008** No API change; the choice lives in the browser as the other device preferences do.
  Instrument stays the default. (The maintainer may later make another look the default: nothing
  may assume Instrument is the only base.)

## Success criteria

- **SC-001** Unit tests for the preference and for FR-002's rule.
- **SC-002** Browser tests: choosing each look sets it and survives a reload; the overview, the
  incidents list, an incident's page, Hosts, the knowledge base and a settings screen pass the
  accessibility check (nothing serious) in each look, in light and dark; at 390 px nothing scrolls
  sideways in each look; with reduced transparency the surfaces are solid.
- **SC-003** In Instrument every existing browser test passes unchanged: the look did not move.
- **SC-004** Screenshots of the overview, an incident's page, Hosts and a settings screen in the
  three looks, light and dark, for the maintainer.
