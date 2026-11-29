# Feature Specification: Availability report by label

**Feature Branch**: `023-sla-by-label`

**Created**: 2026-11-13

**Status**: Draft

**Input**: The maintainer, 2026-11-13: "SLA: it should have the option to select by label."

**Decisions this spec builds on**: spec 021 (labels are `key=value` on hosts; `GET /labels` lists
them with their colours; `LabelChip` draws them), spec 004's and the availability spec's report
(`GET /availability`, one request per object). No new ADR: this adds a way to choose objects, it
does not change a decision.

## The problem

The availability report covers "every host" or the objects a person ticks one by one. A fleet of
500 hosts split by `env` or `site` cannot be reported on by those two choices: the person must
find and tick each host of a site, and a host added next week is left out without anyone noticing.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Report the hosts that carry a label (Priority: P1)

In the object picker of the availability report, a **Labels** group lists every `key=value` in use
on the hosts. Choosing one adds every host that carries it to the report, and its chip appears in
the toolbar in the label's colour. Choosing several labels adds the hosts that carry any of them.
A chip's remove control takes that label off; its hosts leave the report unless they were ticked
by hand.

**Why this priority**: it is the request; the report is otherwise unchanged.

**Independent Test**: on a lab with hosts labelled `env=prod` and `env=dev`, choose `env=prod`:
the report lists exactly the prod hosts, the chip shows `env=prod` with its colour, and the summary
follows. Remove the chip: the report returns to the hosts ticked by hand.

**Acceptance Scenarios**:

1. **Given** hosts carrying `env=prod` and others that do not, **When** `env=prod` is chosen,
   **Then** the report covers every host carrying it and no other.
2. **Given** `env=prod` and `site=home` chosen, **When** the report runs, **Then** it covers the
   hosts carrying either label, each host once.
3. **Given** a label chosen, **When** the picker lists the hosts, **Then** the hosts it covers are
   shown as chosen and cannot be unticked there; the note says to remove the label to change them.
4. **Given** a label chosen, **When** the report is printed or saved as PDF, **Then** the heading
   says `Label: env=prod` (`Etiqueta: env=prod` in Brazilian Portuguese).
5. **Given** the "All hosts" choice, **When** it is picked, **Then** every label is removed and
   every host is chosen.

---

### User Story 2 - The label choice is in the address (Priority: P2)

The labels chosen are in the URL as repeated `label=key=value` parameters, so a report by label
can be bookmarked or sent, and reloading the page keeps it. Unknown or malformed parameters are
ignored.

**Independent Test**: choose two labels, copy the address, open it in a new tab: the same two
labels are chosen and the report is the same.

**Acceptance Scenarios**:

1. **Given** `?label=env%3Dprod&label=site%3Dhome`, **When** the page opens, **Then** both labels
   are chosen.
2. **Given** `?label=env` or `?label==prod`, **When** the page opens, **Then** they are ignored.

## Requirements *(mandatory)*

- **FR-001**: The picker MUST offer every `key=value` in use on the hosts, and choosing one MUST
  add every host that carries it to the report.
- **FR-002**: Several chosen labels MUST combine as a union: a host is in the report when it
  carries at least one of them.
- **FR-003**: The chosen labels MUST be shown as chips in the label's colour, each with a remove
  control, and MUST be kept in the URL as repeated `label` parameters.
- **FR-004**: The report MUST treat a label-chosen host like a ticked host: one request per host,
  its host check, the same figures, CSV and PDF.
- **FR-005**: The printed heading MUST name the chosen labels.
- **FR-006**: Labels MUST be resolved in the browser from the overview's data already loaded; the
  API MUST NOT change.
- **FR-007**: Both catalogs MUST carry every new text in English and Brazilian Portuguese, and the
  UI guide (English and Brazilian Portuguese) MUST describe the choice.

## Success Criteria *(mandatory)*

- **SC-001**: A report of the hosts of one site is one click, and stays right when a host with that
  label is added later (the next load covers it).
- **SC-002**: Nothing changes for a person who does not choose a label: the report, its URL and its
  requests are the same as before this spec.

## Assumptions

Decided without the maintainer, who could not be asked:

1. **Several labels are a union ("any")**, not an intersection. The existing label filter on the
   Hosts and overview screens takes one label and tests equality, so no screen combines labels
   and there is no AND to match. A report of "every host of `env=prod` or `site=home`" is the
   usual selection for a report. An intersection ("only hosts with both") is not offered; changing
   the rule later is one function (`labelled` in `availability-data.ts`).
2. **No API change.** The overview already carries every host's labels, and the report already
   asks for one host at a time. Resolving labels in the browser costs no request and no new
   parameter; `GET /availability` keeps its parameters. Adding `label=` to the API would only pay
   off for a script that wants labels without the UI, which nobody has asked for.
3. **Labels select hosts only, not checks.** "All hosts" selects hosts and their host checks through
   the host's own report; a standalone check carries labels too, but choosing a label adds hosts,
   as the request says. Checks are still ticked by hand.
4. **The label choice starts from nothing.** While no label is chosen, the report covers the
   hosts ticked (by default every host up to 50). Choosing the first label replaces that default
   with the label's hosts plus what was ticked by hand before; choosing a label does not add to
   "every host". Removing every label brings the default back if nothing was ticked.
5. **Hosts covered by a label cannot be unticked** in the picker: the label is the reason they are
   there, and the chip is where it is taken off.
6. **Only the labels go in the URL.** The period, the maintenance choice and the ticked objects are
   still kept as they were (in the page, not the address). Putting them in the URL is a separate
   change; a bookmark of a label report opens with the default period.
7. **Portuguese term: "Etiqueta"** (the label of spec 021's Portuguese catalog says "Label" in
   places; this spec uses "Etiqueta" as the maintainer asked for the new screens).

## Revision 2026-11-14: where the label choice lives

**Input**: the maintainer, on production v0.0.9: "SLA - Disponibilidade continua nao sendo possivel
selecionar por papel/projeto." Then: "nessa versao o SLA ja esta correto, so a usabilidade que ficou
ruim." The choice sat inside the "N objects" dropdown, where nobody found it, and with more than 50
hosts the screen opened on "0 objects" and an empty report. Production labels are `papel` and
`projeto`: people think in label **keys**.

**Scope**: usability only. The semantics above do not change (several labels are still a union; the
URL is still repeated `label=key=value`, so old links work). A "group by" option was considered
and dropped at the maintainer's word.

- **FR-008**: The toolbar MUST show one control per label key in use on the hosts (for example
  "papel", "projeto"), outside the objects list. Each lists its values with how many hosts carry
  each; picking keeps the list open so several values can be chosen; a badge on the control counts
  the values chosen.
- **FR-009**: The chosen labels MUST stay visible as chips with a remove control, plus a "Clear
  labels" link, and a hint line MUST say what is happening (with none chosen, every host is in).
- **FR-010**: With nothing chosen the report MUST cover every host, whatever their number. It MUST
  NOT open on "0 objects". The objects list's "All hosts" returns to this default; "Clear" still
  empties the choice on purpose, and the empty state says how to leave it.
- **FR-011**: The toolbar is two labelled rows (Period, Covers) that use the width: the report's
  outage bar column takes the room left, the lead text is not capped at 70 characters.
- **FR-012**: The objects list no longer carries a Labels group.

**Assumptions (revision)**:

8. Dropping the 50-host cap on the default means a 500-host installation opens with 500 requests.
   They already ran four at a time and are cancelled by the next choice; the same cost was one
   click away ("All hosts"). Not worth a second rule.
9. Only the labels' *keys* get controls; a host's name or a check is still chosen in the objects
   list.
