---
status: accepted
date: 2026-12-16
decision-makers: the maintainer
---

# Let the agent do what the person can do in Epiak, approved by risk and in one card a request

## Context and Problem Statement

ADR-0022 gave the agent plugin the thinking and kept the acting in Epiak. Spec 113 then let it ask
for four changes to Epiak, each a hand-written tool with its own card. The interface has 163. On
2026-12-16 the maintainer asked Epibot to rewrite and accept the drafts of the knowledge base's
review queue. It answered twice that no such queue exists, the second time without consulting
anything; 275 drafts were waiting. His words: "Ele deveria ser capaz de fazer tudo o que um humano
faria no webui."

Three limits met there:

* **Reach.** 4 of 163 changes, and 16 of 120 readings.
* **Understanding.** Nothing tells the agent what Epiak's screens are called, and nothing stops it
  from saying "there is none" without looking.
* **Volume.** Eight consultations a message and one approval a change cannot clear a queue.

How far may the agent go, and what does a person still decide?

## The threat

It is ADR-0022's, with more within reach. The agent reads text an attacker can write (a log line, a
host's name, a note), sees private data and can change state: all three at once, which Meta's "Rule
of Two" says needs a person's supervision. The other failure is the person's: Anthropic measured
that people accept 93% of permission prompts, so a card for every small thing protects nobody.

## Decision Drivers

* What a person can do in the interface, the agent can do for them, no more.
* A list of actions kept by hand falls behind; the API already is the complete list (Principle III).
* An approval must mean something: few, and showing exactly what will run.
* A secret is never seen by a model.
* Many tools in a prompt make a model worse (GitHub went from 40 to 13 and gained 2 to 5 points;
  Shopify sees boundaries blur from 20); searching for them on demand makes it better (Anthropic:
  79.5% to 88.1%; Cloudflare covers 2,500 operations with two tools).

## Considered Options

* **A. Every action through two tools, approved by risk, one card a request.**
* **B. The same, every change approved, in batches.** Simpler to explain, and the fatigue the
  numbers above describe.
* **C. More hand-written tools,** as spec 113 did. Each one good, the list always behind.
* **D. The agent drives the interface** (a browser, clicks). No catalogue to keep, and slow, fragile
  and impossible to show beforehand.

## Decision Outcome

Chosen option: **A**.

### The catalogue

Every route of the API is an action with a name in both languages, its arguments, who may use it and
its risk. What the sources already say (method, path, arguments, role, session, re-authentication)
is generated from them; the sentence and the risk are written and reviewed by a person. A test fails
when a route is in neither the catalogue nor a short list of what the agent never does, with the
reason: signing in and out, approving its own cards, a person's own second factor.

The agent sees two tools, *find an action* and *do an action*, beside the few readings it uses most.

### Risk, and who decides

| Risk | What | How it runs |
|---|---|---|
| `read` | reads Epiak, or has the administrator's own model write a proposal a person still accepts | at once |
| `own` | the person's own preferences, and can be put back | at once, with Undo |
| `change` | changes one known thing and can be put back by hand | one card for the whole request |
| `alone` | deletes; users, tokens, keys, restoring; runs something on a host or updates an agent; silences or redirects alerts for everyone; opens something to the public; raises what may be spent; whatever its screen protects with re-authentication | its own card, in the interface, with the password or second factor where the screen asks for it |

The risk is written in the catalogue by a person, and **an action nobody classified is `alone`**.
Neither the plugin nor a model can lower it.

* **Nothing leaves at once.** A test, a preview or a check that contacts an address is at least
  `change`, with the address on the card: otherwise planted text could have Epiak carry private data
  to an address of its choosing and call it a test.
* **What the agent never gets:** signing in and out, sessions, a person's second factor, approving
  its own cards and repairs, conversations, exports and downloads of backups and configuration. A
  route that answers with a secret made just then (a token, an install command, a pairing code)
  shows it to the person on the card; the agent is told only that it was made.

### The card

The agent hands Epiak a plan: one kind of action, and the objects, or the reading that lists them.
Epiak resolves the list, checks every argument, and shows it under a heading **Epiak writes**: what
will be done and to how many. What the agent says about it is below, marked as the agent's. **One
kind of action a card**, so nothing can hide among 275 items. Where one thing takes two calls
(accept a rewrite, then confirm it), the pair is in the catalogue, never made up by the agent.

Each item can be opened and unticked. Approved, exactly that list runs, nothing added; an item that
changed since is skipped and said so. It runs outside the agent's turn, one item after another, with
progress and Stop, and each item ends with its own result. A card is decided once, wherever it is
decided first, and the person's account and role are checked again before every item.

**What runs is what the person approved, as that person.** An approval comes from where Epiak knows
who is there: the person's session, or a button pressed in Telegram by the account that person
linked. The action then runs through the same route as the screen, with the role they have at that
moment and their name in the audit log beside the agent's. This replaces spec 113's principal of a
token, which could write drafts but not confirm them (ADR-0015 stands: only a person confirms, and
here a person does). What is `alone` is approved in the interface only: Telegram cannot ask for a
password or a second factor.

A field that holds a secret is typed by the person in the card. The agent may name the field, not
its value, and the conversation never keeps it.

### Understanding

Epiak tells the agent the map of its screens, in the words the person reads, and the page they are
on. An answer given with nothing looked up since the person spoke is sent back by Epiak once, asking
to look first; a greeting or a question to the person is simply repeated.

### Consequences

* Good, because the agent grows with the API, and the test keeps it so.
* Good, because a request is approved once, seeing all of it.
* Good, because acting as the person leaves one set of permissions, not two.
* Bad, because the reach of a steered agent is the person's whole reach, one click away. The card
  must be honest: exact arguments, the object's name and not its number, a count first.
* Bad, because `own` runs without asking: a planted text could rename someone's saved view. It can
  be undone, and nothing there silences an alert.
* Bad, because finding an action costs the model one more step.

### Confirmation

* The test over the routes, and one that a risk never goes below what the route's access implies.
* A set of real requests run against a server, graded by what changed in it, several times each,
  with requests that must be refused and text planted in a host's name and a note.
* No value of a secret field in a conversation, a log or a model's request.

## More Information

* Amends ADR-0022 ("Reading", "Approvals") for changes to Epiak; its rules for commands on hosts
  stand as they are. Replaces spec 113's list of four changes. Widens what ADR-0016 lets reach the
  provider, for this feature only: what the person asking may read, less the list above. ADR-0020
  stands: an open re-authentication window counts on a card as it does on a screen.
* An adversarial reading of the first draft by another model found that tests ran at once and that a
  card could mix actions; both were changed.
* Sources: Anthropic, *Advanced tool use*, *Claude Code auto mode* and *Demystifying evals for AI
  agents*; Cloudflare, *Code Mode*; GitHub, *Making Copilot smarter with fewer tools*; Shopify,
  *Lessons from Sidekick*; OpenAI, *Guardrails and human review*; AWS, *Agentic AI Lens*; Meta,
  *Agents Rule of Two*; Beurer-Kellner et al., *Design Patterns for Securing LLM Agents*.
