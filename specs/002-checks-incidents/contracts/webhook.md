# Webhook contract

One `POST` per event to the channel's URL, with `Content-Type: application/json`.

## Headers

| Header | Value |
|---|---|
| `X-Epiak-Event` | the event, as in the body |
| `X-Epiak-Delivery` | the delivery id; the same on every retry of one delivery, so receivers can drop duplicates |
| `X-Epiak-Signature` | `sha256=` followed by the lowercase hex HMAC-SHA256 of the exact body bytes, keyed with the channel secret |
| `User-Agent` | `Epiak/<version>` |

A 2xx answer is success. Anything else, or no answer within 10 s, is retried (research R8).

## Body

```json
{
  "version": 1,
  "event": "opened",
  "sent_at": "2026-10-14T03:12:09Z",
  "summary": "🔴 pve1 is down · +10 impacted",
  "incident": {
    "id": 42,
    "url": "https://epiak.example.com/incidents/42",
    "severity": "critical",
    "state": "open",
    "root": { "object": "host:pve1", "name": "pve1" },
    "reason": "no reply to ping",
    "opened_at": "2026-10-14T03:11:02Z",
    "resolved_at": null,
    "resolution": null,
    "acknowledged_by": null,
    "acknowledged_at": null,
    "impacted": [
      { "object": "host:vm-web", "name": "vm-web", "since": "2026-10-14T03:11:30Z" }
    ],
    "probable_cause": null
  }
}
```

- `event` is one of `opened`, `reminder`, `unstable`, `still_down`, `acknowledged`, `resolved`,
  `merged`, `cause`, and, without `incident`, `started`, `restarted`, `stopping` and `test`.
- `summary` is the first line Telegram would show, in the channel's language, with the default
  template.
- `url` is present only when Epiak's public address is set.
- `probable_cause` (spec 010) is the model's cause when one was written, else the first candidate of
  the rules, in the channel's language; null when there is none. Event `cause` (spec 010) sends the
  incident again when the model's cause arrives after the opening.
- Every field is always present; unknown fields may be added later, never removed within
  `"version": 1`.

## Verifying a signature

```python
import hmac, hashlib
expected = "sha256=" + hmac.new(secret.encode(), body, hashlib.sha256).hexdigest()
ok = hmac.compare_digest(expected, request.headers["X-Epiak-Signature"])
```
