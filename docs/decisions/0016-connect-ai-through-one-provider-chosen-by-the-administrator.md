---
status: accepted
date: 2026-10-25
decision-makers: maintainer
---

# Connect AI through one provider chosen by the administrator, opt-in per feature, sending only the context bundle

## Context and Problem Statement

ADR-0015 gave Epiak a knowledge base and one context bundle, `epiak.context/v1`, that every AI feature
reads. The advanced mode in the backlog then asks for features that call a model: the probable
cause of an incident, its summary when it closes, rewriting a knowledge draft, the "Enhanced" text
of the health report, and the native MCP server that lets assistants read Epiak. Before any of them
is specified, four things must be settled once:

1. Which models Epiak can talk to, and how it is configured.
2. When Epiak calls a model, and what happens when the call fails.
3. What may leave the server for the provider.
4. How the cost is seen and kept in hand.

The constitution bounds the answer: one binary and no mandatory external service (Principle II);
simple outside, deep inside (Principle V); secrets never leave, and anything a model does is opt-in
(Principle VI). The maintainer runs a self-hosted OpenAI-compatible gateway, and wants local models
(Ollama) to be first-class; Epiak is for a homelab up to a mid-size company, so the setup must fit in
one screen.

## Decision Drivers

* Epiak works fully with AI switched off. A model makes it better; it is never required.
* Nothing leaves the server before an administrator chooses a provider, and the screen says exactly
  what would be sent.
* A model proposes; a person confirms. What a model writes is a draft (ADR-0015).
* One way to configure it, small enough for a homelab, and a local model as good a citizen as a
  hosted one.
* The cost is visible and proportional to what it buys.

## Considered Options

* **A. One provider, one key, a model per feature, each feature switched on by itself** (chosen).
* **B. One switch for everything.** Turning the provider on turns every feature on.
* **C. A list of providers with fallback.** An ordered list, a provider skipped after repeated
  failures (as itops-agent-platform does).

## Decision Outcome

Chosen option: **A**, because it keeps the setup to one screen while letting the administrator decide
feature by feature what is worth a model call, and use a cheap model where it is enough.

### The provider

