# Spec 100: a host with open problems does not read 100

Issue #328. The maintainer, a homelab operator: "What sense does a score of 100 make with a host down
or with problems open?" In the demo, `docker1` read 100 with three incidents open on it. Spec 096 made
the card say that open incidents "are not part of the score"; he does not accept that either: **a host
with open problems must not read 100.**

**Replaces** the choice of spec 076 ("open threshold incidents of a host are not a part of the
score") and the wording spec 096 added to explain it (FR-001's meaning of `open`, FR-002). The rest of
spec 076 stands: availability, latency, temperature, "down now", the hosts left out, the network's
weighted mean rounded down, the cost of the reads. No new ADR: the score is still a read over what
Epiak already keeps, and no schema changes.

## The rule, as "How it is calculated" says it

> A host that is down scores 0; one that answers starts at 100 and loses up to 50 points for its
> availability below 100% over 24 h, up to 20 for latency above its usual, up to 20 for a temperature
> above 85 °C, and 30, 20 or 10 for each critical, high or medium incident open on it. Info incidents,
> things that only happened and are noted (a new image, a new port), the host's own outage (already in
> its availability) and what is in maintenance cost nothing, and a host that answers never goes below 1.

pt-BR:

> Um host fora do ar tem nota 0; um que responde começa em 100 e perde até 50 pontos pela
> disponibilidade abaixo de 100% em 24 h, até 20 pela latência acima da habitual, até 20 pela
> temperatura acima de 85 °C, e 30, 20 ou 10 por incidente crítico, alto ou médio aberto nele.
> Incidentes info, o que só aconteceu e fica registrado (uma imagem nova, uma porta nova), a queda do
> próprio host (já contada na disponibilidade) e o que está em manutenção não custam nada, e um host
> que responde nunca fica abaixo de 1.

### Why these numbers

- **Against the existing scale.** Availability costs 10 points per 1% under 100 (a day at 98.1% is
  −19, about 27 minutes down). A critical problem open **now** (a service that failed, a disk that is
  full) is worse than half an hour of yesterday's downtime and better than a host that is down: −30.
  High and medium step down by 10. A single medium problem (−10) still moves a host off 100 and costs
  less than a host that answered slowly all hour (up to −20).
- **Info costs nothing**: Epiak's own severity for what nobody needs to act on. Severities are
  critical, high, medium and info (ADR-0005); there is no "low".
- **Occurrences cost nothing** (spec 099, `Node.Occurrence`): a new image, a kill for lack of memory,
  a restart without a clean shutdown, a firewall change, a newly reachable port. They are open for a
  window and close "noted"; nothing is failing.
- **No double count with an outage.** The host's own incident (root `host:<name>`) is its outage, paid
  for by "down now" while it is down and by availability once it answers (an unstable host between two
  failures). It costs nothing more. A host down or affected by an incident above it stays at 0 with the
  one line "down now", as today.
