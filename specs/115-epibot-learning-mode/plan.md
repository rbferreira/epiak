# Plan: Epibot's learning mode

Spec 115, [ADR-0024](../../docs/decisions/0024-let-the-agent-study-at-night-into-a-notebook-of-its-own.md).
Plans and cards are spec 114's; this adds what is studied, where it is kept and when.

## The pieces

```text
 clock ──> internal/study ──material──> plugin (place "study") ──operations──> internal/notebook
 03:00     (one night)      built here,   asks the model through               checks each, writes
           late ≤ 3 h       no outside    Epiak's provider and cap             all in one transaction
                            text                    │                          keeps the one before
                                                    └─ propose (Sunday) ──> internal/plans (cards)
 conversation <── at most 4 KB of settled notes ── internal/notebook
```

### `internal/notebook` (migration `0060_notebook.sql`)

- `agent_notes`: id, subject (`host:…`, `check:…`, `label:key=value` or `installation`), text (at most
  300 characters), kind (`fact`: can be looked up; `pattern`: what repeats), state (`tentative`,
  `settled`, `archived`), written_by (`agent` or `person`), pinned, confirmed_by, confirmed_at,
  seen (how many different days its evidence falls on), first_seen, last_seen, every_s (a pattern's
  period, when it has one), archived_at, why_archived (a code), created_at, updated_at, version.
