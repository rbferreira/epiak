# Maintenance and availability

## Maintenance

Put a host or a check in maintenance before planned work. Everything that depends on it is in
maintenance too.

- **A switch**, on until you switch it off:
  `{"object": "host:pve1", "kind": "switch", "active": true}`, then `PATCH` with `"active": false`.
- **A window**, from a start to an end:
  `{"object": "host:pve1", "kind": "once", "starts_at": "2026-10-17T22:00:00Z", "ends_at": "2026-10-18T02:00:00Z"}`.
- **A weekly window**, on chosen days, from a time, for a duration, in Epiak's time zone (the
  `timezone` setting; the machine's zone by default):
  `{"object": "host:pve1", "kind": "weekly", "weekdays": ["sun"], "local_start": "02:00", "duration_s": 7200}`.
  It keeps its local time across daylight-saving changes.
- **A monthly window**, on a day of the month (`"month_day": 1`; 31 means the last day in shorter
  months) or on the Nth weekday (`"month_week": 2, "month_weekday": "tue"` for the second Tuesday;
  `5` means the last), from `local_start`, for `duration_s`.
- **A cron window**, the advanced option: `{"kind": "cron", "cron": "0 2 * * 0", "duration_s": 3600}`
  starts at every match of the five fields (minute, hour, day of the month, month, weekday), in
  Epiak's time zone.

Every recurring window lasts at most 7 days.

Operators and administrators manage maintenance (`/api/v1/maintenance`); every change is in the
audit log.

### From the screens

- **Put in maintenance** is the first button of a host's header and of a check's page, for
  operators. Choose 1 h, 4 h, tomorrow at 08:00, no end, or a date and time of your own; add a note
  if you like. It creates a one-off window (or a switch, for no end) from now.
- While a switch or a one-off window runs, the header says "In maintenance until …" and offers
  **End maintenance**, which ends the window now. The window stays on the Maintenance screen,
  ended, and the time it covered is still counted as maintenance in availability reports. Checks
  in a host's list show the same in their row.
- In the selection bar of the Hosts list, **End maintenance** is the counterpart of
  "Maintenance…": it ends the switches and one-off windows running on what is selected and says
  what it could not end.
- A recurring window is edited or removed on the **Maintenance** screen; **End now** there ends
  a switch or a one-off window.
- A host in maintenance because it is **On demand** and its machine is stopped has no window to
  end: it follows the machine. The header says so; turn On demand off to watch it while stopped.

During maintenance:

- no incident opens for an object in maintenance, nor for what depends on it, nor for an On-demand
  host that is off: it is not recorded as an incident and nobody is told. The state series still
  records the time as maintenance, so availability reports are the same;
- when the maintenance ends (the window is over, you ended it, or the On-demand host is on again)
  and the object is still failing, an ordinary incident opens then, and is notified as any other;
- an incident that was already open when the maintenance began is not touched: the problem
  predates it. It keeps its conversation: its resolution is notified, and it gets no reminders
  while the window lasts.

**On demand** works on any host. A host that is On demand and off is silent through everything that
belongs to it: its ping, its agent, its checks, its limits, its containers, its ports and its
firewall. Marking a host On demand while it is off closes what is open on it, and so does the
machine switching off later: each incident's closing says "closed, the host was set to On demand",
and its page names who marked it. When the machine is on again everything is watched as usual; an
agent still silent a minute after the machine answers opens an incident. On a host a reader
(Proxmox VE, Coolify or a plugin) reads, the reader tells Epiak when the machine is running; on a
host with no reader, "off" means only that its host check does not answer, so a real failure of the
machine is not reported either (and a host with no host check cannot use On demand).

Some incidents stand for something that **happened** rather than a state: a container updated to a
new image, a program killed for lack of memory, a restart without a clean shutdown, a firewall that
changed or lost protection, a new port reachable from other machines. They stay open for a while so
they are seen, then close as **noted**, never as "back to normal".

## Availability reports

```sh
curl "https://epiak.example.com:8443/api/v1/availability?host=web1&from=2026-09-01T00:00:00Z&to=2026-10-01T00:00:00Z" \
  -H "Authorization: Bearer $TOKEN"
```

Use `host=<name>` for a host (its ping), or `check=<id>` for a check. The answer has:

| Field | Meaning |
|---|---|
| `availability_percent` | up ÷ (up + down) |
| `up_s`, `down_s` | time up and down, in seconds |
| `maintenance_s` | time in maintenance |
| `no_data_s` | time Epiak did not check: it was not running, or the check did not exist yet |
| `away_s` | the part of `no_data_s` in which Epiak itself was not running, from when the check existed |
| `absences` | the times Epiak was away in the period, newest first: `start`, `end`, `how` (`clean`, `unclean`, `found`) and `down` |
| `epiak_host` | the host is Epiak's own: its agent runs on the machine Epiak runs on |
| `incidents` | the incidents of the period |

By default, time in maintenance is left out of the percentage and reported apart; with
`include_maintenance=true`, failures during maintenance count as downtime like any other. Time
without data never counts as up or down.

### Time not measured

While Epiak is not running it measures nothing, so that time is **not measured**: not up, not
down, and never in the percentage. Epiak knows when it was away: every start records the time
since the run before it stopped cleanly (an upgrade, a restart by a person) or was last known
alive (a crash, a kill, a power cut). For the times before it kept that record, the first start
of a version that keeps it looks once over the data it still has at full detail and records each stretch of more than 2 minutes in which no
check has a result.

On the Availability screen, a row with time not measured shows it as a mark, "Not measured for
3 h 12 min", that opens to the stretches. Such a row is never folded under "N hosts with no
outage": it goes to "N hosts with no outage seen, not measured for part of the period". The
head of the report says once how long Epiak was away in the period, in how many stretches. The
CSV has the seconds in `away_s`.

**Epiak's own host** is the host whose agent runs on the same machine as Epiak; its page says
"Epiak runs here". For that host alone, a time away that did not end with a clean stop counts as
**down**, with an outage in the list ("Epiak's machine went off without a clean shutdown"): the
machine went off, and Epiak is the witness that came back. The hosts beside it were probably off
too, but Epiak did not see it, so for them it stays not measured. Nothing here opens an incident
or sends a message.

Availability is exact at any age: it is computed from sums that the long-term history keeps
exactly, however coarse the stored resolution has become.
