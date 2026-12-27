# Incidents and notifications

One problem makes one incident, and one conversation in your chat. Epiak follows what depends on
what, so a host outage is one message listing what it took down, not one message per service.

## Dependencies

- A check, a collection target and a threshold on a host depend on that host. This is automatic.
- Any host or check can depend on any other host, check or target: `"depends_on": ["switch1"]` for
  a host, `"check:12"` for a check (by its id), `"target:node-exporter"` for a target. A switch can
  depend on the router, a server on the switch, and an application's check on the database's
  check, even on another host. In the host and check forms, type to search among all of them.
  A check that belongs to a host still depends on that host as well. A dependency that would
  make a cycle, whatever it goes through, is refused, and the error names the cycle. Removing
  an object removes the dependencies on it. A host depending on another host's own "is it up"
  check is the same as depending on the host.

### Suggested from traffic

A host with an agent also tells Epiak which machines it opens connections to: every minute the agent
reads `/proc/net/tcp` and `tcp6` (no extra privilege), keeps the established connections to a port
it does not listen on, and reports the aggregate by remote address and port every ten minutes.
When that address is the *address* of another host, the first host's page shows "web-01 talks to
db-01 on port 5432: add the dependency?" with **Add dependency** (an admin; recorded in the audit
log as a change to the host, with `source: traffic`) and **Dismiss** (that pair is not suggested
again). Nothing is added without the click.

Only hosts whose address is an IP address are matched, and only what the agent sees at its
once-a-minute reading. Nothing is suggested for a dependency you already have, for one that would
make a cycle, or for an address two hosts share. Agents of older releases report nothing.

When a host has an open incident, failures of what depends on it join that incident as
**impacted**. When it comes back, what depends on it has **three minutes** to come back too (or its
own confirmation time, if longer) before its failure counts, so a virtual machine still starting
after its node returned is not reported as a problem of its own. Each level counts from the return
of what it depends on: the machine from its node, a service from its machine. The same holds when
the parent failed too briefly to open an incident, as a node that restarts in under a minute does.

A machine whose agent says it is shutting down is shown as **Restarting** (or **Shut down by
command**, when it was turned off) and the Overview says it in one line. Nothing alerts for it, or
for what depends on it, until it is back, or for 10 minutes, 3 when it was turned off. Then one
message says the restart. What does not come back in that time is an incident, as any other.

## When the network is the problem: Epiak's own path

Epiak runs its checks from one place. When the gateway or the Internet blips, every check that
leaves the server fails at once, and each would open an incident and send a message of its own.
Name the hosts that are Epiak's own way out in *Settings → Server → Alerts → Epiak's path to the
network* (`vantage_hosts` in the API and in the configuration file), for example your gateway and
a host that pings a public address such as `8.8.8.8`:

```sh
curl -X PATCH https://epiak.example.com:8443/api/v1/settings -H "Authorization: Bearer $TOKEN"   -H 'If-Match: 1' -H 'Content-Type: application/json' -d '{"vantage_hosts": ["gateway", "internet"]}'
```

From then on everything Epiak probes **from the server** (ping, TCP, DNS, HTTP, TLS and speed checks, and
the host checks of those kinds) depends on those hosts, as if you had declared it:

- While one of them is down, what fails joins its incident as **impacted**: recorded in the
  history and listed in the one message, not announced one by one. The incidents of the hosts
  themselves are announced as usual.
- When one of them is down but not yet confirmed, a failing check waits for its verdict.
- A check that fails does not open its own incident until each of those hosts has been heard from
  again after the failure (Epiak runs their checks at once for you), at most 30 seconds. A service
  failing alone with the network fine is therefore announced a few seconds later than its
  confirmation time, not at the moment it fails.
- A check that fails within a minute after one of those hosts last failed is still taken as the
  network's: if it is back by then, it leaves no incident of its own. If it is still failing after
  that, it opens its own incident and notifies as any other.

