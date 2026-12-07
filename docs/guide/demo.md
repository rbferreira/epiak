# Trying Epiak with generated data

`epiak demo` starts Epiak on a made-up homelab with months of history, so you can look around
before installing it, or take screenshots that look like a real installation.

```sh
make ui && go build -o epiak ./cmd/epiak
./epiak demo                       # 3 months of history, http://127.0.0.1:8080
./epiak demo --months 12 --listen 127.0.0.1:9090 --data-dir ./demo-data
```

It prints the address and an administrator password, shown once. Everything else is the ordinary
server: the overview, incidents, charts up to the whole history, availability, maintenance,
knowledge, panels, settings.

- **Made up, and reproducible.** Eighteen hosts (a two-node Proxmox VE cluster with its guests, a Coolify server with three
  applications, a NAS, a gateway, a Windows machine, services) with HTTP, TCP, ping, DNS and certificate checks, dependencies, labels, a panel, past
  maintenance windows and incidents: short flaps, a long outage and one still open. The same seed
  gives the same history, so screenshots can be taken again.
- **Nothing leaves the machine.** Names and addresses are reserved for documentation
  (`example.com`, `192.0.2.0/24`, `198.51.100.0/24`, `203.0.113.0/24`); the checks are answered
  from the scenario and the agent download is skipped. New samples keep arriving, so the charts move.
- **Temporary unless you keep it.** Without `--data-dir` the data lives in a temporary directory
  that is removed when the demo stops (Ctrl+C). With it, the directory stays; run the demo again on
  an empty one.
- **Plain HTTP on a loopback address.** The demo has no certificate; keep `--listen` on
  `127.0.0.1`.

Generating three months takes about half a minute and about 100 MB on disk; `--months`
goes from 1 to 12. Every screen shows a line saying the data is generated.

## What to look at

The demo is made so that what sets Epiak apart is on screen in the first five minutes. Everything
below is produced by the product itself from the generated data, not drawn for the demo.

- **Hosts**: the list is grouped by where things run: the cluster `homelab` with its nodes and
  guests, the Coolify instance `apps` with its server and applications, and the machines on their
  own. Open a guest (`git1`): the hypervisor's charts, "runs on", and the node's temperature.
- **Found devices** and **Network map**: a scan of the home network. Two access points, a printer, a
  TV and a phone are not monitored yet, each with the check Epiak suggests from its open ports;
  two devices are unidentified and highlighted as new. On the map, shapes tell the kinds apart and
  only the open incident has colour.
- **Incidents**: open `git1/http`. Its **probable cause** is a change made to the check minutes
  before and the memory of the host out of its seven-day range; **What we know** says what fixed it
  **last time**. The hypervisor's outage (`pve1`, in the past) is one incident with every guest and
  check it took down listed under it; `sensor1` is flapping, so its incident is unstable.
- **Knowledge**: confirmed entries of every type, and a **review queue** of drafts Epiak wrote from
  incidents that resolved.
- **Charts** of a host show marks for incidents, maintenance windows and configuration changes.
  **Overview** shows a **forecast** ("`docker1` reaches 90 % in about 6 days") and the **health
  score** with its arithmetic: `docker1` answers, and loses points for the problems open on it.
- **Maintenance**: a window running now, one planned and several ended.
- **Agents**: `nas1` has an old agent that stopped talking weeks ago; the others report, so their
  hosts keep showing data.
- **Containers**: fourteen containers on `docker1` and `git1`: a reverse proxy, two databases, the
  Coolify applications, a Compose project and some workers. Each view has something: one container
  is unhealthy, one that must always exist has vanished (its incident is open), one was stopped on
  purpose. Open `image-resizer` (restarted three times last week) and `report-builder` (killed for
  memory four days ago: a mark on the charts, and the probable cause of an incident that resolved).
- **A host's page** (`docker1`): **Health checks** with updates pending (some security), a reboot
  waiting, swap and the clock; **Ports and firewall** with the ports the host listened on from the
  start, a firewall that is on, a port disabled by `admin`, one bound to loopback only, and a new
  port that a container published (`8080`), reachable from the server and not disabled, with its
  incident open.
- **From several places**: the check `web1/http` runs from the server and from the agent of
  `offsite1`; one night the agent saw the site fail for nine minutes and the server did not, so
  nothing opened. `offsite1` shows what its vantage file allows.
- **AI assistance, without a provider**: open `git1/http` again. Beside the rules' cause there is an
  answer "Written by demo-canned-answer": a summary and four claims, each followed by the facts it
  rests on (the past incidents, the knowledge entry, the chart that moved, the change to the check),
  and "1 unsupported claim left out". It is a canned answer stored by the demo, read and checked
  by the same code as a model's; no provider is configured, nothing is sent, and Settings › AI and
  the monthly cap show nothing spent, which is true.
- **Watching the fix**: `admin` took `git1/http` and is watching it ("0 of 15 so far" while it
  still fails, with what was done); the answer proposes another condition to watch instead. The
  database incident of last week (`db1/postgres`) has a fix that **held**: its timeline says so, and
  so does the knowledge draft Epiak writes for it.
- **Status pages** and **Panels**: a published page at `/status`, and a panel on the wall.
- **Internet speed**: a check against a 500/100 Mbit/s plan, weeks of measurements and one evening
  below the plan.

Every check has a state from the first seconds. The containers, the ports and the agents' facts
enter through the stores the agent's reports go through (back-dated, so the first report is the
baseline and a later port is "new"); no agent runs, and the demo keeps the ones it enrolled
reporting.

The cluster and the Coolify instance are stored as you would store yours, but their readers never
run in a demo: the demo does what they would do (sync the inventory, write their series) from the
generated scenario, so nothing leaves the machine.
