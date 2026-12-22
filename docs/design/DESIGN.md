# Epiak design system

How Epiak looks, and why. The decision of record is
[ADR-0014](../decisions/0014-adopt-the-epiak-visual-language.md); this file holds the working
rules and values. The tokens live in `web/app/src/theme/tokens.css`, and that file follows this
one. When the two disagree, fix one of them in the same change.

This file is written for people and for coding agents alike. Section 9 is a short brief for an
agent asked to build a screen.

## 1. Principle and atmosphere

> A dashboard exists to deliver information. A monitoring tool exists to find problems fast and
> draw attention to the alerts. Beauty comes as a consequence.

Epiak looks like an instrument: a gray panel with a dark frame, numbers in a monospaced face, and
saturated color only where something is wrong. A screen where everything works is calm and nearly
colorless. A screen with an open critical alert has one red thing on it, and the eye goes there.

Calm is not packed. A screen is read at a glance (spec 105, chosen by the maintainer on
2026-12-03, revising ADR-0014): what matters comes first and heavier, what supports it is quieter,
the same fact sits in the same place on every line, nothing is said twice, and a small quiet mark
says what differs from the rest (§4, "Mark" and "Lines and blocks with room"). A screen that reads
as a block of text is a bug to fix.

What Epiak never looks like: a dashboard template. No gradients on content, no glow, no colored
cards, no icon for every label, no marketing words. How round a corner is and what a panel is made
of belong to the look (§11, "Themes"): Instrument, the default, is square and solid.

## 2. Color

### Neutrals

| Token | Role | Light | Dark |
|---|---|---|---|
| `--bg` | Canvas behind everything | `#D6D7D5` | `#131416` |
| `--panel` | Panels, tables, cards | `#F3F3F2` | `#2A2D30` |
| `--raised` | Inputs, hover, panel heading rows, a step above a panel | `#FAFAF9` | `#35383C` |
| `--line` | Borders and dividers | `#C6C7C4` | `#3A3D42` |
| `--line-2` | Control borders (inputs, buttons), group rules | `#898C8A` | `#7F848B` |
| `--dim` | Decoration only: ticks, empty tracks. Never text | `#A4A6A9` | `#55585D` |
| `--muted` | Secondary text, labels, units | `#565A5E` | `#A2A6AB` |
| `--text` | Body text | `#222426` | `#E2E3E5` |
| `--strong` | Headings, values, selected controls | `#0E0F10` | `#F5F5F4` |

The light theme is light gray; the dark theme is charcoal. Neither is white or black: those are
for details. Since 2026-11-13 the canvas sits further from the panels (light: canvas darker, panels
lighter; dark: canvas nearer black) so a panel reads as an object, not as a tint of the page.
Spec 085 (approved by the maintainer, 2026-11-29) takes the dark canvas one step further,
`#1A1C1E` → `#131416`, with subtler dividers (`--line` `#41454A` → `#3A3D42`), and the frame with
it (`#0E0F10` → `#08090A`) so the frame stays the darkest tone; the light theme does not change.
Panel against canvas goes from 1.23:1 to 1.33:1. Still charcoal, not black.

Contrast, computed (WCAG, relative luminance): text on panel 14.0:1 light, 10.8:1 dark; text on
canvas 14.4:1 dark; muted on canvas 4.8:1 and 7.5:1, on panel 6.3:1 and 5.7:1, on raised 6.7:1 and
4.8:1 (every text pair above 4.5:1); `--line-2` on panel 3.06:1 and 3.53:1, on raised 3.25:1 and
3.00:1, on the dark canvas 4.89:1 (control borders above 3:1; against the light canvas it is 2.35:1,
a decoration there, never the only cue). `--line` is a divider, not a control border: 1.27:1 on the
dark panel, 1.08:1 on raised, where the step of gray already separates.

### A code to scan

`--code-ink` (`#000000`) and `--code-paper` (`#FFFFFF`), the same in both themes: a QR code (the
two-factor set-up, spec 089) is black on white with its quiet zone, because not every
authenticator app reads one inverted. Nothing else uses them.

### The frame

| Token | Role | Light | Dark |
|---|---|---|---|
| `--bar` | The L-shaped bar, solid | `#2A2C2F` | `#08090A` |
| `--bar-glass` | The bar when it is glass | `#2A2C2F` at 84% | `#08090A` at 82% |
| `--bar-fg` | Text and icons on the bar | `#ECECEB` | `#ECECEB` |
| `--bar-muted` | Secondary text on the bar | `#B9BCC0` | `#8F9297` |
| `--bar-hi` | The selected place, the search field | white at 9% | white at 8% |

The frame is dark in both themes, so it reads as one object around the content.

### Severity and state

Color means **a problem that is open now**. Everything else is gray.

| Token | Meaning | Light | Dark |
|---|---|---|---|
| `--crit` | Critical; a host or check down | `#BD2631` | `#F87B7E` |
| `--crit-fill` | A solid red block with white text on it (alert button, counts on the bar) | `#BD2631` | `#CF3F46` |
| `--high` | High | `#B84A00` | `#F58A38` |
| `--med` | Medium; a value past its limit; impacted | `#876400` | `#F2C230` |
| `--low` | Low | `#3B65A8` | `#7EA6DA` |
| `--up` | Up: only as a small dot | `#276D45` | `#63B486` |
| `--maint` | Maintenance | `#5A45C8` | `#ABA2E6` |
| `--state-unknown` | No data yet | `--muted` | `--muted` |

Since 2026-11-14 (spec 025) critical is a crimson, high a true orange (hue 24 to 26) and medium a gold
(hue 44 to 45), between the pastel of before and full saturation. On `--panel` every one is at
least 4.7:1 light and 5.3:1 dark; high and medium are 10.5 (light) and 13.6 (dark) apart in OKLab
×100. Measured values: `specs/025-type-and-color/spec.md`.

Rules:

- A severity color appears on **an open alert**: its left rule, its severity word, the counter of
  that severity, a value past its limit. A severity with nothing open is gray. A resolved event is
  gray, with two named exceptions: its 4 px rule is `--up` (it came back), and the small symbols of
  a timeline keep their color. Its severity is a plain mark, never a green or a colored word.
- The public status page (`/status`, read by people without a login) draws each day as a bar, green
  when nothing was wrong: the convention of status pages, and the only screen where "up" is more
  than a dot.
- **Never as a surface.** A severity color mixed into a panel, a card or a row turns muddy on
  gray: amber on charcoal reads as olive. Use a line, a dot, a word, a number or a mark (§4,
  "Mark": a tint no wider than its word). The one solid block is the alert button on the bar,
  because it is the single most important control on the screen.
- "Up" is a small green dot next to the word "up". Never a green number, a green card or a green
  ring.
- A color always travels with a word. Severity and state are never shown by color alone.

### Chart series

