# UI routes

The addresses of the UI's screens. They are part of the contract: notifications link to them
(spec 002), people bookmark them, and a panel is opened through one. Every route needs a session
except `/login` and `/panel`; without one, the UI goes to `/login?next=<route>` and back after the
login (FR-006). Routes marked *phone* are designed for a phone first (FR-029).

| Route | Screen | Role | Notes |
|---|---|---|---|
| `/` | Overview | viewer | *phone*. Empty state with the first steps when there are no hosts (FR-017) |
| `/login` | Login | none | `next` accepted only as a same-origin path (research R3) |
| `/password` | Change password | any | the only screen of a `must_change_password` user |
| `/incidents` | Incidents, open and recent | viewer | |
| `/incidents/{id}` | Incident | viewer | *phone*. The "Open in Epiak" link of spec 002. "I'm on it" and maintenance for operators |
| `/hosts/{name}` | Host | viewer | *phone* (charts). Actions for operators; install command for administrators |
| `/checks/{id}` | Check | viewer | |
| `/hosts/new` | Add a host | administrator | ping, agent install command or exporter target (FR-012) |
| `/channels/new` | Add a Telegram channel | administrator | with "send test" |
| `/availability` | Availability report | viewer | CSV download |
| `/charts` | My charts | viewer | |
| `/explore` | Explore | viewer | in the advanced menu only (ADR-0010) |
| `/panels` | Panel accesses | administrator | create, list, revoke |
| `/panel` | Panel | panel session | claims the code in the fragment (`/panel#<code>`), then shows the overview full screen |
| `/settings/me` | My settings | any | password, language, UTC switch, theme of this device |

Screens of spec 006 (configuration) get their own routes there. Until then, the screens above that
show a configuration they cannot change say where it is changed (the API reference).
