# Quickstart: validating spec 002

End-to-end checks that prove the feature works, run on the lab machine with the real binary and
reserved example names only. Contracts: [rest-api.yaml](contracts/rest-api.yaml),
[webhook.md](contracts/webhook.md), [templates.md](contracts/templates.md). Most scenarios are also
automated with a fake clock and fake Telegram and webhook servers (`internal/e2e`).

## Prerequisites

- An Epiak from spec 001's quickstart, logged in, with a read-write token in `$TOKEN`.
- A small web server to take up and down, for example `python3 -m http.server 8081`.
- For Telegram: a dedicated bot token and a chat id. Without one, use the webhook steps only and a
  local receiver such as `python3 -m http.server` logging POSTs (or the fake in `internal/e2e`).
- Unprivileged ping allowed: `sysctl net.ipv4.ping_group_range` covers the user Epiak runs as.

## 1. A host and its checks (Story 1)

```sh
api() { curl -sk -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' "$@"; }
api -X POST https://127.0.0.1:8443/api/v1/hosts -d '{"name":"lab-web","address":"127.0.0.1"}'
api -X POST https://127.0.0.1:8443/api/v1/checks -d '{"host":"lab-web","name":"web","type":"http",
  "params":{"url":"http://127.0.0.1:8081/","expected_content":"Directory listing"}}'
```

Expected:

- `GET /hosts/lab-web` → `state: up` within 30 s; `GET /checks?host=lab-web` lists `ping` and
  `web`, both up, with latencies.
- `GET /prometheus/api/v1/query?query=epiak_check_up` → both checks, value 1.
- Stop the web server: within 90 s `GET /incidents` shows one open incident on `web`, severity
  `high`, with the failure reason. Stopping it for 30 s and starting it again opens nothing.
- Start it again: the incident resolves at the next check, with its duration.

## 2. One problem, one notification (Story 2)

```sh
api -X POST https://127.0.0.1:8443/api/v1/channels -d '{"name":"ops","kind":"telegram",
  "chat_id":"<chat id>","secret":"<bot token>"}'
api -X POST https://127.0.0.1:8443/api/v1/channels/1/test
```

Expected:

- The test message arrives, or the answer says why not (for example "chat not found").
- Add `lab-app` with address `192.0.2.10` (unreachable by design, RFC 5737) and `depends_on:
  ["lab-web"]`, in the same request as changing `lab-web`'s address to `192.0.2.20` (use the
  configuration import, which applies both at once). Listed with no `checks`, `lab-app` gets its
  ping check as it would through the API, and the preview shows it. One message arrives: `🔴 lab-web is down · +1 impacted`, listing `lab-app`. Nothing else arrives.
- Restore the address: the original message is edited to show the resolution and its duration,
  and a reply says it resolved. `lab-app` is still unreachable: after its confirmation time it
  opens an incident of its own. Remove it; that incident closes with "Closed because it was
  removed, not because it recovered."
- `PATCH /hosts/lab-web` with `depends_on: ["lab-app"]` → 400 `dependency_cycle`.

## 3. "I'm on it", reminders, flapping (Story 3)

- With `reminder_critical_s` set to 300, keep `lab-web` down: a reply reminder arrives after
  5 minutes. Press "I'm on it": the original shows who took it; no more reminders.
- Toggle the web server every 20 s for 3 minutes: one "unstable" message; 30 minutes after the
  last change (or `flap_quiet_s` set to 120 for the test), one closing message with the count.

## 4. Maintenance (Story 4)

```sh
api -X POST https://127.0.0.1:8443/api/v1/maintenance -d '{"object":"host:lab-web","kind":"switch","active":true}'
```

- Take `lab-web` down: `GET /incidents` shows it with `maintenance: true`; no message.
- Switch maintenance off with it still down: one opening message arrives.
- A weekly window (`"kind":"weekly","weekdays":["sun"],"local_start":"02:00","duration_s":7200`)
  reports its `next_start` in the configured time zone.

## 5. Thresholds (Story 5)

Thresholds come with the monitoring packages (spec 005). Until then this story is validated by the
automated test with a fake clock and synthetic series (`internal/thresholds`), including the
89% / 87.9% and 78.4 °C / 78.3 °C cases.

## 6. Availability (Story 6)

```sh
api "https://127.0.0.1:8443/api/v1/availability?host=lab-web&from=$(date -u -d '-1 hour' +%FT%TZ)&to=$(date -u +%FT%TZ)"
```

- The percentage, downtime and incidents match what was done in steps 1–4; time in maintenance is
  reported apart and left out; with `include_maintenance=true` it counts.

## 7. Epiak itself (Story 7)

- `systemctl stop epiak` (or Ctrl-C): a "stopping" message; start again: "started".
- `kill -9` the process and start again: "restarted unexpectedly".
- Point the automatic backup at a directory Epiak cannot write and run it: an incident of severity
  Medium opens on Epiak; fix the directory and it resolves at the next backup.