A Proxmox cluster or Coolify instance whose API Epiak cannot reach counts as probed from the server
too: its incident joins the path hosts' incident as **impacted** instead of being announced on top of
it, with the same waits (its own confirmation time is longer than 30 seconds, so it does not wait
for the path to report, but it is held while a path host has an incident or failed in the last
minute).

Not affected: what an agent reports, thresholds, collection targets,
the checks of the named hosts themselves, and the hosts upstream of them (a switch the gateway
depends on). Give the checks of the named hosts a short confirmation time (shorter than the
checks that depend on them), or they are only seen after the others. Names that are not hosts are
ignored. Empty, the default, changes nothing.

## What you receive

Channels are Telegram chats, webhooks, email, ntfy, Discord and Slack (see below). By default every channel receives every notified event; [routing rules](#routing-and-on-call-who-is-told) can send each event only to some of them.

| Severity | Opening and resolution | Reminders while open |
|---|---|---|
| 🔴 Critical | yes | every 30 min |
| 🟠 High | yes | every 2 h |
| 🟡 Medium | yes | no |
| 🔵 Info | no (shown in Epiak only) | no |

The first line of each message says how bad, what and how much, so the phone preview alone is
enough: `🔴 The host pve1 is down · +10 affected`. On Telegram, reminders and the resolution are replies to
the first message, and the first message is edited to show the resolution and its duration.

**"I'm on it"** stops the reminders and shows who took the incident. Operators and administrators
use it in Epiak; on Telegram, only operators and administrators who linked their Telegram account
(see Telegram below) can press it, and the incident and the audit log name their Epiak user. An
installation upgraded from an older version keeps letting anyone in a configured chat press it,
under their Telegram name, until an administrator turns the switch on. Either way a press acknowledges
only an incident whose message went to that chat. The resolution is still notified.

**An info incident is seen, not taken.** Something that only informs (a container took a new image,
updates are pending) has nobody to be "on it": its button says **"Got it"**, on the overview, on its
page and in the notification. Pressing it turns the row into "Seen by …"; a minute after the press the notice
leaves the active alerts, their count and the panel by itself, for everyone, and the incidents list
still shows it as open, with who saw it. It is not closed: it ends by
itself, as before. Every other severity keeps "I'm on it".

## Watching the fix

When someone takes an incident ("I'm on it", on the page, from Telegram or through MCP), Epiak
watches whether the fix holds, with no AI and nothing sent anywhere. The condition comes from the
incident's own rule:

- **a threshold's series** stays on its recovery side (the threshold minus its margin, so 83% for a
  disk threshold of 85%) for 15 minutes;
- **a check** (or a host's ping) passes N times in a row, N covering at least 15 minutes and at least
  the check's "Up for", never fewer than 3.

The incident page says it in words, with how far it got: "It holds once disk used on nas1 stays
under 83% for 15 min. Held for 9 of 15 min." An operator can change it (another value, a length from
5 minutes to a day, another check the incident impacted or depends on), write what they did, or
stop it. A PromQL rule, an agent or a collection target gives no condition by itself.

Every minute Epiak reads the stored data: the threshold's own series, or the check's results as they
were written. Only data measured since the watch started counts, data older than five minutes never
does (the page says "No recent data since 10:12"), and a gap breaks the run. The watch ends:

- **held**: the timeline says "The fix held", the conversation gets a reply, the audit log records
  `incident.watch_held`, and the incident's knowledge draft says what was done and how long it held;
  what the person wrote becomes the draft's *fix*;
- **broken**: it was holding and the value went back past the threshold (or the check failed
  again); the page, the timeline and the conversation say when and at what value;
- **expired** after 24 hours without holding, or **stopped** by a person.

**A watch never closes an incident.** The incident closes by its own rule, as before (a check at
its first pass or after its "Up for", a threshold past its margin), usually before the fix has held
for 15 minutes; the watch goes on after it. What it adds is evidence: the knowledge base's "last
time, this fixed it" now says how long the fix lasted.

