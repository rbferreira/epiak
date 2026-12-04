# How long data is kept

You set two numbers (`PATCH /api/v1/settings`):

| Setting | Default | Range |
|---|---|---|
| `raw_retention_days` (D) | 15 | 1 to 90 |
| `total_retention_days` (R) | 1825 (five years) | D to 1825 |

Samples are kept as collected for D days. After that, detail fades in steps: 1 minute, 5 minutes,
15 minutes, 30 minutes, 1 hour, 2 hours, 4 hours, 8 hours, 1 day. With the defaults:

| Age (days) | Resolution |
|---|---|
| 0 – 15 | as collected |
| 15 – 26 | 1 min |
| 26 – 44 | 5 min |
| 44 – 74 | 15 min |
| 74 – 127 | 30 min |
| 127 – 216 | 1 h |
| 216 – 368 | 2 h |
| 368 – 628 | 4 h |
| 628 – 1070 | 8 h |
| 1070 – 1825 | 1 day |

Each step keeps the minimum, maximum, sum and count of gauges, and the increase and last value of
counters. So peaks stay visible and totals stay exact at any age: `max_over_time` over a day three
years ago returns that day's real peak, and `increase` returns the real growth, counter resets
included. Functions that need every raw sample (`irate`, `changes`, `resets`,
`quantile_over_time` and a few others) are approximate over summarized data, and the response
carries a warning saying so.

A series collected no more often than a step's resolution (every 60 s, at the 1-minute step) keeps
its samples as they are through that step.

Summaries are built every ten minutes. Nothing is deleted before its summary exists, so a delayed
job delays deletion instead of losing data. `GET /api/v1/status` shows disk use, the data held at
each resolution, and the summary job's backlog and last success.

A summary that cannot be built does not hold up the others: it is skipped, tried again an hour
later, then after twice as long each time up to once a day (and at once after a restart), and the
coarser summaries that would read it wait for it, as does the deletion of the data it is built from.
While one fails, the status lists it under `failing`, Epiak's own object "Epiak" has an incident
that names it, and Settings › Epiak itself shows "Rollup windows failing" above its budget of zero.

History (the audit log, the AI call records, and resolved incidents with their events, notifications
and knowledge links) follows the total retention, or its own `history_retention_days` from 30 to
1825 (in a configuration file, 0 means "follow the total retention", and leaving the key out keeps
the current setting). Open incidents are never deleted, and a notification still waiting to be sent keeps its incident. The agent history (reported gaps, finished action runs and finished agent updates) follows the same
setting, and a host that is removed takes its agent history with it, so a host created later under the
same name starts clean.
