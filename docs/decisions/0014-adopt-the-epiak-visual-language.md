---
status: accepted
date: 2026-10-17
decision-makers: maintainer
---

# Adopt the Epiak visual language, with bundled fonts under the SIL Open Font License

## Context and Problem Statement

Spec 004 built the daily screens with a plain, neutral look and left the visual design for later.
The maintainer then reviewed five rounds of a sketch of the overview and settled on a direction.
Two things in it need a decision of record:

- **The visual language itself.** It decides what every screen looks like, and it constrains the
  configuration screens of spec 006, so contributors and agents need one place that states it.
- **The fonts.** The direction uses two typefaces. A self-hosted monitoring tool cannot load them
  from a font service: many installations have no internet access, and a request to a third party
  on every page load leaks who uses Epiak (Principle VI). So the fonts ship inside the binary. Both
  are under the SIL Open Font License 1.1 (OFL-1.1), which is not in the license list of ADR-0006
  and ADR-0012.

The principle the maintainer set for every screen: **a dashboard exists to deliver information,
and a monitoring tool exists to find problems fast and draw attention to the alerts. Beauty comes
as a consequence.**

## Decision Drivers

* An alert is seen first, and nothing else competes with it for attention.
* Numbers read fast: large, aligned, with their limit next to them.
* Nothing that looks generated or decorative: no gradients, no glow, no colored cards.
* Works offline, on a phone, and on a television left on in a corridor.
* WCAG 2.2 AA contrast in both themes (ADR-0009).

## Considered Options

* A grayscale instrument with color only for alerts, and bundled OFL fonts
* Keep spec 004's neutral look and the system fonts
* A colorful dashboard, one color per metric and tinted cards

## Decision Outcome

Chosen option: **a grayscale instrument with color only for alerts, and bundled OFL fonts.** The
complete rules, with values, are in [`docs/design/DESIGN.md`](../design/DESIGN.md). This ADR fixes
the parts that should not change without a new decision.

### Color

- **Gray, from light gray to charcoal.** The light theme has a light gray canvas. The dark theme
  has a charcoal canvas, not black. Black and white appear only in details: the frame, the
  selected control.
- **Color means a problem that is open.** The severity colors (critical, high, medium, low) appear
  only on what is open now: an active alert, the counter of a severity that has something open, a
  value past its limit. A severity with nothing open is gray, and so is a resolved event.
- **"Up" is not colored loudly.** A small green dot next to the word, never a green number or a
  green card.
- **Chart series have their own palette** (blue, violet, cyan), chosen so that no series can be
  mistaken for an alert.
- **No tinted surfaces.** A severity color mixed into a background turns muddy on gray (amber on
  charcoal reads as olive green), so colors appear as a line, a dot, a word or a number, never as
  a fill.
- A color always travels with a word: severity and state are never shown by color alone.

### Shape

- **The frame is one L-shaped bar**, across the top and down the left side, in the darkest tone.
  It has square corners. The end of the top bar is cut at 45 degrees and followed by two parallel
  45-degree stripes (`___///`), and so is the bottom of the side bar. The cut is Epiak's mark.
- **Square corners everywhere**: panels, buttons, inputs, tags. Circles only for status dots.
- **No shadows on content.** Depth comes from steps of gray and from lines.

### Type

- **Archivo** (variable weight) for text and headings, and **IBM Plex Mono** for numbers, times,
  units, host names in tables, and code. Numbers use tabular figures.
- Small labels are uppercase with wide letter spacing; running text is never uppercase.

### Appearance belongs to the device

Settings › Appearance has three choices. Each is kept in the browser, like the theme of spec 004
(research R10):

| Choice | Options | Default |
|---|---|---|
| Theme | light, system, dark | system |
| Bar | glass (translucent, the content blurs under it), solid | glass |
| Background | plain, grid (a faint oscilloscope graticule) | plain |

- Panel mode (television) is always solid and plain: translucency costs too much on weak devices.
- The bar turns solid on its own when the browser does not support it, or when the system asks
  for reduced transparency. Animations stop when the system asks for reduced motion.

### Fonts

- The two families ship inside the UI build, unmodified, from the Fontsource packages on npm.
  Only the Latin subsets download, through `unicode-range`; other scripts load only on a page
  that needs them.
- **OFL-1.1 is accepted for fonts only.** The OFL lets a font be bundled and redistributed with
  any software. It forbids selling the font by itself, and a modified font must change its name.
  Epiak does neither.