The messages use the template event **Watching the fix** (`{watch}`); a channel that threads gets
them as replies to the opening.

## Flapping and micro-outages

- A check whose incident opens and closes 4 times within 30 minutes becomes **unstable**: the
  fourth change is notified as "unstable" instead, and further changes are only recorded. After
  30 minutes without a change, the incident closes with a summary ("changed state 11 times"), or,
  if the check is still down, goes on as an outage ("instability became an outage: down").
- Short failures that never last the confirmation time open nothing on their own. When there are
  15 of them within 30 minutes, a Medium **micro-outages** incident opens, for someone to look
  into. It closes after 30 minutes without one.

The counts and times are settings; each check can switch either behavior off.

## Escalation: a repeating failure is taken more seriously

Off by default. In Settings > Server > Alerting, "Raise the severity at this many incidents of one
object" (2 to 50; 0 is off) and "Incidents counted over" (default 24 hours) turn it on. When an
object opens its Nth incident inside the window, that incident opens one level higher: medium
becomes high, high becomes critical; critical stays critical, and info stays info (shown in Epiak only). Only the new
incident is raised, never one already open. Merged incidents and those closed because the object
was removed, disabled or in maintenance do not count. The incident's timeline says it: "Severity
raised from high to critical: incident number 3 of this object in 1d", and its notifications carry
the raised severity. Changing the setting is in the audit log, like any other, and it is part of
the exported configuration.

## Routing and on-call: who is told

Settings > Routing and on-call. With no rules (the default) every channel receives every incident.
A **rule** names which incidents it takes, by severity (none checked: any) and by labels the host
or target must carry (`env=prod`, or just `env` for any value), and which channels get them. Rules
are read in order and the **first that matches decides**, so "critical with env=prod goes to
Telegram and ntfy; medium goes to email only" is two rules, and a rule with no severity and no label
is the default, last. An incident no rule matches, or whose rule has nobody to tell (its channels
are off or deleted, nobody is on call), goes to every channel, and the server logs it: a
notification never silently goes nowhere.

An **on-call schedule** is a weekly rotation: a name, a time zone, a hand-over day and time, the
day the rotation starts on, and the people in turn, each with the channels that reach them (and,
if you like, their Epiak user). The first person is on call from the first hand-over on or after
the start day; each week the next one takes over, in the schedule's own zone, across daylight-saving
changes. A rule can send to "whoever is on call in" a schedule. The screen shows who is on call now
and who is next.

The recipients are chosen **once, when the incident first notifies**, and kept: its reminders,
acknowledgement, recovery and the edit that adds the probable cause go to the same channels, even
if a hand-over or a rule change happens meanwhile. Epiak's own messages (started, stopping) always
go to every channel. Rules and schedules are audited (`routing.update`), exported and imported with
the configuration file (`routing:`), and read or replaced through `GET` and `PUT /api/v1/routing`.
Labels are looked up on the incident's host (for a host, agent or check) or target.

## Quiet hours: hold the quieter notices at night

A channel can be **quiet** for a daily window (Settings > Notification channels > the channel >
Quiet hours): a start and an end time, which may cross midnight (`23:00` to `07:00`), the days the
window starts on (none chosen is every day), and the lowest severity that still goes through
(`critical`, the default, or `high`). The times are in Epiak's time zone (the `timezone` setting;
the machine's zone when it is empty), by wall clock, so on the night the clocks change the window
is an hour longer or shorter and still ends at `to`. In the API and the exported file it is
`quiet_hours: {from, to, days, always_from}`, `days` counting from 0 for Sunday.

