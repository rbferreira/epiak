# Message templates

A template is text with `{variable}` placeholders. Unknown variables are refused when the template
is saved. The defaults live in `locales/<language>.json` under `notify.template.<event>`; a channel
stores only the events it overrides.

## Events

| Event | When | Sent as |
|---|---|---|
| `opened` | an incident opens, or its maintenance ends while it is still open | new message |
| `reminder` | an unacknowledged Critical or High incident stays open | reply to the original |
| `unstable` | a check starts flapping | new message, or reply when an incident was already open |
| `still_down` | a check stops flapping and stays down: the incident goes on as a normal outage ("🔴 web1 · instability became an outage: down") | reply to the original |

A check that stops flapping while up resolves its incident: that is the `resolved` event, with `{changes}` filled.
| `resolved` | the incident resolves | reply to the original |
| `resolved_header` | the line put at the top of the original message when it resolves | edit |
| `acknowledged_line` | the line added to the original message when someone presses "I'm on it" | edit |
| `merged_header` | the line put at the top of a message whose incident merged into another | edit |
| `started`, `restarted`, `stopping` | Epiak's own lifecycle | new message |
| `test` | the channel's test button | new message |

## Variables

| Variable | Example |
|---|---|
| `{severity_marker}` | 🔴 (Critical), 🟠 (High), 🟡 (Medium), 🔵 (Info) |
| `{severity_name}` | Critical |
| `{target}` | pve1 |
| `{event}` | is down / caiu |
| `{reason}` | no reply to ping |
| `{impacted_count}` | +10 impacted (empty when nothing is impacted) |
| `{impacted_list}` | vm-web, vm-db, nginx +7 |
| `{started_at}` | 2026-10-14 03:11 (configured time zone) |
| `{duration}` | 1h 12m |
| `{acknowledged_by}` | alexander |
| `{changes}` | 11 (state changes while unstable) |
| `{summary}` | It changed state 11 times while unstable. Or, for an incident closed without recovering: Closed because it was removed, not because it recovered. (empty otherwise) |
| `{merged_into}` | 41 (the incident this one merged into) |
| `{incident_id}` | 42 |
| `{link}` | https://epiak.example.com/incidents/42 (empty without a public address) |
| `{epiak_version}` | 0.1.0 |
| `{downtime}` | Ficou 9s parado. (started and restarted only: how long Epiak was away; empty when unknown) |
| `{last_fix}` | Last time: reboot the NIC (spec 009: the fix of the latest confirmed resolution about this object or its host; empty when none) |
| `{runbook}` | Runbook: Web tier https://wiki.example.com/web (spec 009: the first runbook that applies, with its link; empty when none) |
| `{knowledge_link}` | What fixed it? https://epiak.example.com/incidents/42#knowledge (spec 009, `resolved`: when the incident writes a draft and a public address is set) |
| `{probable_cause}` | Probable cause: db-01, which it depends on, opened incident #41 2 min earlier (connection refused) (spec 010, `opened` and `unstable`: the model's cause when one was written, else the first candidate of the rules; empty when none) |

## First-line rule

The first line must make sense alone in a phone preview (ADR-0005). The renderer keeps it within
64 characters: when it is longer, `{impacted_count}` is removed first; when still longer, the text
after `{target}` is cut and ends with "…". The marker and the target are never cut.
