# Data Model: Insights

No new table, column, index or series (SC-005). This file describes the **report** the API returns,
computed per request from the tables of spec 002 as [research.md](research.md) R2 and R3 map them.

## Request parameters

| Parameter | Required | Notes |
|---|---|---|
| `from`, `to` | yes | RFC 3339; `to` after `from`; `from` no earlier than the retention limit, else clamped and reported in `range.clamped_from` |
| `tz` | no | `local` (default, Epiak's time zone), `utc`, or an IANA zone name (R4) |
| `search` | no | case-insensitive substring of the object's display name |
| `label` | no | `key=value`, matched on the object's host labels (R7) |
| `label_key` | no | adds the `by_label` section for this key (R9) |

## Report

```text
Report
├── range        { from, to, previous_from | null, clamped_from | null, granularity: hour|day, tz, filtered: bool }
├── overview
│   ├── opened, resolved            Figure (count)
│   ├── open_now                    integer
│   ├── series[]                    { bucket, opened, resolved }
│   ├── by_hour[24], by_weekday[7]  integers (weekday 0 = Monday)
│   ├── by_severity[]               { severity, count }
│   ├── top_objects[≤10]            { object, name, count }
│   ├── top_labels[≤10]             { label: "key=value", count }
│   └── noise                       { impacts_joined, unstable_changes, unstable_incidents,
│                                     short_failures, micro_outage_incidents,
│                                     maintenance_silenced, messages_sent }   each a Figure (count)
├── reliability
│   ├── recover, take               Duration
│   ├── take_by_severity[]          { severity, take: Duration, taken_share: Figure (ratio) }
│   ├── between_failures            Duration (mean only is shown in the KPI; the stats ride along)
│   ├── fix_did_not_hold            Figure (ratio)  + { failed, resolved }
│   ├── taken_share                 Figure (ratio)  + { taken, notified }
│   ├── per_day                     Figure (number)
│   └── trend[]                     { bucket, recover_mean_s | null, take_mean_s | null }
├── by_object[]                     ObjectRow
├── label_keys[]                    string
└── by_label | absent               { key, carrying_share: ratio | null, rows[]: LabelRow,
                                      series[]: { bucket, counts: { value → count } } (top 5 values) }
```

### Figure

`{ "value": number | null, "previous": number | null }`. `previous` is null when there is no
comparison (R6). A ratio is a number from 0 to 1; null when its denominator is zero.

### Duration

`{ "mean_s", "median_s", "p90_s": number | null, "count": integer, "previous_mean_s": number | null }`,
seconds. Nulls when `count` is 0.

### ObjectRow

| Field | Notes |
|---|---|
| `object`, `name` | root key and display name |
| `incidents` | counted incidents opened in the period |
| `down_s` | total time down within the period (R2) |
| `recover_mean_s`, `between_mean_s` | null without a sample |
| `fix_did_not_hold` | ratio, null without a resolution |
| `last_opened_at` | RFC 3339 |
| `open_now` | boolean |
| `removed` | boolean: the object is no longer in the inventory (the row does not link) |

### LabelRow

`{ value | null, incidents, down_s, recover_mean_s, between_mean_s, fix_did_not_hold, open_now }`;
`value` null is the row of objects without the key; `open_now` here is the number of the value's
objects with an incident open now.

## Validation

- `from`/`to` invalid or `to` not after `from`: `400 invalid_period`.
- `to - from` longer than the history retention: clamped, never an error.
- `label` without `=`, or `tz` not `local`, `utc` or a known IANA zone: `400 invalid_input`.
- Unknown `label_key`: `by_label` with no rows, not an error (the key may have existed in the past).
