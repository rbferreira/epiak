# The web interface

Epiak's interface is part of the server: open its address in a browser, at the same port as the
API. There is nothing else to install. It works on a phone too; the incident screens are made for
one.

## Install on your phone

Epiak can be installed as an app: it gets its own icon, opens without the browser's address bar,
and needs no app store. It is the same web interface, served by your Epiak.

- **Android (Chrome):** open Epiak's address, then the menu (the three dots) and **Install app** (or
  **Add to Home screen**).
- **iPhone and iPad (Safari):** open the address, then **Share** and **Add to Home Screen**.
- **Computer (Chrome or Edge):** the install icon at the right end of the address bar.

The browser offers the install only over HTTPS, the address Epiak serves by default. The app
opens its last copy of the screens when the server cannot be reached, but it cannot show new data
then: the top bar says so, as it does in the browser.

## First start

Log in as `admin` with the one-time password Epiak wrote to its log at the first start (see
[install.md](install.md); an unattended install uses `EPIAK_ADMIN_PASSWORD` instead). The only
thing you can do then is choose a new password. Epiak then shows, once, the password of its
automatic backups: copy it somewhere outside the server, since it is never shown again. If you are
moving Epiak from another machine, restore the backup under **Settings → Backups** once your
password is set.

With nothing monitored yet, the overview shows the two first steps: add a host, and add a Telegram
channel and send it a test.

## The overview

The first row counts what is open by severity, how many hosts are up and how many checks pass. A
severity with something open shows its number in color; everything else stays gray, so a screen
where all is well is calm.

Below it, side by side:

- **Open alerts**, most severe first. Each says what is wrong, how long it has been open, how many
  dependents it affects, and who took it, or that nobody did yet. **I'm on it** takes it from here.
- **The last 24 hours**: what opened, who took it and what was resolved, newest first. Every
  timeline in Epiak uses the same symbols: a diamond in the severity's color when an incident
  opens or changes, a hollow diamond for information, a square when someone takes it, a green dot
  when it is resolved.

When hosts send metrics (through the agent or an exporter), gauges summarize their CPU, memory and
fullest disk, and a chart shows the CPU of the busiest hosts, with a table beside it (under it on
a narrow screen) of each host's current, lowest and highest values.

The screen updates by itself. The top bar says **Live** while it follows changes as they happen;
when the connection to Epiak drops, it says so and refreshes every 30 seconds until it is live
again. At most 16 screens of one account (or one API token) follow changes at once, and 32 on one panel
access; the next one says it is offline and refreshes every 30 seconds. The red button next to it counts the open
alerts and opens the incident list.

## Hosts

**Hosts**, in the side bar, starts with how many are up, how many are down, how many are in
maintenance, how many are disabled, how many send metrics through the agent and how many only answer
ping. Beside *List*, *Tree* and *Map* there is a fourth choice, **Containers**, which swaps the host
counters for those of the containers of every host (see the *Docker* guide); Containers is no longer
a place of its own in the side bar. Below the counters, every host and standalone check, problems
first:

- under each name, how it is watched (agent, or ping only) or how many depend on it;
- its **labels**, as small tags with the value (the key shows on hover), and **Runs on**: the
  machine it runs on, as a link, when a Proxmox VE or Coolify reader found it (a dash otherwise);
- the CPU, memory and fullest disk of each host, with the limit marked on each bar; a value past
  its limit turns amber;
- the last data: how long since the host last sent anything good, in red when it is down.

Search by name, or filter by a label (`site: office`). Click a header to sort; **Runs on** groups
the guests of each node together. **Sort by label** in the tools bar lists the label keys: choose
one and the rows are grouped by that key's value, those without it last; the choice is in the
address, so a link keeps it. On a phone each host is a card, and its tags and where it runs are
one line under the numbers. The overview's "hosts up" counter opens this screen.