- **One provider per Epiak**, configured by an administrator in Settings › AI (and through the API
  and the configuration file, never only in a file). Two kinds:
  - **Ollama**, for local models: a base URL (default `http://localhost:11434/v1`), no key.
  - **OpenAI-compatible**: a base URL, an API key, a default model. This covers hosted APIs and
    other local servers (a self-hosted OpenAI-compatible gateway, vLLM, LM Studio, llama.cpp's server).
- Both are spoken to through the **same client**: the OpenAI chat-completions protocol, which Ollama
  also serves under `/v1`. One code path, no SDK; `net/http` and `encoding/json` only (ADR-0002).
- **One key**, sealed at rest like every other secret (ADR-0007), never returned by the API, never in
  logs, exports or the context bundle.
- A **"Test"** button sends a fixed, harmless prompt and shows the model's name, the answer time and
  the tokens used.
- No fallback list (option C). One provider is enough for this audience; it is in the backlog if it
  is missed.

### The features

- **Each feature has its own switch and its own model**, defaulting to the provider's default model:
  probable cause, incident summary, draft rewriting, the health report's "Enhanced" text. The MCP
  server is switched separately, since it does not call a model; it is read by one.
- Before a feature is switched on, its screen shows **exactly what would be sent**, as the context
  bundle of a real recent incident, so the administrator sees the data before agreeing to it.

### When Epiak calls a model

- **On its own, for the incidents that matter**: the probable cause when an incident opens, the
  summary when it closes. "Matter" is the drafter's filter of ADR-0015: micro-outages, maintenance,
  merged, removed and short unattended incidents never cost a call. The result is ready on the page
  and the probable cause can join the Telegram message.
- **On demand** for everything else: rewriting a draft, asking about an incident, and the
  **"Enhanced"** button of the health report, which sends the report's numbers to the model and shows
  its text beside them. The report's numbers never need a model.
- **When the provider fails** (down, wrong key, out of quota, timeout after 60 s, one retry): the
  incident goes on without the AI part; Settings › AI shows the failure and since when; Epiak tries
  again at the next event. A failure never delays or blocks a notification.

### What leaves the server

- **Only the context bundle** of ADR-0015, which carries no secret by construction (an allow-list).
- One option per feature, **"Include raw metrics"**, off by default, adds the host's main series
  around the incident (CPU, memory, swap, load, disk, network; one row per minute, from an hour
  before the opening to the recovery, or to now while it is open, at most 6 hours). Nothing after
  the recovery: whether it held is the incident engine's job (a new failure reopens or opens one). The option says it raises
  the cost: measured on 2026-10-25 with `qwen3-max` on three real incidents, it multiplied the
  input tokens by 1.9 to 3.8, and found a cause the bundle alone could not (disk at 99% the minute
  memory fell to 1%).

### Cost

- Settings › AI shows the **calls and tokens used per feature this month**, from the `usage` each
  answer carries. No spending cap in this decision (backlog: *AI spending cap*).

### What is kept

- Every call is recorded: feature, model, who or what triggered it, tokens in and out, time taken,
  and whether it failed. Not the prompt or the answer text: those are the bundle (rebuilt on demand)
  and the result, which lives where the feature puts it (a draft, an incident field).
- A probable cause can be rated 👍 / 👎 by the person who handled the incident; Insights shows the
  hit rate.
- A model answers in the language of the incident's reader, as the drafts are written (ADR-0015).

### Non-goals

- No embeddings or vector search (ADR-0015 left them for later, opt-in).
- No model acting on hosts: actions stay with people (ADR-0008); a model may propose one, as text.
- No streaming answers, no chat screen, no fine-tuning, no training on the team's data.
- No spending cap and no provider fallback (both in the backlog).

### Consequences

* Good, because a homelab sets it up in one screen and pays only for what it switched on.
* Good, because local models are first-class: Ollama needs no key and no internet.
* Good, because every feature reads the same bundle, so improving the bundle improves them all.
* Bad, because one provider is a single point of failure for the AI parts; mitigated by Epiak never
  depending on them.
* Bad, because the OpenAI protocol is the only one spoken; a provider without it needs a proxy.
* Follow-ups: the AI spec (provider screen, probable cause, summary, draft rewriting, "Enhanced",
  MCP server); the backlog items *AI spending cap* and *Provider fallback*.

### Confirmation

- The AI spec's tests cover: no call before a provider is set; a feature switched off makes no call;
  the key is never returned or logged; a failed call leaves the incident and its notification as they
  were; "Include raw metrics" off sends the bundle only.
- A lab run with Ollama and with the AI gateway (`qwen3-max`) on real incidents, recorded in the spec's PR.

## Pros and Cons of the Options

### A. One provider, a model per feature, a switch per feature

* Good, because the cost and the data sent are decided feature by feature.
* Good, because a small model can do the frequent, cheap work and a large one the rare, hard work.
* Neutral, because it is one more choice per feature, defaulted.

### B. One switch for everything

* Good, because it is the simplest screen.
* Bad, because switching on the provider would start calls the administrator never looked at.

### C. A list of providers with fallback

* Good, because a provider outage does not stop the AI parts.
* Bad, because it is a second screen of configuration for a problem a homelab rarely has, and
  Epiak works without AI anyway.

## More Information

- Decided with the maintainer on 2026-10-24 and 25, one question at a time: one provider and one key
  with a model per feature; automatic calls for the incidents that matter; a failure leaves the
  incident as it is; only the bundle leaves, with "Include raw metrics" and its cost warning; no
  spending cap for now. Decided under the maintainer's delegation ("vamos fechar a parte de
  IA"), to be reviewed: the one client for both kinds, the 60 s timeout and one retry, what is
  recorded per call, the reader's language, the raw metrics window. Reviewed by the maintainer the same
  day: all kept, except the raw metrics window, which now ends at the recovery instead of 15 minutes
  after it.
- The measurement of raw metrics: `qwen3-max` through the AI gateway, incidents #43, #80 and #12 of the
  lab, two runs each, 2026-10-25.
