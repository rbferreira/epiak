# Feature Specification: Knowledge base

**Feature Branch**: `009-knowledge-base`

**Created**: 2026-10-24

**Status**: Draft

**Input**: User description: "The knowledge base of ADR-0015, the first piece of Epiak's advanced
mode: typed entries tied to the objects Epiak monitors, a To review queue of drafts written when
incidents resolve, the knowledge screen, entries on the object and incident pages, 'last time, this
fixed it' in Telegram messages, runbooks attached by label or object, the context bundle every AI
feature will read, and export and import as Markdown files. It must work with AI switched off. Keep
it light and simple: homelab to mid-size."

**Decisions this spec builds on**: ADR-0015 (the knowledge base: entry types and fields, subjects,
storage and text search, the review queue and its filter, roles, retrieval order, the context bundle,
export and import; this spec does not repeat those decisions, it makes them usable), spec 002
(incidents, their timeline, impacts, dependencies, object keys, notification templates), spec 004
(the object and incident pages, the overview, the UI's roles), ADR-0007 (SQLite, backups, history
retention, the configuration import with its preview), ADR-0011 (resource budget), ADR-0014 and
`docs/design/DESIGN.md` (the look). Backlog items covered: *Knowledge base*, *Context bundle*,
*"Last time, this fixed it"*, *Links and runbooks on incidents*.

**What this spec does not add**: no model is called. Rewriting drafts with AI, the incident summary,
the probable cause and the AI provider settings come with the AI spec, after an ADR on AI providers;
the MCP server has its own spec. This spec leaves them one thing to build on: drafts can already be
written through the API by a token, with the model that wrote them named, and land in the same queue.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Last time, this fixed it (Priority: P1)

The NAS drops off the network at 3 a.m. Someone takes the incident, restarts the NIC, and the NAS
comes back. The next morning the overview says one draft is waiting. The draft already says which
object failed, for how long, what was impacted, who took it and when it recovered; the person adds
one line, "NIC hangs after a firmware update; reboot the NIC", and confirms it. Two weeks later the
NAS drops again: the Telegram message and the incident page both say what fixed it last time.

**Why this priority**: it is the whole point of keeping knowledge, and it works on the first day,
with no AI and nothing to set up. Everything else in this spec makes it richer.

**Independent Test**: in a lab, make a host fail for more than five minutes, take the incident and
let it recover; a draft appears in To review with the timeline facts; confirm it with a fix; make the
host fail again; the new incident's page and its Telegram message show that fix.

**Acceptance Scenarios**:

1. **Given** an incident that qualifies (ADR-0015, *How knowledge is captured*), **When** it is
   resolved, **Then** a draft of type resolution appears in To review, written from the timeline: the
   object, the failure reason as the symptom, how long it was down, what was impacted, who took it and
   when, the agent actions run on its host meanwhile (spec 003), when it recovered.
2. **Given** an agent action that finished on the incident's host shortly before it recovered,
   **Then** the draft proposes that action as the fix, for the person to keep or change.
3. **Given** an incident that does not qualify (a micro-outage, opened and never notified during
   maintenance, merged, ended by removal or missing data, or shorter than the draft threshold with
   nobody taking it), **When** it is resolved, **Then** no draft is written.
4. **Given** a pending draft for an object, **When** another qualifying incident of the same object
   is resolved, **Then** that incident joins the same draft and the draft's text says both, instead
   of a second draft.
5. **Given** a resolved incident with a pending draft, **When** an operator opens the incident page,
   **Then** the draft is there with its fields to fill (cause, fix) and the choices confirm, change
   type, or discard; the same draft is reachable from To review.
6. **Given** a confirmed resolution entry about an object, **When** that object, or a check or target
   of it, opens a new incident, **Then** the incident page shows "Last time" with that entry, and the
   notification for the opening carries one line with its fix.
7. **Given** a resolved incident whose draft is waiting and a public address set, **Then** the
   "resolved" message carries a link to write down what fixed it.

---

### User Story 2 - What do we know about this? (Priority: P1)