While the window lasts, the incident messages of that channel **below the line are held, not lost**:
openings, reminders, escalations that stay below the line, acknowledgements and recoveries. A
message at or above the line is sent at once, with its own reminders and recovery. When the window
ends the channel receives **one digest**: what is still open (severity, object, reason, since,
link), and what opened and resolved meanwhile, in one short line each ("resolved while quiet",
with how long it was down), so a service that flaps every night is still seen. The digest is cut
at 15 lines, with "and N more". The recovery of an incident whose opening was held is never sent
alone at 3 a.m.; it is in the digest. Epiak's own messages (started, stopping, the health report)
and the test message are never held, and a channel without quiet hours is unchanged. A digest
that was due while Epiak was stopped leaves when it starts again, and one is also sent at once
if the quiet hours are removed, or changed so that it is no longer quiet, while it holds notices.

It is visible where it acts: the incident's timeline says, beside the channel, that a notice was
"held by quiet hours" or is "in the digest"; the audit log has a `notify.digest` entry for each
digest (the channel, how many notices were held, how many incidents it covers); the channel's page
says in words what the quiet hours do and how many notices it holds now (`status.held`), and
`GET /deliveries?state=held` (or `digested`) lists them. Quiet hours are on the channel, not on a
routing rule: a rule decides once which channels an incident reaches, while the hour a message is
sent changes during the incident's life, and the quiet is a property of whoever is behind the
channel.

## Telegram

