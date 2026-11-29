# The health report and the weekly check-up

Two messages that arrive by themselves, both **off until you switch them on**, in
**Settings › Health report**. Each goes to a notification channel you choose, or is only kept as a
page under **Reports** (`/reports`) when you choose none.

## The health report

Pick how often (every day, week or month), the time of day in Epiak's time zone, and for weekly or
monthly the weekday or the day of the month (1 to 28). At that time Epiak builds the report of the
period that just ended and sends it. It holds:

- incidents opened, the time down, and the objects that failed most;
- who took the incidents, and how many nobody took;
- what is still open now;
- intermittence: objects whose fix did not hold within a day;
- each host's availability (maintenance left out, as everywhere), the lowest first;
- the check-up below, as the last section (you can leave it out).

The figures come from the same data as **Insights** and **Availability**; no model writes any of them.
Switching the report on starts from that moment: nothing is built for the past. After an outage only
the latest due report is built, not the ones in between.

**Leaving things out.** List host names, or `key=value` labels, to leave out of the report, for
example the test environment. Epiak's own objects stay.

## The weekly check-up

Every Monday at the time you choose, one message about what is about to become a problem. Each item
appears only when Epiak already has the data; an empty item is left out, and with nothing to say the
message says so in one line.

| Item | When it is listed |
|---|---|
| Certificates | a TLS check's certificate expires within 30 days (or has) |
| Disks | a filesystem is over 90 % used, or the last seven days say it will be full within 30 days |
| Proxmox backups | a guest has no backup for more than 8 days |
| Disabled checks | a check is switched off |
| Forgotten maintenance | maintenance with no end (or a long one) has been on for more than 7 days |
| Agents | an agent runs another version than the server |

The thresholds are fixed. **Failing** Proxmox backups are read as *no backup in 8 days*: that is what
the reader keeps.

## A summary by a model (optional)

With an AI provider set and **Health report summary** switched on in **Settings › AI**, a model writes
a short summary on top of the report, from the report's figures. **Preview** there shows exactly what
would be sent. Without it nothing changes, and a failed or slow call never holds the report back: it
goes out without the summary after a few minutes at most. The check-up on its own never calls a model.

## On demand

**Settings › Health report › Build one now** builds the report or the check-up for the last full
period so you can see it. It is kept like the others, and sent only if you ask.

## In a file

The settings are in the configuration file under `health_report:` (left out while everything is off),
with channels named, and in the backups. Each message is also a webhook body with `event` set to
`report` or `checkup`, the whole message in `text`, and no `incident`.
