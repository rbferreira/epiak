# Changelog

All notable changes to Epiak are written here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and the project follows
[Semantic Versioning](https://semver.org/); [docs/versioning.md](docs/versioning.md) says what that
promises, before and after 1.0.

## [Unreleased]

## [0.7.7] - 2026-12-31

### Added

- **A kernel fault says what it was.** The agent reads the kernel log of the boot from its beginning
  when it starts, so a fault of the early boot is no longer missed, and sends where each fault
  happened (file and line, function), the kernel's own words and its release. The incident says so
  ("the kernel logged CPA detected W^X violation (arch/x86/mm/pat/set_memory.c:721, ...), on kernel
  7.0.14-32-pve") instead of "a warning", and the fault is a candidate of the probable cause.
  Needs the agent of this version; with an older one, or a log that cannot be read, the incident
  reads as before. (spec 120)
- **A kernel fault that survives a restart says so.** When the machine restarted while the incident
  was open and the kernel logged the fault again, the incident says that it came back after that
  restart and that restarting does not clear it. (spec 121)
- **A known kernel fault can be accepted for its kernel.** A harmless warning that a kernel release
  logs at every boot kept its incident open until another kernel was installed. On the incident's
  page an administrator can now accept the fault for that kernel: the incident closes saying who
  accepted it, and Epiak says nothing of that fault, through any number of restarts, until the
  kernel logs another fault of the kind or another kernel is installed. "Stop accepting" takes it
  back. Only a fault the agent read in the kernel log can be accepted. (spec 121)

### Fixed

- **A kernel fault's reason no longer promises that a restart clears it.** The flag goes with the
  next boot only if the fault does not happen again, and the reason says so. (spec 121)
- **Probable cause keeps the machine's restart.** When a host restarted and took its guests down, the
  guests' incidents filled the five candidates and the restart itself, recorded seconds earlier, was
  cut; the model then read the load of an upgrade as stress. A restart or an OOM kill of the machine
  an incident is on now keeps its place and ranks before the incidents nearby.

## [0.7.6.1] - 2026-12-26

### Fixed

- **Stopping Epiak takes seconds, however many hosts are off.** The stop waited for each check in
  flight in turn, and a ping without an answer waited out its whole timeout. With many hosts off it
  took over a minute, long enough to report every agent as silent while nothing listened to them.

## [0.7.6] - 2026-12-26

### Added

- **A possible power cut is one card.** When machines apart from each other go down together with
  Epiak, the Overview and the Incidents screen say so once: when, how many hosts went down and came
  back, which did not, and, under Show, each machine with what runs on it, containers included. The
  MCP server has `list_outages`, the API `GET /outages`, and the `settled` webhook an `outage`.

### Changed

- **No incident for each machine that lost power.** "Restarted without a clean shutdown" opens nothing
  for a machine of a possible power cut, not even one turned on hours later. What did not come back
  still has its incident, and so has a machine that restarts again.
- **One machine alone is never called a power cut.** A hypervisor that crashed with its guests and
  Epiak used to be blamed on the power; it now takes two machines apart from each other.

## [0.7.5] - 2026-12-24

### Added

- **A host's services, and leaving one out.** The host's page lists its services (which run, which
  failed, which a timer starts), with views and a search, and an operator switches the monitoring of
  one off in one gesture, on a phone too: its failure raises nothing on that host, an incident open on
  it closes, and every other service stays monitored. The incident of a failed service offers **Stop
  monitoring this service**, and the Epibot can list a host's services and ask to leave one out, on a
  card. It needs the agent of this version for the list; the choice works with any agent (#833).

### Changed

- **A scheduled task that fails no longer alarms.** A service that a systemd timer starts is recorded as
  an informative record when its run fails ("The scheduled task backup failed on the host web1"), with
  no message: the timer runs it again by itself. It needs the agent of this version; an older agent
  still reports it as a failed service (#831).

### Fixed

- **A service that is starting again has not come back.** A failed service that something retries left
  the failed state for the time of each attempt, so its incident closed as "runs again" and a new one
  opened when the attempt failed, over and over. It now stays failed until a run ends well (#831).
- **An On-demand host that switches off sends one closing message.** Five incidents open on it sent
  five identical messages, none saying which incident it closed. One message now names them all, and a
  closing that is about the host names the incident it closed. The same holds when a host is disabled
  or removed (#832).

## [0.7.4] - 2026-12-24

### Changed

- **The README is written again, in both languages.** It tells one story, from the message a person
  gets when a node restarts to how to install, with three pictures taken from the demo, the limits said
  plainly, and what a model can and cannot do inside Epiak. The test behind that part, with what it does
  not show, is in `docs/planted-text-test.md` (#829, #827).

### Security

- **A host cannot put a sentence in a container's name.** What an agent reports of a container (name,
  image, state, health, labels, engine version) was stored with a length limit only, and an assistant
  connected through MCP read it as plain text. A host that was taken over could have written a request
  there. The server now keeps only what an engine can produce there (letters, digits and `._:/@+~-`),
  and the MCP server tells the assistant that every value about a monitored system is data, fenced or
  not. No model obeyed planted text in the tests of #827; this closes the place that had no limit
  (#828).

## [0.7.3] - 2026-12-22

### Changed

- A new password keeps the person's Telegram link. A disabled account and a two-factor reset by an
  administrator still remove it, and linking still asks for the password (#825).

### Fixed

- The list of Epibot's studies no longer answers that a study ended without showing its night, when
  the study ended while the list was being read (#823).

## [0.7.2] - 2026-12-22

### Fixed

- **A tab left open across a release opens every screen again.** Each screen loads its code from a file
  named after the build; a tab older than the release asked for the old names, got nothing, and showed
  "Something went wrong showing this screen" on the first click to a screen it had not opened yet.
  Opening the address directly worked, which is why no test saw it. The tab now asks the server for
  its page when a screen's code does not come: if the page is of another build, it loads the page
  again and the screen opens; if the server does not answer, or the build is the same, it shows the
  failure as before and does not reload. A tab opened before this version still fails once: reload it.
  (#821)

## [0.7.1] - 2026-12-22

The second pass of the whole-code review (#482): once the first findings were fixed, other reviewers
read the interface again, and the fixes themselves. The issues from #721 to #818 have each finding.
It also holds what the first pass had left for being large, or for a decision.

### Added

- **Epiak says when its own clock is behind what it has stored.** A clock that steps back more than two
  hours makes the storage refuse every new sample; it was only logged. It is an alert on Epiak itself
  now, checked every minute. (#682)
- **A host's own limits in one request**, `GET /hosts/{name}/thresholds`, and every host's charts in one
  (`GET /hosts?charts=1`): the thresholds section and the chart picker no longer ask once per limit or
  per host. (#600, #591)
- **A plan's card shows its risk**, as a neutral mark beside the title. (#728)

### Changed

- **One name for each thing, in Portuguese.** A check is a "checagem", to answer an incident is "atuar", an
  incident that ended is "encerrado", what is behind something down is "afetado", a knowledge item is a
  "registro", what the AI does to a host is a "conserto", a user has a "perfil", to delete is "remover" and
  a monitored machine is a "host", in every screen and message. About a hundred sentences that read as
  translated English, or came out wrong in the singular ("1 nós", "1 incidentes"), are rewritten. (#735)
- **Stop on a plan says what it does**: it stops after the item that is running, and the card says when
  the stop came too late. (#721)

### Fixed

- **Fixes of 0.7.0 that went too far or not far enough.** A container's page was replaced by an error on a
  failed refresh though it had the data (#736); the status of an action stopped being asked for at the
  first error (#737); the Telegram panel still said "linked" after a new password unlinked it (#738); an
  Ollama provider's stored key was removed at every save (#740); a routing draft could be replaced after a
  save (#741).
- **Forms.** While a secret is being replaced the second button is always Cancel: emptying the field no
  longer turns it into Remove in the same place (#747). Adding a label row no longer marks the form as
  changed (#750). A bulk change asks before the screen is left while it runs (#751). After the live
  connection comes back the open host and check are read again (#748), and a storm of events no longer
  holds every refresh back (#749).
- **Network map.** A host that is down with no open incident is not painted critical (#754). The zoom
  buttons reach both ends and no longer step the wrong way (#755). A collapsed branch of the radial view
  keeps its button (#756). A drag released outside the map no longer pans it on hover (#757). A click on
  the minimap keeps the selection (#758); a jump to an alert that a filter hides clears the filter (#759).
- **The assistant's screens.** A secret a plan made is shown as soon as it exists and kept until copied,
  whatever screen the person is on (#724). A decision on a proposal that is no longer waiting refreshes the
  card, and its error shows on that card alone (#722). A plan that ended in the Proposals tab keeps its card
  with what failed (#723). A failed read no longer hides the assistant for thirty seconds (#726).
- **Keyboard, screen readers and phones.** Focus rings that were clipped, invisible or missing are drawn:
  the alert button, the brand link and the go-to field, the row menus, the radial map's nodes (#763 to
  #766, #787). Error text and "no data" marks reach the contrast the guide asks for (#772, #773), and a
  page printed from the dark theme is legible (#768). Sections that drew nothing while loading or on an
  error say so: sessions, two-factor, knowledge, saved filters, ports (#794 to #797, #807, #808). Errors
  in dialogs are announced, and fields are tied to their hints and errors (#798 to #804). The period
  picker closes when the keyboard leaves it (#793).
- **Left from the first pass.** A reader no longer raises "cluster unreachable" when the node its address
  names restarts: it depends on that host, as a check does on the host it lands on (#650). Where a check
  lands is kept across a restart of Epiak (#649). A rename can no longer be caught half-way by a reload
  (#493). A dependency set on a host's own check, which was accepted and ignored, is refused with where to
  set it (#491). A change of the time zone no longer shifts or doubles a report (#506). The health score
  gives no availability before an hour of it was observed (#511), and "the fix did not hold" counts only
  recoveries that had a day to fail again (#515). Saving the routing takes the version the person read
  (#661). A card of rewrites decided after its day is refused as expired (#695). An incident written late
  is still drafted into knowledge (#562). One-time maintenance windows that ended leave with the history
  (#661). A pinned fingerprint chosen after an authority takes effect (#540).
- **Faster.** The report reads every host's availability with one query (#509); a reader creating many
  hosts reads the dependency graph once (#498); a hover on the network map redraws only what changes
  (#590); Availability keeps the rows it already has (#604).
- And the smaller ones: each is in its issue.

## [0.7.0] - 2026-12-22

The whole code was read again by independent reviewers, one slice each, after the flood of alerts of
21 December; what they found and held against the code is fixed here (#482). The issues from #483 to #719
have each finding, with where it was and how it failed.

### Changed

- **A number alone never marks a host.** The host list coloured a row, and counted it under "Needs
  attention", when its CPU, memory or disk was past a fixed 90% at that instant, with no incident open: a
  node whose memory is full of cache was marked all day. Only an open incident or a failing check marks a
  row now; the numbers stay, in the neutral colour. (#595, #602)
- **Linking Telegram asks for the password again, and a new password removes the link.** A stolen session
  could link its own Telegram account and keep receiving, and approving, the person's plans after the
  password was changed. (#652)
- **A host a reader no longer lists is removed after three reads without it**, not at the first, and stays
  quiet while it waits; a Coolify read that skipped entries it did not understand removes nothing. (#530)
- Backup file names end with the job's number.

### Fixed

- **Alerts.** A failure listed in an incident whose root it no longer depends on was never alerted again
  (#640). At every restart of Epiak the incident of each silent agent closed as recovered and opened again
  a minute later (#641, #663). A dependent not confirmed yet when what it depends on answered again opened
  and closed within seconds (#642). An agent back sooner than ten seconds after its notice left its restart
  window open for ten minutes and said nothing (#643). A limit's incident closed as "no data" while its
  host was restarting or in maintenance (#644). A second shutdown within a minute of the first got no
  window (#699). Disabling many hosts at once froze the engine for thirty seconds (#565).
- **Messages.** One channel that could not be read stopped every channel, silently (#517). A routing rule
  on a host's label did not reach its containers, its limits, its micro-outages or its certificate notice
  (#518). One refused address kept an e-mail from everyone on the channel (#519). A delivery that could
  never be sent held the ones behind it for an hour (#520).
- **Hosts that vanished.** A plugin that answered with no object, or could not decode one device, deleted
  the hosts it had made, with their checks and settings (#486, #542); so did a local-check file ignored
  for a moment (#487), and a Proxmox read for a host Coolify also reads (#488). A Proxmox guest whose
  start-at-boot could not be read flipped between down and stopped (#541, #551).
- **Renaming a host** now moves its public status page entry, the report's exclusion, the notebook's
  notes, and its container engine and containers, whose open incidents closed and opened again (#484,
  #485, #554).
- **Security.** An administrator's token could turn the AI on the host on without the password asked for
  by its own route (#564). The classifier of the commands that AI may run alone read the line as bash,
  where the hosts' `/bin/sh` is dash: a number of several digits before `>` and `&>` are refused now, with
  what else the two shells read differently, abbreviated long options, bracket globs, `sort
  --files0-from`, `dig -f`, `tree -R` and two `smartctl` settings (#697, #698, #700, #703). The sign-in
  routes had no deadline for their body (#566). A viewer saw an ntfy topic (#659). A plugin could write
  series under the agent's metric prefix (#545).
- **Agent.** A Coolify rolling update counted a container exit that never happened, and four in half an
  hour raised a restart loop (#708). An update is tried through the whole start of the new binary, not
  only its hello (#709). A collection stuck on a hung file system no longer stops the reports, the
  heartbeat or the shutdown notice (#710). A dead connection is noticed in under a minute (#713), and a
  renewed certificate is used at once (#716).
- **Start and stop.** The port is taken first, so a busy one no longer queues a "restarted unexpectedly"
  message at each retry (#662). Epiak starts with a stored certificate out of date, and warns (#645). A
  missing key file beside a database is said, not replaced (#670).
- **Storage and backups.** Long charts spiked at each day boundary after a counter reset (#671). A restored
  backup raised "automatic backup failing" and hid the backup taken before the restore (#672); a restore
  went ahead when that backup had failed (#567), and could leave Epiak unable to start (#675). The off-site
  timeout did not apply to SFTP (#674). A status page's check was exported by a number that means another
  check elsewhere (#673).
- **Reports and numbers.** The report ignored Epiak's own machine being off (#500), dropped an incident
  that spanned the whole period (#501), and did not leave out an excluded host's containers and limits
  (#502). A tuning suggestion could raise a percent limit above 100 (#503).
- **The assistant.** A plan's model calls now stop at the monthly cap (#685), which no longer forgets the
  month's first days when history is kept for less (#687). A rewrite answered without a body never empties
  a draft (#688). Deleting a conversation is refused while its plan runs (#686). A study answer over a
  limit is cut, not thrown away (#556), and a night that cannot reach the model stops early and is tried
  again (#558). A note the team wrote survives three nights of a missing subject and can be restored (#554).
- **Screens.** A failed refresh no longer replaces a page with "not found" and throws a form away (#594),
  nor signs the person out (#629); a list that failed is not drawn as "nothing here" (#596). The Incidents
  screen reloaded everything each minute (#576). A machine shut down by command is no longer called
  restarting (#577). Maintenance set from the screen starts by the server's clock, not the browser's (#609,
  #628), and so do the times every screen counts from (#579, #599, #630). The routing form lost its edits
  on any refetch (#610). A version conflict printed typed secrets (#611).
- And the smaller ones: each is in its issue.

## [0.6.1] - 2026-12-21

### Added

- **A check that tests another host's address is part of that host's outages.** A check filed under one host
  that tests a name landing on another (a service that moved, a name behind another machine's proxy) alerted
  on its own when that other host went away. Epiak now notes the address each server-side tcp, http and tls
  check connects to; when three runs in a row reach the address of exactly one other host, the check depends on
  that host too, with nothing to configure, and its page says so with a link. The dependency follows the address
  if it moves, and is never made of a loopback address, of an address two hosts share, or where it would close
  a circle. (#473)

### Fixed

- **The restart message names the machines that restarted with a slow node.** A guest stopped by its restarting
  node has a window of its own, three minutes long; when the node took longer, that window ended first and the
  message said the node alone. A window under another's now waits for it, and has three minutes from the node's
  return: the guest is named when its agent is back, and is an incident when it is not. The restart is said
  before what did not come back from it. (#479)

## [0.6.0] - 2026-12-21

### Added

- **A restart is said once.** When a machine with Epiak's agent is told to shut down or restart, the agent
  says so to Epiak in the instant the shutdown begins. From then until the machine is back, nothing opens for
  it, for what belongs to it or for what depends on it: a node that restarts no longer makes an alert of every
  guest and of every service on them. When it is back, each thing has three minutes to come back too, and one
  message says the restart: "pve1 restarted: away from 10:21 to 10:25. With it: web1, db1 and cache1." What does
  not come back is an incident, as on any day. Meanwhile the screens say "Restarting" where they said "down".
  A machine that does not return in ten minutes (three when it was turned off rather than restarted) is one
  incident that lists what depends on it, with "shut down by a command on the machine itself" as its probable
  cause. Nothing to configure; agents update themselves. A stop of the agent's service alone says nothing, and
  a host gets at most thirty minutes of this in a day, each time on its timeline. (#472)

## [0.5.4] - 2026-12-21

### Changed

- **An info alert is seen, not taken.** An incident that only informs no longer says "Nobody took it yet"
  or offers "I'm on it". Its button says "Got it" ("Ciente"), on the overview, on its page, in Telegram and
  in Epibot's card; pressing it turns the row into "Seen by …", and a minute later the notice leaves the active alerts,
  their count and the panel by itself, for everyone. The incidents list still shows it as open, with who saw it, and it ends by itself as before. (#474)

### Fixed

- **What starts after its parent is no longer an alert.** When a node answered again after a restart, every
  machine on it that was still starting opened an incident in that instant and closed it seconds later, and so
  did the services of a machine that had just answered. Now what depends on something that came back has three
  minutes to come back too, level by level, whether the parent's failure had opened an incident or not; and a
  dependent never announces itself ahead of the parent that then lists it. (#470)
- **Epiak waits when its own machine restarted.** A node restarting in under two minutes took Epiak and its
  neighbours down together, cleanly, and Epiak came back alerting for neighbours that were still starting. A
  start now settles, with one summary, whenever the machine it runs on restarted while it was away. (#471)
- **Epibot looks before it says Epiak lacks something.** Asked for the pending security updates, it read the
  updates of Epiak's own agent and answered that Epiak does not watch the system's, with three alerts open about
  them. Every question now carries what is open at that moment; the catalogue no longer offers the agent's
  updates for the system's, and says where the system's are; and Epibot's module (0.3.2) searches the guide and
  the measures before saying Epiak does not have something. (#475)

## [0.5.3] - 2026-12-17

### Fixed

- **No more alerts for what is already back.** What is read every minute and confirms in a minute, such as
  Coolify, Proxmox and the hosts they report, could have its failure confirmed by the clock while the reading
  that said it was back was on its way: the incident opened and closed in the same instant, with a message for
  each. Now the clock waits five seconds for that reading. A failure nobody reports again is still told, those
  five seconds later. (#468)

## [0.5.2] - 2026-12-17

### Changed

- **What Epibot knows is one click away.** The notebook, the nights and the proposals were behind a quiet
  link in the list of conversations. Epibot's place now has tabs at the top, on a computer and on a phone:
  Conversations, What it knows, Nights, and Proposals with how many wait. (#466)

### Fixed

- **Epibot finds what happened on a host, not only to it.** Asked whether a container of a host ever died for
  lack of memory, it looked at the containers as they are now and said no; asked for a host's incidents, it
  got only the host's own outages. Now those of its checks, containers and limits come too; it can ask what else failed around a time; and a search of the
  knowledge base that finds nothing with every word tries with any of them. The same reads are on the MCP
  server, and the API takes `host` on `GET /incidents` and `words` on `GET /knowledge`. (#464)

## [0.5.1] - 2026-12-17

### Fixed

- **Epibot finds its own note when you do not name the host.** A conversation got the notes of the hosts its
  words named exactly, and people ask about jellyfin, not about the machine it runs on. Now what bears on the
  question comes first, by subject and then by its words, and the rest of the notebook follows while it fits.
  (#463)

## [0.5.0] - 2026-12-17

### Added

- **The weekly study tidies the knowledge base, with your yes.** After it, Epiak prepares one card with up to
  forty drafts of the review queue rewritten by the AI, before and after, and one with the entries about
  what no longer exists, to archive. Any operator approves, unticks or declines, under What Epibot knows ›
  Proposals or in Telegram, where each linked operator gets the cards in their own chat, without a sound,
  after a message about what the week's study wrote. (#448)

## [0.4.1] - 2026-12-17

### Changed

- **The learning mode writes fewer and plainer notes.** A note is one short sentence that names things as a
  person does, never by a key such as check:12. What only informs, like a container's new image, is no
  longer studied. An outage of many hosts at once is told once, for the installation, and not again under
  each host. The Epibot plugin is 0.3.1. (#460)

## [0.4.0] - 2026-12-17

### Added

- **Learning mode: Epibot studies your installation at night.** Once a night, and more widely once a week,
  it reads what Epiak measured and what your team confirmed, and writes short notes in a notebook of its
  own: how something usually fails and recovers, what fails together, what was found out. A note enters
  conversations once its evidence falls on three days or an operator confirms it. Off until an
  administrator turns it on in Settings › AI, which shows what would be sent first. Error texts, logs,
  command output and drafts never go. (#448)
- **What Epibot knows**, beside the conversations: the notes by subject, each with its evidence, to confirm,
  correct, pin, delete or write, and what each night did, with an undo for the last one. (#448)

### Changed

- The Epibot plugin is 0.3.0. An older one keeps working, without the learning mode. (#448)

## [0.3.3] - 2026-12-17

### Fixed

- **A menu opens over the whole screen in the glass looks.** On Availability, Insights and Epiak from the
  inside, the panel below covered half of the period menu. (#456)
- **What only informs is not said to be resolved.** The overview said that a container "was updated to a new
  image was resolved": its last incident is now told in the sentence of how it ended, and notices are left
  out of it. A host's and a check's page call a notice a notice, and the Resolved tab of the incidents is
  called Closed, since it also holds what was closed without coming back. (#457)
- **A probable cause never shows an internal code.** When the cause was another incident of a threshold, its
  sentence began with a code; it now quotes that incident's title. (#457)

## [0.3.2] - 2026-12-17

### Added

- **Undo for your own things.** A saved view or a pinned chart that Epibot made, changed or deleted can be
  put back from its card for an hour. (#447)

### Changed

- **Discarding many drafts shows each by its title.** Asked to discard several, Epibot put a list of numbers
  on the card; now it has a line for each, to untick or to open. (#447)

## [0.3.1] - 2026-12-17

### Fixed

- **A long review queue can be approved after it is rewritten.** A rewrite waited one hour to be accepted,
  and a queue of hundreds takes most of an hour to rewrite: the first ones would have failed. It waits a
  day now, and what a card showed is confirmed even when Epiak restarted in between. (#453)

## [0.3.0] - 2026-12-17

### Added

- **Epibot does what you can do in the interface.** Ask in your own words: "accept every draft of the
  review queue", "put tier=core on these three hosts", "create bia as an operator". It finds the action
  among everything Epiak can do, and your role decides what it may ask for. (#447)
- **One card for the whole request.** Reading, and preparing a rewrite, happen at once. Anything that
  changes something waits on one card: what will be done and to what, with the value before and after;
  untick what you do not want, approve once, follow it, stop it. Deleting, users, and what its screen
  protects with your password ask for it on the card, and what you type there never reaches the
  assistant, the log or the database. (#447, ADR-0023)
- **The same card in Telegram.** One that waits two minutes goes to the private chat of the account you
  linked, with a button for each item. What needs a password is approved in Epiak only. (#447)
- **Epibot knows where you are.** The page you came from, the time, the names of the screens, and what
  each setting accepts. When a word could be two things it asks, with the answers to tap. (#447)
- **An evaluation of the assistant**, `tools/epiboteval`: forty requests as people write them, against
  real demo servers, graded by what changed on the server and not by another model. (#447)

### Changed

- **Rewriting a draft with AI never fills what the draft left empty.** A model would write a likely fix
  where nobody had written one. The field stays empty, for who solved it. (#447)

## [0.2.12] - 2026-12-16

### Security

- **Testing the AI provider at another address no longer sends it the saved key.** An administrator's API
  token, which may not change the provider, could have the key sent anywhere. The key is now asked for
  again, as when saving. (#449)

## [0.2.11] - 2026-12-16

### Fixed

- **The assistant and MCP clients can read metrics.** The `query_metrics` tool asked an address that
  does not exist and answered "not found" to every query; Epibot uses the same tool. A query written
  wrong now comes back with what is wrong in it. (#443)
- **Every open incident is listed.** With more than a hundred open at once, the overview, the incidents
  screen and the assistant showed the newest hundred and did not say so. (#445)

### Security

- **Go 1.27.5 and golang.org/x/net 0.64.0**, which fix six advisories that reach Epiak: memory or
  processor time a crafted request could spend. (#446)

### Added

- **A test that calls every tool and every read address** of a whole running server. One that is left
  out fails the test, so a tool that does not work cannot go unnoticed again. (#445)

## [0.2.10] - 2026-12-10

### Fixed

A review of every screen, in Portuguese, on a 1440 px screen in both themes and on a 390 px phone,
found defects on most of them. This release fixes them. (#433)

- **Charts.** A chart's title is whole: its controls (events, baseline, pin, add to a panel) take the
  line under it when the card is narrow, and they look alike. The last time on the axis is no longer
  cut on a phone. Ticks never repeat a value after rounding ("0,01 / 0,01"), counts get whole-number
  ticks, and zero on a duration axis is written "0". The check's results and Epiak's own measurements
  have names in the legend instead of raw series names.
- **Phones.** Availability shows every column; the network map is readable at a phone's width; the
  maintenance calendar scrolls instead of overlapping; settings lists, the hosts list and the insights
  tabs fit; search boxes and selects reach the edge; a TLS fingerprint breaks between bytes.
- **Lists line up.** Numeric headers sit over their values (containers, agents); a problem row's glow
  stays on its rule instead of boxing the first column; severity is a column of coloured marks on the
  thresholds and on resolved incidents; the network score is a column on the overview.
- **Settings screens.** The title and main action share the width of what they act on: lists use the
  full width, forms 920 px. A select is as wide as its longest option, never narrower than the text
  fields beside it. File pickers are in the house style and in the interface's language.
- **Portuguese.** Numbers use the decimal comma on the container list, status pages and probable
  causes; the probable cause names the memory it saw ("memória livre") instead of a series id; the
  audit log says what a fix watch waits for; no "(s)" plurals; "Timeline" is "Linha do tempo", and a
  dozen sentences that read as translations were rewritten.

## [0.2.9] - 2026-12-10

### Fixed

- **Open incidents line up on a wide screen.** On the incident list each open incident was laid
  out for a narrow panel: the reason wrapped into a narrow column beside the title, the time sat
  top right and the owner and buttons dropped to a second line. Now, when the list is wide, every
  row shares the same columns (severity, what happened with the reason under the title, how long,
  who is on it, actions), so they line up from one row to the next. A narrow list, such as the
  overview's panel or a phone, keeps a stacked card. (#432)
- **Two buttons fit again in Portuguese.** The review of 0.2.8 made the container list's
  *Esperar* / *Deixar de esperar* and the fix watch's *Acompanhar…* longer, and on the container
  list the row's menu button was pushed out of the table. They are short again, and the toggle now
  fills its column, so every row's toggle and menu line up.

### Changed

- **The README is shorter and starts the demo with one command.** `curl -fsSL
  https://epiak-project.rafalab.dev/demo.sh | sh` downloads the latest release, checks it against
  the published checksums and starts the demo. Only the overview screenshot stays; the other
  screens are on the project's site. The text was reviewed in both languages. (#431)

## [0.2.8] - 2026-12-09

### Changed

- **The Brazilian Portuguese of every screen and message was reviewed.** About 620 sentences now
  read as a Brazilian would write them, not as a translation: a thing is named by its kind and its
  name ("o serviço nginx no host web1"), Epiak is the subject when it is Epiak that stopped seeing
  something, and words follow one glossary (checagem, rótulo, convidado, afetado). The rules are in
  `docs/design/MESSAGES.md`. The English text did not change, except where new sentences needed it.

### Fixed

- **A service that comes back after a long outage closes as back, not as "no data".** A failed
  systemd service closes when the agent lists the units again without it, but only while its last
  failed reading was still in the 5-minute look-back. A host down for longer came back with the
  service running, and the incident closed as "the data no longer arrives". It now says
  *The service … is running again on the host …*. The same holds for the other limits that end
  with their condition: kernel taint, reboot required, and security updates.
- **A closing names what the limit watches.** Three closings said "this limit" with nothing else:
  the data stopped arriving, the limit is no longer monitored, and the limit is no longer crossed.
  They now name the thing (*the service nginx on the host web1*, *the disk /var of the host web1*),
  and the first one says that without the data Epiak cannot tell whether the problem was resolved.

## [0.2.7] - 2026-12-09

### Fixed

- **An incident closes when its machine comes back right after Epiak restarts.** When the server
  and the machines it watches restart together (a power outage, say), a machine still booting
  fails its first check, then passes a few seconds later. That pass was not seen as a recovery: the
  incident stayed open and kept sending reminders until the next restart. A failure right after a
  restart, of something whose incident is still open, is now taken as the same outage, so the next
  pass closes it.

## [0.2.6] - 2026-12-08

### Added

- **Epibot can change Epiak for you, after your yes.** Ask it to put a host or a check in
  maintenance, to end a running maintenance, to take an incident, or (administrators) to mark a
  host On demand or take the mark away. The conversation shows the change in Epiak's own words with
  *Approve* and *Reject*; nothing changes before the click, so a line planted in a log can never
  silence an alert. Approved, the change is made in your name through the same route as its
  screen, and the audit log names you and the agent. A card unanswered for an hour expires. The
  Epibot plugin does not change: these arrive as tools marked `changes` in the agent contract.
- **MCP:** `list_maintenance` lists the maintenance windows, and `set_on_demand` marks a host On
  demand (administrators).

### Fixed

- **Every incident's page leads to its host.** An incident about a limit on a series (a new
  reachable port, a container, a disk) had no link to anything, since its object has no screen of
  its own. The incident now names the host it is about, and its page always offers *Open the host*,
  beside the check's own page for a check's incident. The new-port alert says to *disable* the port
  on the host's page, as the button is called since 0.2.5.

### Changed

- **MCP:** `end_maintenance` ends the window as the screens do, keeping it on record so the time it
  covered still counts as maintenance; it deleted it before. It also ends a switch (maintenance
  with no end).

## [0.2.5] - 2026-12-07

### Changed

- **Every listening port can be disabled and enabled.** On a host's page, each row of *Ports and
  firewall* has one button, *Disable* or *Enable*, not only a new port. A disabled port never
  raises the "new port reachable" alert and the server never connects to it. It stays disabled by
  protocol and port, also when the port closes and comes back. A port only the host itself reaches
  can be disabled too, so it stays quiet if it later opens to other machines. This was *Accept*
  and *Undo*, offered only on a new port; the API is the same.

## [0.2.4] - 2026-12-07

### Fixed

- **Testing the Epibot plugin no longer breaks the Plugins screen.** A test that found nothing
  answered without its list of objects, and the screen failed with "Something went wrong". The
  agent plugin never finds objects, so its test always did. Its test now says the module loaded
  and answered, and its row says it is an assistant that reads no hosts, instead of counting
  objects it never reads.

## [0.2.3] - 2026-12-04

### Changed: dependencies suggested by a host's traffic say what they are

- **The service a port usually is.** A suggestion now reads "Uses NFS on nas2 · Port 2049: usually
  NFS, which shares folders over the network", for some thirty common ports, and says so plainly
  when Epiak does not know the port.
- **What recording the dependency does, said once.** The suggestions sit in one block that says
  it: when the other host goes down, this host's alerts come in as a consequence of that outage,
  not as separate problems. Both hosts are monitored either way.
- **The agent's own connection to Epiak is no longer suggested.** Every agent talks to Epiak; that
  is the agent reporting, not a dependency of the host's work. Accepting it would have made every
  host's alerts consequences of Epiak's own host going down.

## [0.2.2] - 2026-12-04

### Added: Epibot answers questions about Epiak from Epiak's own guide

- **The guide inside the binary.** Ask Epibot how something in Epiak works or where it is ("how do
  I give you access to a host?") and it searches the guide of your version, reads the section and
  answers in your language, naming the page; when the guide does not cover it, it says so. The two
  reads, `search_guide` and `read_guide`, are also offered to MCP clients.

### Security

- **Host commands the AI proposes.** A recursive `grep` (also as `-d recurse` or an abbreviated
  `--rec`) is read as reading the folders it walks, the current one included, so it needs the
  person's approval like any other read of the host. A redirection whose file name hides a newline
  or another control character is refused. A reboot behind an unknown program keeps the rule that
  it runs alone.
- **Text from a host cannot close its own fence.** What a host returns reaches the model inside a
  marked block; a host whose output writes the block's closing mark no longer ends it early.
- **A plugin receives only the secrets it declares.** A module replaced in the plugins folder never
  receives a secret an earlier one was given; the next save drops it from storage.
- **A webhook's address stays out of errors.** A failed webhook request no longer shows its address,
  which may be its secret, on screen or in the "channel failing" incident.

### Fixed: data and history

- **An emptied read deletes nothing.** A Proxmox VE or Coolify read that comes back without a single
  guest, node, server or resource, while the inventory still follows some (a token that lost its
  rights reads an empty list), changes nothing instead of deleting every host the reader created.
- **Restoring a backup without its history** works from a backup of an older version, in one
  transaction, and a restore that stopped halfway finishes at the next start. Backups interrupted
  by a stop are marked failed and their leftovers removed; a failed automatic backup is tried again
  an hour later instead of the next day.
- **Importing part of the settings** no longer changes how long history is kept.
- **A damaged rollup block** (a power cut during its write) is set aside instead of stopping the
  start; long reads of rolled-up data stop at the query limit instead of filling the memory.
- **The agent's buffer** survives a full disk and a crash without losing its place or the record of
  what it had to drop.
- **Renaming a host** carries its AI sessions, repair proposals and conversations, and the preview
  counts them; renaming back keeps the host's first name.
- **A scheduled report** that waited for its summary when Epiak stopped is sent at the next start,
  once, while it is still the latest.

### Fixed: what the interface does

- **No blank screen.** A mistyped time zone no longer blanks the app, and a screen that fails to
  draw keeps the menu, says so and is tried again at the next navigation.
- **Pages start over for each host, incident and conversation** (an install command no longer stays
  on another host's page). Incidents, Server and Routing say when their request failed; a pinned
  chart whose host could not be read says so, and one that is gone can be unpinned.
- **Switches** inside a form field keep their own size (they were drawn as tall squares on
  Settings › AI).
- **Forms.** A duration field takes what is typed at once; version conflicts are shown on
  Settings › AI, Backups, the health report and a host's limits; restore, back up, password,
  token and configuration cannot be sent twice; the number of backups kept can be cleared and
  typed again. Screens in UTC read and draw maintenance ends, month ranges and the calendar in UTC.

### Fixed: smaller

- An agent no longer looks silent when a contact lands while its silence is being reported. The
  background work stops before the database closes, on a stop and after a restore. Plugins: two
  installs of one name, a name with a hyphen or a dot, a failed inventory sync and a deleted module
  coming back are handled. And about thirty smaller faults found by the same review.

## [0.2.1] - 2026-12-03

### Changed: two-factor says why it cannot be turned off, and warns when it is off

- **The "Turn off" row is never missing.** When the installation requires two-factor of your
  account, the row stays with its button disabled and one sentence: who requires it, and, for an
  administrator, a link to change who must use it. Saving "Nobody" there tells you that you may now
  turn yours off, and turns nobody's off by itself.
- **A warning that stays.** An administrator who signs in with a password only sees a mark and one
  sentence in My settings and on the Settings page: the password alone opens everything. It goes
  away only when two-factor is turned on.

### Changed: the time Epiak itself was away is said, never called "no outage"

- **Epiak remembers when it was away.** Every start records the time since the run before ended,
  and whether it stopped cleanly. The first start of this version looks once over its own check
  data for the times it was away before, such as the power cuts of the last days.
- **The Availability screen says what it did not measure.** A row with time not measured shows
  "Not measured for 3 h 12 min", which opens to the stretches, and is never folded under "N hosts
  with no outage": those rows have a fold of their own. The head of the report says once how long
  Epiak was away in the period. The CSV gains `away_s`; the API report gains `away_s`, `absences`
  and `epiak_host`.
- **Epiak's own host** (the host whose agent runs on Epiak's machine, "Epiak runs here" on its
  page) counts as down the time Epiak did not stop cleanly, or was off for two minutes or more,
  with an outage in the list. Every other host keeps that time as not measured. No incident is opened and no message is sent.

### Changed: On demand on any host

- **On demand** is now available on any host's page, not only hosts read from Proxmox VE, Coolify
  or a plugin. On a host with no reader, the explanation states that "off" means its host check
  does not answer (so a real failure is not reported either), and the switch is disabled when the
  host has no host check.

## [0.2.0] - 2026-12-03

### Added: Epibot, an agent to ask and to look into a host

- **A conversation with an agent.** With the Epibot Agent plugin installed and on, a place named
  Epibot appears in the bars, and "Ask Epibot" on the page of an incident and of a host. You ask in
  your own words and the answer comes with its conclusion first, what to check first, and each fact
  as a link to the incident, check, host or knowledge entry it came from. A fact with no source is
  left out. It consults what the person asking can read, never more.
- **Looking into a host.** In Settings › AI › Access to hosts an administrator gives an access host
  by host: a user on the machine, a key Epiak makes and keeps sealed, and one of three modes (only
  diagnose; repair, asking first; repair by itself). With it, an operator can ask Epibot to look
  into the host, or press "Investigate with the AI" on an open incident. Every command is
  classified by Epiak's own rules before it runs: what only reads runs, a repair is a plan a person
  approves, and what destroys data or locks people out never runs, whoever approves.
- **A repair proposed in a conversation always waits** for the yes of the person who owns it. After
  it runs, Epiak checks the incident again, writes on its timeline what ran and who approved, and
  leaves a draft in the knowledge base.
- **Conversations are private** (nobody else reads them, an administrator included), kept for 30
  days after their last message, and the audit log records that they happened and what they ran,
  never what was said.
- **Without the plugin none of this exists**: Epiak has the probable cause only, and no screen or
  address for a conversation or for an access to hosts.
- The guide: [docs/guide/epibot.md](docs/guide/epibot.md).

### Added: a plugin can provide an agent

- A plugin whose description says `"provides": "agent"` exports `agent_turn`: it receives a
  conversation and answers with the one thing it wants (ask the model, consult a read tool, run a
  command, propose a repair, say something), and Epiak does it or refuses. The plugin only thinks:
  a turn has 2 seconds, no network, and an answer of at most 256 KiB. At most one agent plugin is
  on at a time. The kit (`pluginkit`) has the types and a harness to test a turn; the contract is
  in the [plugin guide](docs/plugins/guide.md).

### Added: the project's plugins come with every release

- A release now publishes the project's plugins as modules ready to install
  (`epiak-plugin-epibot.wasm`, `epiak-plugin-unifi.wasm`, `epiak-plugin-proxmox.wasm`,
  `epiak-plugin-coolify.wasm`), in the same signed checksums as the server and the agents.

### Changed

- A plugin's sleep now ends with its call instead of holding it past the time limit.
- The database gains the tables of the conversations and of the access to hosts when the server
  starts (three migrations). Nothing of it is used until the agent plugin is installed and on.

## [0.1.5] - 2026-12-03

### Added: three looks to choose from

- My settings › Appearance has a choice of look, kept on the device beside light and dark, each
  with a small live sample. **Instrument** is today's and stays the default: solid panels, square
  corners, the frame's cut. **Glass A** keeps the square shapes and the cut, with panels and bars
  of glass over a soft canvas of colour. **Glass B** has round panels that float, round bars, and
  marks and the alert button as pills.
- No look changes what the screens say: colour still means only what is open, marks, type and
  sentences are the same, and text keeps 4.5:1 over the worst place of the canvas behind the glass.
- Glass turns solid, keeping the look's shapes, when the system asks for less transparency or the
  browser cannot blur. A panel on a television is always Instrument. The bar and background
  choices apply to Instrument.

## [0.1.4] - 2026-12-03

### Changed: three places moved to where you look for them

- Status pages are now the third choice of Charts, Containers are a view of Hosts (next to the
  hosts' own views, with its counters and search), and Plugins in Settings is a list with a
  group of its own, where a plugin is turned off or removed from its row. The old addresses
  (`/settings/status-pages`, `/containers`) still work: they open the new place with the same filters.
- Installing a plugin is always in plain sight: "Install a plugin" is at the top of the Plugins
  screen, whether or not any is installed, and the Settings index shows a card for each installed
  plugin.

### Added: addresses discovery never scans

- Settings › Discovery has a list called "Never scanned": an address, a range of addresses or a
  network, each with a note saying why (a printer that crashes when probed, a neighbour's
  equipment). Discovery never scans, checks or looks up the name of what is listed, a device
  already found there leaves the Found devices list, and the form warns when an entry covers a
  whole registered range. The list is in the configuration export and import.
- An address added to the list while a scan is running is left alone from that moment: the
  server's scan checks the list before every probe, and a scan running on an agent is cancelled
  and given again with the new list.

## [0.1.3] - 2026-12-03

### Changed: screens you can read at a glance

- Every screen follows one written standard for room and marks. A line has three weights (the
  name, what is wrong, the detail), the time is at the right, running text is at most 72
  characters wide, nothing is said twice, a conclusion comes before its evidence, and three or
  more equal lines fold into one that opens.
- A small label, the mark, says what differs from the rest: a severity, a state such as a draft, a
  kind such as a resolution. It is drawn one way everywhere (it was drawn 23 ways). Capitals are
  kept for four words on something open: critical, high, exposed, silent.
- Colour only on what is open, in its own severity: a list no longer paints red an outage that is
  over, and the containers no longer paint every incident as critical. A row's rule on the left is
  the worst severity open on it, and nothing when nothing is open.
- A time in a list is how long ago, with the short date under it and the full one in the tooltip.
  The page of one thing (an incident, a check, a knowledge entry) shows the exact time, with
  seconds.
- The probable cause shows the model's conclusion first, then what to check first when the model
  says it, with the reasoning folded behind a line that says how many points and facts it holds.
- The incidents page has four counters that are its views: Open, Nobody on it, Resolved and All.
  Search, severity and period apply to every view. The old address with `?state=all` opens All.
  The cards of the open incidents and the timeline are as they were.
- The knowledge base drops the object's name from titles inside its group, shows kind, state and
  author in columns, and folds runs of equal entries. "What we know" shows the entry about this
  very host first and never twice.

### Changed: one way to save in Settings

- A settings screen has one bar to save, at the foot of the window, for the whole screen. It
  names what changed ("2 changes not saved: Automatic backups, Backups kept"), with Save and
  Discard. Backups had two Save buttons and Discovery had boxed pairs.
- The AI's switches no longer take effect the moment they are flipped: like every other setting,
  they wait for Save.
- A form that creates something ends with a button named by what it creates ("Create host") and
  Cancel. An action that happens at once (Back up now, Send a test) sits beside what it acts on.
- A setting that is on or off is a row with its switch at the right, and settings screens keep a
  readable width.

### Changed: Portuguese

- A check "para de falhar"; it no longer "volta a passar". Messages, the incident's page and the
  watch of a fix say "parou de falhar" and "verificações seguidas sem falhar".

### Fixed

- On a phone, a long badge on the hosts list pushed the page wider than the screen.
- The owner of an incident is written as the user's name is, not with a capital.
- A data directory with `#`, `?` or `%` in its path had its database opened somewhere else: the
  path was cut at that character, so Epiak started with an empty database beside the real one.
  The path is now read whole.

## [0.1.2] - 2026-12-03

### Changed: after an outage, Epiak says it once

- When Epiak comes back from a stop that was not clean (a power cut, a crash) or from 2 minutes or
  more away, it waits for things to come up before opening alerts. For up to 10 minutes no incident
  opens: a failure is held with its real start, and one that passes meanwhile is forgotten.
  Incidents open from before behave as on any day, and informative records (a machine that
  restarted without a clean shutdown) are still recorded, without a message of their own. A clean
  restart for a release, of a few seconds, does not wait.
- Three messages at most instead of one per thing: the start message says that Epiak waits; 5
  minutes later a partial lists what is still out; at 10 minutes a summary says which machines
  restarted without a clean shutdown ("which points to a power cut" when two or more did), what did
  not come back, and which guests stay off because they do not start at boot. What is still held
  then opens as ordinary incidents, with their real start, said by the summary. Nothing held at 5
  minutes: the second message says everything came back, and the wait ends there. New notification
  events `settling` and `settled`, with their variables and their facts as lists in the webhook
  body; the Overview and the Incidents screen say in one line while Epiak waits
  (`GET /settling`).
- A Proxmox VE guest not set to start at boot, stopped because its node restarted, is off normally,
  on any day: no "stopped after running" incident. One that starts at boot and stays stopped is still
  a problem, and one stopped by hand while its node keeps running is still heard.
- On any day: the closing of an informative record sends no message (it was said once, when it
  happened); a probable-cause message is not sent for an incident that already closed; and a
  container's exits in its host's first 10 minutes after a boot do not make a restart loop.
- A container counts as restarting repeatedly from four exits nobody asked for in 30 minutes (it was
  three), and the Portuguese sentence says "reiniciando repetidamente". A package's new value, duration
  or severity now reaches a limit nobody adjusted when Epiak is updated; an adjusted one keeps its
  value and learns the new default.

### Changed: a host with open problems no longer scores 100

- The health score of a host that answers now loses 30, 20 or 10 points for each critical, high or
  medium incident open on it, listed by its title on the host's card ("−20 The host web1 is low on memory") and
  in the network's panel. Info incidents, things that only happened (a new image, a new port), the
  host's own outage (already in its availability) and what is in maintenance cost nothing, and a
  host that answers never goes below 1: 0 still means down.
- `GET /health-score`: a loss of kind `incident` carries `incident`, `severity` and `title`; `open`
  now lists the incidents that lower the score instead of those it left out. The sentences saying
  that open incidents were "not part of the score" are gone.

### Changed: messages say who, what happened and why it closed

- Every sentence about an incident follows one written pattern,
  [docs/design/MESSAGES.md](docs/design/MESSAGES.md): a situation is a sentence that names its
  subject ("The chronyd service failed on the host web1", "The container blog on the host docker1
  was updated to a new image"), and "·" only joins short loose facts. Titles, timeline lines, the
  incident page, the hosts list and notifications on every channel read the same way, in English
  and Portuguese. No internal names: containers that Coolify runs are called by their resource's
  name everywhere.
- A closing says what ended and why, and who did it when Epiak knows: "alex disabled the host
  web1", "alex removed the host docker1", "alex set the host web1 to On demand". Something that
  recovered says what came back, with the value when there is one, and only that is called
  "resolved"; anything else is "closed".
- Things that happen are not states: a new image, a kill for lack of memory, a restart without a
  clean shutdown, a firewall change and a newly reachable port end as "Only an informative record:
  there is nothing to resolve." and never "return to normal" (resolution `noted` in the API).
- Silence is not a recovery: when a limit's data stops because its host stopped answering or its
  agent went quiet, the incident stays open and says so, with the time, instead of closing as "no
  data". It closes when the data is back and the condition is gone.
- An out-of-memory kill says whose limit was hit and which program was stopped: a container, a
  Proxmox guest or a service that reached its own limit is named, and "the host ran out of memory"
  is said only when the whole machine did. Counts read "8 times", not "8.00".
- The incident page names what was affected, shows a host that keeps going down and up as one line
  with the count and the period, and words "Watching the fix" from what the limit measures, in the
  reader's language.
- Incidents in the API carry the sentences the screens show (`title`, `part`, `closing`,
  `closing_tail`, `merged_into_title`); notification templates gain `{title}`, `{closing}`,
  `{closed_after}` and `{outcome}`. The earlier variables keep working, and templates saved from
  the earlier defaults read as the new closing. Names with markup characters are sent as text to
  Discord and Slack. The e-mail subject is "[Epiak] Incident #12 · title".

### Fixed

- On demand now silences every part of a host that is off: its agent, checks, limits, containers
  and ports, not only its ping. Setting a host to On demand closes the incidents open on it, with
  their own reason (resolution `on_demand`) and who did it, instead of "returned to normal". After a
  server restart nothing opens or closes for such a host before its state is known. A host that is
  on is monitored as before.
- Watching a fix on a limit set at zero (a failed service, a container that stopped by itself) could
  never hold, because it waited for a value below zero; it now holds once the value is back at zero.
- A service that failed and was started again closes at once as recovered, not minutes later as
  "no data"; the same for a kernel fault flag, a pending reboot and pending security updates.
- A host that runs none of the services Epiak knows now has its diagnostics recorded.
- The network map's count of open incidents is readable in the light theme: its red had too little
  contrast on the page's ground.

### Added: the agent on Alpine Linux and other OpenRC hosts

- The install command sets the agent up under OpenRC (an init script run by `supervise-daemon`,
  started at boot), chosen by the init system the host booted with; self-update and removal from
  the host's page work there too.
- On OpenRC, failed or crashed services, the firewall services' state, Alpine's nftables and saved
  iptables files, and the service and top-processes diagnostics are read without systemd. Saving
  the same iptables rules again is no longer seen as a change.
- [docs/guide/agent.md](docs/guide/agent.md) says what differs without systemd.

## [0.1.1] - 2026-12-01

Corrections found after 0.1.0 by using it: on the demo, and with the agent on three real machines
it had not been tried on (Ubuntu with firewalld, nftables and saved iptables rules; AlmaLinux 9 with
SELinux enforcing and Podman 5).

### Fixed: what the interface says

- A host's health no longer says "Nothing lost." while incidents are open on it: the score still
  counts availability, latency and temperature only, and now says how many open incidents it does
  not count (`open` in `GET /health-score`).
- The probable cause no longer names an incident with no relation to the object: an incident opened
  shortly before counts only on the same host, along a dependency, or behind the same hypervisor or
  network path when one of the two is a host's own incident. An object that has since left the
  inventory (a container that is gone) keeps the host its name carries.
- A host whose incident is still open while it answers (an unstable one) is among what needs
  attention on the hosts list, as it is among the overview's alerts; so is a threshold incident whose
  series came back before the incident closed. After a server restart, an open incident of a package
  threshold is on its host's row at once, not after the next evaluation.
- Containers that Coolify runs are listed by the name of their application or service, with the
  component when one resource has several (`coolify_component` in the containers API); the
  container's own name stays beside it and is matched by search. "Forget" always shows the
  container's own name.
- The incident page's "Open …" link uses the interface font.
- Network map: the stray square on the border of grouped blocks is gone, the minimap and the zoom
  controls no longer overlap, and the colour selector fits a phone.
- *Settings → Server* has one "Save": the two-factor policy is saved with the rest, first, so a
  cancelled confirmation leaves nothing half saved; the fields are locked while saving.

### Fixed: the agent on more kinds of host

- Red Hat family (dnf): pending updates were reported as 0 and the package lists as just refreshed.
  The agent now follows the package database file and the repository metadata, not directories that
  every dnf run touches.
- nftables: rules kept in files that the main configuration loads with `include` are now read and
  counted, wherever they are under `/etc`, so losing them is seen; the sample files a distribution
  ships in `/etc/nftables` are not taken for a firewall when nothing includes them. Included files
  are opened below `/etc` only, never through a link, within fixed bounds of files, depth and time.
  A host that keeps rules in included files shows "Firewall configuration changed" once after the
  agent updates, because those files are new to the report.
- Podman's health checks, which run as short-lived systemd units, are no longer reported as failed
  services of the host.
- A port opened through systemd socket activation is listed under the program that serves it, not
  under systemd.
- The guide says what the firewall item reads (the service's state and the saved configuration,
  never the live ruleset), and what a Red Hat family host needs for containers and pressure charts.

### Demo

- `epiak demo` starts sooner: the history is written as one block a day instead of through the
  write-ahead log, so three months serve in well under a minute, and the data directory is a third
  of the size.
- The demo shows the AI assistance without a provider: the open `git1/http` incident has a cited
  answer (stored by the demo, checked by the same code as a model's, and named
  `demo-canned-answer`), and two fixes are watched, one of which held. Nothing is sent anywhere and
  no AI setting is changed.

### Changed

- Rollups build each series' labels once instead of once a sample; their output is the same.
- Dependencies moved to their current releases: Prometheus 0.316, node_exporter 1.13.1, SQLite
  1.63.0, wazero 1.12.0 (plugins), the `golang.org/x` modules, the web interface's libraries, and
  the GitHub Actions the workflows pin.

## [0.1.0] - 2026-11-29

The first release published as source and as signed files. The versions before it, v0.0.1 to
v0.0.47, were private pre-releases used to build and measure the project; they are not itemised.
Everything below is new to anyone who did not run them.

How to check what you downloaded: [docs/guide/verify-release.md](docs/guide/verify-release.md).

### Server and storage

- One static Linux binary (amd64 and arm64) with the web interface inside, and a container image
  for both architectures. HTTPS from the first start, with a certificate Epiak makes itself or one
  you install, swapped in without a restart.
- Behind a reverse proxy, `X-Forwarded-For` is read only from the proxies listed in
  `EPIAK_TRUSTED_PROXIES`; without it every client appears to be the proxy. *Settings → Server*
  shows the list in use.
- Configuration in an embedded SQLite database; metrics in an embedded time-series store. Five
  years of history in about 17 GB for 500 hosts: detail fades in steps while peaks and totals stay
  exact. The resource budget is measured on every release.
- A Prometheus-compatible query API, so Grafana connects without a plugin, and remote write.
- Password-encrypted backups in the open age format, automatic or manual, optional off-site copy
  to S3-compatible storage or SFTP, restore, and moving to another machine. The database is saved
  before an upgrade changes its structure.
- Configuration export and previewed import as YAML.

### Collection

- Collection from any Prometheus-format exporter, with keep and drop lists by metric name.
- A Linux agent that only connects out, authenticated both ways with certificates, enrolled with a
  single-use command, updated in waves with a trial that cannot leave a host without an agent, and
  able to remove itself. It buffers data while the server is away. Local checks and named actions
  are written in files only root can change.
- Monitoring packages (Linux, Windows through windows_exporter, Coolify, Proxmox VE) that choose
  which series are worth keeping, which charts a host shows and which thresholds open incidents.
- System signals on Linux hosts: kernel faults, processes killed for memory, how the last shutdown
  ended, an unsynchronised clock, swap, a required reboot and pending security updates (each is
  noted as an incident once it has waited a week). They show as one health checks block on the
  host page, on the charts and in the probable cause.

### Docker containers

- The Linux agent reads the host's Docker engine (or rootful Podman) through `GET` requests to
  four paths (five on Podman), and each container's usage from cgroup v2. Rootless engines are not
  read ([Docker containers](docs/guide/docker.md)).
- A **Docker** screen lists every host's containers in views; the host page has a Containers
  section and each container its page and charts (CPU against its limit, memory against its limit,
  network, exits and kills). Container events are on the overview timeline and the charts, and in
  the probable cause. A container can be marked as expected or forgotten, and an MCP tool lists
  containers.
- Rules open incidents for containers that exit by themselves, restart in a loop, are killed for
  memory, are unhealthy or vanish. While the engine is down they hold the incident instead of
  closing it for missing data, a restart of the server included, and an exited container's incident
  recovers as soon as it runs again. A host's first report is a silent baseline.
- `podman stop`, `podman kill`, `pod stop` and stopping a container's systemd unit are not counted
  as crashes on Podman 4.7 or later (the agent asks Podman's own record of who stopped the
  container, a fifth allow-listed `GET`); on an older Podman an exit with 0, 137 or 143 is unknown
  and not counted. With Docker and Podman on one host the engine read is the first that answers and
  has containers, so a stopped Docker does not hide Podman;
  `epiak_container_engine_up{engine}` says what each socket did.

### Listening ports and the firewall

- The agent reports the host's listening sockets (with the owning program's name) and its
  firewall's services and the hashes of its rule files. The server keeps them, tries one TCP
  connect from itself to each new port at the host's own address, and opens *Port exposed*
  (medium), *Firewall reduced* and *Firewall changed*. A port is accepted on the host page or stops
  alerting 15 minutes after it closes; the server's connect can be turned off in *Settings →
  Server*. Each host's first report is a silent baseline.
- The host page has a **Ports and firewall** block with an **Accept** for a port that is meant to
  be open; port and firewall events are on the charts and in the probable cause.
  `GET /hosts/{name}/ports`, `PUT /hosts/{name}/ports/{proto}/{port}/accepted`.

### Checks, incidents and notifications

- Ping, TCP, DNS, HTTP(S), certificate and internet speed checks from the server with no agent,
  plus checks that run on a host.
- Checks from several vantages: a network check can run from the server and from agents whose host
  allows it in `/etc/epiak/vantage.yaml` (kinds, targets, ports, and whether secrets, custom
  requests or content may be used), down when all fail (default) or when any fails. One incident
  on the check names the vantages that failed; the check page has a row per vantage, and a host
  page says what its agent allows. Without that file, every check runs from the server alone.
- **Test** in the check editor runs the probe once with the form's values and nothing saved, and
  says "Up in 42 ms" or why it is down. It runs from the server, says so when the check also runs
  from agents, is limited to one at a time and twelve a minute per user, and is written in the
  audit log.
- One incident and one conversation per problem: dependencies between objects, flapping and
  micro-outage handling, confirmation, reminders, escalation, routing and on-call, "I'm on it",
  and maintenance windows. Availability and SLA reports, including by label.
- Notifications to Telegram, signed webhooks, e-mail, ntfy, Discord and Slack, with message
  templates and an external heartbeat that tells you when Epiak itself stops. On Telegram, "I'm on
  it" acknowledges only an incident that was sent to that chat, and a switch (on in a new
  installation) lets only linked operators and administrators press it.
- A probable cause for each incident from rules (what failed first, what changed, what left its
  usual range, what containers, ports and the firewall did), kept with the incident.
- Taking an incident starts a watch, without any model, that tells whether the fix held (a metric
  staying on the right side for a while, a check passing a number of times). It says so on the
  timeline, in the conversation and in the knowledge draft. A metric watch counts stored samples
  only, so a gap in the data breaks the run.

### Discovery and plugins

- Network discovery of registered ranges by unprivileged scans, also from an agent on a remote
  segment, with identification of what answered, and one object for one machine seen by several
  sources.
- A plugin system: sandboxed WebAssembly modules on wazero with approved hosts, limits and
  signatures; a Go kit and a guide to write them; Proxmox VE, Coolify and UniFi readers written as
  plugins.

### Web interface

- A live overview, an incident flow designed for a phone, host pages with charts up to five years,
  pinned charts, saved views, PromQL in Explore, a tree and a network map of dependencies, an
  Insights screen, a health score and a health report, and a panel mode for a wall display.
- One button language (primary, secondary, quiet, danger and icon), a square sliding switch for
  every boolean, menus and dialogs that arrive and leave, a highlight that slides between items,
  sentence case for buttons, headings and labels, and a deep dark theme. Durations come from four
  tokens and stop under reduced motion.
- English and Brazilian Portuguese, a visual language of its own, installable as an app, and
  every API write has a screen that uses it. Settings lists keep the view they opened on.
- Public status pages that show only what an administrator chose, and a demo mode with generated
  data (`epiak demo`) that shows a Proxmox cluster, Coolify, discovery, the probable cause, drafts,
  forecasts, Docker containers, listening ports and the firewall, the health list and a check run
  from two places.

### Knowledge and AI

- A knowledge base tied to monitored objects: resolutions, runbooks, known issues and post-mortems,
  drafted from incidents and confirmed by a person.
- Optional AI assistance through one provider the administrator chooses (a local Ollama or any
  OpenAI-compatible server): a probable cause in a sentence, incident summaries, rewriting drafts,
  PromQL from a question and a health report summary. Nothing is sent without a provider and a
  feature switched on, after the exact request is shown; a monthly token cap is available, and no
  fallback or second try goes past it.
- The model's probable cause is a set of claims, each with the facts of the incident it rests on,
  shown in Epiak's own words beside the rules' cause, with ratings for the rules and the model
  apart. Structured output is given up only when the request without it is answered.
- An MCP server for assistants, with tools bound to the caller's API token.

### Sign-in and accounts

- Two-factor sign-in with TOTP codes from any authenticator app and ten single-use recovery codes,
  required of nobody, administrators or everyone (administrators by default on a new installation;
  set it up on your own account first in *My settings → Security*, then require it in *Settings →
  Server*). `epiak reset-two-factor <user>` is for the last administrator who lost the phone.
- A list of your sessions, each of which you can end; a session ended elsewhere loses its live
  updates within 5 seconds. A password change or reset signs out the user's known browsers and
  ends any sign-in waiting for its code.
- The password (and the code, with two-factor) is asked again before a change that could take over
  an account or the installation: a password, a user (creating, disabling, enabling, removing), a
  token, a backup download or restore, the AI provider, removing an agent and the like. The window
  then lasts 10 minutes, or less with `EPIAK_REAUTH_WINDOW`.
- An API token reaches monitoring reads and writes, and no account or whole-installation route
  (users, passwords, two-factor, sessions, tokens, backups' download and restore, the configuration
  file, agent installation and removal): those answer `403 session_required`.

### Security

- Argon2id passwords, hashed sessions and tokens, secrets sealed with a key kept apart from the
  database, an audit log, roles, throttled sign-in and CSRF protection. See
  [SECURITY.md](SECURITY.md) for what each part can reach and what is not covered yet, including
  what the agent reads (the Docker socket and, on Podman, one container's stop record; the kernel
  log; listening sockets and firewall file hashes) and runs (the package manager, read-only;
  network checks for the server, only as its host's `vantage.yaml` allows), and the server's own
  TCP connects to new ports of the hosts it monitors.
- No default password: without `EPIAK_ADMIN_PASSWORD`, the first start writes a one-time random
  password for `admin` to the log.
- Viewers do not read a check's headers, body or query string, nor a target's or a webhook's query
  string; error messages carry no addresses. The heartbeat address is sealed and never shown again.
  A stored password or token is sent only to the endpoint it was given for: moving that endpoint
  needs it typed again, while another path on the same endpoint keeps it (saving, testing and
  following a redirect agree on this).
- Every sign-in attempt is counted before anything is checked; a browser that signed in before keeps
  its own count, and the password's wrong tries and the code's are counted apart. HSTS is sent for
  7 days once a trusted certificate is in place.
- Checks run by an agent: a refused connection is always unknown, never down, whatever the reason
  code; a redirect to another endpoint drops the check's own Authorization, Proxy-Authorization and
  Cookie headers; the metadata blocklist also covers 169.254.170.2, fd00:ec2::23 and 192.0.0.192;
  and a host named `server` cannot be chosen as a vantage, as its name is the server's own.

### Project

- Apache License 2.0. Built from specifications and architecture decision records kept in the
  repository ([docs/decisions/](docs/decisions/), [specs/](specs/)).

[Unreleased]: https://github.com/rbferreira/epiak/compare/v0.2.9...HEAD
[0.5.3]: https://github.com/rbferreira/epiak/releases/tag/v0.5.3
[0.5.2]: https://github.com/rbferreira/epiak/releases/tag/v0.5.2
[0.5.1]: https://github.com/rbferreira/epiak/releases/tag/v0.5.1
[0.5.0]: https://github.com/rbferreira/epiak/releases/tag/v0.5.0
[0.4.1]: https://github.com/rbferreira/epiak/releases/tag/v0.4.1
[0.4.0]: https://github.com/rbferreira/epiak/releases/tag/v0.4.0
[0.3.3]: https://github.com/rbferreira/epiak/releases/tag/v0.3.3
[0.3.2]: https://github.com/rbferreira/epiak/releases/tag/v0.3.2
[0.3.1]: https://github.com/rbferreira/epiak/releases/tag/v0.3.1
[0.3.0]: https://github.com/rbferreira/epiak/releases/tag/v0.3.0
[0.2.12]: https://github.com/rbferreira/epiak/releases/tag/v0.2.12
[0.2.11]: https://github.com/rbferreira/epiak/releases/tag/v0.2.11
[0.2.10]: https://github.com/rbferreira/epiak/releases/tag/v0.2.10
[0.2.9]: https://github.com/rbferreira/epiak/releases/tag/v0.2.9
[0.2.8]: https://github.com/rbferreira/epiak/releases/tag/v0.2.8
[0.2.7]: https://github.com/rbferreira/epiak/releases/tag/v0.2.7
[0.2.6]: https://github.com/rbferreira/epiak/releases/tag/v0.2.6
[0.2.5]: https://github.com/rbferreira/epiak/releases/tag/v0.2.5
[0.2.4]: https://github.com/rbferreira/epiak/releases/tag/v0.2.4
[0.2.3]: https://github.com/rbferreira/epiak/releases/tag/v0.2.3
[0.2.2]: https://github.com/rbferreira/epiak/releases/tag/v0.2.2
[0.2.1]: https://github.com/rbferreira/epiak/releases/tag/v0.2.1
[0.2.0]: https://github.com/rbferreira/epiak/releases/tag/v0.2.0
[0.1.5]: https://github.com/rbferreira/epiak/releases/tag/v0.1.5
[0.1.4]: https://github.com/rbferreira/epiak/releases/tag/v0.1.4
[0.1.3]: https://github.com/rbferreira/epiak/releases/tag/v0.1.3
[0.1.2]: https://github.com/rbferreira/epiak/releases/tag/v0.1.2
[0.1.1]: https://github.com/rbferreira/epiak/releases/tag/v0.1.1
[0.1.0]: https://github.com/rbferreira/epiak/releases/tag/v0.1.0
