# Implementation Plan: The AI Goes into the Host (proof of concept)

**Spec**: `specs/104-ai-on-the-host/spec.md` · **ADRs**: 0016 (AI rules), 0008 (the agent is not
changed), 0015 (knowledge drafts), 0020 (re-authentication) · **Branch**: `repair` · **Migration**:
0054

The work goes in the order of the brief; each part leaves something that works on its own.

## Part 1: the classification (FR-002), `internal/hostcmd`

A package with no dependency inside Epiak. `Classify(cmd string) Verdict` reads one command line
and answers one of four classes, from the most permissive to the strictest: **read**, **safe
repair**, **needs a person**, **never**, with the id of the rule that decided and the part of the
line it decided on.

- **Lexer.** A POSIX-shell lexer of its own (no new dependency) for the subset Epiak understands:
  words, single and double quotes, backslash escapes, `|`, `||`, `&&`, `;`, and the redirections
  `<`, `>`, `>>`, `>|`, `N>`, `N>>`, `N>&M` (N one digit, M a number or `-`). Anything that would
  make the shell compute text Epiak cannot see is **never** (rule `unreadable`): `$` outside single
  quotes (variables, `$(...)`, `${...}`, `$((...))`), backticks, `(`, `)`, `{`, `}`, a lone `&`,
  here-documents and here-strings, `<>`, process substitution, newlines and control characters.
  So is what bash and dash (`/bin/sh` on Debian) read differently: `&>` and `&>>`, a number of
  more than one digit before a redirection, `>&` or `<&` with anything but a descriptor or `-`,
  bash's reserved words (`[[`, `function`, `select`, `coproc`), `time` with an option other than
  `-p`, and bash's builtins that set variables or run commands (`printf -v`, `let`, `mapfile`,
  `fc`). Being sure beats being complete: a model can always write the command plainly.
- **The strictest part decides.** A line is split into simple commands (pipes and lists); each is
  classified alone, every redirection is classified as what it writes, and the line takes the
  strictest class. A few rules look at the whole line: a downloader (`curl`, `wget`) together
  with a shell, an interpreter, `chmod +x` or a program run by path is **never** (download and
  execute).
- **A simple command.** Assignments before the command (`LD_PRELOAD=… cat`) are **never**
  (`environment`). A program named by a path runs only from the system's own directories
  (`/bin`, `/usr/bin`, `/sbin`, `/usr/sbin`, and their `local` siblings), its base name then
  decides; any other path is an unknown program. Wrappers Epiak reads through: `sudo` (only
  `-n`; `-s`, `-i` and `su` are **never**, other options **needs a person**), `timeout DURATION`,
  `nice`, `nohup`, `xargs` and `find -exec` (the program they run is classified as the command).
  Wrappers that run what Epiak cannot read are **never**: shells (`sh`, `bash -c` …), `eval`,
  `exec`, `source`, interpreters' inline code (`python -c`, `perl -e`, `awk` with `system`),
  `env` with arguments, `chroot`, `nsenter`, `docker exec`/`run`, `ssh`/`scp` to another machine.
