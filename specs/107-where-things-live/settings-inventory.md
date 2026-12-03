# What else lives in Settings

User Story 4 of spec 107: a list for the maintainer to decide on later, "com calma". Nothing here is
implemented. "Who and how often" is an estimate from how each screen is built and reached, not usage
data: Epiak does not measure its own screens. The suggestions are mine; every one is open.

Already moved by this spec: **Status pages** (now the third choice of Charts), **Containers** (now a
view of Hosts), **Plugins** (now a group of its own in the index).

| Screen | What it is | Who uses it, how often | Suggestion |
|---|---|---|---|
| My settings | Language, theme, password, two-factor, sessions | Everyone, a few times a year | Stays. It is also in the user menu, which is where people look. |
| API tokens | Keys for scripts and the MCP server | Whoever automates, a few times a year | Join My settings as a section: a token belongs to a person. |
| Notification channels | Where alerts are sent (Telegram, email, webhook) | Administrator, once, then rarely | Stays. |
| Escalation routing | Who is told, in what order, when | Administrator, once, then rarely | Join Notification channels as a second tab: both answer "who hears about an alert". |
| Thresholds | Limits that open an alert | Administrator, now and then | Stays. The day-to-day way is already a host's own page. |
| Maintenance windows | Silence alerts for planned work | Operators, often around changes | Move beside Incidents (a view "Silenced"): it is used while looking at alerts, not while configuring. |
| Users | Accounts and roles | Administrator, rarely | Stays. |
| TLS | The certificate of the web interface | Administrator, once | Join Server as a section. |
| Server | Address, time zone, retention | Administrator, once | Stays. |
| Backups | Copies of the database, restore | Administrator, set once, glanced at | Stays; sit in one group with Configuration file and YAML ("Data and configuration"). |
| Configuration file | Export and import of everything | Administrator, rarely | Join the YAML editor: one screen, two ways to the same file. |
| YAML editor | The configuration as code | Administrator, rarely | Stays under Advanced. |
| Proxmox clusters | The clusters Epiak reads | Administrator, once per cluster | Stays; with Coolify and Plugins it forms the three ways objects come in. A group "Sources" is worth considering. |
| Coolify | The Coolify instances Epiak reads | Administrator, once per instance | Same as Proxmox clusters. |
| Scrape targets | Exporters Epiak collects from | Administrator, now and then | Move into Hosts as a view, as Containers did: a target is an object people look at. |
| Labels | Keys and values that group objects | Administrator, now and then | Stays; the label filter of Hosts already links to the objects. |
| Discovery | Subnets to scan | Administrator, once | Join the "Found devices" screen as a panel: the scan and its result are one thing. |
| Agents | Versions, who is connected, install and update | Administrator, when updating, a few times a year | Move into Hosts as a view ("Agents"): the question is "which hosts have an old agent". |
| AI assistance | Model, key, monthly cap | Administrator, once | Stays. |
| Health report | The weekly summary and where it goes | Administrator, once | Join Reports, where the summaries are read. |
| Audit log | Who changed what | Administrator, when something is wrong | Stays under Access. |
| Epiak itself | Self-monitoring: database, memory, queue | Administrator, when something is wrong | Stays; one day it could be an object in Hosts like any other. |

What this would leave in Settings: Server (with TLS), My settings (with tokens), Users, Channels (with
routing), Thresholds, Backups, Configuration (with YAML), Sources, Labels, AI, Audit, Epiak itself:
twelve cards, not twenty-two.