**Tree** in the tools bar shows the same objects as a tree: each host with the guests that run on it
and the checks of its host nested below, and the hosts that depend on it under it. An object that
depends on several others appears under each. Use the arrow at a node to fold its branch. The search,
the label filter and "Problems only" work as in the list; a match shows the nodes above it, and
nothing below a match unless that matches too. The tree is read-only, has no column sort and no bulk
selection, and remembers its choice on this browser. **Map** opens the [network map](discovery.md#the-network-map). The overview's "hosts up" counter opens this screen.

### Saved views

The search and the label of the object list and of Insights can be kept under a name: open **Saved views** (it appears once a search or a label is set, or a view exists), write a name and save. Choosing a view sets both filters again, on this list or on Insights; the name you give is only yours, and no one else sees it. A view can be renamed or deleted from the same menu; deleting it changes nothing the view matched. There are twenty at most. The period, the sort and the problems switch are not part of a view.

### Labels

A label is `key=value`, such as `projeto=shop`. The key uses letters, digits and `_` only (no
spaces or dashes), does not start with a digit or with `__`, and is not one Epiak sets itself
(`host`, `check`, `type`, `state` and `maintenance`; for a collection target also `job` and
`instance`). The value is any text. The rule is written under every label field, and a key that
breaks it is refused as you type, with the rule repeated.

Wherever labels are edited (a host's page, adding a host, a collection target, and *Add a label*
for many hosts) the key and the value are lists you can open and type in. The key offers the keys
already in use, the most used first; once a key is chosen, the value offers that key's values.
Anything else can be typed: a new key or a new value is accepted. The keyboard is enough: Down and
Up move through the list, Enter takes the highlighted one, Escape closes it.

**Settings > Labels** (administrators) lists every `key=value` in use and how many hosts carry it,
and gives each one a color from a palette of ten (blue, cyan, teal, indigo, violet, plum, magenta, mauve, brown or slate), or none, picked from swatches and saved with Save (Cancel drops the changes). The color is a small square
before the value on every tag, in the Hosts list and on a host's page, so `env=prod` and
`env=dev` are told apart at a glance. It never colors the text and is never green, red or amber,
which mean a state. Colors travel in the configuration file (`label_colors`, keyed `key=value`).

## Going straight to a host or an incident

Press `Ctrl K` (or `/`), or click the field at the right of the top bar, and type part of a name:
Epiak lists the hosts, checks, open incidents and screens that match. Enter opens the first; the
arrow keys choose another. It goes somewhere; it never filters the screen you are on.

## An incident, from the phone

The "Open in Epiak" button of a Telegram message opens the incident; if the phone has no session,
the login comes first and then the incident, not the overview. The page tells the incident's
story:

- at the top, what failed and how bad, then when it opened, how long it has lasted, who took it
  and how many objects it affects;
- **What happened**, one line per entry: the opening, each notice with the channels it went to
  (a failed one in red), who took it, the resolution. A run of reminders is one line;
- beside it, the host's ping around the incident, with the incident's stretch shaded, and the
  objects that depend on it.

- **I'm on it** takes the incident: reminders stop, and everyone sees who is on it, in Epiak and on
  Telegram. Operators and administrators can use it.
- **Put in maintenance**, for 30 minutes to 4 hours, silences the object and what depends on it
  while you work. When other objects depend on it, Epiak asks first.
- **Stop monitoring this service**, on the incident of a failed service or scheduled task, asks once and
  then leaves the service out of monitoring on its host: the incident closes within a minute. Bring it
  back on the host's page.

Viewers see the same page, without the buttons.

## A host

A host's page shows its state, address, dependencies, labels and agent, its checks, its recent
incidents, and six charts: CPU, memory, filesystems, disk and network throughput, and load. They
need the agent, or a node_exporter attached to the host; a host checked by ping only says how to
get them.

A host with an enabled ping check also shows **Presence**, above its charts: seven days, one cell
per clock hour, online (at least half its pings answered that hour) or gone, each return to online
marked, and the count of online, gone, no-data hours and returns. Under it, the round-trip time of
the pings that were answered and the jitter (the standard deviation of the round-trip time, failed
pings included, since their time is how long they took to give up), over the period the page has
selected. Nothing extra is collected: these are the ping check's own series. Epiak does not show a
TTL trend, because the ping check does not store one.

A host with an enabled internet speed check also shows **Speed**, above its package's charts: one
chart per check, download and upload in Mbit/s over the selected period. It is there as soon as the
check is saved and has data after the first run, within 5 minutes.

- Periods go from 1 hour to 5 years. Under each chart, Epiak names the resolution it shows (raw
  data, or a rollup such as 1 hour), and warns when old values are approximate.
- All charts of a grid have the same size. A legend shows each line's name and current value, and its lowest and highest on the right; past three lines it scrolls.
- Drag across a chart to zoom in; double-click to go back.
- **Pin** puts a chart on "My charts".
- **Events** (in each chart's title row, off until you turn it on; the choice is remembered in your
  browser) marks what happened to the host inside the period: a red line where an incident opened,
  a green one where it was resolved, a gray one for an action run, an agent update or, for
  administrators, a change of the host's configuration, and a shaded stretch for a maintenance
  window. Point at a mark for what it was and when. A check's page has the same on its charts.
  Maintenance of a recurring window is drawn from the window as it is now, so a window you edited
  or deleted is not drawn as it was.
- **Baseline** (on a chart of up to three lines, for periods up to 14 days, off by default, per
  chart) shades behind each line its usual range for that hour of the week: from the average of
  the lowest values to the average of the highest, over the four weeks before the period. A chart
  needs at least two weeks of history for an hour to be shaded; with less, it says so. It is drawn
  from the rollups, which keep each bucket's lowest and highest value.
- Administrators get **Disable host** in the header (and **Enable host** on a disabled one). A
  disabled host is kept in the inventory with its history and past incidents, marked *Disabled* on
  the overview, the Hosts list and its own page, and counted apart: neither up nor down. Nothing
  about it is monitored: its checks stop, and no threshold on its metrics, silence of its agent or
  state read from Proxmox VE or Coolify opens an incident. Its open incidents close, and their
  timeline says it was disabled and by whom. A Proxmox VE or Coolify reader that reads the host again
  never enables it and never makes a second one. This is the switch for a machine you want to keep
  listed but not watch; removing a host the reader reads only makes it come back.
- Administrators get **Rename** in the header. The dialog asks for the new name and says, from the
  server, what moves with it: the hosts and checks that depend on it, its maintenance windows,
  incidents, knowledge entries and pinned and panel charts. The page then opens under the new
  address. Its metric history reads as one line under the new name, and a chart or query written by
  hand with the old name (`host="old"`) keeps working; the dialog lists the charts and thresholds
  whose text still names the old host. The agent keeps its certificate and renews it under the new
  name. A name another host had stays taken, so history never merges into a stranger's; renaming back
  undoes a rename. A host a Proxmox VE or Coolify reader reads takes its name from there: rename it at
  the source. A fleet-wide query with no host in it (`sum by (host)`) shows the old name as a host of
  its own until those samples age out.
- On any host, **On demand** is for a machine that starts on demand: while it is off nothing
  alerts, not its ping, not its checks, not a reader's "stopped" state, and it shows in
  maintenance; while it is on, everything is monitored as usual, so a service that fails on a
  running machine is heard. On a host no reader reads (a physical machine or one added by hand),
  "off" means only that its host check does not answer, so a real failure of the machine is not
  reported either; a host with no host check and no reader cannot use On demand until a host check
  is added.
- **Services**, under the ports, lists the host's services: the failed ones first, each one's state,
  *Scheduled* for one a timer starts, and a switch. Operators switch a service off to stop its alarms
  (its open incident closes) and on again; viewers see the list and the choices and change nothing.
  See [A host's services](packages.md#a-hosts-services).
- Operators run the host's actions from here (see [local checks and
  actions](actions-and-local-checks.md)); administrators get the agent's install command.