1. Create a bot with [@BotFather](https://t.me/BotFather), only for Epiak: another program reading
   the same bot's updates would take the button presses.
2. Add the bot to your group and find the chat id (a negative number for groups).
3. Add the channel and send a test:

```sh
curl -X POST https://epiak.example.com:8443/api/v1/channels -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' -d '{"name": "ops", "kind": "telegram", "chat_id": "-1001234567890",
  "secret": "<bot token>", "language": "en"}'
curl -X POST https://epiak.example.com:8443/api/v1/channels/1/test -H "Authorization: Bearer $TOKEN"
```

Epiak reaches Telegram, never the reverse: nothing on the Internet has to reach your server for the
buttons to work. Set the `public_url` setting to your Epiak address to get an "Open in Epiak"
button.

**Linking your Telegram account.** On your profile (*My settings*), press **Link Telegram**. Epiak
shows a link to the bot, valid for 15 minutes and for one use. Open it in Telegram and press Start:
the bot confirms, and the profile shows your account. Unlink it from the same place. A Telegram
account belongs to one Epiak user at a time.

**Who may press "I'm on it".** *Settings → Server → Telegram* has the switch "Only linked operators
and administrators can press I'm on it". It is on for a new installation; one upgraded from before
keeps the value it had (off, unless someone turned it on), and should turn it on once its people
have linked their accounts: a press silences the incident's reminders and escalation, and anyone
added to the chat could press it. When it is on, a press from an account that is not linked, from a
viewer, or from a disabled user changes nothing, and the bot says why.

## Webhooks

A webhook receives one signed JSON request per event (`opened`, `reminder`, `unstable`,
`still_down`, `acknowledged`, `resolved`, `merged`, and Epiak's own `started`, `restarted`,
`stopping`). Epiak generates the secret and shows it once, when the channel is created; to see a
new one, regenerate it (`"regenerate_secret": true`). Check the `X-Epiak-Signature` header,
`sha256=` and the HMAC-SHA256 of the body with the secret, and drop duplicates by
`X-Epiak-Delivery`. The full format is in `specs/002-checks-incidents/contracts/webhook.md`.

A webhook address carries no user name or password: Epiak refuses one that does. If one saved by an
older version still has them, the API shows it as `"url_has_credentials": true`, the address
without them, and the channel's page warns. Put the credentials in the signing secret or in a
header your receiver accepts, then save the channel: saving stores the address without them. Until
you do, the notification keeps going out with the stored address, and Epiak logs one warning at
startup naming the channel.

## Email, ntfy, Discord and Slack

These four write the same messages as Telegram, from the same templates, in the channel's language.
Add them in Settings › Notification channels › Add channel, or through the API; each has a **Send a test**
button. Their secret (a password, a token, a webhook address) is kept encrypted, never shown again,
and exported only as a placeholder.

- **Email** threads an incident's messages (`Message-ID`, `In-Reply-To`, `References`), so a mail
  program shows each incident as one conversation. Security is STARTTLS (port 587 by default), TLS
  (465) or none (25); a user name and password need STARTTLS or TLS. Up to 20 recipients.
- **ntfy** sends a push to a topic, on [ntfy.sh](https://ntfy.sh) or a server of yours, with the
  priority from the severity: Critical 5, High 4, Medium 3, Info 2; a recovery is 3 and an
  acknowledgement 2. On the public server a topic is readable by anyone who knows it: pick one that
  is hard to guess, or protect it with an access token.
- **Discord** posts through a channel webhook with the severity's colour and edits the opening
  message as the incident changes, as Telegram does.
- **Slack** posts one message per event through an incoming webhook.

```sh
curl -X POST https://epiak.example.com:8443/api/v1/channels -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' -d '{"name": "mail", "kind": "email", "host": "smtp.example.com",
  "security": "starttls", "username": "epiak@example.com", "secret": "<password>",
  "from": "epiak@example.com", "to": ["ops@example.com"], "language": "en"}'
curl -X POST https://epiak.example.com:8443/api/v1/channels -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' -d '{"name": "phone", "kind": "ntfy", "topic": "homelab-x7k2"}'
curl -X POST https://epiak.example.com:8443/api/v1/channels -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' -d '{"name": "discord", "kind": "discord",
  "secret": "https://discord.com/api/webhooks/<id>/<token>"}'
```

## Message templates

Each event of a Telegram, email, ntfy, Discord or Slack channel has a template made of variables, such as `{severity_marker}`, `{target}`,
`{event}`, `{impacted_count}`, `{duration}`. Change a channel's with `templates`, try it with
`POST /channels/{id}/preview`, and list every event, variable and default with `GET /templates`.
Removing an override restores the default. The first line is kept within a phone preview: the
impact count is dropped first, and the target's name is never cut.

## Delivery

A message that cannot be delivered is retried, with growing delays, for up to one hour, and then
marked failed; `GET /deliveries` lists them. A channel that keeps failing for 10 minutes opens a
Medium incident about Epiak itself, sent through your other channels.

## Epiak itself

Epiak tells you when it starts, when it is stopped on purpose, and when it started after stopping
without a clean shutdown ("restarted unexpectedly"). The start message says how long Epiak was
away: "It was stopped for 9s", or after a crash "It was away for about 2m", counted from the last
time it was known to run (it notes that every 30 seconds). A failing automatic backup or rollup
opens a Medium incident, like any other problem.

After an outage Epiak says it once. When it comes back from a stop that was not clean, from two
minutes or more away, or with the machine it runs on having restarted meanwhile (however quickly),
everything beside it is starting too: for up to ten minutes it opens no alert, and then one message
says what came back and what did not. A restart for a new version, on the same boot, does not wait.

When two or more machines apart from each other went down with Epiak, without a clean shutdown, that
is a **possible power cut**, and it is one thing: one card at the top of the Overview and of the
Incidents lists for a day, and on the Incidents timeline for as long as Epiak keeps it. The card says
how many hosts went down and came back and which did not; **Show** lists them under the machine each
one runs on. Their restarts open no incident, not even that of a machine turned on hours later. What
did not come back has its own incident, and a machine that restarts again afterwards opens one as on
any day. A hypervisor that crashes with its guests is one machine: its incident opens, and nobody
blames the power. Epiak sees this only when it went down too: with Epiak on a UPS, each machine opens
its own incident.

The reason of an incident is in the reader's language. What only the system can say, an address or
an error from the network, stays as it was, in parentheses: "the ping could not be sent (sendto:
invalid argument)".
