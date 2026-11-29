# Feature Specification: Motion and interaction

**Feature Branch**: `design-motion`

**Created**: 2026-11-29

**Status**: In progress; reviewed by the maintainer 2026-11-29 (see the last section)

**Input**: The maintainer asked for a design-system pass: "light effects on hover, on click, smooth
transitions, menus with a sliding focus — that is nice. Just don't add the spotlight that follows
the mouse, that one is worn out." He loved the sliding knob of the segmented choice (2026-11-14) and
wants such small finished touches used everywhere, the same way. A review of a rival's look named
three reasons it read as calmer: sentence case where Epiak writes UPPERCASE with wide tracking, a
deeper dark canvas with subtler hairlines, and colour kept for what is critical.

**Decisions this spec builds on**: ADR-0014 (the visual language: no glow, no gradients, square
corners; "animations stop when the system asks for reduced motion"), DESIGN.md §4 (Segmented: "a
`--strong` block that slides to it") and §6 (depth). No ADR: motion is a set of tokens and rules
inside ADR-0014. The two visual proposals of US5 and US6 change rules ADR-0014 states and wait for
the maintainer's confirmation.

## What is wrong today

1. **Nothing has a time of its own.** Five hard-coded durations (0.12 s, 0.3 s, 0.35 s, 120 ms,
   1.6 s) and four curves live in five files; no token says how long anything takes.
2. **Hover is uneven.** Some buttons fill, some change their border, the rail only changes its text,
   a row menu's items light up while the Radix menus' items jump; nothing answers a press.
3. **Things appear and vanish.** Menus, the go-to dialog, confirmation dialogs and the edit form
   below a row pop in and out in one frame; "Loading…" blinks on every fast load.
4. **One sliding knob.** The segmented choice slides; the rail, the views counters, the menus and
   the list/tree switch light each item up on its own.
5. **Reduced motion is honoured twice**, by a global `animation: none` (which also stops the
   `animationend` an exit animation waits for) and by a block of its own in the network map.

## User stories

### US1: One set of motion tokens (P1)

`tokens.css` holds three durations (`--dur-fast` for hover, press and colour; `--dur-base` for menus,
toggles and a highlight that follows the pointer; `--dur-slow` for a dialog, a row that opens and a
knob that travels; 110, 180 and 280 ms when first written, 250, 320 and 400 ms since the review
below), four curves (`--ease-out` the standard,
`--ease-in` for exits, `--ease-emph` for something arriving, `--ease-glide` for a travel from A to
B, the segmented knob's own curve), a spring-like `--ease-spring` through `linear()` with
`--ease-glide` as its fallback, the distance something shifts when it appears (`--shift` 4 px) and
the wait before a loading state shows (`--wait` 300 ms). No duration or curve is written anywhere
else. With `prefers-reduced-motion: reduce` every duration becomes 0.01 ms and every distance 0:
changes are instant, and an exit still ends.

### US2: Hover and press, the same everywhere (P1)

Every interactive surface answers the pointer within the palette: a button (primary, secondary,
quiet, danger), a list row, a counter used as a view, a rail place, a segmented option, a menu
item, a link, a form control. Hover is a step of gray or a border to `--strong` in `--dur-fast`; a
press is 1 px down (`translate: 0 1px`), except a control that opens a menu (it opens instead) and
a row (it does not move). Never a glow, a shadow bloom, a scale on text, a gradient, or anything
that follows the cursor. Focus-visible is drawn at once and never animated.

### US3: A sliding focus (P1)

One highlight slides between the items of a group instead of each item lighting up on its own:

- the rail's current place (and on a phone the bottom bar's), with a second, fainter highlight
  that follows the mouse between places;
- the pressed counter of the views (hosts, devices found, audit, maintenance, agents): its 3 px
  rule travels to the counter chosen;
- the list/tree/map switch of the hosts list, like the segmented choice;
- the highlighted item of a menu (the user menu, the phone's More menu, a row's menu) and the
  chosen line of the go-to list, by pointer and by keyboard.

It is one shared hook (`useGlide`): it measures the item once per change, moves one absolutely
placed element with `transform`, sets its size without a transition, jumps (no slide) the first
time and when the group is resized, and leaves the items' own marks in place until it is ready, so
nothing is lost without script. The mouse highlight follows only a mouse: on touch the finger is
already there.

### US4: Smooth state changes and finished small things (P2)

- Menus and dialogs fade in with a 4 px shift from where they come from (`--dur-base`,
  `--ease-emph`) and fade out faster (`--dur-fast`, `--ease-in`); the overlay only fades.
- The edit form below a row opens by growing its height (`grid-template-rows` 0fr → 1fr,
  `--dur-slow`), never in one jump.
- A counter's number cross-fades when it changes; tabular figures keep its width.
- A theme change does not flash: the View Transitions API cross-fades the page where the browser
  has it; elsewhere transitions are held for the frame of the switch.
- A loading message shows only after `--wait`, so a fast load does not blink.
- Every boolean setting (`Toggle`, the host's switches) is a square sliding switch with the
  segmented knob's curve; a checkbox that selects rows stays a checkbox.
- Save confirms itself: "Saved" arrives with a check mark that draws in. Copy says "Copied" with
  the same mark, and returns to "Copy" after a few seconds.
- The chart's crosshair and legend stay instant: nothing animates what follows the cursor on a
  chart.

### US5: Proposal — calmer type (P3, needs the maintainer)

Sentence case, without wide tracking and one step larger, for buttons, table headers, rail labels,
panel and group headings, small labels, crumbs and dialog titles. Uppercase stays where it carries
meaning: the name `EPIAK`, the alert button, and the badges and severity words that say something
needs someone (CRITICAL, EXPOSED, SILENT). One commit, so it can be dropped.

### US6: Proposal — a deeper dark theme (P3, needs the maintainer)

A darker dark canvas with subtler hairlines, so panels read as raised: `--bg` and `--line` move,
the frame moves with them so it stays the darkest tone, and every text pair is re-measured against
DESIGN.md's rules (≥ 4.5:1, `--dim` never on text). The light theme does not change. One commit, so
it can be dropped.

## Requirements

- **FR-001** Durations, curves and distances only through the tokens of US1; `prefers-reduced-motion`
  through the same tokens, plus one global net for anything outside them.
- **FR-002** Only `transform` and `opacity` move; colour, border and background may fade; nothing
  animates width, height or position, except the edit row's height of US4.
- **FR-003** No animation library: CSS and a few lines of TypeScript; the first-load budget
  (250 KB gzipped) holds.
- **FR-004** No glow, no shadow bloom, no gradient, no cursor-following light, no rounded corner.
- **FR-005** Focus-visible is never transitioned; keyboard focus is never late.
- **FR-006** Every screen keeps working at 390 px with no sideways scroll.
- **FR-007** DESIGN.md has a "Motion and interaction" section that states these rules.

## Success criteria

- **SC-001** `grep` finds no duration or `cubic-bezier` outside `tokens.css` in `web/app/src`.
- **SC-002** With reduced motion every transition and animation is instant, and a menu still closes.
- **SC-003** Vitest, lint, `npm run check` and the build pass; the budget holds.
- **SC-004** Desktop 1440 × 900 (both themes) and phone 390 × 844 screenshots of the overview, the
  hosts list, a settings list and the go-to dialog show the same end states as before (US1–US4),
  and the before/after pairs of US5 and US6.

## Tasks

- [x] T001 Motion tokens and the reduced-motion rule in `tokens.css`; hard-coded times replaced.
- [x] T002 Hover and press layer (`theme/interaction.css`) and the components' own hover rules.
- [x] T003 `useGlide` (model with tests) and its adoption: rail, bottom bar, views counters,
      hosts switch, menus, row menu, go-to.
- [x] T004 Enter and exit: menus, dialogs, go-to, row menu (`usePresence`), the edit row, the
      counters' numbers, the theme switch, the delayed loading message.
- [x] T005 The sliding switch for booleans; the save and copy confirmations.
- [x] T006 DESIGN.md "Motion and interaction".
- [x] T007 Proposal US5, its own commit.
- [x] T008 Proposal US6, its own commit.
- [x] T009 Lab: vitest, lint, check, build; screenshots before and after.

## Maintainer's review, 2026-11-29

The maintainer looked at the reference page and **approved the whole design, both visual proposals
included** (US5 calmer type, US6 deeper dark theme: they are no longer proposals). Then he gave three
pieces of feedback, which this section turns into requirements.

1. "The button animations can be a bit better than just shifting a few pixels."
2. "The button itself should stand out a little more: there are buttons that go unnoticed."
3. "The speeds are too high. I would use something around 250 to 400 [ms]."

### US7: Slower, in three tiers (P1)

`--dur-fast` 250 ms (hover, press release, colour, every exit), `--dur-base` 320 ms (a menu or dialog
arriving, a toggle, the highlight that follows the pointer or the arrow keys), `--dur-slow` 400 ms
(something that travels or grows: the segmented knob, the views' rule, the rail's mark, the switch's
knob, the row that opens, the check mark, cross-fades). An exit is never slower than its entrance
(250 against 320). What the hand waits for does not wait: a press shows at once (`--dur-press`
70 ms, its own token) and lets go over `--dur-fast`; a list row still lights at once and fades out;
focus-visible is never in a transition; the chart's crosshair, legend and tooltip stay instant;
with reduced motion every duration, `--dur-press` included, is 0.01 ms.

### US8: Buttons that are seen (P1)

An audit of the screens found the same cause in every case that goes unnoticed: a secondary,
the row action of a list and the icon-only buttons were text with a 1 px `--line-2` border (3:1
on a panel, 2.35:1 on the light canvas) in 12 px, and since US5 without the uppercase and tracking
that used to make them read as buttons. The hierarchy is made unmistakable by weight, border, fill and
contrast, never by hue:

- **Primary**: `--strong` fill, `--bg` text, 600. At most one per screen (the overview's "I'm on it"
  on an open alert is the one exception: one per alert that needs someone).
- **Secondary**: a `--strong` border on a `--raised` face, `--strong` text, 500.
- **Quiet**: no border, a `--wash` fill at rest, so it still looks pressable; `--strong` text.
- **Danger**: a secondary written in `--crit`, outlined, never filled.
- **Icon**: a secondary that is a square of `--control-h`.
- One height (`--control-h`: 32 px, 44 px under a coarse pointer), one padding (16 px; 12 px for a
  row's action and a quiet button), one size (13 px). Every kind is built from one shared module
  (`components/Button.module.css`) that a screen's own class composes; no screen restates a
  colour, a border or a time for a button.
- Contrast is measured against DESIGN.md's rules in both themes (see DESIGN.md §4).

### US9: Button motion, one language (P1)

Hover is more than a colour swap: a square of ink sweeps in from the left in `--dur-base`, its
leading edge cut at 45 degrees (the motif of the frame), the border sharpens by 1 px, and an icon
marked `data-arrow` nudges 2 px toward the action. Press is acknowledged at once: the button goes
down 1 px and draws in to 97.5%, the ink deepens, and all of it lets go over `--dur-fast`. A busy
primary or removal confirm is not dimmed: a line runs along its foot while it waits (still, with
reduced motion), so nothing bounces the layout. A save or a copy still ends in the check mark that
draws in. Only `transform`, `opacity`, `clip-path`, a colour and the 1 px sharpening move; no glow,
no bloom, no gradient, nothing that follows the cursor, no overshoot. The ink and the nudge run only
under a pointer that hovers (`@media (hover: hover)`), so a touch screen is never left in a hover
state. Instant under reduced motion. It does not shift layout and does not touch the sliding-focus
groups (a segmented choice, a view counter and a rail place are not buttons of this kind).

### US10: Left over from the first pass (P2)

The period picker's presets get the sliding focus (the mark of the period in force and the
highlight that follows the pointer or the arrow keys). The installed app's maskable icon is drawn on
the new dark canvas (`CANVAS` in `scripts/icons.mjs`).

### Decisions taken

- No cut corner on the primary: `clip-path` would clip the focus ring, and the cut already belongs
  to the frame and the alert button; the 45-degree edge of the ink says the same in motion.
- The press scales a button to 97.5%, which DESIGN.md §10 used to ban ("a scale on text"):
  the ban is now on reading text; a button's label is not read while it is pressed.
- The busy cue is on the primary and the removal's confirm only; the other buttons of a group dim as
  disabled, so four buttons are not all running at once.

### Tasks

- [x] T010 Durations retuned (250, 320, 400 ms), `--dur-press`, `--press-scale`.
- [x] T011 `components/Button.module.css` and the audit: every button kind composes it.
- [x] T012 `aria-busy` on the buttons that wait; the busy line.
- [x] T013 Period picker presets glide; the icon canvas.
- [x] T014 DESIGN.md §4 and §10, ADR-0014 notes, the reference page, lab checks and screenshots.