## My charts and Explore

**Charts** has two tabs, and three for an administrator: **Panels** and **Status pages** (the public
pages of the *Public status pages* guide) sit beside it. "My charts" shows the charts you pinned, in a grid. Drag them into the order you want, or use the
arrow buttons. They are kept on the server, so every device you log in from shows the same.

**Explore**, in the **Advanced** menu, runs any PromQL query over Epiak's data, with suggestions of
metric names, labels and values as you type. Nothing else in Epiak needs PromQL. A query over the
server's limits stops with an error that says which limit. Above the query, an operator with an AI
provider switched on can describe what they want in plain language and get a query to use, edit or
discard; see [the AI guide](ai.md#promql-from-a-question).

## The incident list

**Incidents** shows the open ones as the overview does, then those resolved in a period, each with
a green rule: it came back. The period is the last 7 days until you choose another: click it for
presets (an hour to 3 months) or a start and an end. The switch at the top, *List | Timeline*,
changes the format: the timeline puts a line down the middle with the openings, acknowledgements and
resolutions of the period alternating on its two sides, newest first, with the same search and
severity filters; `?view=timeline` in the address opens it directly (the overview's "See the full
timeline" goes there).

## Knowledge

What the team learned about its environment, kept next to what it is about. It works with no AI
and nothing to set up.

- **When an incident that mattered resolves**, Epiak writes a draft from what happened: the object,
  how long it was down, what it took down, who took it, the agent actions run meanwhile. Short
  incidents nobody took, micro-outages, maintenance and merged incidents write none, and one object
  has one draft at a time. The overview says how many wait, for operators and administrators.
- **On the incident's page**, the draft asks *What fixed it?*: write the cause and the fix and
  confirm. The next time that object fails, its page and its Telegram message start with **Last
  time** and that fix.
- **On a host, check or incident page**, *What we know* lists what applies, each with why: about this
  object, for every host with a label (`role=db`), about a neighbour it depends on, or because its
  words match the failure. **Add** writes a resolution, a runbook (its steps, or a link to your
  wiki), a known issue (with an end date), a postmortem or a note, about this object, its host, one
  of its labels or the whole installation.
- **Copy context** puts everything Epiak knows about the incident or object on the clipboard, as
  one Markdown document: paste it into any AI chat or a ticket. It never contains a secret. The same
  document is `GET /api/v1/context/incidents/{id}` (or `/objects/{key}`), as JSON or Markdown.
- **Knowledge** in the side bar has two places. The **Library** is what the team knows: confirmed
  entries, searched without minding accents and filtered by type (*How it was fixed*, *Runbook*,
  *Known issue*, *Incident report*, *Note*), each showing what it is about and when (a search that
  matches more than 1,000 entries counts "1,000+" and still lists the best matches first); operators
  **Write an entry** there, and archived ones are one choice away. The **Review queue** is the
  drafts Epiak wrote, grouped by what they are about and oldest first, with the count on its tab
  (and in the Library, when something waits). Open a draft: its page says it is a draft and offers
  **Confirm**, **Edit** and **Discard** (which asks first). A resolution needs *Fix* before it can be
  confirmed, so Confirm opens the form and says what is missing. On an entry's page the content
  comes first; what it is about, its incidents and who wrote and confirmed it are beside it.
  **Export** (under *Files*, closed until you open it) gives one Markdown file per entry, for Git or a
  notes tool; administrators **import** such a file after seeing what it would change.

A draft can also come through the API, from a script or a model, with a token: it waits in the
*Review queue* like any other, and only a person confirms it. How short an incident may be and still write
a draft is the setting `knowledge_draft_threshold_s` (5 minutes; 0 drafts every one).

## Availability

One bar sets what the report covers: the period (as on the incident list, plus this month and last
month), the objects (every host until you choose; the list has a search), and whether maintenance
counts as down. The report follows each choice at once:

- a summary: the average, the worst object, the downtime summed over all, the outages;
- each object, worst first, with its availability, its downtime and the maintenance excluded, and
  the period drawn as a bar with every outage on it in red; each one opens its incident.

To report on a group of hosts, use the **Covers** row: next to the objects list there is one
control per label key in use (for example `papel`, `projeto`). Open one to see its values with how
many hosts carry each, and tick the ones you want; its chips appear beside it in the label's colour
and the `×` on a chip, or **Clear labels**, takes them off. A host with any chosen label is in the
report. With no label chosen, every host is in. The labels are in the address, so a report by label
can be bookmarked; the period and the maintenance choice are not. Hosts added by a label cannot be
unticked in the objects list; remove the label to change them.

**Download** gives the figures as a CSV file, or the report as a PDF through the browser's print
(choose Save as PDF). The PDF is a document of its own: a cover with the period, the objects covered
and the labels chosen; the summary; the table; then each object's outages, with page numbers.

## Forecasts: when a disk will be full

Epiak watches how each Linux or Windows filesystem fills over the last 24 hours. When the line
says a filesystem reaches its alert threshold (90 % by default) within the next 7 days, the host's
page shows it in the header ("Disk / reaches 90 % in about 4 days"), and the overview lists it under
the alerts. A forecast is only a statement about the future: it opens no incident, changes none, and
sends no notification. It appears only when the trend is straight and steady; a disk that swings
up and down, or barely grows, gets no date.

## Insights

How incidents behaved over a period, against the period of the same length before it. The period
is the last 30 days until you choose another (a day to 12 months, or a start and an end); the search
and the label filter work as on the overview. The period, the filter and the view are in the
link: bookmark it or send it. Four views:

- **Overview**: incidents opened and resolved, open now and per day, each with its change from the
  period before; the incidents over time, by hour of the day and by day of the week (in the time
  zone you see times in); the objects, labels and severities with the most; and what Epiak's grouping
  kept from becoming a message, beside the messages it did send.
- **Reliability**: time to recover, time to take (until someone pressed "I'm on it") and time
  between failures, each as a mean with its median and 90th percentile; how often a fix did not
  hold (the object failed again within 24 hours); the share of notified incidents someone took; the
  trend of both times; the same per severity.
- **By object** and **By label**: a table to sort, each with a CSV download. By label breaks the
  figures down by the values of one label key, such as `site`.

Below the Overview, **Tuning suggestions** proposes changes from the last 30 days of incidents, with
no AI involved. A check or host whose failures flapped, or went away within minutes three times or
more, gets a longer confirmation time, with the number of incidents it would have avoided. A
threshold with short incidents gets a longer wait before it opens or, when it already waits 15
minutes or more, a value 10% further from the breach (its effect is not counted). Nothing is changed
for you: each suggestion links to the check or to the thresholds, where you decide. A quiet object
gets no suggestion, and when nothing qualifies the section says so.

Every figure says on screen how it is measured. An incident merged into another counts once, and
incidents that ended because their object was removed or stopped sending data are left out of the
times. Nothing is stored for this screen: it reads the incident history, so it covers what the
history retention keeps.

## A panel on a wall

A panel shows the overview, a board of charts, or both, on a screen left on, such as a TV, with
no login and large text. Panels live on the **Panels** tab of **Charts** (administrators only).

1. As an administrator, open **Charts → Panels** and press **New panel**: give it a name, choose
   what it shows and create it. The next step shows the link with a **Copy** button.
2. Open the link on the screen's browser within 10 minutes. It works once: a second device that
   opens it is refused. The link is not shown again; if it is lost, revoke the panel and make
   another.
3. The screen stays live for as long as the access exists. If it loses its connection, it says so,
   with the time of its last update.

What a panel **shows** is one of:

- **Overview**: every host and check as a tile, problems first, and the open incidents. This is
  what every panel showed before charts, and what a new panel shows unless you choose otherwise.
- **Charts**: the charts of its board, each with its current values in large type (no hover
  needed) and the chart below, refreshed every minute. No alerts.
- **Charts with alerts**: the overview's verdict and open incidents on top, the board below.

### Putting a chart on a panel

Next to **Pin** on any chart (a host's page, Explore) there is **Show on a panel**, and on the
**My charts** tab there is one for each pinned chart and **Show all on a panel** for the lot.
Choose a new panel, which is created showing charts and gives its one-time link, or one that
exists. The chart is **copied** to that panel's board: unpinning it later does not change the
wall. A host chart follows its monitoring package, so a package update reaches the wall.

Adding charts to a panel that shows the overview does not change what it shows; switch it to
**Charts** or **Both** on the Panels tab.

### The Panels tab

Each live panel is a card: its name, its state (**in use**, **waiting for the device**, **link
expired**), what it shows as a sliding control (**Overview**, **Charts**, **Both**), a miniature of
what the screen draws, its board and when it last made contact. **Add charts** opens a list of
your own charts and of every chart of every host, searched by typing; ones already on the board
are marked. On the board each chart has up and down buttons to reorder it and a **Remove**
button. A board holds up to 24 charts. Revoked panels are folded under **Revoked (N)**.

A panel reads only what it shows: the overview if its content has one, and the data of the charts
on its own board, never another query, host, setting or another panel's board. To stop it, revoke
it on the same page: the screen says "access revoked" within a minute. Creation, first use,
changes of what it shows, charts added or removed, and revocation are in the audit log. A panel's
board is kept in the database, so it comes back with a backup; it is not part of the
configuration file, as panel accesses are not.

If Epiak's public address is not set in the settings, the link uses the address of the browser you
created it from.

## Your settings

Every Settings screen looks the same: a link back to **Settings** (and to the list, on a detail
page), the title and a line on what the screen is for, and the main action (Add, Update all...) at
the right of the title. Whatever you change, you change and then **Save**: one bar at the bottom of
the screen stays in view, says how many changes wait and which ("2 changes not saved: Automatic
backups, Backups kept"), and has **Save** and **Discard**, which throws the changes away. Both are
off until something changed, nothing takes effect before Save, and leaving with unsaved changes
asks first. A form that creates something (a host, a channel, a token) ends with a button named by
what it creates and **Cancel**; an action that happens at once (Back up now, Send a test) sits
beside what it acts on. Editing a row of a list (a
cluster, a Coolify instance, a user, a window) opens the form right under that row. Language and
times in My settings are saved the same way; the appearance is a choice of this device and applies
at once.

**Settings**, in the side bar, opens the list of everything Epiak lets you change; **My
settings** is the first entry (also in the menu of your user, at the bottom of the side bar):

- **Language**: English or Brazilian Portuguese; until you choose, the browser's.
- **Times**: in the browser's time zone, or in UTC, on every device. The host and incident pages
  end with a line that names the zone (*Times in UTC · change*); *change* opens My settings.
- **Appearance**, on this device only:
  - **Theme**: light, dark, or the same as the system.
  - **Look**: **Instrument** (the default: solid panels, square corners, the frame's cut),
    **Glass A** (the same square shapes and cut; panels and bars of glass with a light blur over a
    soft canvas of colour) or **Glass B** (round panels that float, round bars, marks as pills).
    Each has a small live sample. Colour still means only what is open, in every look. The glass
    turns solid when the system asks for less transparency or the browser cannot blur, and a panel
    on a television is always Instrument.
  - **Bar**: glass, which lets the content show through as it scrolls under the bar, or solid,
    lighter for televisions and slow machines. The bar is solid anyway when the system asks for
    less transparency.
  - **Background**: plain, or with a faint grid. Bar and Background apply to Instrument: in the
    glass looks the bar is always glass and the background is the look's own.
- Your **password**. Changing it ends your other sessions.

## Configuration

Everything Epiak lets you change is in the interface; the API and the configuration file are for
scripts and git, never the only way. An object's own settings are on its page; the rest is under
**Settings**. Everyone sees their own settings and API tokens, operators also maintenance, and
administrators every section.

- **Labels**: the color of each label in use (see *Labels* above).
- **A host**: *Edit* on its page changes its address, its labels, the check that says whether it
  is up, and what it depends on. *Remove host* says what goes with it (its checks, its agent) and
  what stays (its history). On a host a Proxmox VE cluster reads, *Remove host* is disabled
  with the reason beside it: it comes from the cluster and is removed with it. The server refuses
  the removal too (409), as a bulk removal skips it, because the next read would create it again. Its package's thresholds are listed with the value this host uses,
  and *Change* gives it its own.
- **Checks**: *Create check* on a host's page. Choose what to check (ping, a TCP port, DNS, HTTP(S), internet speed,
  a TLS certificate) and only that type's fields appear, with Epiak's defaults; timing, severity
  and flapping are under *More*. A check written in a file on the host (`actions.d`) is changed
  there.
- **Notification channels**: Telegram chats and webhooks. On a Telegram channel, the messages of
  each event are edited with the message as it will be sent beside them, rendered by the server
  for an example incident in the channel's language. Names between braces, such as `{target}`,
  are filled in when it is sent; a misspelt one is named before anything is saved. A webhook
  receives JSON; its signing secret is shown once, when it is made.
- **Thresholds**: the packages' thresholds for every host: value, how long, severity, on or off,
  or back to the package's values.
- **Maintenance**: windows once, every week, every month, by cron, or *now, until I end it*. The
  next runs show while you type, before saving, and a calendar shows the next 30 days.
- **Many at once**: tick hosts in the *Hosts* list, or checks on a host's page, then *Add a
  label*, *Remove a label* or *Maintenance…*. Each object is changed on its own; at the end, the
  ones that failed are listed with the reason.
  Administrators also get *Disable…*, *Enable…* and *Remove…*, for hosts, checks and targets.
  These are one request that is applied in full or not at all. Before it runs, a dialog lists
  every object by name and what goes with it: for a removal, its checks, the hosts and checks
  that depend on it and lose that dependency, its open incidents (they close), its agent's
  enrolment and its maintenance windows (history and knowledge entries are kept). Disabling a host
  sets the same switch as *Disable host* on its page (its checks keep their own setting), and the
  dialog lists the incidents that close. What cannot be changed is
  listed apart with the reason (the built-in target, a host read from Proxmox VE when removing,
  a check defined by an agent when removing, something already in that state) and the rest
  proceeds only when you confirm. At most 200 objects at a time; each object has its own audit
  entry. The list comes from the server, which builds it with the code that makes the change
  (`POST /api/v1/bulk`, `dry_run` for the list alone).
- **Users** and **API tokens**: a token's value is shown once, when it is made.
- **Server**: the public address, the agent address, the time zone, how long data is kept, how failures become
  incidents, which hosts are Epiak's own path to the network, query limits, and which reference profile Epiak's own use is compared against. Shortening a retention says what it will delete, with the date,
  before saving.
- **TLS certificate**: a certificate and its key are checked (they parse, match and are valid
  now) and described before Epiak switches to them.
- **Backups**: back up now with a password of yours, the automatic backups' schedule and password,
  download, and restore, which takes a backup of now first.
- **Configuration file**: export the configuration as YAML; import a changed one after reading
  what it would add, change and remove. Nothing changes before *Apply*.
- **Proxmox VE clusters**, **collection targets**, **agents** (older ones first, *Update all* in
  waves) and the **audit log** (by person, action and period; each action reads in words, with its code
  beneath, which is what the filter takes).
- **Epiak itself** (administrators): Epiak's own memory, CPU, active series, check scheduler lag,
  query latency, storage size and connected agents. Each shows its value now and, where the
  resource budget (ADR-0011) sets a limit, a meter with the limit marked. The meter is gray while
  the value is within it and takes the medium color, with the words "over budget", only past it.
  Under each is its history over the period you choose. The page compares against the
  reference profile set in *Settings → Server → Epiak itself* (`self_profile`): **Standard** (500
  hosts, 2 vCPUs, 2 GB), the default, or **Small** (50 hosts, 1 vCPU, 512 MB; choose it on a
  machine like a Raspberry Pi), and the page says which applies. Scheduler lag and agents have no limit in the budget, so they show no meter. The same
  figures are at `GET /api/v1/status/inside`, for any role that reads the status.

If someone saves the same thing while you are editing it, Epiak shows what they changed and lets
you take theirs or keep yours; leaving a screen with unsaved changes asks first.

### An external heartbeat

*Settings → Server → External heartbeat* (off by default) makes Epiak ping an address you choose,
such as a ping URL from healthchecks.io, every interval (60 seconds by default, 30 seconds to 24
hours). Epiak sends a plain GET only while its engine loop runs; if Epiak stops or stalls, the pings
stop, and the service outside alerts you. The screen shows the last ping, its result and the
reason when it failed, and **Send now** sends one at once, whether the heartbeat is on or off. A
failing address never opens an incident. The address is a secret: anyone who has it could keep
pinging it after Epiak stopped. It is stored encrypted, never shown again (the screen says only
where it pings, its scheme and host), and left out of configuration exports; Epiak logs only its
scheme and host. An address with a user or password is refused.
