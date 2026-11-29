# Research: Checks and Incidents

Implementation choices for spec 002. Each one: decision, rationale, alternatives considered. The
ADRs listed in the spec are not re-decided here.

## R1. Packages and import boundaries

**Decision**: new packages, each with one job:

| Package | Job |
|---|---|
| `internal/inventory` | hosts, checks, dependencies, maintenance windows: storage, validation, the dependency graph |
| `internal/probe` | one function per check type: run once, return up/down, latency and a reason |
| `internal/checks` | one loop per check: schedule, retry until confirmed, write series, report results |
| `internal/incident` | the incident engine: state per object, incidents, impacts, flapping, reminders, maintenance |
| `internal/thresholds` | threshold definitions and their evaluator |
| `internal/notify` | channels, templates, rendering, the delivery queue, Telegram and webhook senders |
| `internal/sla` | availability reports |

No new module dependency except `golang.org/x/net` (ICMP, BSD-3-Clause, already in the module
graph) and the standard library's `time/tzdata`. The Prometheus library stays inside `store`,
`query` and `collect`: thresholds and reports go through `internal/query`, which gains a typed
`Vector` call so callers never touch the library's types.

**Alternatives**: one large `alerting` package (rejected: the engine must be testable without
network or HTTP); a third-party Telegram client (rejected: the Bot API calls needed are five plain
HTTPS requests).

## R2. Object identity

**Decision**: every monitored thing has a key `kind:id` and a display name.

| Kind | Key | Display |
|---|---|---|
| host | `host:<name>` | host name |
| check | `check:<id>` | `<host>/<check name>`, or the check name when standalone |
| TLS expiry notice | `check:<id>/notice` | `<host>/<check name>` |
| micro-outages | `check:<id>/blips` | `<host>/<check name>` |
| collection target | `target:<name>` | target name |
| threshold series | `threshold:<id>/<hash of series labels>` | threshold name, host and the labels that tell series apart |
| Epiak itself | `epiak:<problem>` (`backup`, `rollups`, `channel/<name>`) | "Epiak" plus the problem |

A host's state is the state of its host check: the ping check created with it, or another of its
checks chosen by the administrator. That check's failures are reported as the host's.

## R3. Dependencies

**Decision**: edges point from an object to the hosts it depends on.

- Automatic: a check, a target attached to a host, and a threshold series collected from such a
  target depend on that host. The host check is the host itself.
- Declared: a host or a standalone check lists the hosts it depends on (`depends_on`). Declaring
  dependencies on hosts only covers the ADR's examples (host on switch, switch on router, external
  site on the router) and keeps the graph small and checkable.
- Cycles are refused at write time with a depth-first search over the host graph, inside the same
  transaction; the error names the cycle.
- Removing a host removes it from every `depends_on` in the same transaction and records each
  change in the audit log.

**Alternatives**: arbitrary object-to-object edges (rejected: rarely needed, harder to explain and
to keep acyclic).

## R4. Running checks

**Decision**: one goroutine per enabled check, spread over the interval like collection loops.

- After a failure the check re-runs every `retry` (10 s, or its interval if shorter) until it
  succeeds or the confirmation time passes; then back to its interval.
- Ping uses unprivileged ICMP sockets (`udp4`/`udp6`, Linux `net.ipv4.ping_group_range`), and
  falls back to a raw socket when the process holds `CAP_NET_RAW` (a capability on the binary, or
  root in a container). When neither is allowed, the reason says so and names both fixes. Epiak
  never needs to run as root for ping.
- DNS uses the standard resolver, with a custom dialer when a server is given. Record types: A,
  AAAA, CNAME, MX, NS, TXT, PTR, SRV. The expected answer matches if any returned value equals it
  (names compared without case and trailing dot).
- HTTP(S) uses a per-check client: method, headers, body, expected status ranges (`200-299` by
  default), expected content as a substring or a regular expression over the first 1 MiB,
  redirects followed or not, basic or bearer authentication (secret sealed like target secrets),
  custom CA or explicit skip-verify.
- TLS dials, verifies the chain against the system roots or the custom CA, and reads the leaf's
  expiry. Inside the alert period, or invalid, the check is down. Inside the notice period a
  separate Info object (`check:<id>/notice`) fails, so the notice is recorded without changing the
  check's own state.

## R5. Check data in the time-series storage

**Decision**: each scheduled run writes three samples; retries write nothing.

