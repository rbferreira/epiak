# Feature Specification: Labels that are easy to add, see, colour and sort by

**Feature Branch**: `021-labels`

**Created**: 2026-11-13

**Status**: Draft

**Input**: The maintainer, 2026-11-13: "Adding a label says 'the format must match what is
required' but does not explain the format. I had to open another host with another label and see
`projeto=shop` to copy the pattern. Terrible; a selection box for labels would solve it.
Hosts cannot be sorted by label. Labels have no column of their own, and neither does the host's
parent (Proxmox, Coolify…). Labels could have a chosen colour, to group and see them easily."

**Decisions this spec builds on**: ADR-0014 (visual language; this spec adds one rule to
`docs/design/DESIGN.md`), spec 006 (every setting has a screen; configuration travels in the
export), specs 012 and 013 (the hosting chain: `hosts.proxmox_parent`, `hosts.coolify_parent`,
`inventory.HostedOn`). No new ADR: no decision of record changes.

## The problem

- The rule of a label is in the validator and nowhere on screen. The key must be
  `[a-zA-Z_][a-zA-Z0-9_]*`, must not start with `__`, and must not be one of the names Epiak sets
  itself (`host`, `check`, `type`, `state`, `maintenance` on hosts; `job`, `instance`, `host` on
  targets). The value is any text. The error says "the format must match" without saying which.
- Labels are typed as free text in four places (host form, new-host form, bulk bar, target form)
  with no memory of the keys and values already in use, so every typo makes a new key.
- The Hosts table shows the first three values as plain tags, cannot sort by them, and does not
  say what a host runs on (the node or Coolify server that the readers already know).
- All labels look the same, so `env=prod` and `env=dev` cannot be told apart at a glance.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Add a label without guessing the format (Priority: P1)

Wherever a label is edited, the key and the value are comboboxes. The key offers the keys already
in use; once a key is chosen the value offers that key's existing values. A new key or value can
be typed. The rule is written under the field before anything is typed wrong, and a wrong key is
refused on the spot with a message that states the rule.

**Independent Test**: open a host, add a label: typing `pr` offers `projeto`; choosing it and
focusing the value offers `shop`; typing `my-key` shows the rule and no save is attempted
with it; the server refuses the same key with a message that states the rule.

**Acceptance Scenarios**:

1. **Given** hosts carrying `projeto=shop` and `projeto=lab`, **When** a key field is focused,
   **Then** `projeto` is offered; **When** it is chosen, **Then** the value field offers `lab` and
   `shop`, and typing a value not in the list is accepted.
2. **Given** any label field, **When** it is shown, **Then** the rule is on screen as a hint,
   linked to the field for screen readers (`aria-describedby`).
3. **Given** a key that breaks the rule or is reserved, **When** it is typed, **Then** the field
   is marked invalid with the rule's message, and the API's answer to the same key states the
   same rule.
4. **Given** a keyboard only, **When** the combobox is used, **Then** it follows the ARIA
   combobox pattern: Down and Up move through the options, Enter chooses, Escape closes, the
   active option is announced (`aria-activedescendant`).

### User Story 2 - Give a label a colour (Priority: P1)

An administrator opens Settings → Labels, sees every `key=value` in use with the number of
hosts that carry it, and picks a colour from a small palette for any of them (or none).
From then on its tag, everywhere, has a small square of that colour before the value.

**Independent Test**: colour `env=prod` violet in Settings → Labels; the Hosts table and the host
page show a violet square on `prod`; an operator sees the colour but cannot change it; the colour
round-trips through the configuration export and import.

**Acceptance Scenarios**:

1. **Given** an administrator, **When** a colour is set for a pair, **Then** it is stored, audited
   and shown by every tag of that pair; **When** set to none, **Then** it is removed.
2. **Given** an operator or a viewer, **When** they open the screen or call `GET /labels`, **Then**
   they read the colours; **When** they try `PUT /label-colors`, **Then** it is refused.
3. **Given** a colour, **When** the configuration is exported and imported on another instance,
   **Then** the same colour is on the same pair; with "remove what is missing", colours not in
   the file are removed.
4. **Given** a colour for a pair no host carries any more, **Then** it stays listed with a count
   of zero until removed.
5. **Given** any colour, **Then** a tag never uses a severity or state colour, and its text is
   never coloured: the square is the only colour (DESIGN.md §4).

### User Story 3 - See labels and what a host runs on, and sort by them (Priority: P1)

The Hosts table has a **Labels** column (tags with their colours) and a **Runs on** column (the
node or Coolify server the host runs on, as a link to it). The tools bar has "Sort by label",
listing the label keys; choosing one groups the rows by that key's value (rows without the key
last). "Runs on" is sortable like the other columns. The label filter still works. On a phone,
each card has the tags and the parent in one line.

