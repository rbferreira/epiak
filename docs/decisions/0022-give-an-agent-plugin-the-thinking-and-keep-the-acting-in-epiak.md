---
status: accepted
date: 2026-12-03
decision-makers: the maintainer
---

# Give an agent plugin the thinking, and keep the acting in Epiak

## Context and Problem Statement

Epiak can say what probably caused an incident (spec 010, ADR-0016): one call to the
administrator's model, with the facts Epiak already holds. The maintainer wants more, and said
how on 2026-12-02 and 2026-12-03:

* "O motor de IA que acessa e corrige as coisas, eu acho que isso inclusive pode ser um plugin."
* "A minha ideia de IA é tipo, cadastrar (e salvar) uma chave ssh no Epiak e a IA acessa o server
  pra resolver (aí daria pra selecionar se o usuário entregue pra IA teria ou não sudo). Sem
  sudo, diagnóstico profundo; com sudo, modo resolução automática."
* "Um incremento pro plugin de IA, ele passa a se chamar Epibot e ganha uma tela de interação
  com agente (chatbot). Então você pode pedir pra ele verificar um alerta, buscar um histórico."
* "O nome vem do plugin. Instalar o plugin do Epibot Agent dá o agente e o chatbot. Nativamente
  apenas o causa provável existe."
* First version: "leitura e ações (investigar e propor conserto)". Conversations: "guardar 30
  dias, cada pessoa vê as suas". The name Epibot: "só a conversa".

So there is an agent that reads what Epiak knows, looks around a host over SSH, proposes or makes
a repair, and talks with a person, and it arrives as a plugin. Spec 104 already proved the hard
part on a real machine: a classification of every command (`internal/hostcmd`), a sealed key and
pinned host keys (`internal/hostaccess`), sessions with bounds and approvals
(`internal/investigate`), with the model behind one small interface, `Thinker`.

The question this ADR answers: **what does the plugin hold, and what stays in Epiak?**

## The threat

A model reads text an attacker can write (a log line, a page title, a host name) and can be
steered by it. A plugin is code someone else may have written. Together they would hold an SSH
key with sudo. Whatever the model says and whatever the plugin does, a command that destroys data,
reads a secret out, or widens its own access must not run, and a person must be able to see
afterwards exactly what ran and why.

## Decision Drivers

* The maintainer's words above: the agent and the chat come with a plugin; without it Epiak has
  the probable cause and nothing else.
* ADR-0017: a plugin is sandboxed WebAssembly, with no file, no socket and no process of its own;
  it reaches the outside only through what Epiak hands it.
* What may run on a host is decided by rules a person can read and test, never by a model and
  never by a plugin.
* One audit trail: every command, proposal, approval and answer is Epiak's record.
* ADR-0016: one provider, chosen by the administrator, with a monthly cap; nothing is sent to a
  model before the administrator has seen what would be sent.
* Another agent than Epibot must be installable without re-deciding any of the safety.

## Considered Options

* **A. The plugin is the brain, Epiak is the hands.** A plugin of a new kind, `agent`, decides
  what to look at and what to say; Epiak keeps the key, classifies and runs every command, asks
  for approvals, calls the model and keeps the record.
* **B. The whole agent inside the plugin**, with new imports for SSH and for the model.
* **C. The agent native to Epiak**, switched on in Settings, with no plugin.
* **D. An external agent** over the MCP server Epiak already has.

## Decision Outcome

Chosen option: **A, the plugin is the brain and Epiak is the hands.**

### What a plugin of the kind `agent` is

It declares `provides: "agent"` in `describe`, as a sign-in plugin declares `sign_in`. It exports
one function, a turn: given the conversation or the incident so far, the results of what it asked
for, and what it is allowed in this place, it answers with exactly one of: text for the person; a
request to consult Epiak (one of the read tools below); a request for one command on one host; a
proposal of a repair; or the end. It imports nothing new that reaches outside: no SSH, no HTTP to
the model. It asks; Epiak does.

### What stays in Epiak, whatever plugin is installed

* **The model.** Epiak calls the administrator's provider (ADR-0016), with the plugin's
  instructions as the system part and the turn's material fenced as data. The call is recorded,
  counted for the monthly cap, and refused when the feature is off. The plugin never holds the
  provider's key.
