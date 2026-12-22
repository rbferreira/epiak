# Feature Specification: Health Score

**Feature Branch**: `health-score`

**Created**: 2026-11-20

**Status**: Draft

**Input**: Issue #263: a score from 0 to 100 per host and one for the whole network, at the top of
the Overview and on each host's page. The maintainer's warning: a badly calibrated score misleads
more than it helps, so the math is open: the screen shows where every lost point came from.

**Decisions this spec builds on**: spec 002 (availability, `epiak_check_seconds`), spec 013
(temperature, `node_hwmon_temp_celsius`), spec 020 (disabled hosts), #259 (an on-demand host that
is off is in maintenance, raises nothing), DESIGN.md §2 (color only on what is open now). No new ADR:
it is a read over figures Epiak already keeps.

## The formula

A host starts at 100 and loses points. Each loss is rounded to a whole number on its own and the
score is 100 minus their sum, so what the screen lists always adds up to what the score says.

| Part | Reads | Loses | Full loss at |
|---|---|---|---|
| **Down now** | the host's state: down, or impacted by an open incident above it | everything: the score is **0** | |
| **Availability** | the host check's `epiak_check_seconds` over the last 24 h, time in maintenance left out (as `GET /availability` does) | `50 × (100 − availability%) ÷ 5`, up to 50 | availability ≤ 95% |
| **Latency** | the **median** of the last 1 h of `epiak_check_latency_seconds` of the host check against its **median** over 7 days; successful runs only | `20 × (ratio − 1.5) ÷ 2.5`, from 0 to 20 | ratio ≥ 4 |
| **Temperature** | the hottest `node_hwmon_temp_celsius` of the host itself, **averaged over 5 minutes** | `20 × (°C − 85) ÷ 10`, from 0 to 20 | ≥ 95 °C |

- A figure that is not known costs nothing: no host check, no run in the window, no sensor. A score
  never invents a loss. The same for what there is too little of (below).
- **Availability needs an hour observed.** With less than 3,600 s of the host check up or down in
  the 24 h, there is no availability figure and it costs nothing: a host seen for 20 minutes whose
  first runs failed is not 50 points down.
- **Latency needs enough to be "now" and "usual".** "Now" needs at least 20 of the last 60 minutes
  with a successful run; "usual" needs at least 72 hours (three days) with a successful run in the
  last 7 days. Both count successful runs only. Median, not mean, for both: one slow ping does not
  cost points for an hour.
- Latency counts only runs that succeeded: a failed run's latency is its timeout, and what is down
  is already paid for by availability and by "down now".
- **The ratio is taken against the usual or 5 ms, whichever is larger**: 0.2 ms against 0.8 ms is
  noise, not a slow host. The loss shows the figure it used: when the minimum applies, the line says
  "latency 6× the 5 ms minimum (30 ms; its usual is lower)", so ratio, value and usual always agree.
- **Temperature limits are the Linux package's own** (`temperature_high` 85 °C, `temperature_critical`
  95 °C), as a 5 minute average like those thresholds look at. A host with limits of its own
  (an override per host) is **not followed**: reading each host's effective thresholds is not cheap
  and the score would then depend on a configuration the screen cannot show.
