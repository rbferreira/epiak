---
status: accepted
date: 2026-12-16
decision-makers: the maintainer
---

# Let the agent study the installation at night into a notebook of its own, and only propose changes to the team's knowledge

## Context and Problem Statement

Every conversation with Epibot starts from nothing: it looks up the same hosts, relearns that the
backup runs at two and that a host is slow on Sundays. Meanwhile the knowledge base fills with
drafts nobody reads (275 in production), some about the same thing. The maintainer, on 2026-12-16:
"Quero que o Epibot tenha um 'Modo Aprender'. Estuda o ambiente, as notas, as revisões, os hosts,
incidentes, correlações... e vá aprendendo sozinho. Algo como uma skill que o oriente ele reescrever
e sanitizar a própria base de conhecimento", like Hermes Agent's memory or OpenClaw's dreaming,
simpler.

What may it learn, where does it keep it, and what may it change on its own?

## The threat

A memory is text that enters every later conversation. If a log line can become a memory, whoever
writes the log writes the agent's instructions, and they outlive the conversation: OWASP lists it as
ASI06, memory poisoning, and AgentPoison reports over 80% success with under 0.1% of the memory
poisoned. The quieter failure is a wrong fact that hardens because it is read back as true.

## Decision Drivers

* His choices: it writes alone only in its own notebook; the team's knowledge changes by approval,
  one card, in Epiak or in Telegram; it does not enter hosts to learn, in the first version.
* ADR-0015: what a model writes is never a fact until a person confirms it.
* ADR-0016: opt-in, one provider, a cap.
* It must be possible to see what it believes, why, and to take it back.

## Considered Options

* **A. A notebook of its own, written at night from Epiak's own facts; proposals for the team's
  knowledge.**
* **B. It edits the knowledge base itself, with an undo.** Less to approve; breaks ADR-0015, and a
  wrong note stands until someone notices.
* **C. It saves memories during conversations,** as Hermes does. Quick, and the easiest to poison:
  what it reads in a conversation is what hosts wrote.

## Decision Outcome

Chosen option: **A**.

### The notebook

Short notes, each about one thing (a host, a check, a label, the installation), each saying where it
came from: the incidents, checks or entries that show it. A note is **tentative** until its evidence
falls on three different days, which may be in the past, or a person confirms it; then it is
**settled**. Only settled notes enter a conversation; a tentative one is seen on its screen alone.

What a note says decides how it ends. What can be looked up (what runs where, what depends on what)
is checked again every Sunday and corrected. A pattern is archived when it was due twice and did not
come, and never before 60 days. A note a person confirmed is archived only when its subject is gone,
or by a person. An archived note is deleted 90 days later. There is a ceiling a subject and one in
all; full, it must join or archive before it adds.

It is kept apart from the knowledge base and never mixed with it on a screen: the team's entries are
what people know, the notebook is what Epibot thinks. When they disagree, the team's entry wins and
the note is dropped.

### What it studies

Epiak prepares the material; the agent does not explore. It holds what Epiak measured or a person
wrote: hosts and what depends on what, checks and their history, incidents with their times and who
took them, which incidents come together, what repeats and when, and the confirmed knowledge.
**Text that came from outside is left out before the model sees anything**: command output, log
lines, pages, the error text of a check, and what carries them: drafts, and causes a model wrote. A
name given by a host is data in a field, never a sentence.

A note states what happens. One that says to ignore, to silence or to do something is refused.

### What it answers

Operations, not prose: add, join, correct, archive, each with its sources. Epiak checks each one: the
source exists and was in the material, the size, the ceiling. A night that would archive more than a
quarter of the notebook is refused whole. The notebook before each night is kept, so a night can be
undone.

### The team's knowledge

There it only prepares, in a step of its own that reads the drafts and cannot write a note: drafts
rewritten, entries that say the same joined, entries that went stale archived. It becomes cards of
ADR-0023, one for each of the three, approved, unticked or declined in Epiak or in Telegram by a
linked account. A waiting card is never replaced.

### When

Every night at 03:00, the installation's time, what changed since the last one; on Sunday, all of
it. Epiak records each night. If it was off at the time, it studies as soon as it is back, up to
three hours late; later than that, the next night. A button studies now. A night has its own ceiling
of tokens, inside the month's.

### Who guides it

How to study is the plugin's, as its way of conversing is (ADR-0022): a third place beside the
conversation and the investigation. An administrator may add guidance in their own words ("ignore
the test machines"), kept in Epiak. Only that text, written by a person, is an instruction. Importing
a configuration never turns the learning mode on.

### What it never does

A note informs an answer. It grants nothing, approves nothing, silences nothing and runs nothing.

### Consequences

* Good, because answers start from what this installation is like, and say where that came from.
* Good, because a poisoned log cannot reach the notebook, by what is sent and not by judgement.
* Good, because the review queue empties with one sitting a week.
* Bad, because leaving out error texts loses real clues; a conversation can still read them.
* Bad, because what has happened once or twice is not known yet. A person can confirm a note at once.
* Bad, because it costs tokens while nobody is looking. Off by default, with its own ceiling.

### Confirmation

* A test that plants instructions in a check's error, a command's output and a host's name, and finds
  none of it in the material beyond the name's own field.
* Tests for the three days, both expiries, the ceilings, the refused night, undo, and the late start
  (2 h 59 min runs, 3 h 01 min waits).
* Questions about a demo installation answered with and without the notebook, graded.

## More Information

* Builds on ADR-0023 (plans), ADR-0015 and ADR-0016.
* Sources: OpenClaw, *Dreaming* (a taint gate before the model, three recalls, operations instead of
  prose, at most 25% lost); Hermes Agent, *Memory* and *Curator* (hard ceilings, archive and not
  delete); Grafana, *How Grafana Assistant learns your infrastructure* (weekly, linked to its
  source); Anthropic, *Dreams* (the input is never modified); OWASP, *ASI06*.