Charts are history, not alarms, so they have a palette of their own. The order is fixed and never
cycled: it keeps neighbours apart for color-blind readers. Checked (2026-10-25) under protanopia and
deuteranopia on `--panel` in both themes: worst neighbouring pair ΔE 9.6 (OKLab ×100, target 8),
normal vision 16.0 or more, every series at least 3:1 on the panel. A seventh series folds into
"Other". A chart with one series uses `--s1`.

| Token | Light | Dark |
|---|---|---|
| `--s1` blue | `#3475C4` | `#5294E6` |
| `--s2` magenta | `#AF4D80` | `#D06B9E` |
| `--s3` green | `#428731` | `#60A750` |
| `--s4` violet | `#825EB9` | `#A07CDB` |
| `--s5` gold | `#976B03` | `#BD8708` |
| `--s6` teal | `#00896C` | `#12A7A7` |

Magnitude (a heatmap) is one blue from light to dark (dark to light on the dark panel); zero is
`--well`:

| Token | Light | Dark |
|---|---|---|
| `--seq-1` … `--seq-6` | `#B5CDEB` `#8FB4E4` `#6598D8` `#407BC5` `#2460A8` `#164781` | `#314968` `#395F8F` `#4576B4` `#578ED4` `#77ABEC` `#A1C7F8` |

The previous palette (`#2F63B0` … `#4E5A6B`) failed that check: blue and violet were the same color
to a deuteranope, and three of five read as gray.

A limit line on a chart is gray and dashed, with its value written next to it.

## 3. Typography

| Family | Use |
|---|---|
| **IBM Plex Sans** (400, 500, 600) | Text, headings, labels, buttons |
| **IBM Plex Mono** (400, 500, 600) | Numbers, times, units, code, PromQL; chart axes |

No weight above 600 anywhere (spec 025); titles and labels 600, body 400, values 500. Both are bundled with the UI (ADR-0014), Latin subset first. Fallbacks: `"Helvetica Neue", Arial,
sans-serif` and `ui-monospace, Menlo, Consolas, monospace`.

| Role | Face | Size / line | Weight | Notes |
|---|---|---|---|---|
| Big number (counters) | Mono | 30 / 1 | 500 | Tabular figures |
| Value in a table | Mono | 17 / 1 | 500 | Unit after it at 11.5, `--muted` |
| Page title | Sans | 22 / 1.2 | 600 | Sentence case |
| Host name in a card | Sans | 17 / 1.2 | 600 | |
| Host name in a table | Sans | 15.5 / 1.2 | 600 | |
| Body | Sans | 15 / 1.45 | 400 | |
| Meta line (times, durations) | Mono | 12.5 / 1.5 | 400 | Important part at 600, `--text` |
| Panel heading | Sans | 13.5 / 1.2 | 600 | Sentence case, no tracking (spec 085) |
| Label | Sans | 12 / 1.2 | 600 | Sentence case, no tracking, `--muted` (spec 085) |
| Brand | Sans | 12 / 1 | 600 | `EPIAK`, 0.2em letter spacing |

- Numbers always use tabular figures, so columns line up and live values do not jump.
- **Uppercase carries meaning, nothing else** (spec 085, approved by the maintainer on
  2026-11-29, revising ADR-0014): the name `EPIAK`, the alert button, and the four words that say
  something needs someone, on a thing that is open: CRITICAL, HIGH, EXPOSED, SILENT (capitals carry
  0.08em of tracking, at 10.5 px in a mark; medium, low, a state such as "open" or "resolved", and
  anything closed are in sentence case). Buttons, table headers, rail
  labels, panel and group headings, small labels, crumbs and dialog titles are in sentence case
  without wide tracking, one step larger than they were in uppercase (10.5 → 12 px, 12 → 13.5 px,
  9 → 10.5 px in the rail). Running text is never uppercase.

## 4. Components

### The frame

- One **L-shaped bar**: across the top, 48 px tall, and down the left side, 76 px wide. The
  content scrolls under it.
- **The cut.** The top bar ends in a 45-degree cut, followed by two parallel 45-degree stripes,
  11 px wide with 6 px gaps (`___///`), reaching the right edge of the window. The side bar ends
  the same way at the bottom. The cut is Epiak's mark; nothing else on the screen is cut at 45
  degrees, except the alert button. A look may leave it out (Glass B's bars are round and float,
  §11); it is drawn in one place, `components/Cut.module.css`.
- **Top bar, left to right:** `EPIAK` in the corner where the two bars meet; the live status
  ("Live", a small dot); the **alert button**; and, at the far right, the **go-to field**.
- **Side bar, top to bottom:** the places (Overview, Incidents, Hosts, SLA, Charts, and Panels for
  administrators), then Settings right under them; at the bottom, the signed-in user, which opens a
  menu with My settings, Explore (kept out of the way, ADR-0010) and sign-out. The current place
  has a light rule on its left edge and a lighter background. Labels are short, one word, so they
  fit the 76 px bar.
