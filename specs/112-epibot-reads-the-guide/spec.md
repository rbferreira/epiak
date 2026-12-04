# Feature Specification: Epibot Reads Epiak's Guide

**Feature Branch**: `epibot-guide`

**Created**: 2026-12-04

**Status**: Draft

**Input**: Issue #394. The maintainer asked Epibot, in production, "como eu te dou acesso a um
host?", and it answered that it could not tell, guessing in general terms. He: "Seria interessante
que o Epibot soubesse ler a documentação do epiak pra responder duvidas do sistema também (Eu sei
que isso é meio fora do escopo do bot, mas seria mesmo interessante. Afinal é um plugin oficial."

**Builds on**: spec 109 and ADR-0022 (Epibot: the plugin thinks, Epiak acts; the plugin has no
network and reads only what Epiak's read tools give it, run as the person), spec 010 and spec 016
(the read tools of the MCP server, `internal/mcp/tools.go`, each a route of the API),
`docs/guide` (the guide, in English and in Brazilian Portuguese under `docs/guide/pt-BR`),
`docs/design/MESSAGES.md`.

## Why

The guide answers most "how do I…" and "where is…" questions (the access an AI needs to look into
a host is in `docs/guide/epibot.md`, "Looking into a host"). Epibot cannot read it: nothing gives
it the guide, so it guesses, or says it cannot tell. A person who asks the agent of a monitoring
system how that system works should get the system's own answer, in their language, with where to
read more.

## The idea in one paragraph

The guide ships inside the binary. A read tool finds the sections of the guide that answer a
question, in the person's language, and another reads one section whole. Like every read tool,
they are offered to Epibot and to MCP clients. Epibot is told: for a question about Epiak itself,
read the guide first and answer from it, naming the page, and never invent a menu, a setting or a
step the guide does not give.

## User Scenarios & Testing

### User Story 1 - A question about Epiak gets the guide's answer (P1)

1. **Given** Epibot is on and a person asks "how do I give you access to a host?" (or "como eu te
   dou acesso a um host?"), **Then** the agent searches the guide, reads the section about access
   to hosts, and answers with its steps in the person's language (Settings › AI › Access to hosts,
   the user, the key, the host key to approve, the modes), and names the page it came from.
2. **Given** a question the guide does not answer, **Then** the agent says the guide does not cover
   it, and does not make up a menu or a setting.
3. **Given** a question about the person's own installation ("which hosts are down?"), **Then**
   nothing changes: the agent uses the tools it already has.

### User Story 2 - The guide as a read tool (P2)

1. `search_guide` takes words (in either language) and an optional language, and returns at most 5
   sections, best first: each with its page (for example `epibot.md`), its heading, its place in
   the guide (the headings above it) and its text cut to about 1,500 characters, and the total of
   matches. The person's language is the default; a page that exists only in English is given in
   English.
2. `read_guide` takes a section's id (as `search_guide` gave it) and returns that section whole
   (cut at 12,000 characters, with a note that it was cut).
3. Both are read tools: any signed-in person, token or agent may call them, whatever the role. The
   guide is public; they reveal nothing about the installation.
4. An empty or one-letter query, or one with nothing but stop words, is a field error with a
   sentence; a query with no match returns an empty list, not an error.

### Edge cases

- Searching ignores case and accents ("configuracoes" finds "Configurações") and the Markdown
  around words (links, emphasis, code marks).
- A heading's words weigh more than the body's; a section of the person's language comes before
  the same section in English.
- The guide in the binary is the guide of that version: an upgrade brings the new guide.

## Requirements

- **FR-001**: The binary embeds `docs/guide/*.md` and `docs/guide/pt-BR/*.md`, read once at start
  into sections: a section is a heading (`#`, `##` or `###`) and the text until the next heading
  of the same or a higher level. Each section has a stable id: `<lang>/<page>#<slug of its
  heading>`.
- **FR-002**: `GET /api/v1/guide/search?q=&lang=&limit=` and `GET /api/v1/guide/sections/{id}`
  answer as User Story 2 says; read permission; no audit entry (a read).
- **FR-003**: The MCP server offers them as `search_guide` and `read_guide`, among its read tools,
  with descriptions that say they read Epiak's own guide (how Epiak works, where things are),
  not the installation.
- **FR-004**: Epibot's instructions (in `plugins/epibot`, where its instructions live) say: a
  question about how Epiak works, where something is or how to do something in Epiak is answered
  from the guide: search it, read the section, answer from it in the person's language, and name
  the page; when the guide does not say, say so. The guide's words are Epiak's own, not a host's,
  and need no fence.
- **FR-005**: The guide's search is fast enough to be called inside an agent's step: under 50 ms
  for the whole guide on the lab, with no disk access after start.
- **FR-006**: `docs/guide/epibot.md` and its Portuguese page say that Epibot answers questions
  about Epiak from the guide, and that it says so when the guide does not cover a question.

## Success Criteria

- **SC-001**: In production, "como eu te dou acesso a um host?" gets the steps of Settings › AI ›
  Access to hosts, in Portuguese, naming `epibot.md`.
- **SC-002**: Unit tests: the sections of a page (headings, nesting, ids), the search (accents,
  case, Markdown, heading weight, language order, limit, empty and stop-word queries), and the
  section read (cut, unknown id).
- **SC-003**: The plugin's test with a scripted model shows a guide question leading to
  `search_guide`, then `read_guide`, then an answer that names the page.

## Out of scope

A screen for the guide in the interface; searching the ADRs, the specs or the plugin author's
guide; any model call to rank sections.
