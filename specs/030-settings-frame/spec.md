# Feature Specification: Settings Frame

**Feature Branch**: `030-settings-frame` (worktree `settings-frame`)

**Created**: 2026-11-14

**Status**: Implemented

**Input**: The maintainer's verdict on production (issues #179, #180, #181): "the labels are
ridiculous, colors limited, no save button, no back button... a screen thrown any which way into
the project; it looks like all of them are". And: clicking Edit on a Coolify instance puts the form
in the same row as the summary, which is squeezed until the address and "last read" overlap.

**Decisions this spec builds on**: ADR-0014 and `docs/design/DESIGN.md` (tokens, square corners,
color only on what is open; label tags are the one deliberate exception, §4 "Label tags"). Specs
006 (every setting editable on a screen) and 021 (labels). No new ADR: this is a pattern and a
palette inside decisions already taken.

## The problem

Each Settings screen drew its own head (some had a sentence, some did not), none had a way back,
list screens opened an edit form inside the grid cell of the row, a few things saved on change
(a role, a language, a label colour, the MCP switch) with no Save, and the label palette was four
colours in a plain select.

## Requirements

- **FR-001 One frame.** Every Settings screen (all of `sections.ts`, the channel detail page, the
  new-channel, new-cluster and new-Coolify pages) uses `SettingsFrame`: a way back to Settings (and
  to the parent list on a detail page), the title, one line saying what the screen is for, the
  screen's main action on the right of the head, and the content in the page grid's width.
- **FR-002 One way to edit.** Where a screen edits something, the change is made in a form with
  **Save** (off until something changed) and **Cancel** (drops the changes), a "Saved" confirmation,
  errors next to the field, and the existing unsaved-changes guard on leaving. Nothing saves on
  change. The form's bar (`SaveBar`) stays in view while the form scrolls.
- **FR-003 Edit forms never squeezed.** An edit form of a list item opens below its row and takes
  the row's whole width (Clusters, Coolify, Targets, Thresholds, Maintenance, Users). Fixes the
  Coolify screen.
- **FR-004 Labels.** A palette of ten colours (blue, cyan, teal, indigo, violet, plum, magenta,
  mauve, brown, slate) that read on both themes and are none of the severity or state colours; shown
  as swatches (radio group, keyboard by arrows), with the tag as it will look; Save and Cancel per
  FR-002. The server's palette, the API contract and DESIGN.md say the same ten.

## Assumptions (the maintainer could not be asked)

- The ten names keep the original four first (stored colours stay valid; nothing migrates).
- Appearance (theme, top bar, background) in My settings stays instant: it is per device, kept in the
  browser, and a theme has to be seen to be chosen. Language and the UTC switch (kept on the server)
  now go through Save.
- The Users screen shows role and state as text; Edit opens a form with the role and "can sign in"
  and Remove. The API call is the same PATCH; one request carries both fields.
- Renaming a label value across its hosts is not offered: the API has no such call. Follow-up.
- Token creation and "add user" keep their own inline "Create"/"Add" button: they create, they do
  not edit. Two other forms (AI provider, monthly cap, backup schedule) keep their single Save; their
  Cancel and guard are a follow-up.
- Colours for the six new names are `--l-*` tokens (light and dark) chosen to be 3:1 against the panel.

## Success criteria

- SC-001 Every Settings screen has a way back and a title with a line; checked by looking at each.
- SC-002 No Settings control changes server state on change; the API-write-has-a-screen test passes.
- SC-003 With a Coolify instance open for editing at 1920 px, nothing overlaps (screenshot).

## Revision 2026-11-14: any colour

The maintainer asked why only ten colours (issue #190). A label's colour can now also be any
`#rrggbb`: the system colour picker next to the swatches, and its code to type or paste. The ten
named colours stay as quick choices. The server accepts a palette name, a `#rrggbb`, or empty; the
colour stays a 7 px square beside the words, so any hue keeps the text readable in both themes.
