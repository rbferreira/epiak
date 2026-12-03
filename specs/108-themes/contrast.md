# Contrast of the glass looks (FR-005)

Measured 2026-12-03 by `contrast.py` (`python3 specs/108-themes/contrast.py`),
with the token values of `web/app/src/theme/tokens.css` at that date. WCAG 2 contrast, from
relative luminance; colours composited as the browser does for `color-mix(in srgb)` and alpha.

**How.** Behind a glass panel is the canvas. Its places are the plain canvas (`--bg`) and the
centre of each of its three shapes of colour (`--glow-1` to `--glow-3`, at 55% in Glass A and in
full in Glass B), the brightest and the darkest the canvas gets. The glass ground (`--glass`) is
laid over each place, and every text colour is measured against each result; the table gives the
worst. The blur only averages the canvas, so the unblurred centre of a shape is the worst case.
Marks are their word (the tone mixed 68% with `--strong`, 62% for a series tone; plain: `--text`
78% with `--muted`) over their 13% tint (plain: `--wash`) over the glass. The bars are measured
over what scrolls under them: the canvas, or a raised panel (the lightest large thing).

**Result.** Every pair is 4.5:1 or more, in both themes and both glass looks. The tightest: muted
text straight on the light canvas (4.65:1 in Glass B, against 4.8:1 on the plain canvas), `--high`
on light glass (4.55:1), the bar's muted text over a light raised panel (4.75:1).

**Why these values.**

- Light glass is white at 64%: at 50% (the drawing's value) `--high` and `--med` fell to about
  4.4:1 over the canvas.
- The light canvas's shapes are tints of the series toward white (`--s1` 30%, `--s6` 30%, `--s2`
  26%), never darker than `--bg`: shapes of the series itself over the light canvas put muted text
  on the canvas under 4:1.
- The glass looks' bars are `--bar` at 86%. Instrument's glass bar (`--bar-glass`, 84% light) puts
  the bar's muted text at 4.45:1 over a raised panel in the light theme; this spec does not change
  Instrument, so that value stays as it was and is reported, not fixed.

## light, glass-a

Canvas places: canvas #d6d7d5, s1 shape #cbd6e2, s6 shape #c2dad4, s2 shape #e1d4da
Glass ground over them: #f0f1f0, #ecf0f5, #e9f2ef, #f4eff2

| Text | On | Worst ratio | Where |
|---|---|---|---|
| strong | glass | 16.78 | s6 shape |
| strong | canvas | 13.01 | s6 shape |
| text | glass | 13.62 | s6 shape |
| text | canvas | 10.56 | s6 shape |
| muted | glass | 6.08 | s6 shape |
| muted | canvas | 4.71 | s6 shape |
| muted | heading row | 6.77 | s6 shape |
| strong | heading row | 18.69 | s6 shape |
| --crit word | glass | 5.27 | s6 shape |
| --high word | glass | 4.57 | s6 shape |
| --med word | glass | 4.77 | s6 shape |
| --low word | glass | 5.08 | s6 shape |
| --up word | glass | 5.47 | s6 shape |
| --maint word | glass | 5.89 | s6 shape |
| crit mark | glass | 6.76 | s6 shape |
| high mark | glass | 6.17 | s6 shape |
| med mark | glass | 6.34 | s6 shape |
| low mark | glass | 6.61 | s6 shape |
| up mark | glass | 6.91 | s6 shape |
| maint mark | glass | 7.24 | s6 shape |
| s1 mark | glass | 6.32 | s6 shape |
| s2 mark | glass | 6.58 | s6 shape |
| s4 mark | glass | 6.53 | s6 shape |
| s6 mark | glass | 6.06 | s6 shape |
| plain mark | glass | 10.05 | s6 shape |
| bar text | bar | 7.66 | a raised panel |
| bar muted | bar | 4.75 | a raised panel |

## light, glass-b

Canvas places: canvas #d6d7d5, s1 shape #c2d6ed, s6 shape #b2dcd3, s2 shape #ead1de
Glass ground over them: #f0f1f0, #e9f0f9, #e3f2ef, #f8eef3

