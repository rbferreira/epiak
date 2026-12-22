# Feature Specification: Epibot's Learning Mode

**Feature Branch**: `epibot-learns` (after spec 114's plans)

**Created**: 2026-12-16

**Status**: Draft

**Input**: Issue #448 and the maintainer's answers of 2026-12-16: only its own notebook alone; every
night and a general one on Sunday, up to three hours late when Epiak was off, else the next night; no
host entered; a screen and a weekly message, with the approvals possible in Telegram.

**Builds on**: ADR-0024, ADR-0023 and spec 114 (plans, cards, Telegram), ADR-0016 (provider, cap).

## User Scenarios & Testing

### User Story 1 - It knows the place (P1)

1. **Given** the learning mode is on for a week, **When** someone asks "o que tem de estranho no
   git1?", **Then** the answer uses what it learned ("cai quase todo domingo de madrugada, junto com o
   backup do nas1") and names the incidents that show it.
2. A conversation about a host starts with the settled notes about it, its neighbours and the
   installation. Tentative ones stay on their screen.

### User Story 2 - One sees and corrects what it believes (P1)

1. **What Epibot knows**: notes by subject, each with its sources, since when, how often seen, and
   tentative or settled. Anyone who may operate confirms, edits, pins or deletes; a note a person
   wrote or edited is never changed by a night.
2. **Nights**: each with what was added, joined, corrected and archived, its tokens, and Undo. A night
   that did not run says why: off, late, over the ceiling, the model did not answer.

### User Story 3 - It tidies the knowledge base (P1)

1. After Sunday's study there are at most two cards: drafts rewritten, entries archived. Joining entries
   that say the same waits for a knowledge base large enough to need it. Each is approved, unticked or declined in Epiak or in Telegram.
2. The message goes out only when there is something to approve. Nothing changes until then.

### User Story 4 - The clock (P1)

1. 03:00 in the installation's time zone. Off at 03:00 and back at 05:59, it studies; back at 06:01,
   the next night. A change of daylight saving neither skips nor doubles a night.
2. **Study now** runs at any time and does not move the schedule.
3. A night stops at its ceiling of tokens, keeps what was already checked and says so.
4. A night that finds the model unreachable stops at the third group in a row that could not reach it. If no group could be used, a scheduled night writes nothing, so it is tried again within the same three hours; after them, it is missed. One asked for by hand says so in its row.

## Requirements

- **FR-001** Off until an administrator turns it on, in Settings › AI, with what will be sent shown
  first. Settings: on, hour, weekday of the general study, ceiling of tokens a night, guidance (at
  most 2,000 characters). In the configuration's export and import, which never turns it on.
- **FR-002** Tables `agent_notes`, `agent_note_sources`, `agent_nights` (with the notebook before).
- **FR-003** Material built by Epiak, with a list of the columns allowed; text from outside is never in
  it. Split by subject so that each request fits the model.
- **FR-004** Contract: place `study`, its answer a list of operations (`add`, `join`, `correct`,
  `archive`, `propose`), each with sources. Epiak validates each; a night that would archive over 25%
  of the notebook is refused. The 25% counts what a join archives as well (the notes it folds into
  one), by design: a night that rewrites a quarter of the notebook in any way is one nobody read, and
  a refused night writes nothing, so it can be run again after the person looks.
- **FR-005** Tentative until its evidence falls on three days, past ones counted, or a person confirms
  it. Facts are checked again on Sunday; a pattern is archived when due twice and absent, never before
  60 days; a note a person wrote or confirmed only when its subject has been gone on three nights in a
  row (a rename or a reader that drops a guest for a day costs the team nothing), and a person brings an
  archived note back by confirming it while its subject exists. Confirming asks for the version read, as
  editing does. Deleted 90 days after. At most 10 notes a
  subject, 1,000 in all, 300 characters each.
- **FR-006** At most 4 KB of settled notes enter a conversation: by subject, then by the words of the
  question, then the rest while they fit.
- **FR-007** After a general study, the scheduled or one asked for, what would tidy the knowledge base
  becomes plans of spec 114, one kind each, with no owner; while one waits, no other of its kind is made.
  Plans wait a week, except the card of rewritten drafts, which waits a day, as long as the rewrites
  do: decided later, it would confirm the model's text with no model named, so it expires instead.
  Epiak chooses the entries, not the model: drafts that could be confirmed, rewritten by the review
  queue's own feature, and confirmed entries whose every subject is gone. The weekly message and the cards
  go to each linked operator's own chat, never to a channel.
- **FR-007a** A night is written in one transaction, after every subject was checked.
- **FR-008** A team entry about the same thing wins; the note is dropped.
- **FR-009** Screens in both languages and the guide's page.

## Success criteria

- **SC-001** ADR-0024's confirmations, as tests.
- **SC-002** Twenty questions about a demo of three months, with and without the notebook, graded by
  facts right, facts wrong and readings used: more right, none wrong that was right, fewer readings.
- **SC-003** In production, a week of nights within the ceiling.

## Out of scope

Entering hosts, learning during a conversation, sharing a notebook between installations, acting.