| Series | Value | Use |
|---|---|---|
| `epiak_check_up{host, check, type}` | 1 or 0 | graphs, PromQL |
| `epiak_check_latency_seconds{host, check, type}` | latency | graphs |
| `epiak_check_seconds{host, check, type, state, maintenance}` | the interval in seconds, on the series matching the current state | availability |

`state` is `up` or `down`, `maintenance` is `true` or `false`; only the matching series gets a
sample. Availability is `sum_over_time` of the `up` series divided by the sum of all four, which
is time-weighted (intervals may change), exact over rollups (the `sum` stat), and splits
maintenance out without another store. "No data" is the period minus the observed seconds.

**Alternatives**: counting `epiak_check_up` samples (rejected: retries and interval changes skew
counts); computing availability from incident times (rejected: incidents measure notifications,
not results, and do not know about runs during maintenance).

**Spec 001 defect found**: over rollups, `count_over_time` counts buckets and `avg_over_time`
averages bucket averages. Both are fixed first (task T001): the query planner rewrites them to
read the `count` and `sum` stats and sum them, as ADR-0010's table intends. A test now covers both.

## R6. The incident engine

**Decision**: a single-threaded state machine behind a mutex, driven by four inputs:
`Observe(key, failing, reason, at)`, `Acknowledge`, `Tick(now)` (every 5 s from the clock) and
`Reload` (inventory, maintenance or settings changed). It writes incidents in SQLite in the same
transaction as the deliveries it queues, so a crash never leaves an incident without its
notification or the reverse.

Rules, in order, when an object becomes failing:

1. If any ancestor has an open incident, the object joins it as impacted (the oldest such
   incident when several).
2. (Clarified.) When a check of a host fails for the first time, the scheduler runs the host check
   at once, out of schedule, and keeps it on the retry cadence while it fails. If an ancestor is
   failing but not yet confirmed, the object waits; it joins the ancestor's
   incident when that opens, or opens its own when the ancestor recovers.
3. Otherwise it opens its own incident. Open incidents of its descendants are merged into it: they
   resolve with the reason "merged", their Telegram message is edited to say so, and their objects
   become impacted.

When a root recovers, its incident resolves and every impacted object still failing goes through
the same rules again, once it has failed for its confirmation time after the recovery: its last
results date from the outage, and a guest still booting when its node is back is not yet a problem
of its own.

**Quiet dependents** (clarified): targets and threshold series follow rule 1 without being added to
the impacted list: while an ancestor's incident is open they are held, unlisted, and re-evaluated
when it resolves.

**Flapping** (clarified): the engine counts, per check, incident openings and closings in a
sliding window. The change that reaches the threshold (4 in 30 min) is notified as "unstable"
instead of as an opening or a resolution, and the incident stays open as unstable; later changes
are timeline events only. After the quiet time (30 min) without a change, an unstable incident
resolves with a summary if the check is up, or becomes a normal open incident if it is down.

**Micro-outages** (clarified): a failure that recovers before the confirmation time is counted per
check in its own sliding window. At 15 in 30 min the object `check:<id>/blips` fails with severity
Medium, its reason naming the count; it recovers after 30 min without a short failure. It is a
separate object, so the check's own state and incidents are unchanged.

**Reminders**: due when `now - max(opened, last reminder) ≥ interval` for Critical and High,
unacknowledged, notified, not unstable, not in maintenance, and the check's switch on.

**Maintenance**: an object is in maintenance when it or any ancestor has an active window. An
incident opened in maintenance is recorded with `maintenance` set and not notified; when its
maintenance ends and it is still open, the opening is notified then. Resolution of an incident
that was already notified is always notified, so a thread never stays open.

**Restart**: open incidents are loaded at start. The first observation of each object decides:
still failing keeps the incident without notifying again; recovered resolves it. An object that no
longer exists closes as "object removed".

## R7. Thresholds

**Decision**: a threshold is a PromQL expression that returns one value per series, a comparison
(`>` or `<`), a value, a unit (`percent` or other), a duration, an optional margin override and a
severity. The evaluator runs every threshold every 30 s with an instant query. Per series it keeps
"pending since"; past the duration it observes the series as failing; a failing series recovers
when the value crosses back past the threshold by the margin (2 points for `percent`, else 2% of
the value). A series missing for longer than the duration recovers with the reason "no data".

Definitions are written by the monitoring packages (spec 005) through a Go call; the API only lists
them and changes value, duration, margin, severity and enabled. Each keeps its shipped defaults so
"restore default" is possible.

## R8. Notification delivery

**Decision**: a persistent queue in SQLite (`deliveries`), one sender goroutine per channel,
processing in order.