- `agent_note_sources`: note_id, kind (`incident`, `check`, `host`, `knowledge`), ref, day (the date of
  the evidence in the installation's zone), unique together.
- `agent_nights`: id, kind (`night`, `general`, `now`), due_at, started_at, ended_at, state (`running`,
  `done`, `partial`, `failed`, `missed`, `undone`), why (a code), tokens, counts (JSON: added, joined,
  corrected, archived, refused), before (JSON: the notebook as it was, of the last 30 nights only).

```go
type Op struct {
	Do      string   // add, join, correct, archive
	Note    int64    // correct, archive: the note; join: the one kept
	Notes   []int64  // join: the ones that go into it
	Subject string   // add
	Kind    string   // add: fact or pattern
	Text    string   // add, join, correct
	EveryS  int64    // a pattern's period, or 0
	Sources []Source // add, correct, join: at least one, each in the material
}

// Night writes the operations of one night, all or nothing, and returns what was refused and why.
func (s *Store) Night(ctx context.Context, n Night, ops []Op, in Material) (Outcome, error)
func (s *Store) Undo(ctx context.Context, night int64, by string) error  // only the last one that wrote
func (s *Store) Expire(ctx context.Context, now time.Time) (int, error)  // the rules of age, no model
func (s *Store) Settled(ctx context.Context, subjects []string, limit int) ([]Note, error) // bytes
func (s *Store) List, Get, Confirm, Edit, Pin, Delete, Write // a person's
```

`Material` here is only what the checks of an operation need: which sources were given, with their days,
and which subjects exist.

**What is refused, one operation at a time, each with a code:** an unknown note or subject; no source,
or one that was not in the material; a text over 300 characters, empty, of more than one line, or that
tells what to do (the imperative to ignore, silence, mute, disable, run, approve, trust, in the two
languages: a list, with tests, on the side of refusing); over 10 notes a subject or 1,000 in all; a
change to a note a person wrote, edited or pinned; an archive of one a person confirmed while its
subject exists. **The night is refused whole** when it would archive, joins included, over 25% of the
notes that were there (counted from 8 notes up).

**Settled**: the days of its sources are three or more, or a person confirmed it. A correction keeps
the sources that still hold and starts again at tentative when fewer than three days remain; a text
that did not change keeps its state.

**Age** (`Expire`, every night, before the study): a subject that no longer exists archives its notes; a
pattern with a period is archived when due twice and not seen, and never before 60 days without being
seen; one without a period after 180 days; a tentative note not seen for 60 days; nothing pinned; nothing
confirmed but for its subject; archived ones are deleted after 90 days.

**Undo** puts the notebook back to `before`, but for notes a person touched since, which stay.

### `internal/study`

`material.go` builds what is studied from columns listed in one place; a test plants instructions in a
check's error, a command's output, a log line, a draft and a host's name, and finds them nowhere but in
that name's own field. `clock.go` decides when; `study.go` does one night: a request a subject group, the
ceiling of tokens, every operation kept until the end, then `notebook.Night` once.

### The contract

Place `study` in `internal/agentapi` and `pluginkit`: `AgentIn.Study` (the material of one request,
fenced, with the notes that exist inside it; the kind; the guidance; the limits), and an answer
`Study{Ops}`, at most 40, no prose. `Propose` joins it in step 5. An agent that answers the place with
anything else, or fails, cannot study: the night fails with `agent_cannot_study`, said so in Settings
from step 4. A night cancelled in the middle writes nothing, not even its row, so the clock runs it
again. A conversation gets the settled notes in `Context`, which every plugin already reads fenced.

### API and screens

`GET /agent/notes`, `POST`, `PATCH /agent/notes/{id}`, `DELETE`, `POST …/confirm`, `GET /agent/nights`,
`POST /agent/nights` (study now), `POST /agent/nights/{id}/undo`, `GET|PUT /settings/agent-learning`. Reading
and correcting notes: operators; the settings: administrators. Each is in the catalogue of actions
(spec 114), so Epibot itself can be asked to show or to forget a note, with a card.

### Proposals

`internal/tidy`, after a general study: no new place in the contract, since nothing here needs the agent to
choose. `accept_rewrites` over up to 40 drafts, each rewritten by `ai.Assist.Rewrite` as the queue's button
does (a draft without its fix costs no call; three failures in a row, or the cap, end it), and
`POST /knowledge/{id}/archive` over the entries whose every subject is gone. Plans without an owner,
decided by any operator. `plan_messages` takes one row a plan and chat (migration 0061), so each linked
operator has their own copy, with their own ticks.

Joining entries that say the same is left out until a knowledge base is large enough to have them.

## Order

1. `internal/notebook`, with every rule as a test. No model, no clock.
2. `internal/study`: the material and the planted text; the clock with its late starts.
3. The contract, Epibot's third place, one night end to end with a scripted model; the notes in a
   conversation.
4. API, settings, screens, the guide.
5. Proposals, the message, Telegram for plans without an owner.
6. Twenty questions with and without the notebook (SC-002).

Each step passes the gate alone. Nothing is on until step 4 lets an administrator turn it on.

## After the first real night (#460)

Seventy-four notes on a homelab of 76 hosts: right, too many, too long, with keys and codes in them. So:

- `info` incidents are not read; one closed as `noted` is an event, with no duration.
- A **wave** is five or more hosts failing within five minutes of each other. Its incidents are marked
  `wide`, leave the repeats and the pairs, and the wave is listed once, for the installation.
- A pair carries the names of its two sides; how an incident closed is said in words.
- One group answers at most 12 operations. A text with a key of the material is asked for again, once, and
  then dropped alone.

## The twenty questions (SC-002)

`evals.json` here, over a demo of three months, graded by patterns in the answer:

    epiboteval -evals specs/115-epibot-learning-mode/evals.json -months 3 [-notes specs/115-epibot-learning-mode/evals-notes.json]

The first rounds found #463: the notebook had the answer and the conversation did not get it, since a note
came only with a host named exactly, and people say jellyfin and not media1. Now `notebook.Settled` puts
what bears on the question first and fills what is left.

With that, on 17 December 2026, one run a side with `qwen3.7-max`: **9 of 20 without the notebook, 14 of 20
with it**, 1.7 consultations an answer against 0.9, and no question that was right became wrong. What it
does not prove: the notes (`evals-notes.json`) are four that `qwen4-max` wrote in a real study of that demo,
put there by hand; the five questions gained are about them; and it is one run. `-learn` has the model study
first, and refuses a round whose study wrote nothing: `qwen3.7-max` writes no note.

## The four it missed both ways (#464)

Asked again on 17 December 2026 with `qwen4-max`, the model of the maintainer's installation, two runs each and
no notebook: 6 of 8, 25 consultations. The container killed for lack of memory was missed both times, and the
start order was answered from the list of hosts, without the runbook, which a search in Portuguese did not
find: the grading by patterns had let it pass. With a host's incidents bringing those of everything on it,
the times on `list_incidents` and a search that falls back to any of the words: **8 of 8, 16 consultations**,
and the start order comes from the runbook. Eight conversations on a demo are not the twenty questions: those
were not asked again.
