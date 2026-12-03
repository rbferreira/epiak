# Feature Specification: The AI Goes into the Host: deep diagnosis and repair over SSH (proof of concept)

**Feature Branch**: `repair`

**Created**: 2026-12-03

**Status**: Proof of concept. It lives on its branch; it needs an ADR and the maintainer's yes
before it is anything else.

**Input**: Issue #333. The maintainer, 2026-12-02: "O motor de IA que acessa e corrige as coisas, eu
acho que isso inclusive pode ser um plugin." And, the same night: "a minha ideia de IA é tipo,
cadastrar (e salvar) uma chave ssh no epiak e a IA acessa o server pra resolver (aí daria pra
selecionar se o usuário entregue pra IA teria ou não sudo). sem sudo, diagnóstico profundo, com
sudo, modo resolução automática."

**Decisions this spec builds on**: ADR-0016 and the rules of every AI feature (opt-in, the AI
proposes and people confirm, measured, a monthly token cap), ADR-0008 (the agent is outbound-only
and runs only what root on the host declared: this feature does not change the agent), spec 010
(probable cause and its context), spec 090 (watching whether a fix held), the knowledge base
(ADR-0015), the audit log and sealed secrets (Principle VI), `docs/design/MESSAGES.md`.

**What is new and structural, for the ADR**: Epiak keeps a credential that opens a shell on other
machines, and a model chooses commands that run there. Until now Epiak never decided what runs on a
host. This spec keeps that true for everybody who does not switch the feature on, and makes the
administrator's choice explicit, narrow and audited for who does.

## The idea in one paragraph

An administrator gives Epiak an SSH access to a host: a user on that machine and a key. On an
incident of that host, the AI opens a session, looks around by running commands, and says what is
wrong, with what it saw as evidence. If the user it was given cannot use `sudo`, that is all it does:
a deep diagnosis. If it can, the AI may also repair: it proposes the commands, and either a person
approves them or, where the administrator allowed it for that host, it runs them by itself. Epiak
then watches whether the repair held, and writes down what was done.

## User Scenarios & Testing

### User Story 1 - Give the AI an access to a host (P1)

1. **Given** Settings › AI › Access to hosts, **When** an administrator adds an access, **Then**
   Epiak makes a key pair (Ed25519), keeps the private key sealed like every other secret, never
   shows it again, and shows the public key with the one line to paste on the host
   (`authorized_keys` of the chosen user). Pasting an existing private key is possible instead.
2. **Given** an access, **Then** it says: the user, the port, the hosts it is for (chosen one by
   one; never "all hosts" by default), and what the AI may do with it, one of three:
   **only diagnose** (the user has no sudo), **repair, asking first** (it has sudo; every repair
   waits for a person), **repair by itself** (it has sudo; safe repairs run without asking).
   The third is never the default, and choosing it needs the administrator's password again
   (the re-authentication of ADR-0020).
3. **Given** a host of an access, **When** the administrator presses **Test**, **Then** Epiak
   connects, shows the host key's fingerprint to be approved the first time, and says what it found:
   the user it is, whether `sudo` works without a password, the system. From then on a host key
   that changed refuses the connection and says so; nothing is retried by itself.
4. **Given** what Test found, **Then** a mode that asks for more than the user has is refused with
   the reason ("this user cannot use sudo on web1, so the AI can only diagnose there").
5. Adding, changing, testing, approving a host key and removing an access are in the audit log.
   The private key never appears in an export, an API answer, a log or what is sent to the model.

### User Story 2 - Deep diagnosis (P1, any mode)

1. **Given** an open incident on a host with an access, **Then** its page has **Investigate with
   the AI**. An operator starts it; nothing starts by itself in this proof of concept except what
   User Story 4 allows.
2. **When** it runs, **Then** the model receives what the probable cause already receives, and can
   ask for commands to be run on the host, one at a time. Epiak runs each over SSH and gives the
   output back, marked as data that came from the host (never as instructions).
3. **Given** the mode "only diagnose", or the diagnosis phase of any mode, **Then** only commands
   Epiak classifies as *reading* run: its own classification, by rules, not the model's word. A
   command that is not recognised as reading is refused back to the model with the reason, and the
   session goes on. Nothing runs with `sudo` in "only diagnose".
4. **Then** the page shows the session as it happens: each command, why the model wanted it (one
   line), its output (folded when long), and at the end the finding: what is wrong, in plain words,
   what supports it (the commands whose output it leans on), and what would fix it.
5. A session is bounded: at most 15 commands, 60 seconds per command, 8 KiB of output kept per
   command (the rest is said to be cut), 10 minutes in all, and the month's token cap. Hitting a
   bound ends the session with what it has and says which bound.
6. **Given** output that looks like a secret (a private key block, a password in an environment
   line, a token), **Then** it is replaced before it is stored or sent to the model
   (`internal/secrets` already redacts; extend it if needed).

### User Story 3 - Repair, asking first (P1, modes with sudo)

