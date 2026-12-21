# Plan: An info alert is seen, not taken (spec 117)

The server already sends every open incident to the overview (`GET /overview`) and the browser
filters, so the change is in the browser plus the words the server writes.

1. `overview-data.ts`: `SEEN_STAYS_MS` (60 s), `leavesAt`, `nextLeave` and `activeAlerts(list, now)`
   (open, less the info ones seen 60 s ago or more, counted from `acknowledged_at`; seen with no time
   is seen long ago); `allWell(o, now)` uses it. Used by the overview's alerts, the top bar's alert
   button and rail count, and the panel. The incidents list, the go-to list and the object screens keep
   the whole list. `components/useAlertsNow.ts` is the one hook that gives the present time and sets one
   timer for the earliest mark (`useNow`'s 30 s tick would leave a row up to 30 s late).
2. `Overview.tsx` (`AlertCard`, only for info): "Got it" and its hint; no "nobody" line when unseen;
   "Seen by {name} since {time}" when seen (this is the row the incidents list draws too).
3. `Incident.tsx`: button, hint, the "who" fact (nothing when unseen, name and time when seen), and the
   story line's key (`timeline.saw_it`). `timeline-data.ts`: `timeline24.saw` for the day timeline.
4. Server: `ackButtonKey` / `ackLineEvent` in `internal/notify/render.go`, used by Telegram, Discord and
   the plain channels; the press answer `notify_ack_done_seen`; Epibot's card
   `agent_change_acknowledge_incident_info`.
5. Catalogs `en` and `pt-BR` (interface and server), guide pages, changelog.
6. Tests: vitest (`overview-data`, `incidents-data`, `timeline-data`), Go (`seen_test.go`), Playwright
   (`info-seen.spec.ts`).