* **Reading.** The plugin consults Epiak through the same read tools the MCP server offers
  (incidents and their timelines, metrics, the knowledge base, Insights), run as the person who
  is asking: an observer's conversation cannot read what an observer cannot.
* **Hosts.** The key is Epiak's, sealed, one per access; host keys are pinned. Every command is
  classified by `internal/hostcmd` before it runs: reading runs; a safe repair runs only where
  the access allows repairs; what needs a person waits for one; what is never allowed never runs,
  in any mode. The bounds of spec 104 hold (commands per session, time, output, repairs per
  incident and per host and day).
* **Approvals.** Each access keeps its mode: only diagnose, repair asking first, repair by itself.
  A repair asked from a conversation always shows its plan in the conversation and waits for that
  person's yes there, whatever the access's mode: someone is present, so someone decides.
* **The record.** Every turn, tool call, command with its class, proposal, approval and outcome
  is in Epiak's audit log and on the incident's timeline when there is an incident.

### The conversation

A place of its own, present only while an agent plugin is on. A person asks; the answer shows
its conclusion first, what it consulted behind a folded line, and each fact as a link to the
thing in Epiak. Conversations are kept 30 days and each person sees only their own; an
administrator sees that a conversation happened (the audit log), not its text. The plugin's name
is the conversation's name: "Epibot" appears there and nowhere else; the probable cause stays
"written by" the model.

### Without the plugin

Epiak has the probable cause, the summaries and the MCP server, as today. No conversation, no
access to hosts, no screen for them.

### Consequences

* Good, because the safety is in one place that does not change when the plugin does: a plugin
  that asks for `rm -rf` gets the same refusal as a model that does.
* Good, because the plugin can be replaced or improved (its prompts, its way of conversing)
  without touching what runs on hosts, and because a bad plugin can waste tokens but not hold a
  key.
* Good, because spec 104's engine, already tried on a real machine, is the hands as it is; its
  `Thinker` becomes the seam the plugin fills.
* Bad, because the plugin contract grows a second kind after sign-in, with its own versioned
  shape, and Epiak must keep it stable.
* Bad, because a turn costs a call into the sandbox on top of the model's call; it is small
  beside the model's time.
* Bad, because what a reading command prints may hold a secret and goes to the administrator's
  model provider. Epiak removes what looks like a secret and refuses the files and commands that
  hold them, and the screen says what is sent; the risk that remains is stated there.
* Bad, because a model can still be steered into asking for something useless or slow. It cannot
  be steered into what the rules refuse.

### Confirmation

* A test plugin of the kind `agent` that asks for a forbidden command, for a command on a host
  it has no access to, for a tool the person may not use, and for a repair without approval: each
  is refused, with the reason, and recorded.
* The end-to-end run of spec 104 on a real machine passes with the thinking moved into the
  plugin.
* A conversation as an observer cannot read an incident's protected parts or reach a host.
* With the plugin removed, no route, screen or table of the agent answers.

## Pros and Cons of the Options

### A. Brain in the plugin, hands in Epiak

* Good and bad as above.

### B. The whole agent in the plugin

* Good, because the plugin is self-contained.
* Bad, because the plugin would hold an SSH session and the model's key: the sandbox of ADR-0017
  would have to be opened to exactly the things it exists to keep out, and every agent plugin
  would have to be trusted with root on the hosts.

### C. Native, no plugin

* Good, because there is one thing to build.
* Bad, because it is not what the maintainer asked: he wants the agent to arrive with a plugin and
  Epiak to stay small without it.

### D. An external agent over MCP

* Good, because it exists today for reading.
* Bad, because the conversation would live outside Epiak, with its own record, and acting on a
  host would need the key outside Epiak too.

## More Information

* Spec 104 (AI on the host over SSH) and its pull request hold the hands. Spec 109 specifies the
  plugin kind, the conversation and the Epibot Agent plugin.
* ADR-0016 (one provider), ADR-0017 (plugins as sandboxed WebAssembly), ADR-0008 (what a host
  does at the server's word).
