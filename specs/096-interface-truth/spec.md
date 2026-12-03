# Spec 096: three places where the interface contradicted itself

Seen in `epiak demo` after v0.1.0 (#313, #314, #315). Each is fixed where the contradiction starts,
not hidden on the screen.

## What was wrong, and why

- **#313: a host's health read "100 / 100, Nothing lost." with incidents open on it.** In the demo,
  docker1 scored 100 with three open incidents (a container gone, an unhealthy container, a new port
  reachable). Spec 076 decided on purpose that the score reads availability, latency and temperature
  only: open threshold incidents are not a part of it, because they are on the page and in the alerts,
  they can be many, and their thresholds are the administrator's own. That decision stays. What was
  wrong is the wording: "Nothing lost." over a host with something open reads as "nothing is wrong".
  The answer of `GET /health-score` now says, per host, which open incidents the score does not count,
  and the screen says what was not lost, and how many are open beside it.
- **#314: the probable cause named an incident of an unrelated host.** In the demo, the container
  ddns-updater gone on docker1 had "git1/http opened incident #15 8 min earlier" as its cause. The rule
  was "nearby" (spec 010, research R5): any incident opened in the 10 minutes before, on any object,
  unreachable ones last. docker1 and git1 are related only by pve2, the hypervisor both run on, which
  answered, and the two failures are inside two machines that both answered. The rule now keeps an
  incident only when a relation can be stated.
- **#315: sensor1 looked different on the overview and on the hosts list.** Its incident was unstable
  (it fails and answers again): open, and listed as a critical alert on the overview, while the host
  itself answered, so its state was "up". The hosts list read only the state, and the incidents its row
  carries (`alerts`) were only those of its threshold series **while down**: the same mistake as the
  "Checks OK" count (spec 095), reading an object's state where its open incident was meant. sensor1
  was in "Up", with nothing to say. The same held for a threshold incident whose series came back while
  the incident was still open.

## Requirements

- **FR-001** `GET /health-score` gives each host `open`: the ids of the incidents open on objects that
  belong to the host (its threshold series, containers, checks, agent) that its score does not count,
  oldest first. The one it counts is the incident that makes the host "down now": its own while it is
  down, or the one above it while it is impacted, which its checks share. Its own incident while it
  answers (an unstable one) is not counted, so it is listed. (contract: `contracts/rest-api.yaml`)
- **FR-002** A host's health with no point lost says "Nothing lost." only when nothing is open beside
  it; otherwise "No points lost to availability, latency or temperature.", and under the score
  "N open incidents on this host are not part of the score" (also under a score with losses). The
  network's panel with every scored host at 100 says how many incidents are open beside the score.
  "How it is calculated" says what the score leaves out.
- **FR-003** A nearby incident is a probable cause only when the two objects are related: on the same
  host; one depends on the other, directly or through a chain (either way); or they depend on a common
  object (a hypervisor, a network path) and one of the two is a host's own object, the failure a shared
  parent explains. Two failures inside two machines that both answer are not related by what is under
  them, and an object with no path to the other is not related at all. The dependency rule (a parent or
  hypervisor down) is unchanged.
- **FR-004** The overview's host row carries in `alerts` every open incident of its threshold series,
  whatever the series' state at that instant, and its own open incident while the host is up. A host
  down or impacted says so by its state, so its own incident is not repeated there.
- **FR-005** The hosts list puts such a host among what needs attention, with a badge in the colour of
  the incident's severity: "Answering, its incident still open" for its own.

## Decision taken (#313)

The score stays what spec 076 made it (availability, latency, temperature, and 0 when down): adding
open incidents to it would be the second set of weights spec 076 refused. What changes is that the
score never reads as "nothing wrong" while something is open: the answer carries what it leaves out,
and the screen says it.

*Replaced by spec 100 (#328): a host with open problems does not read 100; open incidents cost points,
and the sentences of FR-002 are gone.*

## Success criteria

- **SC-001** In the demo, docker1's health no longer says "Nothing lost." while it has open incidents,
  and the answer lists them in `open`.
- **SC-002** In the demo, the container gone on docker1 has no candidate from git1; the dependency and
  shared-path cases still give theirs (table tests).
- **SC-003** In the demo, sensor1 with its unstable incident is among the hosts that need attention on
  the hosts list, as it is among the alerts of the overview.

## Tasks

- [x] T001 FR-001: `openBeside` in `internal/api/healthscore.go`, `HostScore.Open` in
  `internal/healthscore/score.go`; tests `TestOpenBeside`, `TestHealthScoreSaysWhatIsOpenBeside`
- [x] T002 FR-002: `noLossesKey`, `openBeside` in `health-score.ts`, used by `HealthScore.tsx`; texts in
  both languages; `health-score.test.ts`
- [x] T003 FR-003: `graph.related` in `internal/cause/rules.go`, used by `nearby`;
  `TestNearbyNeedsARelation`, `TestNearbyByGraphDistance` updated (the unrelated host is no longer a
  candidate)
- [x] T004 FR-004: `hostAlerts` in `internal/api/live.go`; `TestHostAlertsWhileUp`,
  `TestOverviewUnstableHostOnItsRow`
- [x] T005 FR-005: `alertName` moved to `hosts-data.ts`, null for the host's own incident, worded by
  `Hosts.tsx`; `hosts-data.test.ts`
- [x] T006 Proof from the demo for each of the three

## Review round

An independent review raised five points, each checked in the code.

- **Shared parent, host that answers: not a defect, no change to the rule.** A host's own incident
  that sits in the 10-minute window opened because that host stopped answering at that moment (the
  reason is the ping's or the agent's silence); whether it answers now does not change that it failed
  8 minutes before the new one. `TestNearbyNeedsARelation` now records that reason on the host-side
  incident, so the cases named "stopped answering" say it.
- **Root missing from the graph: real, narrow.** An incident from the last 10 minutes on an object the
  inventory no longer has (a container pruned, an agent removed since it closed) had no host, so its
  host's other incidents were not related to it. `hostOf` now reads the host the key names
  (`container:<host>/<name>`, `agent:<host>`, `docker:<host>`) for an object the graph does not have.
  The opening's own root is always in the graph: the engine closes an open incident whose root is gone.
- **Down but not yet confirmed: real, transient.** A host down without an incident of its own (waiting
  for its confirmation) had the parent's incident, which holds its checks impacted, listed as beside
  its score. `openBeside` now counts it as what explains the outage, only while the host has no
  incident of its own. An incident rooted on one of its own objects stays beside the score.
- **Empty badge: real.** `alertName` returned "" for an incident whose `root_name` was empty; it now
  falls back to the root key.
- **Restart window of a threshold incident.** Measured in the code and in `TestResume`: the first
  evaluation runs at start, and each series it returns is given to the engine with its host, so the
  window is one evaluation. A series that does not return closes as "no data" after `max(for, interval)`.
  Unbounded only for a series held by its guard (Docker down on its host), always a package
  threshold, whose coded name carries the host: `Resume` now gives the engine that node at once.
  Left: a plain-named custom threshold (`name · host · labels`) has no reliable host in its name, but
  it is never held, so it waits one evaluation. Giving it a host for good would need the host stored
  with the incident (a column on `incidents`, written when the series opens): a schema change.
