# Feature Specification: Epibot

**Feature Branch**: `epibot`

**Created**: 2026-12-03

**Status**: Draft

**Input**: Issue #349 and ADR-0022, which holds the maintainer's words and the decision: an agent
arrives as a plugin; the plugin thinks, Epiak acts. "Instalar o plugin do Epibot Agent dá o agente
e o chatbot. Nativamente apenas o causa provável existe." First version reads and acts
(investigates a host, proposes a repair). Conversations are kept 30 days and each person sees
their own. The name Epibot shows only in the conversation.

**Builds on**: spec 104 (AI on the host over SSH: `internal/hostcmd`, `internal/hostaccess`,
`internal/investigate`), spec 010 and ADR-0016 (the model, the monthly cap, the features), spec
016 (the read tools of the MCP server), ADR-0017 and `docs/plugins/guide.md` (plugins),
`docs/design/DESIGN.md` and `docs/design/MESSAGES.md`. The drawing of the screen the maintainer
saw: the lab's `visual/glass-e-epibot.html`, section 2.

## The contract between Epiak and an agent plugin (`epiak.agent/v1`)

A plugin whose `describe` says `"provides": "agent"` also gives `"agent": {"name": "Epibot",
"suggestions": {"en": [...], "pt-BR": [...]}}` (at most 4 suggestions of at most 80 characters)
and exports one more function, `agent_turn`, with the same calling convention as `discover` (a
JSON document in, a JSON document out). It imports nothing new. At most one agent plugin is on at
a time; turning a second one on is refused with a sentence that says which one is on.

**In** (one JSON object):

- `v`: 1.
- `place`: `"chat"` (a conversation) or `"investigation"` (a session on an incident's page, spec
  104).
- `lang`: the person's language (`en`, `pt-BR`).
- `person`: `{"name": "...", "role": "observer" | "operator" | "admin"}`.
- `allowed`: `{"tools": [{"name": "...", "what": "...", "args": {JSON schema}}], "hosts":
  [{"name": "web1", "mode": "diagnose" | "repair_ask" | "repair_auto"}], "steps_left": 9}`: only
  what this person may use here, now. A plugin that asks for anything else is refused.
- `subject`: `{"incident": 15, "host": "git1"}`, each optional: what the conversation was opened
  about.
- `context`: text Epiak already holds about the subject (the incident's facts, as the probable
  cause receives them), fenced as data.
- `history`: the turns so far, oldest first, each `{"role": "person" | "agent", "text": "..."}`,
  `{"role": "tool", "name": "...", "args": {...}, "result": "..."}`, `{"role": "command", "host":
  "...", "command": "...", "ran": true, "exit": 0, "output": "...", "refused": ""}` or `{"role":
  "proposal", "id": 3, "state": "waiting" | "approved" | "rejected" | "ran" | "failed"}`. Results
  and outputs are fenced as data from outside and cut to Epiak's limits.
- `model`: absent on the first call of a step; afterwards `{"text": "...", "error": "", "attempt":
  1}`: what the model answered to the plugin's request (or why it could not). `attempt` is 1 for
  the answer to the step's first `ask_model` and 2 for the answer to its second, which is the
  last.

**Out** (exactly one of):

- `{"ask_model": {"system": "...", "user": "...", "schema": {...}}}`: Epiak calls the
  administrator's model with it (recorded, counted, capped: ADR-0016) and calls `agent_turn` again
  with `model` set. At most 2 model calls in a row (the second is the retry of an answer the plugin could not use); an action in between starts the count again.
- `{"say": {"text": "...", "conclusion": "...", "check_first": "...", "facts": [{"ref": "...",
  "text": "..."}]}}`: an answer for the person. `text` alone is a plain reply; with `conclusion`
  it is drawn as the screen does (conclusion first, then what to check first, then the facts).
  A fact's `ref` must be a reference Epiak gave in a tool's result (an incident, a check, a host,
  a knowledge entry, a chart); a fact with an unknown `ref` is dropped and counted, as spec 090
  does for the probable cause.
- `{"consult": {"tool": "...", "args": {...}}}`: one read tool.
- `{"run": {"host": "...", "command": "...", "reason": "..."}}`: one command on one host.
- `{"propose": {"host": "...", "problem": "...", "evidence": [step numbers], "commands":
  [{"command": "...", "what": "..."}], "expect": "...", "risk": "..."}}`: a repair.
- `{"end": {"reason": "..."}}`.

Anything else, or a document over 256 KiB, or a turn over 2 seconds or the plugin's memory limit, ends the step with
a plain sentence to the person ("the agent's plugin gave an answer Epiak could not read") and is
recorded.

## What Epiak does with each answer

- **consult**: runs the read tool as the person who is asking, with that person's role (the same
  functions the MCP server uses; no new data is exposed). A tool the person may not use is
  refused. The result goes back in `history`.
- **run**: only for an operator or an administrator, only on a host with an access (spec 104),
  through the same path as an investigation: classified by `internal/hostcmd`; what is not
  reading is refused in the conversation's own steps (a change only happens through a proposal).
  The command, its class, its exit code and its output (cut, with what looks like a secret
  removed) are recorded and shown folded in the conversation.
- **propose**: becomes a repair proposal of spec 104, classified whole (a download and its
  execution split in two commands are refused). **From a conversation it always waits**: the
  person sees the plan, each command with its class in plain words, what should be true after
  and the risk, with Approve and Reject, whatever the access's mode. From an investigation on an
  incident's page the access's mode decides, as spec 104 says.
