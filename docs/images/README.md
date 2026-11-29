# Images of the README

The pictures used by the [README](../../README.md) and [README.pt-BR.md](../../README.pt-BR.md).
`banner.svg` is drawn by hand. The `.png` files are screenshots of `epiak demo` (see
[the demo guide](../guide/demo.md)); the demo's data is generated, so nothing private is in them.

## How to capture

1. Build with a release version, so the host page says "version v0.1.0" and not "dev"
   (`make release VERSION=v0.1.0 REVISION=<sha>`, with the UI built into `internal/webui/dist`). Then
   `./epiak demo --months 3` and sign in with the password it prints. The same seed gives the same
   history, so a screenshot can be taken again. Starting takes a few minutes; capture about 90 seconds
   after it is up, so every check has run and the demo's late incident (the silent agent on `nas1`)
   has opened: the alert count must be the same in every picture.
2. Desktop: a 1440 x 900 window, device scale factor 1.5 (it keeps each file under about 500 KB without a
   PNG optimiser), the page captured whole, or cut at the end of a row of cards where it is very tall
   (`host.png`). Phone: 390 wide, 844 high, the window only, device scale factor 1.5.
3. Light theme unless said otherwise (Settings > My settings > Appearance). Where the table says
   "also dark", a dark one can be taken too (`<name>-dark.png`), but the README uses only the light
   ones: keep the dark ones out of `docs/images/`, so every file there is referenced.
4. Nothing hovered, no tooltip open, no toast on screen, the language set to English.
5. PNG, no larger than about 500 KB each (run `oxipng` or similar when it is installed). Do not
   crop the interface's own frame. Wait for the animations to end before each capture (the e2e
   helper `web/app/e2e/settle.ts` shows how).

## What to capture

| File | Route and state | What must be visible |
|---|---|---|
| `overview.png` | `/` (also dark) | The object list with several hosts and checks, at least one open incident in colour (everything else grey), the summary at the top, the generated-data line. |
| `incident.png` | `/incidents`, then open the incident that is still open (`/incidents/<id>`) | Its title and severity, the timeline, the **probable cause** with its reason, and the **"last time, this fixed it"** block from an earlier incident of the same object. If the open one has no past fix, open one that does. |
| `host.png` | `/hosts`, then `docker1` (`/hosts/docker1`), cut at the end of the containers table (2254 CSS pixels, before the charts) | The header with its state and agent, the **Health checks** list (updates and a reboot waiting, one item needing attention), **Ports and firewall** (a new port that is reachable and not accepted, an accepted one, one on loopback, the firewall on) and **Containers** (an unhealthy one and a vanished one with their incidents). The charts below the cut are not pictured. |
| `containers.png` | `/containers`, the **All** view | The four counters with *Need attention* in colour, the rows grouped by host with state in words, the two containers that need someone marked, CPU and memory. |
| `network-map.png` | `/network-map`, a subnet with several devices, tree view | Devices drawn by type, one incident in colour, the view switch (tree / radial) and the search field. |
| `hosts.png` | `/hosts`, the **All** tab | The list grouped by where things run (cluster, Coolify, by hand), with state, collection and the CPU, memory and disk bars; no row selected. |
| `discovery.png` | `/discovery` (the Found list) | Found devices with vendor, type and name, at least one new device highlighted and one suggestion to link or add. |
| `insights.png` | `/insights`, period of 30 days, "Overview" view (also dark) | The incident counts with their change from the previous period, the hour-of-day and weekday charts, and the noise avoided. |
| `knowledge.png` | `/knowledge`, the **All** tab | Drafts and the library, each with the object it applies to. |
| `status-page.png` | First publish a page in `/settings/status-pages`, then open `/status/<slug>` in a window of its own | Several rows under typed names, the 90-day strips, one open incident. |
| `phone-incident.png` | 390 wide: `/incidents/<id>` of the open incident | The header with severity, the **I'm on it** action, the timeline and the probable cause, with no sideways scroll. |

## Rules

- Take them from the demo only. Never from a real installation: names and addresses there are
  not the documentation ranges.
- Keep the names above: the README links them by name.

## Not pictured yet

The second-factor sign-in has no picture: it needs a sign-in with a code and the demo turns
two-factor off. Nothing is mocked. The single container's page (`/hosts/docker1/containers/<name>`)
was looked at and left out: its charts are four small panels, and the kill for memory is a thin spike.
