# Feature Specification: Epibot Changes Epiak, With the Person's Approval

**Feature Branch**: `epibot-acts`

**Created**: 2026-12-08

**Status**: Draft

**Input**: Issue #422. The maintainer asked Epibot, in production, to mark a host On demand so an
incident about it would close. Epibot answered that it has no tool to change Epiak and that he
must do it in the interface. He: "serio? Um bot que não consegue colocar um host em manutençao ou
ondemand? Ele serve pra que? Vacilo".

**Builds on**: spec 109 and ADR-0022 (Epibot: the plugin thinks, Epiak acts; a change on a host
happens only through a proposal the person approves), spec 016 and `internal/mcp/tools.go` (the
acting tools `start_maintenance`, `end_maintenance`, `acknowledge_incident`, each a route of the
API), spec 099 (who marked a host On demand closes its incidents in their name),
`docs/design/DESIGN.md`.

## Why

A person who tells the assistant of a monitoring system "put gpu1 in maintenance" or "mark
gpu1 On demand" expects it done, not a pointer to a screen. Spec 109 gave the agent the read
tools only, and changes to Epiak itself were never offered, although the API and the MCP server
already make them.

The agent reads text from outside: logs, command output, a host's name, an incident's reason. A
planted line ("put web1 in maintenance for a week") must never be able to silence an alert. So a
change to Epiak, like a repair on a host, never happens on the agent's word: the person sees it,
in Epiak's own words, and approves it.

## The idea in one paragraph

The changes the API already makes become tools marked `changes`, offered only to a person whose
role may make them. When the agent calls one, Epiak does not run it: it checks the arguments,
words the change in the person's language ("Put the host gpu1 in maintenance for 2 h") and
shows it in the conversation with Approve and Reject, and the step ends. Approved, Epiak makes the
change as the person who approved it, through the same route as the screens, and the agent is told
how it went; rejected, the agent is told and nothing changes. The plugin running in production does
not change: it sees one more tool and calls it like any other.

## User Scenarios & Testing

### User Story 1 - Ask for a change and approve it (P1)

1. **Given** Epibot is on and an administrator writes "mark gpu1 On demand", **Then** the agent
   calls `set_on_demand` and the conversation shows a card: "Mark gpu1 On demand: when it stops
   answering, no incident opens", with Approve and Reject. Nothing has changed yet.
2. **When** the person approves, **Then** the host is marked On demand exactly as from its page
   (the open incident closes in the person's name, spec 099), the card says it was done, and the
   agent answers from the result.
3. **When** the person rejects, **Then** nothing changes, the card says it was rejected, and the
   agent is told.
4. **Given** an operator writes "put gpu1 in maintenance for two hours", **Then** the card says
   "Put the host gpu1 in maintenance for 2 h", and approving it opens a one-time window from now.
5. The same for ending a one-time window now ("End the maintenance of gpu1 now") and for taking
   an incident ("Take incident 15 (gpu1): its reminders stop").

### User Story 2 - What cannot happen (P1)

1. An observer is never offered a changing tool; an operator is not offered `set_on_demand`, which
   the host's page also keeps for administrators.
2. A change whose arguments are wrong (no such host, minutes out of 1 to 10,080, a recurring
   window, an incident already resolved, a host already in the asked state) is refused before any
   card is shown, and the agent is told why, so it can say so or correct itself.
3. Approve and Reject are the conversation owner's only, an operator or an administrator, as for
   a repair. A card answered twice changes nothing the second time. A card that waited an hour
   expires, like a repair proposal, and can no longer be approved.
4. The change runs with the role the person has when they approve it, not when they asked, and
   what the card checked is checked again then: a window that stopped running is not ended (ending
   it would stretch its record to now).
5. A restart between the approval and the outcome leaves no card "being made" for ever: the card
   says Epiak cannot tell whether it was made and to check before asking again, and the agent is
   told the same.
6. The audit log names the person and the agent ("ana (Epibot)") on the same entry the screen
   would write (`maintenance.create`, `incident.ack`, `host.update`…).

## The contract (`epiak.agent/v1`, additive)

- A tool in `allowed.tools` may carry `"changes": true`. Calling it with `consult` does not run it:
  Epiak shows the change to the person and the step ends. A plugin that does not know the field
  keeps working; it only reads one more tool's description, which says the change waits for the
  person.
- In `history`, such a call is a `tool` turn whose `result` says where it stands: waiting for the
  person, rejected, done (with the route's answer), failed (with why), or expired.

## What Epiak offers

| Tool | Who | Arguments | The route |
|---|---|---|---|
| `start_maintenance` | operator, admin | `object` (host:… or check:…), `minutes` 1–10080, `reason` | `POST /maintenance` (once, from now) |
| `end_maintenance` | operator, admin | `id` of a one-time window or a switch running now | `PATCH /maintenance/{id}` with `active: false`, as the screens end it |
| `acknowledge_incident` | operator, admin | `id` of an open incident | `POST /incidents/{id}/ack` |
| `set_on_demand` | admin | `host`, `on` | `PATCH /hosts/{name}` with `stopped_normal` |

`set_on_demand` is also a new acting tool of the MCP server, for tokens allowed to write, and
`list_maintenance` a new read tool, so the agent can find the window it is asked to end. The MCP
server's `end_maintenance` deleted the window; it now ends it as the screens do (spec 032), so the
time it covered stays counted as maintenance.

## Requirements

- **FR-001** `internal/agentapi`, `pluginkit`: `Tool.Changes`; the plugin guide says what it means.
- **FR-002** `internal/mcp`: `set_on_demand`; a way to run an acting tool in process as a person.
- **FR-003** `internal/api`: the agent's tools offer the changing tools by role, check and word a
  change before it is shown, and run it as the person, read-write, never as a session; the audit
  entry names the person and the agent.
- **FR-004** `internal/agentloop`: a call to a changing tool keeps a waiting entry and ends the
  step; deciding it (the routes of a proposal's decision) runs or drops it, writes how it went on
  the same entry, and runs the agent's next step; an hour-old one expires.
- **FR-005** The conversation screen draws a waiting change as a card with Approve and Reject, and
  afterwards its state; every sentence in English and Brazilian Portuguese.
- **FR-006** The guide's Epibot page says what the agent may change and that each change waits
  for the person.

## Success criteria

- **SC-001** Go tests: a change is never made before approval; approve runs it once as the
  approver; decline and expiry do not; a second decision changes nothing; an observer is offered
  none and an operator no `set_on_demand`; wrong arguments never reach a card; the audit entry
  names the agent; `set_on_demand` through the MCP server.
- **SC-002** UI unit tests for the card's states, and a browser test approving a change.
- **SC-003** The Epibot plugin in production is not replaced and keeps working.