- **say**, **end**: the step ends.
- **Bounds**: a step (from the person's message to the agent's answer) is at most 12 actions of the plugin (a question to the model is not one),
  8 tool consultations, 6 commands and 3 minutes; the monthly cap of ADR-0016 applies;
  the feature "agent" in Settings › AI must be on. When a bound ends a step the person is told
  which, in a plain sentence.

## User Scenarios & Testing

### User Story 1 - Ask and get an answer with its sources (P1)

1. **Given** the agent plugin on, **Then** the side bar has a place named as the plugin names its
   agent ("Epibot"). Without an agent plugin there is no such place, no route, nothing.
2. **Given** the place, **Then** a person writes a question ("Check the git1 alert", "What
   happened to proxy1 this week?") and sees, while the agent works, a line that says what it is
   doing ("Consulting the incidents of git1…"), then the answer as the screen draws it: the
   conclusion first, what to check first, the facts each as a link to the thing, and behind a
   folded line what it consulted and ran.
3. **Given** an empty conversation, **Then** the plugin's suggestions are offered as buttons.
4. **Given** an incident's page or a host's page and the plugin on, **Then** a button "Ask
   Epibot" opens a new conversation about it (`subject` set), with the question field focused.
5. **Given** an observer, **Then** the agent consults only what an observer can read and runs no
   command.

### User Story 2 - Look into a host from the conversation (P1)

1. **Given** an operator or administrator and a host with an access, **Then** the agent may run
   reading commands there, each shown folded with why it ran, its result and its class, and
   refused ones with the reason in plain words.
2. **Given** a host with no access, **Then** the agent says it cannot look there and where an
   administrator sets an access up.
3. **Given** a proposal, **Then** it waits in the conversation with Approve and Reject; approved,
   it runs as spec 104 runs a repair, and the conversation shows each command's outcome and
   whether the incident's check recovered; rejected, the agent is told and goes on.

### User Story 3 - The investigation on the incident's page thinks through the plugin (P1)

1. **Given** the plugin on, **Then** the investigation of spec 104 (the button on the incident's
   page, the automatic one) asks the plugin for each move (`place: "investigation"`), and the
   instructions to the model live in the plugin, not in Epiak.
2. **Given** no agent plugin, **Then** there is no investigation, no "Access to hosts" screen and
   no route for them: Epiak has the probable cause only.

### User Story 4 - Conversations are kept and private (P1)

1. A person's conversations are listed (today, this week, older), each titled by its first
   question, and can be reopened and deleted by that person.
2. A conversation is deleted 30 days after its last message.
3. Nobody reads another person's conversation, an administrator included; the audit log says
   that a conversation happened and what it ran or proposed, not its text.

### User Story 5 - The Epibot Agent plugin (P1)

1. `plugins/epibot`, built like the other official plugins, with `provides: "agent"` and the name
   "Epibot". Its `agent_turn` holds the instructions for both places (the investigation's are
   today's `internal/ai/host.go` instructions, moved), asks the model for one JSON object per
   step, and turns the model's answer into one of the answers above; a malformed answer is asked
   again once with what was wrong, then ends the step.
2. In conversation it answers in the person's language, cites only what a tool returned, says it
   does not know when no tool gave it, and never invents a reference.
3. It is installed and turned on from the Plugins screen like any plugin, and removed there.

## Requirements

- **FR-001** `internal/plugin`: the kind `agent` (describe's `provides` and `agent` block,
  validation, the export, its limits), `pluginkit` support (`Agent` in `pluginkit.Plugin`, the
  types of the contract, a harness to test a turn), the schema in `docs/plugins/` and a chapter
  in the plugin guide.
- **FR-002** `internal/chat`: conversations and their steps in SQLite (the next free migration),
  owned by a user, pruned at 30 days; the loop that runs a step (the bounds above), calling the
  plugin, the model (`ai.Runner`, feature `agent`), the read tools and `internal/investigate`.
- **FR-003** API: whether an agent is on and its name and suggestions; list, create, read, add a
  message to, and delete one's conversations; approve and reject a proposal of a conversation. A
  step runs in the background; the screen reads the conversation while it works. Every write has
  a screen and an audit entry.
- **FR-004** `internal/investigate`: a `Thinker` that asks the plugin, used whenever an agent
  plugin is on; the model-only thinker stays for tests. The host AI's routes and screens answer
  only while an agent plugin is on.
- **FR-005** The screens (the conversation, its list, a proposal in a conversation, the buttons
  on the incident's and host's pages, the place in the bars) follow `docs/design/DESIGN.md` as it
  is on this branch and the drawing; every sentence in English and Brazilian Portuguese.
- **FR-006** What the agent may send to the model is shown before it is turned on ("What would be
  sent", as the other AI features), and says that the output of reading commands goes to the
  provider.
- **FR-007** Text from outside (a tool's result, a command's output, a host's name, a log line)
  is fenced as data in everything given to the plugin and to the model, and never changes what
  is allowed: the allowed tools, hosts and classes are computed by Epiak from the person and the
  access, never from the conversation.

## Success criteria

- **SC-001** Go tests: the contract (each answer, each refusal, the limits); a test plugin that
  asks for a forbidden command, a host without access, a tool the person may not use, a fact with
  an invented reference, a repair without approval: each refused and recorded; conversations are
  private and pruned; without the plugin the routes do not exist.
- **SC-002** `plugins/epibot` unit tests with canned model answers for both places, in both
  languages, including malformed answers and a planted instruction in a tool's result.
- **SC-003** Browser tests with a fake model: ask and see the answer with links; a command shown
  folded; a proposal approved in the conversation; another person does not see the conversation;
  with the plugin off the place is gone.
- **SC-004** The end-to-end run of spec 104 on a real machine with the real model passes with the
  plugin thinking, and one real conversation asks about an incident and gets a cited answer.
