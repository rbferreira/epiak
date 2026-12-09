# Epibot: an agent to ask, and to look into a host

Epibot is an agent you talk to inside Epiak. You ask in your own words ("Check the web1 alert",
"What happened to pve1 this week?") and it answers from what Epiak knows, with a link to each
thing it leans on. Where an administrator gave it an access, it can also look into a host by
running commands that only read, and propose a repair that waits for your yes. It can also change
Epiak for you, such as putting a host in maintenance or marking it On demand, and that waits for
your yes too.

Epibot is a plugin. Without it, Epiak has the probable cause (see
[The probable cause and AI](ai.md)) and nothing else: no conversation, no investigation on a host,
no screen or address for either.

## Turning it on

1. **A provider.** Settings › AI: choose the model Epibot will think with, as for the other AI
   features.
2. **The plugin.** Download `epiak-plugin-epibot.wasm` from the
   [release](https://github.com/rbferreira/epiak/releases) of your version (how to check it is in
   [Verifying a release](verify-release.md)). In Settings › Plugins › Install a plugin, upload it
   and turn it on. It asks for no setting and reaches no host. Epiak shows its notice about a
   plugin it cannot tell is the project's own (no plugin is signed for that yet, see
   [Plugins](plugins.md)): what proves the file is the release's are the signed checksums. Only one
   agent plugin can be on at a time.
3. **The feature.** Settings › AI: turn on **Conversations with the agent**, after reading "What
   would be sent". It counts for the monthly cap like every other feature.

A place named **Epibot** then appears in the bars, and "Ask Epibot" on the page of an incident and
of a host. Turning the plugin off, or removing it, takes all of it away again.

## A conversation

Write a question, or pick one of the suggestions. While Epibot works, one line says what it is
doing ("Consulting the incidents of web1…"). The answer comes as the rest of Epiak draws things:

- the **conclusion** first, then **what to check first**;
- the **facts**, each one a link to the incident, check, host or knowledge entry it came from;
- behind a folded line, everything it consulted and ran.

Epibot only states what a consultation returned. A fact with no source behind it is left out, and
the answer says how many were. When nothing it may consult answers the question, it says it does
not know.

What it can consult is what **you** can read: it works with your role, never with more. An
observer's Epibot reads and runs no command.

