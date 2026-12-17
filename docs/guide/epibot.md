# Epibot: an agent to ask, and to look into a host

Epibot is an agent you talk to inside Epiak. You ask in your own words ("Check the web1 alert",
"What happened to pve1 this week?") and it answers from what Epiak knows, with a link to each
thing it leans on. Where an administrator gave it an access, it can also look into a host by
running commands that only read, and propose a repair that waits for your yes. It can also do in
Epiak what your role lets you do on its screens, such as disabling a host or confirming the drafts
of the review queue, and what changes something waits for your yes too.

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

## Doing things in Epiak

Ask in your own words ("disable web1 and web2", "revise the review queue", "add carla as an
observer") and Epibot looks up what Epiak can do for it, then asks Epiak to do it. It can do what
your role can do on Epiak's screens, and nothing more: an observer's Epibot changes nothing.

**What it does at once.** Reading something, and what only reads even when it takes many calls
(asking the AI to rewrite every draft, which saves nothing), happens without asking.

What is only yours (a saved view, a pinned chart) changes at once too, and its card has **Undo** for an
hour.

**What it asks first.** Anything that changes Epiak is a **plan**: one kind of action on one or
many objects. The conversation shows its card: what will be done, Epibot's note, and each object
with what will change, a tick beside each. Untick what you do not want and **Approve**, or
**Decline**. While it runs you see which object it is on, and **Stop** leaves the rest undone. At
the end the card says how many were done, and which failed or were skipped, and why. Epibot then
tells you the same in a sentence.

- **Nothing changes on Epibot's word.** Epibot reads logs and text that anyone could have written;
  a line planted there must never be able to silence an alert. The card is made by Epiak from what
  each object is now, so no text inside an object can add an object, change the heading or make a
  plan look smaller than it is.
- **Approved, it runs in your name**, through the same route as the screen, one object at a time,
  as you are at that moment: if your account is disabled or your role lowered meanwhile, what is
  left does not run. The audit log names you and Epibot ("ana (Epibot)"), and records the decision
  with how many objects and how many you unticked.
- **What the screen protects, the card protects.** An action whose screen asks for your password
  again (creating a user, a token) asks for it again on the card. A password is typed on the card,
  never by Epibot: it goes to the route and is kept nowhere else. A token the plan makes is shown
  once, on the card, to you, and never to Epibot.
- Only you decide a plan of your conversation. One nobody answers within an hour expires: ask
  again.
- When your words could mean two things ("the alert", with two open), Epibot asks which, with the
  choices to tap, before anything changes.

**In Telegram.** If you linked your Telegram account in your profile, a card still waiting after
two minutes is also sent to your own chat with the bot, once: eight objects a page, each with a
button to untick it, **Approve**, **Decline** and **Open in Epiak**. Only your linked account is
answered, and only while it is an operator's or an administrator's. A card whose screen would ask
for your password, a second factor or a secret has only **Decline** there: approve it in Epiak.
The message follows the run, and whichever place decides first wins; the other says so.

**The review queue.** "Revise the review queue" rewrites every draft with the AI, which needs no
approval, then shows one card to accept the rewrites and confirm the drafts. A draft that cannot
be confirmed as it is (a resolution without its fix) is listed, unticked, with what it lacks.

**What it never gets.** Files and whole exports (backups, imports, the TLS certificate, a plugin's
upload), your sign-in, second factor, sessions and Telegram pairing, the pages for wall panels and
the public status page, and its own conversations, cards and repairs: those are yours, on their
screens.

## Learning mode

With the learning mode on, Epibot studies your installation every night and keeps what is worth
remembering in a notebook of its own: how something usually fails and recovers, what fails together,
what the team found out about it. Later, when you ask about one of those things, it already knows.

It is off until an administrator turns it on, in **Settings › AI › Learning mode**, where the hour, the
day of the weekly study, the tokens a night may spend and a guidance in your own words are set too.
**See what would be sent** shows the exact text before anything leaves. It needs an agent plugin that
knows how to study (Epibot does from version 0.3.0) and the agent's feature on.

**When it runs.** Every night at the hour you chose, over what changed since the night before, and once
a week over the last 90 days. If Epiak was off at that hour and comes back within three hours, it
studies then; later than that, it waits for the next night. An administrator can also ask for a study
at any time with **Study now**.

**What it reads.** Only what Epiak itself measured or a person wrote and confirmed: hosts, checks,
dependencies, when incidents opened and closed, what repeats, and the confirmed knowledge entries. Error
texts, logs, command output, drafts and what a model wrote never go: a line planted in any of them
would otherwise be remembered for good. Incidents still open are left out too.

**What it writes.** Short notes, each about one subject and resting on evidence you can open. The only
thing a night changes is the notebook; no host, check or setting is touched. A new note is **tentative**:
Epibot uses it in conversations only after its evidence falls on three different days, or after an
operator confirms it. A note that tells the reader what to do is refused.

Epibot's place has tabs at the top: **Conversations**, **What it knows**, **Nights** and, for operators,
**Proposals**. **What it knows** lists the notes by subject. An operator can confirm, edit, pin or
delete any of them, and write one. A note you wrote, edited or pinned is yours: no night changes it. The
**Nights** tab says what each night did, or why it did not run, and can undo the last one that wrote.

**What it proposes.** After the weekly study, and after one you ask for, Epiak prepares what would tidy the
knowledge base: the drafts of the review queue rewritten by the AI, up to forty at a time, oldest first,
and the entries whose every host or check is gone, to archive. Each is one card under **Epibot ›
Proposals**, with each entry before and after, a tick beside it, **Approve** and
**Decline**. Any operator decides, within a week; nothing changes until then, and while a card waits no
other of its kind is made. A resolution without its fix is never rewritten: only who fixed it knows how.

An operator who linked a Telegram account gets the same cards in their own chat with the bot, without a
sound, after a message that says what the week's study wrote. The first to decide decides for everybody.

The notebook is history: a backup without history leaves it out. The settings are in the configuration
file, and importing a file never turns the mode on.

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
Epiak does it or refuses. `find_action` and `do_action` are consulted like any other tool, but
`do_action` never changes anything on the plugin's word: Epiak makes a plan, shows it to the
person, and the next step's history says where it stands. An answer given with nothing looked up
since the person spoke is sent back once. Epiak also sends the map of its screens and the page the
person wrote from, and reads a question with choices in an answer; all of it is optional, so a
plugin written before still works. It has no network while it thinks. The contract is in the
[plugin guide](../plugins/guide.md).
