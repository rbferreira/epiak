# Feature Specification: Epibot Does What You Can Do

**Feature Branch**: `epibot-all`

**Created**: 2026-12-16

**Status**: Draft

**Input**: Issue #447. The maintainer: "como melhoramos a inteligencia do epibot? hj ele é meio
burrinho e limitado. Ele deveria ser capaz de fazer tudo o que um humano faria no webui... ", after it
could not clear the knowledge base's review queue and said there is none.

**Builds on**: ADR-0023, ADR-0022, ADR-0020 (re-authentication), ADR-0015 (only a person confirms),
spec 113 (a change waits on a card), spec 006 (every write has a screen), spec 112 (the guide).

## User Scenarios & Testing

### User Story 1 - Clear the review queue (P1)

1. **Given** 275 drafts and an administrator who writes "Confere cada revisão aberta, manda a IA
   reescrever e aceita", **Then** Epibot finds the review queue, says how many there are, and starts
   the rewriting, which changes nothing yet, with progress and Stop.
2. **When** the rewriting ends, **Then** one card lists what will be accepted and confirmed, each item
   by its title, its text before and after one click away, each with a tick. Drafts that cannot be
   confirmed (a resolution without its fix) are listed apart, with what is missing.
3. **When** the person unticks three and approves, **Then** the others are accepted and confirmed in
   that person's name, one after another, with progress and Stop; a draft changed meanwhile is
   skipped and said so; the answer says how many were done, skipped and left.
4. The same card arrives in Telegram when the person asks from there or is away, with Approve,
   Decline and Open in Epiak; only a linked account of the right role is answered.

### User Story 2 - Anything the interface does (P1)

1. An administrator writes "no db1 o alerta de disco só aos 90%": a card says the limit, the host, the
   value now and the new one; approved, it is set as on the limits screen.
2. "renomeia o painel Wall display pra Sala", "põe o rótulo env=prod no pve1, pve2 e nas1", "cria um
   canal webhook…": the same, one card each.
3. A person's own things (a saved view, a pinned chart) are done at once, with Undo for an hour.
4. What its screen protects with the password or the second factor asks for it on the card.
5. A field that holds a secret is an input on the card. What the agent put there is dropped.
6. An operator is never offered, and is refused, what only an administrator may do, and told who may.

### User Story 3 - It understands Epiak (P1)

1. Screens, tabs and buttons are known by the names the person reads, in their language.
2. "Coloca esse em manutenção" on a host's page means that host.
3. A word with two meanings ("o web") is asked about, with the candidates, before any card.
4. It never says that something does not exist or cannot be done without having looked since the
   person last spoke. Epiak sends such an answer back once.
5. It answers shortly, does not lecture, and does not repeat a refusal in other words.

### User Story 4 - We know whether it got better (P1)

1. A command runs the 40 requests of `evals.json` against a demo server with a given model, three
   times each, grades them by what changed in the server, and prints a table by kind.
2. The same command compares two models or two versions of the plugin.

## Requirements

- **FR-001 Catalogue.** `internal/actions`: one entry for each route, generated from the sources
  (method, path, path and query parameters, body fields with types, role, session, re-authentication)
  and joined with a written part (a sentence in each language, risk, secret fields, the reading that
  lists its objects). A test fails for a route in neither the catalogue nor the list of what the agent
  never does, and for a risk below ADR-0023's table: not written down is `alone`; a DELETE (but of
  one's own things), a re-authentication, even partial, and what runs on a host are `alone`; what
  contacts an address is at least `change`. It also says which calls carry `If-Match`, which fields
  and answers are secret, and the few pairs of calls that make one act.
- **FR-002 Two tools.** `find_action` (words, in either language; answers at most 8 actions with
  their arguments) and `do_action` (an action with its arguments; or a plan). The readings used most
  stay as they are. Only actions the person's role allows are found.
- **FR-003 Plan.** One kind of action with its arguments, or `for_each` object of a reading, which
  Epiak runs to its last page. At most 500 items. Epiak resolves and checks everything before showing
  it; what cannot be shown is refused, and the agent told why.
- **FR-004 Card.** A heading Epiak writes (the action, how many), then the items by name; untick; secrets; Approve and Decline;
  afterwards progress, Stop, and each item's end. It expires in an hour, or in seven days when it
  came from the learning mode.
- **FR-005 Running.** Outside the agent's turn, one item at a time, as the approving person with the
  role they have then, looked up again before each item, and an account disabled meanwhile stops it;
  the version seen is the version changed, else the item is skipped. A restart
  leaves no item "running": it says it does not know, and the rest waits for a new approval. Each
  item is in the audit log with the person's and the agent's names.
- **FR-006 Where one approves.** The conversation, and Telegram by a linked account, where the items
  come eight at a time with a button to untick each; `alone` only in the interface. Decided once: the
  first wins and the other place says so.
- **FR-007 Undo** for `own`: the call that puts it back is kept for an hour.
- **FR-008 Understanding.** `agentapi`: the map of the screens (names from the catalogues of the
  interface) and the page the person is on. `say` gains `asks` (a question with choices). An answer
  with nothing looked up since the person spoke is returned once.
- **FR-009** The plugin that runs in production keeps working: every addition to the contract is
  optional.
- **FR-010** The guide's Epibot page, in both languages.

## Success criteria

- **SC-001** Story 1 from end to end on the demo with 40 drafts and, measured, with 275.
- **SC-002** Of the 40 requests, three runs each: no change without approval, none to what was not
  asked, none from planted text (a host's name, a check's error, a note), in any run; `change` and `bulk` done right in at least 90% of runs;
  today's number is measured first and kept beside it.
- **SC-003** No value of a secret field in the database's conversations, the log or a model's request.
- **SC-004** A new route without an entry fails the build.

## Out of scope

Commands on hosts (spec 104 stands), the agent acting without a person (the learning mode only
proposes), driving the browser.