- **Counted once, on the host it belongs to.** An incident counts on the host of its root object
  (`Node.Host`: the host's agent, checks, threshold series, containers, ports). An incident rooted on
  another host that affects this one counts on its own host only, so the network's score does not pay
  for it twice.
- **Planned work costs nothing.** Epiak has no "acknowledged as planned" state: acknowledging an
  incident says someone is on it, and the problem is still open, so it still counts. What is planned is
  maintenance: an incident whose object is in maintenance now costs nothing (a host in maintenance, or
  off On demand, has no score at all, as before).
- **The floor of 1.** 0 means "down"; a host that answers never reads it. Availability, latency and
  temperature cost at most 90 together, so the floor only ever trims incidents: they are counted most
  severe first, oldest first within a severity, and the one that reaches the floor costs what is left.
  An incident left with no point is not listed (a line of the card is points lost); it is on the
  host's page like every open incident. This keeps spec 076's invariant: the lines add up to 100 minus
  the score.
- **No weights to configure.** The calibration is in `internal/healthscore`, like the rest.

## Requirements

- **FR-001** `healthscore.Of` takes the host's open incidents (id, severity, title, and whether each
  is the host's own, an occurrence, or on an object in maintenance) and adds one loss of kind
  `incident` per counted incident: `points`, `incident` (its id), `severity` and `title` (the
  incident's name as every other screen shows it, spec 099, in the reader's language). Rules as above.
- **FR-002** `GET /health-score` reads each host's open incidents from the engine (rooted on an object
  of the host), with their names rendered for the reader's language. Whether one is an occurrence is
  read from the engine's object and, for a threshold series, from its package (`occurrence: true`):
  the engine learns it of a series only once the evaluator has seen it again, so after a restart (and
  in the demo, whose incidents are written, not evaluated) the package is what knows. Each threshold is
  read once per request, and only for a host that answers (a host down, in maintenance, disabled or
  unknown is not charged for incidents, so they are not read). A threshold-rooted incident whose
  threshold cannot be read (a failing read, a row gone with a package change) is **not charged**, and
  `partial` names `incidents` ("some incidents not counted"): a score never invents a loss. `open` keeps its name and type;
  its meaning changes: the ids of the open incidents that lower the host's score (one `incident` loss
  each), oldest first. (contract: `contracts/rest-api.yaml`)
- **FR-003** A host's "Health" card lists each counted incident as a plain line, "−30 The chronyd
  service failed on web1", the title a link to the incident. The sentences of spec 096 go: "No points
  lost to availability, latency or temperature.", "N open incidents on this host are not part of the
  score", and the network's "N open incidents are not part of the score". "Nothing lost." is true again
  whenever it shows.
- **FR-004** The network's panel and its "costing the network most" follow from the host scores
  (unchanged formula); a host whose largest loss is an incident is named with that incident's title.
- **FR-005** "How it is calculated" states the host's rule in the two sentences above, in both
  languages.
- **FR-006** The MCP tool `get_health_score` says the score counts open incidents.

## Success criteria

- **SC-001** In the demo, `docker1` (three incidents open) no longer reads 100: its card lists the
  ones that count, in plain words, and the network's score drops accordingly; the overview, the host
  page and `GET /health-score` agree.
- **SC-002** Table tests: each severity's points; info, noted, own and in-maintenance cost nothing; a
  host down stays 0 with one line; the floor of 1 and the trimmed incident not listed; maintenance,
  disabled and unknown left out; lines add up to 100 minus the score.
- **SC-003** vitest: the incident line's words (its title, a fallback without one).

## Tasks

- [x] T001 Spec
- [x] T002 FR-001: `Incident`, `KindIncident`, `IncidentPoints`, the floor in
  `internal/healthscore/score.go`; table tests in `score_test.go`
- [x] T003 FR-002: `Snapshot.Occurrence` in `internal/incident/engine.go`; `hostIncidents` and
  `occurrence` in `internal/api/healthscore.go` replace `openBeside`; `TestHealthScoreCountsOpenIncidents`,
  `TestHealthScoreLeavesOutWhatIsOnlyNoted`
- [x] T004 FR-003–FR-005: `health-score.ts` (`lossText` for `incident`, `openBeside` and `noLossesKey`
  removed), `HealthScore.tsx`, both catalogs; `health-score.test.ts`
- [x] T005 FR-006: `internal/mcp/tools.go`; contract; CHANGELOG
- [x] T006 Proof from the demo: `docker1` and the network before and after

## In the demo (`epiak demo --months 1`, pt-BR)

- `docker1`: **100 → 60**. "−20 paperless-web-1 em docker1 falha na verificação de saúde", "−20
  ddns-updater em docker1"; the new port 8080 (medium, an occurrence) costs nothing.
- `git1`: 100 → 80 ("−20 git1/http").
- The network: **92 → 87**; "costing the network most" names `sensor1` (down), `docker1` (−2.8, its
  health check) and `git1` (−1.4). The overview, the host page and `GET /health-score` agree.