- `NOTICE` names each font, its copyright holder and its license, and the OFL text ships with the
  source, as the license requires.
- The UI license check allows OFL-1.1 only for packages that contain fonts and nothing else.

### Consequences

* Good, because an open alert is the only saturated color on the screen, so it is found in a
  glance, even from across a room.
* Good, because the look is specific to Epiak: the L-shaped frame and its 45-degree cut work as a
  signature without a logo.
* Good, because Epiak makes no third-party request to draw a page.
* Bad, because the fonts add about 110 KB to the first visit, outside the 250 KB JavaScript budget.
  The browser caches them after that.
* Bad, because the frame and its cut need care on small screens. On a phone the side bar becomes
  a bottom bar, and the cut stays on the top bar.
* Bad, because a new license enters the project, if only for fonts.

### Confirmation

- `docs/design/DESIGN.md` holds the tokens and rules, and `web/app/src/theme/tokens.css` follows it.
- The browser tests check contrast (axe, WCAG 2.2 AA) on every screen, in both themes.
- `make ui-check` fails if a shipped package has a license outside the list, and accepts OFL-1.1
  only for font packages.
- No request leaves the Epiak server when a page loads: the browser tests fail on any request to
  another host.

## Pros and Cons of the Options

### A grayscale instrument with color only for alerts, and bundled OFL fonts

* Good, because attention goes where the maintainer wants it: to what is broken.
* Good, because it reads as a tool, not as a template.
* Bad, because a new license and about 110 KB of fonts.

### Keep spec 004's neutral look and the system fonts

* Good, because no new dependency and nothing to download.
* Bad, because numbers and labels vary by operating system, and the screens have no identity of
  their own.

### A colorful dashboard, one color per metric and tinted cards

* Good, because it is what many dashboard templates look like.
* Bad, because when everything has a color, nothing draws attention. The maintainer reviewed this
  version and rejected it.

## Revisions

The decision above stands as it was written. These notes record what the maintainer changed
later; `docs/design/DESIGN.md` is the current statement of every rule and value.

- **2026-11-29, small labels** (spec 085). The rule "small labels are uppercase with wide letter
  spacing" is revised. Buttons, table headers, rail labels, panel and group headings, small labels,
  crumbs and dialog titles are now in sentence case, without wide tracking and one step larger.
  Uppercase stays only where it carries meaning: the name `EPIAK`, the alert button, and the badges
  and severity words that say something needs someone (CRITICAL, EXPOSED, SILENT). Running text is
  still never uppercase.
- **2026-11-29, the dark canvas.** The dark theme stays charcoal, not black, but its canvas and
  hairlines moved one step darker so panels read as raised. This ADR names no hex value for it; the
  values are in DESIGN.md §2.
- **2026-11-29, motion and buttons** (spec 085). "No glow, no gradients" and "animations stop under
  reduced motion" stand. Motion now has tokens (250, 320 and 400 ms tiers) and buttons one shared
  language; see DESIGN.md §4 and §10.
- **2026-12-03, marks and room** (spec 105). "Color only on what is open now" stands for saturated
  color: a rule, a number, a severity word. It is revised for one thing: a small mark, with a tint
  no wider than its word, may say what differs from the rest of a list or a panel (a severity, a
  state such as a draft, a kind such as a resolution), in a severity token or in a series token
  that is never a severity's hue. The maintainer was shown four screens as they were, with room
  and hierarchy only, and with marks too, and chose the marks on all four, as the standard for
  every screen. A surface, a row or a card is still never tinted; see DESIGN.md §4, "Mark" and
  "Lines and blocks with room".
- **2026-12-03, themes** (spec 108). The look of Epiak becomes a theme, a device choice beside
  light and dark. "Square corners everywhere", "no shadows on content" and solid panels are the
  theme called Instrument, the default, which keeps today's look pixel for pixel. Two more looks
  are offered: Glass A (the same square shapes and the frame's cut, panels and bars of glass with a
  light blur) and Glass B (round floating panels and bars, marks and the alert button as pills).
  What does not change in any look: saturated colour only on what is open, marks, the faces, the
  sentences and the contrast of text, measured over the canvas behind the glass. Panel mode stays
  Instrument, and glass turns solid under reduced transparency. The maintainer saw the overview
  drawn in the three looks and asked for both glass looks; whether one becomes the default is left
  for later. See DESIGN.md §11.