- **Tables.** Each known program has a function over its arguments: reading commands with
  options known not to write (`journalctl` without `--vacuum…`, `systemctl status`, `ps`, `ss`,
  `df`, `docker ps`, `curl` to the host itself…), safe repairs (`systemctl restart|start|reload`
  of a unit, `service X restart`, `docker restart X`, `nginx -s reload`, `journalctl --vacuum-*`,
  `apt-get clean`, `mount -o remount`, `networkctl renew`…), and the never list of the spec (disks
  and file systems, block devices, recursive deletion of a system path, accounts, SSH, sudo, the
  firewall's default policy, power, download and execute). A program in no table is **needs a
  person**.
- **Power.** `reboot`, `shutdown`, `poweroff` and their `systemctl` forms are **needs a person**
  with `Alone` set: a proposal holding one of them with anything else is refused, and nothing runs
  them by itself.
- **Policy.** `ForDiagnosis(v, sudo)` accepts only *read* (and refuses `sudo` when the access is
  "only diagnose"); `ForRepair(v)` accepts everything but *never*; `ForAutomatic(v)` accepts only
  *read* and *safe repair*.
- **The table test** (`classify_test.go`): more than 150 lines, written before the code,
  including every slip-through attempt of FR-002, and a property: no line of the never list is
  allowed by any policy.

## Part 2: accesses (User Story 1), `internal/hostaccess`

- **Tables** (migration 0054): `host_accesses` (id, name, user, port, mode, `key_sealed`,
  public key, created/updated, version), `host_access_hosts` (access, host, pinned host key, its
  fingerprint, what the last Test found: user, sudo, system, at), `investigation_settings`
  (enabled, version), `investigations`, `investigation_steps` (Part 3).
- **Key.** Ed25519 made with `crypto/ed25519`, the private key in OpenSSH form sealed by
  `secrets.Sealer` with associated data `hostaccess/<id>`; a pasted private key is parsed with
  `golang.org/x/crypto/ssh` (refused when it has a passphrase or is not a private key) and sealed
  the same way. The API shows the public key line and `authorized_keys` text only.
- **SSH.** `ssh.ClientConfig` with `HostKeyCallback` comparing to the pinned key (none pinned:
  only Test may connect, and it returns the fingerprint to approve), the key only, a 10 s
  connection timeout, no agent, no forwarding, no PTY. A command runs as
  `env -i HOME=… PATH=<system dirs> LANG=C.UTF-8 PAGER=cat SYSTEMD_PAGER=cat timeout -k 5 60
  /bin/sh -c 'eval "$(cat)"'` with the command written on the session's standard input, so the
  login shell never parses text from the model and the line runs in the shell Epiak classified
  for. Output is read up to 8 KiB per stream, the rest counted as cut.
- **Test.** `id -un`, `sudo -n true`, `uname -srm` and `/etc/os-release`'s `PRETTY_NAME`; the
  answer is stored on the host row and the mode is checked against it: a mode with sudo on a user
  without it is refused with the reason.
- **Rules.** Only an administrator; choosing "repair by itself" asks for the password again
  (`auth` re-authentication, ADR-0020). Every write is in the audit log; the private key appears
  nowhere but the sealed column.
- **API**: `/api/v1/ai/host-access` (settings: on or off), `/api/v1/ai/host-accesses` (list,
  create), `/{id}` (get, change, remove), `/{id}/hosts/{host}/test`, `/{id}/hosts/{host}/approve`.
- **Screen**: Settings › AI › Access to hosts, as a list screen of spec 079.

## Part 3: deep diagnosis (User Story 2), `internal/investigate`

- **Thinker** (the seam of User Story 5): `Next(ctx, Brief, []Step) (Move, error)` where a Move is
  a command with its reason, or a finding (what is wrong, the steps it leans on, the fix, and in
  modes with sudo a proposal). The built-in thinker asks the provider through `ai.Runner` with the
  context the probable cause receives, the outputs fenced by `internal/untrusted`, and a JSON
  answer it validates (the cited-answer pattern of spec 090). A scripted thinker serves the tests.
- **Loop.** One SSH connection per session; each command the thinker asks for is classified, and
  only what the policy of the phase accepts runs; a refusal goes back to the thinker with the rule
  as its reason and the session goes on. Bounds: 15 commands, 60 s each, 8 KiB kept per command,
  10 minutes, the month's cap (`ai.Store.CapReachedNow`); a bound ends the session with what it
  has and names the bound.
- **Redaction.** `secrets.RedactOutput` (new, next to `redact.go`): private key blocks, lines
  `NAME=value` and `name: value` whose name says password, secret, token or key, bearer tokens,
  URLs with credentials. Applied before an output is stored or sent.
- **Audit.** `investigation.started`, `investigation.command` (classification, exit code),
  `investigation.refused`, `investigation.ended`; outputs only in `investigation_steps`.
- **Screen.** The incident page's panel "Investigate with the AI": the steps as they happen
  (polled), each command, its reason, its output folded when long, and the finding.

## Part 4: repair asking first (User Story 3)

- **Proposal.** The finding's commands, each re-classified by Epiak; a never command refuses the
  whole proposal (with the rule); a power command must be alone. Expires after an hour.
- **Approve and run** (operator): in order, stop at the first failure, each result stored; then
  `verify.Verifier.AfterAction` re-runs the incident's checks, `watch.Service.Start` watches the
  fix (spec 090), the timeline gets `repair_ran`, and the knowledge base gets a draft with the
  finding and the commands. **Decline** closes it with an optional reason.

## Part 5: repair by itself (User Story 4)

An incident that opens confirmed on a host whose access says "repair by itself" (not settling,
not in maintenance, not On demand) starts a session with the trigger `auto`; a proposal made only
of safe repairs runs at once, inside one attempt per incident and three per host per day.

## Part 6: the thinker as a plugin (User Story 5)

**Done: the seam.** `investigate.Thinker` (`Next(ctx, Brief, []Step) (Move, Usage, error)`) is the
only thing the session loop asks; the built-in `ModelThinker` and the tests' scripted thinker both
fill it. Everything that touches the machine (the key, SSH, the classification, the bounds, the
approvals, the audit) is outside it, so a thinker that misbehaves can only propose.

**Not tried: the WebAssembly module.** Argued, not measured. What it would take, from
`internal/plugin/runtime.go`:

- One new optional export of the module, `next`, taking the brief and the steps as JSON and
  answering the move as JSON; `ParseMove` validates it exactly as it validates a model's text.
- One new host import, `ask_model`, that calls the administrator's provider through `ai.Runner`
  (feature `host_investigation`: the switch, the cap and the call records stay as they are).
- One new capability the administrator approves, and it must **exclude** the `http` import: a
  thinker reads the hosts' outputs, and with `http` it could send them to its approved addresses.
- Cost: a module call per step is microseconds to milliseconds against seconds for the model; the
  memory and time limits of plugins already bound it.

**Recommendation:** keep the seam, do not ship a module thinker yet. The thinking part is a prompt
and a JSON contract; a plugin adds a supply chain to the one place that reads every output of the
hosts, and buys little that a prompt per installation would not. Worth it only if people want
thinkers other than "ask the model", such as runbooks written as code.