| Text | On | Worst ratio | Where |
|---|---|---|---|
| strong | glass | 16.68 | s6 shape |
| strong | canvas | 12.83 | s6 shape |
| text | glass | 13.54 | s6 shape |
| text | canvas | 10.41 | s6 shape |
| muted | glass | 6.05 | s6 shape |
| muted | canvas | 4.65 | s6 shape |
| --crit word | glass | 5.24 | s6 shape |
| --high word | glass | 4.55 | s6 shape |
| --med word | glass | 4.74 | s6 shape |
| --low word | glass | 5.05 | s6 shape |
| --up word | glass | 5.44 | s6 shape |
| --maint word | glass | 5.85 | s6 shape |
| crit mark | glass | 6.71 | s6 shape |
| high mark | glass | 6.13 | s6 shape |
| med mark | glass | 6.31 | s6 shape |
| low mark | glass | 6.57 | s6 shape |
| up mark | glass | 6.88 | s6 shape |
| maint mark | glass | 7.20 | s6 shape |
| s1 mark | glass | 6.29 | s6 shape |
| s2 mark | glass | 6.54 | s6 shape |
| s4 mark | glass | 6.49 | s6 shape |
| s6 mark | glass | 6.03 | s6 shape |
| plain mark | glass | 10.00 | s6 shape |
| bar text | bar | 7.66 | a raised panel |
| bar muted | bar | 4.75 | a raised panel |

## dark, glass-a

Canvas places: canvas #131416, s1 shape #1d2938, s6 shape #13292b, s2 shape #2a1f26
Glass ground over them: #202225, #242b34, #202b2e, #2a272c

| Text | On | Worst ratio | Where |
|---|---|---|---|
| strong | glass | 13.05 | s1 shape |
| strong | canvas | 13.46 | s1 shape |
| text | glass | 11.08 | s1 shape |
| text | canvas | 11.44 | s1 shape |
| muted | glass | 5.81 | s1 shape |
| muted | canvas | 6.00 | s1 shape |
| muted | heading row | 5.14 | s1 shape |
| strong | heading row | 11.54 | s1 shape |
| --crit word | glass | 5.51 | s1 shape |
| --high word | glass | 5.81 | s1 shape |
| --med word | glass | 8.50 | s1 shape |
| --low word | glass | 5.66 | s1 shape |
| --up word | glass | 5.70 | s1 shape |
| --maint word | glass | 6.13 | s1 shape |
| crit mark | glass | 5.90 | s1 shape |
| high mark | glass | 6.06 | s1 shape |
| med mark | glass | 7.26 | s1 shape |
| low mark | glass | 6.02 | s1 shape |
| up mark | glass | 6.02 | s1 shape |
| maint mark | glass | 6.26 | s1 shape |
| s1 mark | glass | 5.78 | s1 shape |
| s2 mark | glass | 5.64 | s1 shape |
| s4 mark | glass | 5.72 | s1 shape |
| s6 mark | glass | 5.81 | s1 shape |
| plain mark | glass | 7.93 | s1 shape |
| bar text | bar | 16.17 | a raised panel |
| bar muted | bar | 6.12 | a raised panel |

## dark, glass-b

Canvas places: canvas #131416, s1 shape #263a54, s6 shape #133a3c, s2 shape #3d2734
Glass ground over them: #202225, #283340, #203335, #322a32

| Text | On | Worst ratio | Where |
|---|---|---|---|
| strong | glass | 11.76 | s1 shape |
| strong | canvas | 10.55 | s1 shape |
| text | glass | 9.99 | s1 shape |
| text | canvas | 8.96 | s1 shape |
| muted | glass | 5.24 | s1 shape |
| muted | canvas | 4.70 | s1 shape |
| --crit word | glass | 4.96 | s1 shape |
| --high word | glass | 5.24 | s1 shape |
| --med word | glass | 7.66 | s1 shape |
| --low word | glass | 5.10 | s1 shape |
| --up word | glass | 5.13 | s1 shape |
| --maint word | glass | 5.52 | s1 shape |
| crit mark | glass | 5.37 | s1 shape |
| high mark | glass | 5.52 | s1 shape |
| med mark | glass | 6.59 | s1 shape |
| low mark | glass | 5.45 | s1 shape |
| up mark | glass | 5.45 | s1 shape |
| maint mark | glass | 5.67 | s1 shape |
| s1 mark | glass | 5.24 | s1 shape |
| s2 mark | glass | 5.13 | s1 shape |
| s4 mark | glass | 5.19 | s1 shape |
| s6 mark | glass | 5.26 | s1 shape |
| plain mark | glass | 7.15 | s1 shape |
| bar text | bar | 16.15 | s1 shape |
| bar muted | bar | 6.12 | s1 shape |