- **Alert button:** a solid `--crit-fill` block with white text, its right end cut at 45 degrees (a
  pill in Glass B).
  It shows the number of open alerts, the word "Alerts", and the split by severity ("1 critical ·
  1 medium").
  With nothing open it turns gray and says "No alerts". It opens the incident list.
- **Go-to field** (`Ctrl K`, or `/`): a search that **goes somewhere**, never a filter. It lists
  hosts, checks, open incidents and screens that match, and Enter opens the first. The screen
  behind it never changes.
- **Before a session** (login, first start, restore): a card on the canvas, topped by a piece of
  the top bar with `EPIAK` in it and the cut at its right end. The name lives only in that band;
  the screen's heading below it stays plain.

### Counters (the top of the overview)

A row of cells, divided by 1 px lines, no gaps: Critical, High, Medium, Hosts up, Checks OK,
Maintenance.

- A label, a big number, a short context in mono ("1 host down", "5 / 6").
- A severity cell with something open shows its number in the severity color and a 3 px rule of
  that color on top. Otherwise it is gray; a zero is `--muted`.
- A view counter of a list (§ Pages) that counts what waits for a person (drafts to review, hosts
  that need attention, devices exposed) may show its number and rule in `--med` while it is not
  zero. No other counter is colored.

### Alert card

An open incident on the overview (spec 105). Compact: the maintainer found a roomier version "too
much room", so an incident with a two-line cause is at most about a quarter taller than a packed
one. The room comes from weight and alignment, not from padding.

- A 4 px rule of the severity color on the left; the rest is a normal panel.
- First line: the severity as a mark (§ "Mark"), the host or check name (15 px, 600, `--strong`),
  what is wrong in `--text`; at the right edge, always, how long it has been open (mono, 600) and
  since when (mono, `--muted`).
- The probable cause, when there is one, under it: `--muted`, 13 px, at most 72 characters wide,
  after a small label that names it.
- Last line: at the left, how many are affected and maintenance, as plain marks; at the right, who
  took it (a plain mark) or **"Nobody took it yet"** as a mark in the severity color with a pulsing
  dot, then the action: "I'm on it" (filled, `--strong`) when nobody took it, "Open" (outlined)
  when someone did, and at most one quiet link to where the thing lives ("See host"). The pulse is
  the only loop on the overview: nothing else moves unless someone acts (§10).
- Order: most severe first, then oldest first.

### Timeline

Every timeline (the overview's last 24 hours, an incident's "What happened") is a vertical line
with a symbol for each entry, the time in mono on its left and the entry on its right. The symbols
(chosen by the maintainer, 2026-10-17):

| Symbol | Means |
|---|---|
| ◆ diamond in the severity's color (`--crit`, `--high`, `--med`, `--low`) | an incident opened or changed (unstable, still down, a dependent impacted) |
| ◇ hollow gray diamond | information only: a notice sent, an agent updated |
| ■ square in `--strong` | someone took it ("I'm on it") |
| ● green dot (`--up`) | resolved, or a dependent recovered |

- The symbol keeps its color after the incident is resolved: the line tells the story, red at
  the opening and green at the end. The text of a resolved incident is `--muted`. (This is the one
  exception to "color only on what is open", and only for these small symbols.)
- Overview: newest first, the detail under the entry; the detail of an incident still open is in
  its color ("Critical · open, 1 day ago"); an entry from yesterday says "yesterday" under its time.
- Incident: oldest first, **one line per entry**, the day before the time when it changes
  ("16/10 06:17:39"). A notice names its channels ("Notified · Telegram `homelab-alerts`"), a
  failed one in `--crit`. A run of reminders is one line: "24 reminders, until 16/10 18:18".

### Ring gauge

A ring of 48 ticks. Ticks up to the value are `--muted`, the rest `--dim`. A short darker tick
marks the limit. The value sits in the middle in mono. The ring turns `--med` only when the value
is past its limit. A gauge never uses green, and never a solid arc.

### Host header

A card (`--panel`, 1 px `--line`, `--lift`) in two bands. Above: the identity on the left (name in
mono 26 px, the state word, the address in mono `--muted`, what it depends on, its labels) and the
actions on the right, grouped (`role="group"`), wrapping under the identity on a phone. Below: the
facts as a grid of cells divided by 1 px lines, like the counters: package, Coolify and Proxmox
origin, temperature, agent. A cell is a label (12 px, `--muted`) over its value (mono 14
px, `--strong`). `HostHeader` takes the actions as a prop and each fact as a `Fact` child: a new
action or fact is one more child, nothing else moves.

### Table

- Header: labels (`--muted`), numbers right-aligned.
- A metric cell is the value in mono with its unit, over a 4 px bar. The bar has a tick at the
  limit, and turns `--med` or `--crit` past it, together with the value.
- A row with a problem has a 4 px `--crit` rule on its left. The problems come first.
- The name, and below it in words what Epiak knows: how the host is watched ("agent", "ping
  only") or how many depend on it ("6 depend on it"). Its labels have a column of their own as
  small tags with the value only (`office`), the key on hover (see "Label tags" below), and so
  does where it runs ("Runs on"): the node or Coolify server, as a link, a dash when there is
  none. Never `key=value` in the table, which reads as code. On a phone the tags and "on
  pve1" are one line under the numbers.
- The state is a word with a capital: "Up", "Down".
- The last column is the **last data**: how long since the host last sent good data (a passing
  check or an agent sample). For a host that is down it is in `--crit`.
- A chart of a share (CPU, memory, disk) runs from 0 to 100%, so a quiet host looks quiet and the
  limit stays on it. A chart with its numbers has a light fill under each line, the current value
  at the end of each line in its color, and the period to choose (1 h to 1 year).
- "No data" is an em dash in `--muted`, never a zero.

### Label tags

A label is a small tag: a 1 px `--line-2` box, the value in `--text`, 11.5 px, the key in the
tooltip (or before the value, muted, where there is room, as on a host's page). Labels are
**configuration, not state**, so this is a deliberate and muted exception to "color only on what
is open", with these limits:

- An administrator can give a `key=value` one of ten colors, **blue, cyan, teal, indigo, violet, plum, magenta, mauve, brown, slate**
  (`--s1` blue, `--s6` teal, `--s4` violet, `--s2` magenta; `--l-cyan`, `--l-indigo`, `--l-plum`, `--l-mauve`,
  `--l-brown`, `--l-slate` for the rest): hues that are neither green (up), gold (the medium and high
  family) nor red or orange (critical, high), and that read on both themes. A label never takes a
  severity or state token. Settings > Labels offers them as swatches (spec 030).
- The color is a **7 px square before the value**, never a fill, a border, a glow or the text.
  Square, so it cannot be read as a state dot, which is round. A tag without a color is the plain
  box.
- The color only groups, like a series: the words carry the meaning, and nothing is lost without
  it. It is never the way to tell a label from another that has the same value.
- At most one colored square per tag; the table's problem rule (4 px, `--crit`) always wins the
  row's eye.
- Colors are set per `key=value` in Settings > Labels, by an administrator, and not from the tag
  itself.

### Mark

A mark is a small label in Epiak's own words that says what a thing is, when that differs from
what is around it: a severity, a state (a draft), a kind (a resolution, a note), how sure a model
says it is, "same host". It lets a line say one thing at a glance without a sentence (spec 105).

- **Shape.** The word in the sans, 11 px, 600, padding 2 px 6 px, a 1 px border, the look's pill
  corners (`--r-pill`: square in Instrument and Glass A, a pill in Glass B);
  for a state, a 6 px round dot before the word. A count or a time in a mark is in the mono, 500.
  It is never taller than the line of text it sits on.
- **Three tones, one set of numbers** (measured: text at least 4.7:1 on `--bg`, `--panel` and
  `--raised`, in both themes):

  | Tone | Ground | Border | Text |
  |---|---|---|---|
  | Plain | `--wash` | `--line` | `--text` 78% mixed with `--muted` |
  | A severity or state token (`--crit`, `--high`, `--med`, `--low`, `--up`, `--maint`) | the token at 13% over transparent | the token at 40% | the token at 68% mixed with `--strong` |
  | A series token (`--s1`, `--s2`, `--s4`, `--s6`) | the token at 13% over transparent | the token at 40% | the token at 62% mixed with `--strong` |

- **Which tone.** A severity tone is the severity of something open. `--med` also marks what waits
  for a person or asks for care: a draft to review, an answer its model is not sure of ("fairly
  sure", "not sure"; "sure" is plain). A series tone names a kind of knowledge and is always the
  same one, in every mark of the product: a resolution `--s6`, a note `--s1`, a runbook `--s4`, a
  known issue `--s2`; "same host" `--s1`. Everything else is plain: a count, who took it, a kind
  Epiak writes by itself (an incident report), the kind of a fact, anything resolved or closed.
  `--up` is never a mark's tone for anything but "up". (Series tokens on a chart or on the network
  map are series there, not kinds.)
- A mark starts with a capital ("Medium", "Draft"), whatever the catalog's word.
- **Mark what differs, say once what repeats.** If every line of a group would carry the same
  mark, it goes in the group's header or in the folded line, and the lines carry none.
- At most two toned marks on a line. A line with none is the normal case.
- A mark is always a word, never color alone, and uppercase only where §3 allows it (critical and
  high).
- The tint is never wider than the word: no tinted row, card or panel.
- One definition, `components/Mark`. A screen's stylesheet never draws a mark of its own.
- A mark is not a label tag. A label is the administrator's word (an outlined box, an optional
  square of color); a mark is Epiak's word.

### Lines and blocks with room

What keeps a screen from reading as a block of text (spec 105). These hold for every list, card
and panel.

- **Three weights on a line.** The name (`--strong`, 600), what it is or what is wrong (`--text`),
  the supporting detail (`--muted`, one step smaller). Never three things at the same weight.
- **Fixed places.** Time is at the right edge, in the mono: how long in 600, since when in
  `--muted`. A list never shows seconds: the full date is in the tooltip. The page of one thing
  (an incident, a check, a knowledge entry) shows the exact time in plain sight, with seconds,
  because sometimes the second matters and a phone has no tooltip. (A log read in order of time, the
  timelines and the audit log, keeps its time at the left, as § "Timeline" says.) Who is acting is at the right of the last line. Kind, state with its age and author
  are columns on a wide screen, the same on every line, and wrap under the title on a phone.
- **Running text is at most 72 characters wide** (`max-width: 72ch`): a cause, a summary, an
  entry's text. It never runs from edge to edge of a wide panel.
- **Say it once.** A line does not repeat what its group's header says: inside an object's group,
  a title that starts with the object's name shows the rest. A reason that would be the same under
  each of several lines is the name of their group.
- **Conclusion first.** A text with a conclusion and its evidence shows the conclusion in a block
  of its own (`--raised`, a small label naming it), the next step right under it when there is
  one, and the evidence folded behind one line that says how much is inside ("3 points · 5
  facts"), each point numbered, each fact a short item with its kind as a mark.
- **Fold a run.** Three or more lines in a row that say the same thing (the same kind and state)
  are one line that says how many and what, with their range and the newest one's age, and it
  opens. What is folded is a `details` element; selecting, opening and bulk actions work on what
  is inside as before, and nothing is reachable only by hover.
- **What is about this very thing comes first**, marked, and is not repeated below (the entry
  about this host in "What we know").
- **Room without waste.** Room comes from weight, alignment and one clear division between
  things, not from padding: a list keeps `--row-h`, and no item grows more than about a quarter
  over its packed height.

### Combobox

A text field that offers a list and accepts what is not in it (labels' key and value): the field
is `--raised` with the input's border and focus ring; the list is a floating thing, so it has the
float shadow, `--raised`, square, 14 px mono, the option under the pointer or the arrows a step
of gray (`--panel`) with a 3 px `--strong` rule on its left, never a color. ARIA combobox: Down
and Up move, Enter takes, Escape closes, focus stays in the field, the highlighted option is
`aria-activedescendant`, and the number of suggestions is said to a screen reader. A phone's
options are 44 px tall.

### Charts

The chart components and their live examples are in the Epiak Design System artifact; these are
the rules.

- **Pick the form by the job.** Counts over time: columns. A metric over time: lines. Who fails
  most: a ranked list. When failures happen: a heatmap of weekday by hour. A split by severity: one
  stacked bar and its words. A single figure is a counter, not a chart.
- **Marks are thin and square.** A column is at most 24 px wide and the rest of its band is air; a
  2 px `--panel` gap where marks touch. Lines are 2 px with round joins; a 10% wash under the first
  series only; an end dot of 8 px with a 2 px `--panel` ring. **A zero draws nothing**: no dot, no
  stub.
- **The period before** is hatched at 45 degrees in `--line-2`, offset 3 px behind its column. It is
  the one place a chart borrows the angle of the cut, and it means only that.
- **Quiet chrome.** Three gridlines at round values (0, half, top) in `--line`, 1 px solid; values in
  mono 11.5 px `--muted`; the first, middle and last bucket labelled. Draw in real pixels (measure
  the width), never a stretched picture.
- **One axis.** Two measures of different scale are two charts.
- **Legends and labels.** Two or more series always have a legend above the chart. Label only the
  end of a line or the extreme, never every point. Text never wears a series color: a value is in
  `--strong` beside a dot of its series.
- **Values without hover.** There are no hero numbers. Every chart carries one compact legend under
  its one-line title, Grafana-like: per series a swatch of its color (a dash), its name (mono 12 px,
  cut in the middle when long, the full name in a tooltip), its current value (mono 12.5 px, medium
  weight, `--strong`) and, **only when the series moved**, its lowest and highest in mono 11 px
  `--muted` (left out below 520 px). "Moved" means the two values written in the chart's own format differ: a flat line
  ("8 GiB, min 8 GiB, max 8 GiB") shows its value alone. The legend is a grid of columns capped at
  106 px, scrolling inside itself, so many mounts never squeeze the plot. Moving the cursor over the
  chart moves the values to that bucket and says its time in the title row; leaving it returns the
  latest. A host page opens on the last hour, following the minute.
- **Events and baseline** (spec 043) are two small toggles in the title row, off by default. An
  event is a 1 px line over the plot with a 6 px square at its head, `--state-down` for an incident
  that opened, `--state-up` for one that was resolved, `--muted` for the rest; maintenance is a
  `--state-maintenance` wash under the lines. A baseline is the series color at 16%, under the
  line. Their label is a floating box with the float shadow. With both off the chart is unchanged.
- **Reference lines.** A capacity (a memory total) is a dashed `--line-2` line with its value in the
  legend and no statistics; it takes no color of the palette.
- **Shares stay in range.** A percent chart runs 0 to 100 and a ratio chart 0 to 1: the values are
  held to that range before the numbers and the plot are made, so a bad sample never draws below zero
  or past the whole.
- **Size to content.** A host chart is a short band (120 px) for one line and 150 px for a chart of
  many; the title row is one line of 34 px; titles name the thing, not the unit ("Filesystems").
- **Hover** also draws a hairline at the bucket. Every chart has an `aria-label` that sums it up, and its numbers are
  also in a table or a CSV.
- **Ranked list**: the name on its own line (13.5 px sans, `--strong`), what it is in mono
  `--muted` beside it, the count at the right, and under them a 6 px bar in `--s1` on a `--well`
  track. **A bar never sits behind text.** A label shows its value, its key muted beside it.
- **Heatmap**: square cells with a 2 px gap, `--seq-1` to `--seq-6` scaled to the busiest cell, zero
  in `--well`; totals in the margins (per hour on top, per weekday at the right); a "fewer → more"
  ramp under it.
- **Severity colors** go in a chart only where each color names a severity (the breakdown by
  severity), and never beside `--s5`, the gold series.

### Buttons and inputs

- Corners from the look (`--r-small`: square in Instrument and Glass A). Every control is `--control-h` tall: 32 px on a desk, 44 px on a phone. A
  setting is changed by a small control; only the phone's "I'm on it" is larger (52 px).
- Fields are as wide as what goes in them (at most 320 px), never the width of the page.
- **Buttons are ranked by weight, border and fill, never by hue** (spec 085, review of 2026-11-29:
  "there are buttons that go unnoticed"). One shared module, `components/Button.module.css`, builds
  them all; a screen's class composes it and restates no colour, border or time. 13 px, `--control-h`
  tall (32 px, 44 px under a coarse pointer), 16 px of padding (12 px for a row's action).
  - **Primary:** `--strong` fill, `--bg` text, 600. At most one per screen. The one exception is the
    overview's "I'm on it", one per alert that needs someone.
  - **Secondary:** a 1 px `--strong` border on a `--raised` face, `--strong` text, 500. It was a
    `--line-2` hairline on nothing (3:1 on a panel, 2.35:1 on the light canvas) and, once the
    uppercase was gone, read as a label. The row's one action, the toolbar's "+ Host", a form's
    Cancel and Test are secondaries.
  - **Quiet** (Copy, a knowledge entry's small actions): no border, a `--wash` fill at rest so it
    still looks pressable, `--strong` text. A link inside a sentence stays a link, underlined.
  - **Danger:** a secondary written in `--crit`, outlined; never a red fill.
  - **Icon** (a row's "...", a disclosure): a secondary that is a `--control-h` square; the one
    it opened keeps a 2 px edge and a step of fill.
  - Disabled: 50% opacity, no hover, no press. Busy (`aria-busy`): a primary or a removal's
    confirm is not dimmed and a 2 px line runs along its foot; the other buttons of a group only dim.
  - Contrast, computed: a secondary's `--strong` border is 17.3:1 on the light panel and 12.7:1 on
    the dark one; its text stays above 6:1 under the deepest ink. The primary's `--bg` text on
    `--strong` is 13.3:1 (light) and 16.9:1 (dark), 7.8:1 and 10.5:1 on its hover ink, 5.0:1 and
    7.4:1 pressed.
  - **Motion.** On hover a square of ink (a step of `--strong` over the face) sweeps in from the left
    in `--dur-base`, its leading edge cut at 45 degrees, the motif of the frame; the border sharpens
    by 1 px; an icon marked `data-arrow` nudges 2 px toward the action. On press the button goes
    down 1 px and draws in to `--press-scale`, at once, the ink deepens, and it lets go over
    `--dur-fast`. The ink leaves in `--dur-fast`. Only a transform, a clip, an opacity and a
    colour move; the layout never does; the focus ring is never animated. No cut corner on the
    buttons themselves: the cut belongs to the frame and the alert button, and a clip would
    cut the focus ring.
- **Segmented choice** (theme, bar, background): one bordered strip; the selected option has a
  `--strong` block that slides to it. It is a radio group: the arrow keys move the choice.
- **A boolean setting** (`Toggle`, a host's switches, "with maintenance") is a square switch (a
  pill where the look is round, `--r-pill`): a 36 × 20 px box with a 12 px knob that slides with the segmented knob's time and a 4% spring;
  on, the box is `--strong` and the knob `--bg`. It is still a checkbox. A checkbox that selects
  rows, or one of several choices, stays a checkbox.
- Inputs: `--raised` background, 1 px `--line-2` border, focus ring 2 px `--strong`.
- **Pickers** (a period, a set of objects): a button in mono that names the current choice ("Last
  7 days", "All hosts (17)") and opens a panel. The period panel has presets on the left (1 hour,
  1 day, 7 and 30 days, 3 months, this and last month) and a start and an end on the right, as
  Grafana and Zabbix do. A choice applies at once; there is no "Run" button.
- **Bulk confirmation** (disable, enable or remove many): the dialog of a single removal, wider.
  Every object by name in mono, what goes with it as a plain list under it, then what is left
  alone, with the reason, under a muted heading. The button states the count and, for a removal,
  is outlined in `--crit`, never filled; with nothing to do there is no button. No color on the
  list itself: the objects are not alerts.

### Pages

- **A list of things** (devices found, hosts, checks, incidents, the availability report). The
  devices found (spec 077) are the reference: a list that reads worse than that one is a bug to fix.
  - **Open on the question.** The default view is the one that needs someone: what to review, what
    is down, what is open. The rest is one click away, not in the way. (Incidents, chosen by the
    maintainer on 2026-12-03: Open, Nobody on it, Resolved in the period, All; the cards of the
    open incidents and the Timeline view keep their design.)
  - **The views are counters.** A row of counters on top (as on the overview) names each view and its
    count; a zero is `--muted`. Clicking one shows that view and marks it pressed (`aria-pressed`).
    The view lives in the address (`?view=`), so a link and the back button keep it. Under the
    counters, one bar of tools: search, period, objects, options, the download at the far right.
  - **A row is two lines**, at most 64 px on a desk: the name in the sans with its badges, and under
    it one muted mono line of facts (address · id · maker), cut with an ellipsis, never wrapped. The
    other columns are narrow and say one thing each. No full timestamp with seconds: a relative time
    ("3 h ago") over "since 20/11". No caveat repeated on every row: "(guess)" or "may be wrong" is
    said once, in the details.
  - **Groups in a fixed order**, each under a heading row with its count (a `<tbody>` whose header
    cell has `scope="rowgroup"`). Inside a group: problems first, then what is new, then a stable
    order (address, name).
  - **One action per row**, the likely next step, outlined; a toggle opens the rest. Actions on many
    rows live in a bar that appears with a selection.
  - **Details open below the row**, across the full width, in panes with headings: what Epiak knows
    and where each guess came from, what the action would create, and the form to correct it.
  - **Saturated color only on the open problem**: a 4 px `--crit` rule on a row that is down, a
    word in a severity color (*Exposed* in `--med`). A resolved incident has a 4 px `--up` rule: it
    came back. What differs from the rest of the list (a kind, a state) is a mark (§ "Mark"), and
    the rows follow "Lines and blocks with room".
  - On a phone each row is a block: name and badges, the facts line, then the columns in one muted
    line and the action.
- **One thing** (an incident): a header panel with the severity's rule on its left (`--up` once
  resolved), the name large, the reason, the actions on the right, and the facts in a row of
  counters (opened, resolved or open for, lasted, taken by, affected). Below, the timeline beside
  a chart of the thing around the incident, with the incident's stretch shaded.
- **Settings index:** a grid of cards per group (300 px minimum, 18 px gap, the full width of the
  window; one column on a phone) under a heading with a `--line-2` rule. A card is the section's name
  (15.5 px bold), its sentence in `--muted`, a 3 px `--line-2` rule on top that turns `--strong` on
  hover or focus. No counts or statuses: the index loads nothing.
- **Settings and forms:** sections with the title and a sentence on the left and the controls in
  a panel on the right; a choice is a row (what it is, then its control at the right).
- **Settings screens (spec 030):** every one sits in `SettingsFrame`: a way back (`‹ Settings`, and
  the parent list on a detail page) in 12 px `--muted`, then a head with the title
  (22 px), a line saying what the screen is for, and the screen's main action at the right. An edit
  form of a list item opens below its row, across the full width, never in a cell of the row.
- **Three kinds of button on a settings screen, each always in the same place** (chosen by the
  maintainer on 2026-12-03):
  - **Save, for what already exists.** One sticky `SaveBar` at the foot of the window for the whole
    screen, never a Save per section. It says how many changes wait and names them ("2 changes not
    saved: Automatic backups, Backups kept"), with **Discard** (it throws the changes away: nothing
    was applied, so nothing is undone or cancelled) and **Save**. Both are off until something
    changed. Nothing saves on change; the one exception is a device preference that has to be seen
    to be chosen (theme, bar, background in My settings).
  - **Create, for a new thing.** The button is at the end of the form, named by what it creates
    ("Create host", never "Save" or "Add"), always with **Cancel** beside it.
  - **An action, which happens at once** (Back up now, Send a test, Test the connection): a
    secondary button beside what it acts on, with its result shown in place. It never goes through
    the `SaveBar`.
- **A boolean setting on a settings screen is a row**: what it is in 14 px 600, one sentence under
  it in `--muted`, the switch at the right; rows divided by `--line`. Never a bordered box inside
  the panel.
- A duration is written with its units small and close to the numbers: 1d 13h. Zero is a dash.

### State word

A small dot and the word: "up", "down", "impacted", "maintenance", "no data yet". Only "down" is
written in color and bold. Maintenance has a square dot; no data has a hollow one.

## 5. Layout

- The content fills the window to the right edge. No maximum width on screens that show data.
  Forms and settings keep a readable width (about 920 px).
- Spacing steps: 4, 6, 8, 12, 14, 16, 18, 20, 24 px. Panels sit 18 px apart.
- Overview order, top to bottom: counters; active alerts and the 24-hour timeline side by side;
  gauges; charts; the host table. **Alerts always come before anything else that has data.**
- Two panels side by side are one block: the same height, at least a full page of the taller one
  (the timeline's eight lines), their feet at the bottom. An empty panel says so in its middle; one
  alert, or none, never leaves a hole beside a long timeline.
- Panels: a 1 px `--surface-edge` border, a `--surface-ground` background, `--surface-shadow`, the
  look's `--r-panel` and `--surface-filter`, and a heading row on `--surface-head` of 13.5 px
  `--strong` with a divider under it. In Instrument these are `--line`, `--panel`, `--lift`, square,
  no filter and `--raised` (§11).

## 6. Depth

- Content has depth in three ways: a step of gray (`--bg` → `--panel` → `--raised`), a line, and
  `--lift`, one hairline shadow under a panel (`0 1px 2px` at 8% black light, 40% dark): no blur
  spread, no glow (see Glow below for the one exception), the same on every panel, card and counter row. Panel heading rows sit on
  `--raised`, one step above the body.
- **Dark theme edge.** `--rim` is near-black (`#060707`) in the dark theme and transparent in the
  light one; `--lift` adds it as a 1 px ring around a panel (`0 0 0 1px var(--rim)`) with a short
  `0 2px 5px` shadow, so every panel stands off the canvas. The light theme keeps its borders.
- **Glow, only for what is open or needs action, one rule.** Critical and high only, dark theme
  only (the light theme has none). Two shapes of the same recipe: a card (the open incident's
  header) takes `--glow-crit` or `--glow-high`, a 1 px ring at 24% and a 10 px halo at 12%; a bar
  (the counter's top bar, an open alert's left bar, a problem row's rule, a down host's header rule,
  the alert pill) takes `--glow-crit-edge` or `--glow-high-edge`, an 8 px halo at 32%. Nothing else
  glows, medium never does, and a resolved incident does not. It follows "color only on what is
  open".
- Only floating things cast a real shadow: menus, the go-to list, chart tooltips.
- **Glass, in Instrument,** is for the frame only, never for content: the bar at 82 to 84% opacity,
  with a 14 px blur of what scrolls under it. It is a device choice (Settings › Appearance) and
  turns solid on its own when the browser cannot draw it or the system asks for reduced
  transparency. The glass looks (§11) make panels glass too.
- **Grid background** is a device choice in Instrument: a 48 px graticule at 4 to 5% contrast.

## 7. Do and don't

**Do**

- Put the open alerts first, and let them be the only saturated thing on the screen.
- Make a line readable at a glance: three weights, the time at the right, a mark on what differs.
- Put the conclusion first and fold the evidence behind a line that says how much is inside.
- Write the value and its limit together: "87% · limit 85%".
- Show what a number means in words next to it: "1 host down", not "1".
- Keep zeros gray, and keep "no data" distinct from zero.
- Take corners, panel grounds, blurs and shadows from the look's tokens (§11); keep the 45-degree
  cut for the frame and the alert button, drawn in `components/Cut.module.css` only.
- Use the mono face for anything a person compares: numbers and times. Names are in the sans, in
  every list, card and table; the two exceptions are the large name in a host's or a check's
  header, and a name inside a mono line of facts.

**Don't**

- Don't tint a surface with a severity color: a mark is the only tint, and it is as wide as its
  word.
- Don't repeat on every line what the group's header says, and don't mark what every line shares.
- Don't let running text run wider than 72 characters, and don't draw a mark in a screen's own
  stylesheet.
- Don't color what is fine: no green numbers, green cards or green rings.
- Don't give each metric its own color. Series colors are for marks on a chart.
- Don't put a bar behind text, and don't draw a dot for a zero.
- Don't add gradients or decorative icons, don't write a radius, a blur or a panel's ground of your
  own, and don't glow anything that is not open.
- Don't write running text in uppercase.
- Don't load anything from another host: fonts and icons ship with Epiak.

## 8. Responsive

| Width | Changes |
|---|---|
| ≥ 1240 px | Counters in one row of six; alerts and timeline side by side; four gauges in a row |
| 760 to 1239 px | Counters in two rows of three; alerts above the timeline; gauges two by two |
| < 760 px | The side bar becomes a bottom bar (Overview, Incidents, Charts, Settings, with the alert count on Incidents); the top bar keeps `EPIAK`, the live dot, the alert button (number only), the go-to icon and the cut; counters two by two; one gauge per row; tables scroll inside their panel |

- **Density follows the pointer, not the width.** On a desk (any window width) a control is
  `--control-h` = 32 px, a table or list row `--row-h` = 36 px, a period selector beside a chart
  28 px (`Segmented dense`). Under `@media (pointer: coarse)` they become 44 px and 48 px, and touch
  targets are at least 44 px. Do not write `44px` in a component: use the tokens.
- The incident flow (alert button → incident → "I'm on it") works with one thumb.
- **Panel mode** (a television): no frame, the counters and alerts larger, always solid and
  plain, readable from across a room.

## 9. Brief for an agent building a screen

- Gray canvas (`--bg`), panels from the surface tokens (`--surface-ground`, a 1 px `--surface-edge`
  border, `--surface-shadow`, `--surface-filter`, `--r-panel`), heading rows on `--surface-head`,
  small things with `--r-small`, marks with `--r-pill`. Never a literal radius or blur: a test fails
  (§11).
- Text and names in IBM Plex Sans; every number and time in IBM Plex Mono with tabular figures (a
  host's name is mono only in its header and inside a mono line of facts).
- Severity colors only on something open now, as a line, a dot, a word, a number or a mark. Never a
  surface.
- What differs from the rest (a severity, a state, a kind) is a mark from `components/Mark`; what
  repeats is said once. Lines have three weights, the time at the right, text at most 72
  characters wide, the conclusion first and the evidence folded (§4, "Mark" and "Lines and blocks
  with room").
- Headings: 13.5 px `--strong`, sentence case. Labels: 12 px, `--muted`. Uppercase only on the name,
  the alert button and what needs someone (§3).
- Primary button: `--strong` fill, one per screen. Secondary: a `--strong` border on `--raised`.
  Build them from `components/Button.module.css`, never by hand.
- Put problems first, then the rest. Write values with their limits.
- A list follows §4 Pages, "A list of things": the question first, views as counters, two-line
  rows in groups, one action per row, the details below it.
- Use the tokens; never write a color in a component, nor a duration or a curve (§10).

## 10. Motion and interaction

Spec 085. Motion says what just happened, and stops: an instrument does not move unless someone
acts on it or something changes on it. The tokens live in `tokens.css`; the shared rules in
`theme/interaction.css`; the sliding focus in `components/useGlide.ts`.

### The tokens

| Token | Value | For |
|---|---|---|
| `--dur-fast` | 250 ms | hover, a press's release, a colour that changes; **every exit** |
| `--dur-base` | 320 ms | a menu or dialog arriving, a toggle, the ink of a button, a highlight that follows the pointer or the arrow keys |
| `--dur-slow` | 400 ms | something that travels or grows: the segmented knob, the views' rule, the rail's mark, the switch's knob, the row that opens, the check mark, a number that changes, a theme cross-fade |
| `--dur-press` | 70 ms | the tap: a press shows at once, and lets go over `--dur-fast` |
| `--ease-out` | `cubic-bezier(0.2, 0, 0, 1)` | the standard: whatever answers the user |
| `--ease-in` | `cubic-bezier(0.4, 0, 1, 1)` | exits only |
| `--ease-emph` | `cubic-bezier(0.05, 0.7, 0.1, 1)` | something arriving: starts fast, settles |
| `--ease-glide` | `cubic-bezier(0.65, 0, 0.35, 1)` | a travel from A to B that does not overshoot |
| `--ease-spring` | `linear(…)`, 4% overshoot; `--ease-glide` where `linear()` is missing | the switch's knob only |
| `--shift` | 4 px | how far a menu or a dialog moves as it appears |
| `--press` | 1 px | how far a button goes down |
| `--press-scale` | 0.975 | how much a button draws in when pressed |
| `--wait` | 300 ms | how long a loading message waits before it shows |
| `--step` | 25 ms | the delay between items that arrive one after the other |
| `--pulse` | 1.6 s | the one loop: the dot of an alert nobody took |
| `--wash` | `--strong` at 7% | the light of a hover on any surface |
| `--strong-hover` | `--strong` 84% toward `--bg` | a filled button under the pointer |

No component writes a duration, a curve or a distance: it names a token.

### What moves, and how

- **Hover**: a step of gray (`--wash`, `--raised`) or a border to `--strong`, in `--dur-fast`. A row
  of a list lights at once and fades out as the pointer leaves, so a pass down the list leaves a
  short wake, never a lag.
- **Press**: a button goes down `--press` (1 px) and, for the buttons of §4, draws in to
  `--press-scale`, at once (`--dur-press`), and lets go over `--dur-fast`. Not a button that opens a
  menu (it opens), not a toggle (`aria-pressed`: its new state is the answer), not a row.
- **Buttons** have one motion language (§4): the ink sweeps in, the border sharpens, the press
  draws in. Under a pointer that cannot hover, none of it stays on.
- **Sliding focus**: one highlight slides between the items of a group instead of each item
  lighting up on its own. The current place in the rail (and the bottom bar), the pressed view's
  rule, the list/tree switch and the segmented knob travel in `--dur-slow` `--ease-glide`. What
  follows the hand (the mouse highlight in the rail, the highlighted item of a menu, the chosen
  line of the go-to list) travels in `--dur-base` `--ease-out`, so it never lags behind the mouse
  or the arrow keys. It follows a mouse only, never a finger. It moves by `transform`; its size is
  set, not animated. It jumps, without sliding, the first time it shows and after a resize.
- **Arriving and leaving**: a menu, a dialog, a picker's panel fade in and move `--shift` from where
  they come from (a menu under its button from above, a dialog from below) in `--dur-base`
  `--ease-emph`; they leave the same way in `--dur-fast` `--ease-in`. An overlay only fades.
- **Opening in place**: the edit form below a row, a device's details grow to their height
  (`grid-template-rows` 0fr → 1fr) in `--dur-slow`. Closing is at once.
- **Numbers**: a counter's number cross-fades in when it changes; tabular figures keep its width.
- **Confirmations**: "Saved" and "Copied" come with a check mark that draws in (`--dur-slow`).
  "Copied" returns to "Copy" after 2.5 s.
- **Loading**: a loading message waits `--wait` before it shows, so a fast load does not blink.
- **Theme**: where the browser has view transitions the page cross-fades (`--dur-slow`); elsewhere
  the switch is instant, with transitions held so nothing fades on its own.

### What never moves

- Focus. The focus ring is drawn at once and is never in a transition.
- A chart's crosshair, its legend values and its tooltip: they follow the cursor with no delay and
  no animation.
- Width, height, position and margins (except the row that opens, above); a table's layout; text
  that someone reads (never scaled, tilted or slid while it is read).
- Anything at rest on a working screen. The only loop is the pulse of an alert nobody took.

### Banned

A glow or a shadow bloom on hover; a light, a gradient or a spotlight that follows the cursor; a
tilt; a scale on text that is read (a button's label is not read while it is pressed); a rounded corner on anything that moves, in Instrument (a round look rounds what its tokens
round, §11); an animation library. CSS and a few
lines of TypeScript do it all, inside the first-load budget.

### Reduced motion

`prefers-reduced-motion: reduce` sets every duration to 0.01 ms and every distance to 0, through the
tokens: changes are instant, an exit still ends (so a menu still unmounts), the pulse stops. A net
in `tokens.css` does the same for anything outside the tokens. Waiting is not motion: a loading
message still waits `--wait`.

## 11. Themes

Spec 108, chosen by the maintainer on 2026-12-03, revising ADR-0014: the look of Epiak is a theme.
"Square corners, no glow, solid panels" is the theme called **Instrument**, not a law of the
product. A device chooses its look in My settings › Appearance, beside light and dark (every look
has both); it is kept in the browser (`epiak.look`) and written on `<html>` as `data-look`.

### What a look may change, and what it may not

A look decides three things, through tokens only (`theme/tokens.css`):

- **Shape**: how round a corner is (`--r-small` for inputs, buttons and menu items; `--r-panel`
  for panels, dialogs and menus; `--r-bar` for the frame's bars; `--r-pill` for marks, the alert
  button and the go-to field; `--r-tick`, a square dot's 1 px, the same everywhere), whether the
  frame's bars float (`--frame-float`) and whether its cut is drawn (`--frame-cut`, 1 or 0), and
  where a 3 or 4 px rule sits on its row (`--rule-off` off its edge, `--rule-end` in from its ends).
- **Surface**: what a panel is made of: `--surface-ground`, `--surface-head` (its heading row),
  `--surface-edge`, `--surface-light` (an inner light), `--surface-shadow`, `--surface-filter`;
  for cells divided by 1 px gaps, `--surface-seam`, `--surface-cell`, `--surface-cell-ring` and
  `--surface-clip`; for the bars, `--frame-ground`, `--frame-filter`, `--frame-light`; and the
  canvas behind the panels, `--canvas-image`.
- **Colour** stays the theme's: light or dark. A look adds the glass grounds and the shapes of its
  canvas (`--glass`, `--glass-head`, `--glass-edge`, `--glass-hi`, `--glass-low`, `--glass-cast`,
  `--glow-1` to `--glow-3`), nothing else.

What no look changes: saturated colour only on what is open; marks, their tones and their words;
lines and blocks with room; the faces and sizes; the sentences; text at 4.5:1 or more against
what is really behind it (for glass, the worst place of its canvas, `specs/108-themes/contrast.md`).

No module writes a radius, a blur, a panel's ground or a shadow of its own: `theme/shape.test.ts`
fails on a literal `border-radius` (a round dot, `50%`, is the one exception), a `backdrop-filter`
that is not a token, a shadow with a colour of its own, or a `clip-path` outside the cut's place
(`components/Cut.module.css`; the ink of a button keeps its own lean in `Button.module.css`).
Frozen files (`IncidentTimeline.module.css`, the alert card of an open incident) only ever trade a
literal for the token whose Instrument value is that literal.

### The three looks

| Token | Instrument | Glass A | Glass B |
|---|---|---|---|
| `--r-small` / `--r-panel` / `--r-bar` / `--r-pill` | 0 | 0 | 10 / 18 / 16 / 999 px |
| `--frame-float` / `--frame-cut` | 0 / 1 | 0 / 1 | 10 px / 0 |
| `--rule-off` / `--rule-end` | 0 / 0 | 0 / 0 | 6 px / 8 px |
| `--surface-ground` | `--panel` | `--glass` | `--glass` |
| `--surface-head` | `--raised` | `--glass-head` | transparent |
| `--surface-edge` | `--line` | `--glass-edge` | `--glass-edge` |
| `--surface-shadow` | `--lift` | inner light, `--lift` | inner light and shade, `--glass-cast` |
| `--surface-filter` | none | blur 14 px, saturate 130% | blur 26 px, saturate 170% |
| `--frame-ground` | `--bar` (or `--bar-glass` with the glass bar) | `--bar` at 86% | `--bar` at 86% |
| `--frame-filter` | none (or blur 14 px) | blur 14 px | blur 26 px, saturate 170% |
| `--canvas-image` | none | the shapes at 55% | the shapes |

- **Instrument** (the default): today's look, pixel for pixel. The bar and the background choices
  apply to it only.
- **Glass A**, "Epiak's glass": the same square shapes and the frame's cut; panels and bars are
  glass with a light blur.
- **Glass B**, "liquid": panels round and floating, the top bar and the rail round and standing
  10 px off the window's edges, without the cut; marks, the alert button and the go-to field are
  pills; a stronger light on the edges and a deeper blur. A severity rule is inset and round
  (6 px off the edge, 8 px in from its ends), so a corner never cuts it.

The glass grounds, measured (`contrast.md`): light `--glass` is white at 64% (a heading row 80%),
dark `--panel` at 56% (raised 66%); the edges white at 75% light, 14% dark. The bars are `--bar`
at 86% in both glass looks, a step more solid than Instrument's glass bar: at 84% the bar's muted
text measures 4.45:1 over a raised panel in the light theme.

### The canvas

Behind the glass the canvas is Epiak's own: three soft shapes of colour made from the series
tokens (`--s1` blue, `--s6` teal, `--s2` magenta), never an image and never a severity colour. In
the light theme they are tints toward white, so muted text on the canvas keeps 4.65:1 at the
worst; in the dark theme they are the series at 22 to 30% over `--bg` (4.7:1 at the worst). The canvas is
fixed while the page scrolls and does not move on its own (§10: nothing at rest moves).

### Where a look gives way

- **Panel mode** (a television) is always Instrument, solid and plain: `Panel` holds the look
  while it shows.
- **Reduced transparency** (`prefers-reduced-transparency: reduce`) or a browser without
  `backdrop-filter`: every surface and bar is solid in the theme's colours (`--panel`, `--line`,
  `--bar`), the look's shapes kept.
- **Blur is on surfaces**, never on rows: a row is drawn on its panel (its ground is transparent in
  a glass look). Menus, dialogs, pickers, tooltips, the save bar and the bulk bar stay solid in
  every look: they float over content, not over the canvas.
- **Controls take the small corner** (`--r-small`): fields, buttons, a label tag (its colour stays
  a square), a segmented strip rounded as one shape with its sliding block rounded inside it. In
  Glass B a checkbox is drawn by Epiak (a `--line-2` box, `--strong` with a tick when checked) so it
  can take a smaller share of that corner; Instrument and Glass A keep the browser's box. The switch
  and the alert button take `--r-pill`.
- Inside a round panel nothing is clipped: content and focus rings keep their place; a grid of
  cells whose focus is drawn inside them (the counters) is clipped to its corners
  (`--surface-clip`), and a rule or a heading row at an edge takes the panel's inner radius
  (`--r-panel-in`).

