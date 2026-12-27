# Webhook: changes of spec 101

Adds to `specs/002-checks-incidents/contracts/webhook.md`; `"version"` stays 1.

- `event` may also be `settling` (the partial, 5 min after a start that settles) and `settled` (the
  summary at its end), both without `incident`.
- `started` and `restarted` of a start that settles carry `settle_until`: the latest the wait ends.
- `settling` and `settled` carry `settling`, the same facts as the message, as lists:

```json
{
  "version": 1,
  "event": "settled",
  "sent_at": "2026-12-02T16:16:00Z",
  "summary": "After the stop at 15:59: 6 machines restarted without a clean shutdown (…). 1 thing did not come back:",
  "settling": {
    "came_back_at": "2026-12-02T16:06:00Z",
    "stopped_at": "2026-12-02T15:59:41Z",
    "unclean_stop": true,
    "unclean_hosts": ["pve1", "pve2", "pve3", "nas1", "web1", "git1"],
    "not_back": [
      { "object": "host:nas2", "name": "nas2", "title": "The host nas2 is down", "severity": "critical",
        "since": "2026-12-02T16:06:10Z", "incident_id": 812, "url": "https://epiak.example.com/incidents/812" }
    ],
    "left_off": ["lab1", "notes"]
  }
}
```

- `still_out` (event `settling`) lists what is still held, without `incident_id` and `url`: no
  incident exists yet. `not_back` (event `settled`) lists the incidents that opened; it is `[]` when
  everything came back. `title` is in the channel's language; `url` only when Epiak's public address
  is set; `stopped_at` is null when unknown.
- Since spec 119 both also carry `outage`, the possible power cut (`started_at`, `hosts_back`, and
  `machines`, their names), or null; `summary` then begins with it ("Possible power cut at 15:59. …").