Someone opens the page of a database host or of one of its incidents. Below the facts, a Knowledge
section lists what the team knows that applies here: the resolution written about this host, the
runbook written for every host labelled `role=db`, the known issue about the switch it depends on,
each saying why it is shown ("this host", "label role=db", "depends on switch-2", "mentions the
failure reason"). From the same place they add a note, a runbook or a known issue about this object,
or about one of its labels so it covers every similar host.

**Why this priority**: knowledge that is not where people look during an incident is not used. The
pages a person already opens are where it must appear.

**Independent Test**: with lab entries at each retrieval rank (about the object, about one of its
labels, about a neighbour, matching only by text), the object page and an incident page of that
object list them in the documented order, each with its reason, and never list a draft, an archived
entry or an expired known issue.

**Acceptance Scenarios**:

1. **Given** confirmed entries about an object, its labels and its direct neighbours, **When** a
   person opens the object page or one of its incidents, **Then** a Knowledge section lists at most 10
   in the order of ADR-0015, *Retrieval*, each with its reason in words.
2. **Given** a runbook with a link to an external document, **Then** the entry shows the link, and the
   incident page shows it among the first lines, so the person on call reaches the runbook in one tap.
3. **Given** an operator on an object or incident page, **When** they add an entry, **Then** they
   choose its type and its subjects among this object, its labels and its checks, fill the type's
   required fields, and the entry is confirmed at once.
4. **Given** a known issue with an end date that has passed, **Then** it is no longer retrieved, and
   on the knowledge screen it reads as expired.
5. **Given** a viewer, **Then** they read the Knowledge section and are offered no way to change it.
6. **Given** an entry about an object that was later removed, **Then** the entry is kept and shows its
   subject as removed.

---

### User Story 3 - The knowledge screen (Priority: P2)

Someone looks for what the team knows about "certificate", or wants to go through the drafts waiting.
The knowledge screen has two parts: To review, with the drafts waiting, oldest first; and All
knowledge, searchable by words (accents ignored, so "manutencao" finds "manutenção"), filterable by
type, by subject and by status. Each entry opens to read, edit, archive or restore.

**Why this priority**: it is where knowledge is reviewed and tidied, read less often than the pages of
User Story 2 during an incident, but needed to keep the base useful.

**Independent Test**: with a lab base of entries of every type and status, a word search, each filter,
and the review actions (confirm, edit and confirm, change type, discard) give the expected results,
and the audit log records each change with who made it.

**Acceptance Scenarios**:

1. **Given** drafts waiting, **Then** To review lists them oldest first, each with its object, its
   incidents and its origin (written by Epiak, by a person, or by a model, with the model's name), and
   the overview shows how many are waiting, in neutral color.
2. **Given** a word, **When** a person searches, **Then** entries whose title, body or fields contain
   it are listed, best matches first, ignoring case and accents.
3. **Given** an operator editing an entry another person changed in the meantime, **When** they save,
   **Then** the save is refused with a message saying so, and nothing they typed is lost.
4. **Given** an operator, **When** they archive an entry, **Then** it leaves retrieval and the default
   list, stays findable with the archived filter, and can be restored.
5. **Given** a draft written through the API by a token, **Then** it waits in To review like any
   other draft, and the token can never confirm, edit a confirmed entry, archive or discard.

---

### User Story 4 - Everything Epiak knows, in one document (Priority: P2)

Someone wants help from an AI chat with an incident, or a script wants to hand an incident to another
tool. On the incident page (and on an object page), "Copy context" puts one document on the
clipboard: the incident, its object and dependencies with their states, the timeline, the object's
recent incidents and how they were fixed, and the knowledge that applies, with why each piece is
there. No secret is ever in it. The same document is served by the API as Markdown and as JSON, with
a versioned schema, and it is exactly what Epiak's own AI features will read later.

**Why this priority**: it gives AI help today, with any model the person already uses, at no cost to
Epiak, and fixes the shape every later AI feature and the MCP server will consume (ADR-0015).

**Independent Test**: for a lab incident on a host whose HTTP check carries an authentication header,
the copied Markdown and the JSON from the API hold the same facts in the documented sections, carry
the schema identifier, stay under 32 000 characters, and contain no part of the header's value.

**Acceptance Scenarios**:

1. **Given** an incident, **When** a person uses "Copy context", **Then** the clipboard holds the
   Markdown document of ADR-0015, *The context bundle*, and the screen says it was copied.
2. **Given** a program with an API token, **When** it asks for the context of an incident or an
   object, **Then** it gets the same content as JSON, or as Markdown when it asks for it.
3. **Given** an object with a long history and many entries, **When** the document would pass
   32 000 characters, **Then** parts are dropped in the documented order and the document says what
   was left out.
4. **Given** any object or incident, **Then** the document never contains a secret, a check
   parameter that can carry one, an API token or a person's e-mail address.

---

### User Story 5 - Take the knowledge out, bring it back (Priority: P3)

Someone keeps their notes in Obsidian, basic-memory or Git. They export the knowledge as a file of
Markdown documents, one per entry, and read them there. Later an administrator imports a file edited
outside Epiak; before anything changes, Epiak shows what would be added and changed.

**Why this priority**: it keeps the knowledge from being locked in Epiak (Principle III), and lets a
team seed a new installation; useful, but not daily.

**Independent Test**: export a lab base, import the same file into the same installation: the preview
shows no change. Import it into an empty installation: every entry appears with its type, fields,
subjects and status.

**Acceptance Scenarios**:

1. **Given** an administrator, **When** they export, **Then** they get one file holding a Markdown
   document per confirmed entry, with drafts and archived entries only if they ask for them.
2. **Given** an administrator importing a file, **Then** Epiak first shows what would be added and
   changed, and applies all of it or nothing.
3. **Given** an imported draft, **Then** it is still a draft after the import.
4. **Given** an operator or a viewer, **Then** import is not offered; export is offered to operators
   and administrators.

---

### Edge Cases

- An incident closes while the person is filling its draft: the draft stays as typed; grouping only
  adds incidents to a draft that is not being saved at that moment, and a save with a stale version is
  refused (User Story 3, scenario 3).
- A draft whose object was removed while waiting: it stays in To review, showing the object as
  removed; confirming it is still allowed, since what was learned is still true.
- An incident deleted by the history retention: entries that came from it keep its number and show
  "no longer in history".
- A resolution entry about a check: shown on incidents of that check and of its host.
- Two entries say different things about the same object: both are shown, most recently confirmed
  first; Epiak never merges or picks between them.
- An entry whose subjects are only labels no host carries any more: kept, found by search, retrieved
  for no object until a host carries the label again.
- A notification already long: the "last time" line is cut to fit the message limit of the channel,
  never dropping the incident's own lines.
- A channel template edited by the person without the new variable: no "last time" line in that
  channel; nothing breaks.
- The draft threshold set to 0: every qualifying incident writes a draft, whatever its length.
- An entry title or field with Markdown or HTML: shown as text, never run as code.
- Thousands of entries: search and the Knowledge section stay within the times of SC-003.

## Requirements *(mandatory)*

### Functional Requirements

**Entries**

- **FR-001**: Epiak MUST keep knowledge entries of the five types of ADR-0015, *Entries*, with their
  common and type fields, limits and required fields, and refuse an entry that breaks them, saying
  which field and why.
- **FR-002**: Every entry MUST have at least one subject: an object key, a label (`label:key=value`)
  or the whole installation, as ADR-0015 defines them.
- **FR-003**: An entry MUST record its origin (a person, Epiak's timeline, or a model with the model's
  name), who created, confirmed and last changed it, and when.
- **FR-004**: A change saved over a newer version of the same entry MUST be refused, saying so.
- **FR-005**: Creating, editing, confirming, archiving, restoring and discarding an entry MUST be
  recorded in the audit log with who did it.
- **FR-006**: Entries MUST be kept independently of the history retention, and an entry MUST keep
  pointing at incidents and objects that no longer exist, showing them as gone.

**Review queue**

- **FR-007**: When an incident is resolved, Epiak MUST write a draft for it unless the filter of
  ADR-0015 leaves it out, and MUST group it into the pending draft of the same root object when one
  exists.
- **FR-008**: The mechanical draft MUST be a resolution with the facts of the timeline: object, failure
  reason as symptom, time down, impacted objects, who took it and when, the agent actions run on its
  host between opening and recovery, recovery time, and its incidents. Cause is left for the person;
  fix too, except that an action that finished on the host within 10 minutes before the recovery is
  proposed as the fix.
- **FR-009**: The draft threshold MUST default to 5 minutes and MUST be adjustable by an administrator
  between 0 and 24 hours.
- **FR-010**: Operators and administrators MUST be able to confirm a draft as is, edit and confirm it
  (including changing its type), or discard it; drafts MUST never expire.
- **FR-011**: The overview MUST show how many drafts are waiting, in neutral color, linking to To
  review, and only to roles that can review them.

**Retrieval and where knowledge shows**

- **FR-012**: For an object or an incident, Epiak MUST retrieve confirmed entries in the order and with
  the limits and reasons of ADR-0015, *Retrieval*.
- **FR-013**: The object page and the incident page MUST show the retrieved entries with their reasons,
  and the incident page MUST show first the resolutions about the same object ("Last time") and any
  runbook link.
- **FR-014**: The notification templates MUST offer a variable with the fix of the most relevant
  resolution entry and one with the most relevant runbook (its link, or its title and the entry's
  address in Epiak), used by the default templates of the opening and reminder messages, and left
  empty when there is none.
- **FR-015**: The "resolved" message MUST offer a variable with the address of the waiting draft,
  used by the default template, and left empty when there is no draft or no public address.
- **FR-016**: Operators and administrators MUST be able to add an entry from an object page or an
  incident page, with subjects proposed from that object, its labels and its checks.

**Knowledge screen**

- **FR-017**: A knowledge screen MUST list To review and All knowledge, with search by words that
  ignores case and accents, and filters by type, subject and status.
- **FR-018**: Archived entries MUST leave retrieval and the default list and MUST be restorable.
- **FR-019**: Known issues past their end date MUST read as expired and MUST NOT be retrieved.

**Context bundle**

- **FR-020**: Epiak MUST serve, for an incident and for an object, the context bundle of ADR-0015,
  *The context bundle*: its schema identifier, sections, size limit with its drop order, and
  exclusions, as JSON and as Markdown with the same content.
- **FR-021**: The incident page and the object page MUST offer "Copy context", which copies the
  Markdown bundle.

**Writing through the API**

- **FR-022**: Every action on entries MUST be available through the public, versioned API, which the
  UI uses (Principle III).
- **FR-023**: A request made with an API token MUST be able to create drafts only, naming a model if
  a model wrote it, and MUST be refused when it tries to confirm, edit a confirmed entry, archive,
  restore or discard.

**Export and import**

- **FR-024**: Operators and administrators MUST be able to export the knowledge as one file of
  Markdown documents with front matter, as ADR-0015, *Export and import as files*, describes;
  confirmed entries by default, drafts and archived entries on request.
- **FR-025**: Administrators MUST be able to import such a file: a preview of what would be added and
  changed first, then all of it or nothing, keeping each entry's status.

**Roles**

- **FR-026**: Viewers MUST read entries and the To review list and MUST NOT change anything; operators
  and administrators MUST create, edit, archive, restore, confirm and discard; only administrators
  import (ADR-0015, *Who can do what*).

**General**

- **FR-027**: Everything in this spec MUST work with no AI provider configured.
- **FR-028**: The screens MUST follow `docs/design/DESIGN.md`: knowledge is not something open, so it
  carries no severity color; the waiting-drafts count is neutral.
- **FR-029**: The screens MUST be usable at phone width.
- **FR-030**: Every user-facing string, including the mechanical draft's sentences and the new message
  lines, MUST be translatable, with English and Brazilian Portuguese provided; the mechanical draft is
  written in the language of the first administrator account, and a context bundle in the language
  of whoever asks for it.
- **FR-031**: Epiak MUST stay within the resource budget of ADR-0011 with 10 000 entries.
- **FR-032**: Entries MUST be part of the automatic and manual backups, like the rest of the
  database.

### Key Entities

- **Entry**: one piece of knowledge of one type, with its fields, status, origin, version and the
  people and times of its life (ADR-0015, *Entries*).
- **Subject**: what an entry is about: an object, a label value or the whole installation. Subjects
  make the dependency graph the knowledge graph.
- **Draft**: an entry waiting in To review, written by Epiak when an incident resolved, by a person, or
  through the API; linked to one or more incidents of the same object.
- **Retrieved entry**: an entry chosen for an object or incident, with the reason it was chosen.
- **Context bundle**: the versioned document of everything Epiak knows about an incident or an
  object.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: In a lab, every incident that qualifies writes exactly one draft, or joins its object's
  pending one, and no incident that does not qualify writes any, for every case of the filter.
- **SC-002**: After confirming a resolution, the next incident of the same object shows it on its page
  and in its opening message, with no other step and no AI.
- **SC-003**: With 10 000 entries at the target scale of ADR-0011, a word search answers and the
  Knowledge section of an object or incident page appears in under 1 second.
- **SC-004**: A person who has never used the screen turns a waiting draft into a confirmed resolution
  in under one minute.
- **SC-005**: No context bundle, in either format, contains any part of a secret configured in Epiak.
- **SC-006**: Exporting and importing the same knowledge shows no change; an import that fails changes
  nothing.

## Assumptions

- "Object" and object keys are those of spec 002. A check or target attached to a host is a
  neighbour of that host for retrieval, and resolution entries about a check also show on its host's
  incidents (Edge Cases).
- Epiak has no installation-wide language setting; the first administrator account is the closest
  thing to one, so drafts written in the background use its language. Entries are kept as written.
- Telegram and webhook messages already drop a line whose variable is empty (spec 002), so channels
  whose templates were edited keep working unchanged.
- Entries hold operational knowledge, not documents: long, versioned documents stay in the tool that
  already keeps them, and a runbook links to them (ADR-0015, *Non-goals*).
- Viewers can read drafts: they are knowledge in progress about the same environment, and every role
  reads all knowledge (ADR-0015, *Non-goals*).