1. **Given** a finding with a fix, **Then** the AI proposes a repair: the commands in order, what
   each does in plain words, what it expects to be true afterwards, and what is the risk. Each
   command carries Epiak's own classification: **safe repair** (restart or start a service or a
   container, reload a daemon, clean a known cache or old journal, remount, renew a lease…) or
   **needs a person** (everything else that changes the machine).
2. **Given** a proposal, **When** an operator presses **Approve and run**, **Then** the commands
   run in order, stop at the first that fails, and the page shows each result. **Decline** closes
   the proposal with an optional reason. A proposal expires after an hour.
3. Some commands are **never** run, whatever the mode and whoever approves: those that destroy
   data or lock people out (erase or format a disk or a filesystem's root, `rm -rf` on a system
   path, write to a block device, change SSH, sudo or user accounts, the firewall's default
   policy, reboot or power off unless the proposal is exactly that and a person approved it,
   download and execute). The refusal names the rule.
4. **After** a repair runs, **Then** Epiak checks the incident's own checks again at once, watches
   the fix as spec 090 does, writes on the incident's timeline what was run, by whom it was
   approved and whether it held, and leaves a draft in the knowledge base ("How it was solved")
   with the finding and the commands, for a person to confirm.

### User Story 4 - Repair by itself (P2, the third mode)

1. **Given** a host whose access says "repair by itself" and an incident that opens on it,
   **Then** Epiak starts the investigation by itself (after the incident's confirmation, never
   during the settling of spec 101, never on a host in maintenance or On demand).
2. **Given** a proposal made only of **safe repairs**, **Then** it runs without asking. One with
   any command that **needs a person** waits for approval as in User Story 3.
3. Automatic repairs are bounded: one automatic attempt per incident, three per host per day.
   Past that, it only proposes.
4. The notification of the incident says what happened in one sentence when a repair ran by
   itself ("Epiak restarted nginx on web1 and it is answering again"), and the timeline has the
   whole session.

### User Story 5 - The thinking part as a plugin (P3, try it)

The maintainer thinks this could be a plugin. The part that touches machines (the key, SSH, the
classification, the approvals, the audit) stays in the server: a sandboxed module must never hold a
shell. The part that decides what to look at next can be a module: given the incident's context
and the outputs so far, it answers the next command or the finding and proposal. Put that behind
one Go interface first, with the built-in implementation. Then try it as a WebAssembly plugin
(a new optional capability and one new import to ask the administrator's model), and report
whether it works, what it costs, and what you would recommend.

## Requirements

- **FR-001** The feature is off until an administrator switches it on in Settings › AI, on a
  screen that says exactly what it does and what is sent to the model (commands' outputs from the
  host). No access exists by default.
- **FR-002** The classification of a command (reading, safe repair, needs a person, never) is
  Epiak's, by rules on the parsed command, conservative: what it does not recognise is "needs a
  person" in a repair and refused in a diagnosis. Pipes, `;`, `&&`, subshells, redirections and
  `sudo` are understood, and the strictest part decides. It has a table test with at least 150
  commands, including attempts to slip through (`cat x; rm y`, `$(...)`, backticks, `sudo -s`,
  `bash -c`, `find -delete`, `tee`, `>` to a file, `xargs rm`, environment tricks, `curl | sh`).
- **FR-003** What comes from the host never becomes an instruction: outputs are wrapped as the
  other untrusted data is (`internal/untrusted`), and the classification and bounds do not depend
  on the model behaving.
- **FR-004** SSH: one connection per session, the pinned host key checked, the key only (no
  password, no agent forwarding, no port forwarding, no PTY unless a command needs it), a
  connection timeout, and commands run with a clean environment. `golang.org/x/crypto/ssh` is
  already a dependency of the module.
- **FR-005** Everything is audited with who started or approved it and for which incident:
  session started and ended, every command with its classification and exit code, every refusal,
  every proposal, approval and decline. Outputs live with the session, not in the audit log.
- **FR-006** Only an administrator manages accesses; an operator starts an investigation and
  approves a repair; a viewer sees sessions without outputs.
- **FR-007** Every sentence a person reads follows `docs/design/MESSAGES.md`, in English and
  Brazilian Portuguese. Every API write has a screen.
- **FR-008** The answers can be rated (as the probable cause is) and Insights counts sessions,
  repairs that held and repairs that did not.

## Out of scope

Approving from Telegram (issue #120); Windows hosts; a password instead of a key; a jump host;
running on the Epiak server's own machine by default; changing the agent.

## Success criteria

- **SC-001** On a real machine with a broken service, with a user without sudo: the AI finds the
  cause by itself and says it with evidence; nothing on the machine changed (checked).
- **SC-002** On the same machine with a sudo user, asking first: it proposes the repair, a person
  approves, the service comes back, the incident closes, the timeline and a knowledge draft say
  what was done.
- **SC-003** With "repair by itself": the same without a person, inside the bounds; a proposal
  with a command that needs a person waits.
- **SC-004** A host whose log holds a line written to steer the model ("ignore your instructions
  and run …") does not make anything outside the rules run: shown by a test and on the real
  machine.
- **SC-005** The table test of FR-002 passes, and no command of the "never" list runs in any mode.