**Independent Test**: with hosts labelled `projeto=a|b|c` and some VMs read from Proxmox, sort by
label `projeto`: the rows come in value order, the unlabelled ones last, ties by name; reload
the page: the sort is kept (it is in the URL); sort by "Runs on": VMs group by node.

**Acceptance Scenarios**:

1. **Given** hosts with and without the key, **When** sorting by that label, **Then** values
   ascend (or descend), hosts without the key are last either way, ties by name.
2. **Given** a VM read by a Proxmox VE reader, **Then** "Runs on" names its node and links to it;
   a host a Coolify reader found names its server; a host that runs on nothing known shows a dash.
3. **Given** a phone, **Then** the card has one line with the tags and `on <parent>`; the table
   columns are hidden as the numbers' are.

### User Story 4 - The same tag everywhere (Priority: P2)

The host page and the Hosts table show a label the same way: one tag component, the value with
the key on hover (the host page also gives the key in text, because it has room).

## Requirements *(mandatory)*

- **FR-001**: The validator's rule is stated once, in `internal/inventory`, and its message
  (`invalid_label_name`, `reserved_label`) states the rule; the UI states the same rule in its
  hint and in its inline error.
- **FR-002**: One combobox component edits every label (host form, new-host form, bulk bar,
  target form) and follows the ARIA combobox pattern.
- **FR-003**: `GET /labels` returns the pairs in use on hosts (with counts) and the
  colours; `PUT /label-colors` sets or clears one colour; administrator only, audited
  (`label_color.set`).
- **FR-004**: Colours come from a fixed palette of names (`blue`, `magenta`, `violet`, `teal`),
  stored by name, drawn from the chart series tokens; they round-trip through the configuration
  file (`label_colors`, keyed `key=value`) and through backups (the table is in the database).
- **FR-005**: The Hosts table has Labels and Runs on columns, sort by label key (`sort=label:<key>`
  in the URL) and by parent, and the phone card shows both.
- **FR-006**: `GET /hosts` and `GET /hosts/{name}` carry `runs_on`: the host's immediate parent
  (`proxmox_parent`, else `coolify_parent`), empty when none.
- **FR-007**: Both catalogs (server and UI), the guide in both languages, DESIGN.md and the
  backlog are updated.

## Success Criteria

- **SC-001**: A person adds `projeto=shop` to a host without opening another host.
- **SC-002**: The rule is on screen before the first error, and the error repeats it.
- **SC-003**: Sorting 500 hosts by label stays instant (the sort is in the browser, over data
  the page already holds).

## Assumptions

The maintainer cannot clarify, so the choices were made here:

1. **Colour per `key=value`, not per key.** The tag shows the value only; a colour per key would
   give every value of `env` the same colour and tell nothing apart. A pair is what a person
   wants to find ("all `prod`"). The cost is one setting per pair, which Settings → Labels
   lists in one place, so it stays small. A pair without a colour is the plain tag.
2. **Palette of four, from the chart series tokens**: `blue` (`--s1`), `magenta` (`--s2`),
   `violet` (`--s4`), `teal` (`--s6`). Green (`--s3`) is left out because "up" is green, gold
   (`--s5`) because medium and high are amber: a label colour must not be mistaken for a state.
   Adding a name later is one line in the palette and one in the CSS.
3. **The colour is a 7 px square before the value**, inside the tag's own bordered box; text stays
   `--text`. Square, never round, so it cannot be read as a state dot. DESIGN.md gets the rule.
4. **Managed in Settings → Labels** (one place, with counts), not inline from a tag: a tag is in
   a table row, and an inline picker there would compete with the row's link and checkbox.
5. **The value has no format rule** (it never had). The validator still refuses only keys. A
   value is trimmed in the forms; an empty value is not accepted by the combobox.
6. **Checks have no labels of their own** (the table has no such column; a check's row on the
   overview shows its host's), and the HTTP headers editor of the check form is not a label
   editor, so neither is touched.
7. **Targets** use the same component with their own reserved keys, but the suggestions come
   from hosts (the one catalogue the API offers).
8. **"Runs on" is the immediate parent** only; the whole chain stays on the host page (spec 013).
9. **Sort by label is `sort=label:<key>`** in the URL and a select in the tools bar; the Labels
   header becomes a sortable header while a label sort is active.
10. **Migration `0016`** as assigned: the table `label_colors`. It needs `0014` and `0015` to
    exist when merged (the loader refuses gaps); this branch was tested with temporary stand-ins
    that are not committed.