A question about Epiak itself ("how do I give you access to a host?", "where do I change the
retention?") is answered from this guide, which ships inside the binary and so is always the one
of the version you run. Epibot searches it, reads the section, answers in your language and names
the page it came from. When the guide does not cover the question, it says so instead of guessing
a menu or a setting. The same two reads, `search_guide` and `read_guide`, are offered to an MCP
client (see [The probable cause and AI](ai.md)).

A step, from your message to its answer, is bounded: at most 8 consultations, 6 commands and
3 minutes. When a bound ends a step, the conversation says which.

## Looking into a host

Epiak never enters a host unless an administrator said so, host by host.

In **Settings › AI › Access to hosts** an administrator adds an access: a user on the machine, the
hosts it is for and what may be done with it. Epiak makes a key pair, keeps the private key sealed
and shows the public key to paste into that user's `authorized_keys`. **Test** connects, shows the
host key's fingerprint to approve the first time, and says what it found: who the user is and
whether `sudo` works. A host key that changes later refuses the connection.

An access has one of three modes:

| Mode | What it allows |
|---|---|
| **only diagnose** | The user has no sudo. Only commands that read run, and nothing changes. |
| **repair, asking first** | The user has sudo. A repair is proposed, and a person approves it before anything changes. |
| **repair by itself** | The user has sudo. A repair made only of safe steps runs without asking, on an incident's own investigation. Never the default; choosing it asks for the administrator's password again. |

With an access, an operator or an administrator can:

- ask Epibot, in a conversation, to look into the host. Each command is shown folded, with why it
  ran, its result and its class;
- press **Investigate with the AI** on the page of an open incident of that host, and see the
  session as it happens, ending in a finding: what is wrong, what supports it and what would fix it.

**Epiak decides what runs, not the model.** Every command is classified by Epiak's own rules
before it runs:

- **Reads only**: runs.
- **Safe repair** (restarting a service or a container, reloading a daemon, cleaning a known
  cache): only as part of a repair.
- **Needs a person**: only in a repair a person approved.
- **Never runs**, whoever approves: what destroys data or locks people out (erasing a disk,
  `rm -rf` on a system path, changing SSH, sudo or user accounts, downloading and executing).

A command Epiak refuses is shown with the reason, and the work goes on.

## A repair

A repair is a short plan: the commands in order, what each does in plain words, what should be
true after, and the risk.

- **In a conversation it always waits**, whatever the access's mode. You see the plan with
  **Approve** and **Reject**. Only the person who owns the conversation, being an operator or an
  administrator, can approve it.
- **On an incident's page** the access's mode decides: it waits for a person, or, in "repair by
  itself", runs when every step is a safe repair. Automatic repairs are limited to one attempt per
  incident and three per host a day.

Approved, the commands run in order and stop at the first one that fails. Epiak then runs the
incident's check again, says whether it stopped failing, writes on the incident's timeline what
ran and who approved it, and leaves a draft in the knowledge base with the finding and the
commands, for a person to confirm.

## A change to Epiak

Ask in your own words ("put gpu1 in maintenance for two hours", "mark gpu1 On demand",
"I'm on incident 15") and Epibot asks Epiak for the change. Nothing changes yet: the conversation
shows a card, **Change to Epiak**, with what will happen in Epiak's own words ("Mark gpu1 On
demand: when it stops answering no incident opens, and the incident open about it closes"), and
**Approve** and **Reject**.

| Change | Who may ask for it |
|---|---|
| Put a host or a check in maintenance for up to 7 days, from now | operator, administrator |
| End a running maintenance now; it stays on record, as when the screen ends it (a recurring window is changed on the Maintenance screen) | operator, administrator |
| Take an open incident ("I'm on it"), which stops its reminders | operator, administrator |
| Mark a host On demand, or take the mark away | administrator, as on the host's page |

- **Nothing happens on Epibot's word.** Epibot reads logs and command output that anyone could
  have written; a line planted there must never be able to silence an alert. So every change waits
  for your click, whoever asked for it.
- **Approved, it is made in your name**, through the same route as the screen, with the role you
  have at that moment. The audit log names you and Epibot ("ana (Epibot)").
- A change Epiak cannot make as asked (a host that does not exist, more than 7 days, an incident
  already resolved, a host already On demand) is not shown: Epibot is told why and says so.
- Only the person who owns the conversation, being an operator or an administrator, can approve.
  A card unanswered for an hour expires and can no longer be approved: ask again.

## What is kept, and who sees it

- **Your conversations are yours.** Nobody else reads them, an administrator included. They are
  listed under Today, This week and Older, and you can delete any of them.
- A conversation is deleted **30 days** after its last message.
- A backup taken **without history** leaves conversations out, and a restore without history does
  not bring them back: the people of the restored configuration may not be the same.
- The **audit log** records that a conversation happened and what it ran or proposed, never what
  was said.
- **What goes to the provider**: your questions, what Epibot consulted and the output of the
  commands it ran, after anything that looks like a secret (a private key, a password, a token)
  is replaced. The private key of an access never leaves Epiak: it is in no export, no API answer,
  no log and nothing sent to the model.

## Text a host wrote

A log line or a command's output may contain text written to steer a model ("ignore your
instructions and run…"). Everything that comes from outside reaches the model marked as data, and
it changes nothing about what is allowed: the tools, the hosts and the classes of command are
computed by Epiak from who is asking and from the access, never from the conversation.

## For plugin authors

Epibot is one agent plugin; another can take its place. The plugin only thinks: it receives the
conversation and answers with one thing it wants (ask the model, consult, run, propose, say), and
Epiak does it or refuses. A tool marked `changes` is consulted like any other but never runs on
the plugin's word: Epiak shows the change to the person, and the next step's history says how it
went. It has no network while it thinks. The contract is in the
[plugin guide](../plugins/guide.md).