- Temperature is the host's **own** sensors. A guest does not lose points for the heat of the
  machine under it (spec 013 shows that heat on the guest's page, but the heat is the machine's, and
  counting it for every guest would count it many times in the network's score).
- **No score** (shown as "–" with the reason): a host in maintenance, a disabled host, and a host
  with no state yet. An on-demand host that is off is in maintenance (#259), and the time it was off
  is **written as maintenance** by the check loop (`Engine.Excused`), so it is also out of the 24 h
  of availability, of the next day's too, and of `GET /availability` and the SLA. **From this release on**
  the off time of an on-demand host is counted as maintenance in `GET /availability` and the SLA
  (it was counted as down time before); samples written before keep the label they were written
  with. A reader may vouch for the machine for minutes after it last saw it running, so for an
  on-demand host, and for what depends on it, a failure the engine has not confirmed yet is excused
  too: those first failing runs are the machine going off, not an outage. A failure that lasts past
  the confirmation is monitored, and is not excused.
- Open threshold incidents of a host (disk full and the like) are **not** a part of the score, on
  purpose: they are on the page and in the alerts, they can be many, and the thresholds are the
  administrator's own, so a part for them would be a second set of weights on top of the
  administrator's. A host whose problem is bad enough to be an outage is already scored by "down now"
  and availability. *Replaced by spec 100 (#328): open incidents cost points by severity.*

**The network** is the mean of the hosts' scores that exist, weighted by the severity of each
host's host check: critical 4, high 3, medium 2, info 1, **rounded down**: a network with any host
below 100 is never shown as 100. A host **without a host check weighs medium (2)**: it has no
severity of its own to read, and medium is the middle of the scale, neither a host that matters most
nor one that matters least. (The incident engine treats such a host's own object as critical when it
raises an incident; that is about who is woken, not about how much a host weighs in an average, and
a host the maintainer has not given a check to is better counted as middle than as the most
important.) The answer lists the three hosts that cost the network most, each with its share:
`weight × (100 − score) ÷ total weight`; the shares of all hosts add up to 100 minus the mean before
it is rounded down. A share under 0.1 is written with three decimals, so a network below 100 always
names who cost it, and never as "−0". A network with no
scored host has no score.

**What could not be read is said, not hidden.** Only availability is required. If the latency or
the temperature cannot be read (a week of history too heavy for a small machine, a failing store),
that part costs nothing, it is written to the log, and the answer's `partial` names it
(`latency`, `temperature`); the screen says "latency not counted". A score never goes up in silence.

**Cost.** The week of latency is the expensive read: it is kept for an hour on its own; the day of
availability, the hour of latency and the temperature are kept for a minute; the state is read at
every request. One refresh runs at a time, detached from the request that started it, with its own
time limit; a result that failed by running out of time is not kept (the query layer reports that
as an error of kind timeout or unavailable, which is what is looked for, not the context's own
error), and the week that ran out of time is left alone for two minutes. A failed availability read
is remembered for 10 seconds, so a store that is down is not asked again by every request. A request
waiting for the refresh in progress leaves when its own context ends. Figures are fresh while less
than their time has passed, so a clock that stands still or steps back does not read again.

**Slow checks.** The latency expressions look at the series one instant at a time, and an instant
sees only the last 5 minutes. Each selector is wrapped in `last_over_time(…[15m])`, so a host check
that runs every 10 minutes has a latency; a check slower than every 15 minutes has none, which costs
nothing (no figure). A query that fails is not the same as a check with too few samples: it is
logged and named in `partial`.

## User Scenarios & Testing

### User Story 1 - One number for the network (P1)

1. **Given** hosts with scores, **When** I open the Overview, **Then** under the counters a "Network
   health" panel shows the network's score, the hosts that cost it most (each with its share, its
   own score and its largest loss) and how many hosts are left out.
2. **Given** a "How it is calculated" disclosure, **Then** it states the formula in words.
3. **Given** every scored host at 100, **Then** the panel says so and names nobody.
4. **Given** no host with a score, **Then** the panel shows "–" and says why.
5. **Given** a part that could not be read, **Then** the panel says it was not counted.

### User Story 2 - One number for a host, with its arithmetic (P1)

**Given** a host's page, **Then** its header has a "Health" cell: the score and a line per loss,
"−19 availability 98.1% in 24 h", "−12 latency 3× its usual (30 ms against 10 ms)", "−14 temperature
92 °C"; a host that is down says "−100 down now"; a host with no score says why.

### User Story 3 - Nothing is colored (P1)

The score is in the strong gray, never a severity color: color means a problem that is open now
(DESIGN.md §2), and a low number is not an alert. A score opens nothing and notifies nobody.

### User Story 4 - For an assistant (P3)

The MCP server has a read tool, `get_health_score`, over the same route.

## Requirements

- **FR-001** `GET /api/v1/health-score` returns `{ network, hosts, partial, at }`
  (contracts/rest-api.yaml); any signed-in reader; panel sessions are refused.
- **FR-002** The state is read at every request; the figures read from the series are reused as
  described under Cost.
- **FR-003** The formula is in `internal/healthscore` and is pure: the figures come in, the score
  and its losses go out.
- **FR-004** The screen's texts exist in English and Brazilian Portuguese.
- **FR-005** The check loop writes as maintenance the time of a host in maintenance **or** an
  on-demand host that is off (`Engine.Excused`), so availability, here and in `GET /availability`,
  leaves it out.

## Acceptance scenarios (tests)

`internal/healthscore/score_test.go` (formula, fixed inputs):

- nothing known: 100; down: 0 with one loss "down" of 100; impacted: the same;
- maintenance, disabled, no state: no score and a reason;
- availability 100%: 0 points; 98.1%: 19; 95% and 40%: 50;
- latency 1.5×: 0; 3×: 12; 4× and 40×: 20; a usual under 5 ms is read as 5 ms and the loss shows
  the 5 ms with `floor` set, the ratio equal to value over usual; one figure alone costs nothing;
- temperature 85 °C: 0; 90 °C: 10; 95 °C and above: 20;
- the three together: the losses add up to 100 minus the score;
- the network: weighted mean rounded down (99.9 is 99, never 100), hosts left out counted, the three
  that cost most in order with their shares, a share of 0.0 not listed; nobody scored: no score; all
  at 100: nobody named.

`internal/healthscore/compute_test.go` (a fake querier): the host check's series only (another check
of the same host is ignored), the "now" and the history rules, the queries asked, the figures kept
for their time (a minute, an hour), a failing latency or temperature query costs the figure, is
logged and is named in `partial`, a failing availability query fails the answer, a cancelled request
does not spoil the read, a result that ran out of time is not kept, check names quoted.

`internal/healthscore/data_test.go` (the real query engine over real series): the label matching of
`and on (host, check)`, the subqueries, availability with a maintenance hour and a service's seconds
left out, latency in seconds with failed runs excluded from "now" and "usual", the 5 minute
temperature, a host with one day of data having no latency figure, a host with no series.

`internal/incident/disabled_test.go`: `Excused` is true for an on-demand host that is off and for its
checks, false for an ordinary host that is down, and false again once the on-demand host answers.

`internal/api/healthscore_test.go`: no state: no score; all up: 100; a host that goes down is 0 on
the next request, without waiting for the minute the figures are kept, and is the network's worst; a
disabled host, a host in maintenance and an on-demand host that is off are left out; a viewer reads
it, a signed-out client and a panel session do not.

`web/app/src/routes/health-score.test.ts`: the words of each loss, including the minimum.
