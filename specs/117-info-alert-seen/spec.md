# Feature Specification: An info alert is seen, not taken

**Feature Branch**: `info-seen`

**Created**: 2026-12-21

**Status**: Draft

**Input**: Issue #474. The maintainer, 2026-12-21, looking at an info alert in *Alertas ativos*
("O contêiner proxy-logrotate no host web1 foi atualizado para uma imagem nova ...
Ninguém atuando ainda · Atuar"): "'incidentes' do tipo info deveriam ter um botão de 'ack',
'ciente' ou algo do tipo, porque não faz sentido o botão de Atuar. Clicando nesse botão, o alerta
pode sumir em 1 ou 2 minutos no máximo."

**Builds on**: spec 002 (incidents, acknowledgment), spec 004 (overview and panel), spec 099
(occurrences: things that happened, closed as noted), `docs/design/DESIGN.md` §4,
`docs/design/MESSAGES.md`.

## The problem

An incident of severity info says that something happened or is worth knowing: a container took a
new image, security updates are pending, a certificate ends in three weeks. Nobody has to act on
it now. Yet its row says "Nobody is on it yet" and offers "I'm on it", the words of an outage, and
it stays among the active alerts until it ends by itself, which for pending updates is days.

## Requirements

- **FR-001** Wherever an open incident of severity info offers to be acknowledged (the overview's
  active alerts, the incident's page, the notification's button), the button says "Got it"
  (`pt-BR`: "Ciente"), with a hint that says what it does: it takes the notice off the active
  alerts. Every other severity keeps "I'm on it" ("Atuar") and its hint. The request is the same
  one, `POST /incidents/{id}/ack`, with the same permission, audit entry and timeline line.
- **FR-002** An open info incident that nobody has seen does not say "Nobody is on it yet", there or
  on its page: there is nothing to be on. It says nothing in that place.
- **FR-003** An info incident that someone has seen is not an active alert, but it does not vanish
  under the finger: it stays in the overview's active alerts, and in the panel, for 60 seconds
  after it was seen, its row saying who saw it in place of the button, and then leaves the list
  and its count by itself, with no reload, at most two minutes after the press. The 60 seconds
  count from the incident's `acknowledged_at`, so a reload and every other person see the same.
  The incident is not closed: it ends by itself, as before, when what it says stops being true or
  its window ends. (The maintainer, 2026-12-21: "Na hora não, deixa pelo menos uns 60 segundos.")
- **FR-004** It stays reachable: the incidents list shows it among the open ones, and its row and
  its page say who saw it and when ("Seen by alex since 10:50" / "Ciente: alex, desde 10:50")
  where another severity says who is on it. The view "Nobody on it" of the incidents list keeps
  counting only what waits for someone: an info incident is in it until someone has seen it.
- **FR-005** The timeline line of the acknowledgment of an info incident says it was seen
  ("alex saw it" / "alex ficou ciente"), not that someone is on it.
- **FR-006** The notification of an info incident, on a channel with buttons, offers "Got it"
  ("Ciente"); the message that follows the press says the person has seen it. The callback is the
  one of today.
- **FR-007** Epibot's card for acknowledging an info incident says it marks it as seen.
- **FR-008** Every sentence in `en` and `pt-BR`, composed in each language; the guide's pages on
  incidents (`docs/guide/incidents.md`, `docs/guide/pt-BR/`) say it in one short paragraph.

## Not in this spec

No new endpoint, no new state of an incident, no migration. Seeing an info incident does not close
it and does not silence a later, different one. Severities other than info do not change. The
frozen incident timeline (`IncidentTimeline.tsx`) is not touched; on the alert's row only the
button's words, its hint and the "nobody" line change, and only for info.

## Success criteria

- **SC-001** With one info and one high incident open, the overview offers "Got it" on the first
  and "I'm on it" on the second. Pressing "Got it" turns the info row into "Seen by ..." at once;
  the row is still there 50 seconds later and gone, with the count, before two minutes, with no
  reload; the high row stays. A reload in the first minute shows the row, one after it does not.
- **SC-002** The incidents list still shows the info incident as open, with who saw it; it closes
  later by itself, with the closing sentence it would have had.
- **SC-003** In `pt-BR` the button reads "Ciente" and no sentence about an info incident uses
  "atuar" or "atuando".
- **SC-004** Works in the three looks and at 390 px with no sideways scroll.