- Retries: 5 s, 15 s, 1 min, 5 min, 15 min, then every 15 min until one hour after creation; then
  `failed`. Pending deliveries resume after a restart.
- A channel whose deliveries keep failing for 10 minutes raises the Epiak incident
  `epiak:channel/<name>`, which notifies through the other channels; it resolves at the next
  success.
- Telegram limits: one message per second per chat, and one every 3 s in groups (Telegram allows
  about 20 per minute there); a `429` waits for `retry_after`.

## R9. Telegram

**Decision**: the Bot API over HTTPS, plain text (no parse mode, nothing to escape).

- Opening: `sendMessage` with an inline keyboard: "Open in Epiak" (URL button, only when the public
  address is set) and "I'm on it" (callback data `ack:<incident id>`).
- Reminder and resolution: `sendMessage` with `reply_parameters` pointing at the original message,
  whose id is stored per incident and channel.
- Resolution and acknowledgment edit the original with `editMessageText`; the edit drops the "I'm
  on it" button once acknowledged or resolved.
- Button presses arrive by long polling `getUpdates` (50 s), one poller per bot token, so nothing
  on the Internet reaches Epiak. A press is accepted only when the message's chat is a configured
  chat of that bot; it is answered with `answerCallbackQuery` in the channel's language.
- A bot used by another program that also polls, or has a webhook, conflicts (`409`); the channel
  shows that error. The guide says to use a dedicated bot.
- The API base URL is a setting of the sender, so tests run against a fake server.

## R10. Webhook

**Decision**: one `POST` per event with a JSON body (contracts/webhook.md). Headers:
`X-Epiak-Event`, `X-Epiak-Delivery` (the delivery id, stable across retries) and
`X-Epiak-Signature: sha256=<hex HMAC-SHA256 of the body with the channel secret>`. Any 2xx is
success; 10 s timeout. The secret is always generated (32 random bytes, base64url) and shown once,
at creation or when regenerated (clarified).

## R11. Message templates

**Decision**: `{variable}` substitution over a fixed list (contracts/templates.md), not a template
language: safe to edit from the UI, impossible to make loop or fail at send time. Unknown
variables are refused when saved. Defaults live in the locale catalogs, so they are translated
like any other string; a channel stores only its overrides. The renderer enforces the first-line
rule: when the first line passes 64 characters, the impact part is dropped first; if still too
long, the text after the object name is cut with "…". The object name is never cut.

## R12. Time zone and recurring windows

**Decision**: a `timezone` setting (IANA name), defaulting to the machine's zone; the binary
embeds `time/tzdata` so a minimal container still knows every zone. Weekly windows store weekdays,
a local start time and a duration, and are expanded in that zone, so 02:00 stays 02:00 across
daylight-saving changes (a start time that does not exist that day moves to the next valid
minute).

Monthly windows (clarified) start on a day of the month, the last day when the month is shorter, or
on the Nth weekday (5 meaning the last). Cron windows, the advanced option, start at every minute a
standard five-field expression matches (lists, ranges and steps; day of month and weekday combine
with "or" when both are restricted), in the configured zone; Epiak parses them itself rather than
adding a dependency. Every recurring window lasts its duration, at most 7 days.

## R13. Availability reports

**Decision**: `internal/sla` runs two instant queries over the period (`sum_over_time` of
`epiak_check_seconds` by `state` and `maintenance`) through the query engine, and lists incidents
from SQLite whose root or impacted objects include the check or host and overlap the period. With
maintenance excluded (the default), availability is up ÷ (up + down) outside maintenance; with it
included, over all four series.

## R14. Epiak's own problems and lifecycle

**Decision**: a watcher reads, every minute, the automatic backup's last result and the rollup
status, and observes `epiak:backup` and `epiak:rollups`. Lifecycle messages are queued as
deliveries without an incident: at start (after channels load) "started" or "restarted
unexpectedly", and on an intentional stop "stopping", which the shutdown waits for, for at most
10 s.

## R15. Collection failures

**Decision**: the collection manager gains a result callback. A target attached to a host is
observed as failing once it has failed continuously for the confirmation time (60 s), and recovers
at the first successful collection. The built-in `epiak` target is not observed.

## R16. Benchmark

**Decision**: the ADR-0011 load generator also serves TCP and HTTP endpoints, and the standard
profile adds 500 hosts × 5 checks (ping on loopback addresses, TCP, two HTTP, DNS against a local
answer) at 30 s, plus the incident storm: a host with 50 dependents going down and back every
10 minutes. The report adds incident write latency and notification queue depth.
