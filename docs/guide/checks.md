# Checking hosts and services

A **host** is a machine with an address. Adding one is enough to watch it: Epiak creates a ping
check for it at once, which decides whether the host is up.

```sh
curl -X POST https://epiak.example.com:8443/api/v1/hosts -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' -d '{"name": "web1", "address": "192.0.2.10"}'
```

`"ping": false` creates the host without its ping check, for a machine that does not answer ping
by design. Such a host has no state of its own; its checks open their own incidents.

In a configuration file, a new host listed with no `checks` gets the same ping check; `checks: {}` creates it without one.

## Checks

A **check** is a probe Epiak runs from the server: no agent is needed. It belongs to a host, or
stands alone (an external site, a public DNS name).

| Type | What it does | Main parameters |
|---|---|---|
| `ping` | ICMP echo | `address` (the host's by default) |
| `tcp` | connects to a port | `address`, `port` |
| `dns` | resolves a name | `name`, `record_type` (A, AAAA, CNAME, MX, NS, TXT, PTR, SRV), `server`, `expected` |
| `http` | requests a URL | `url`, `method`, `headers`, `body`, `expected_status` (`200-299`), `expected_content`, `content_match` (`contains` or `regex`), `json_path`, `json_op`, `json_value`, `follow_redirects`, `auth_kind` (`basic` or `bearer`, with `secret`), `tls_ca_pem`, `tls_skip_verify` |
| `tls` | reads the certificate's expiry | `address`, `port` (443), `server_name`, `notice_days` (30), `alert_days` (14) |
| `speed` | measures internet download and upload against a `speed.cloudflare.com`-compatible server and fails below a share of the contracted plan | `url` (`https://speed.cloudflare.com`), `plan_down_mbps`, `plan_up_mbps` (0 = measured, not judged), `min_percent` (70) |

```sh
curl -X POST https://epiak.example.com:8443/api/v1/checks -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' -d '{"host": "web1", "name": "site", "type": "http",
  "params": {"url": "https://web1.example.com/health", "expected_content": "ok"}}'
```

An HTTP check can also expect **a value inside a JSON answer**, for services that answer 200 with the
truth in the body (`{"status": "degraded"}`). Set `json_path` to where the value is, `json_op` to how
it is judged, and `json_value` to what it is judged against:

| `json_op` | Holds when the value at the path... | `json_value` |
|---|---|---|
| `exists` (the default) | is there, even `null` | none |
| `equals` / `not_equals` | is / is not the value: text as it is, numbers as exact numbers (`3` equals `3.0`, and `9007199254740993` is not `9007199254740992`), `true`, `false`, `null` by name, an array or object by what it holds (the written text is read as JSON; the order of an object's keys does not matter) | required |
| `contains` | is text with the value inside, an array with an element equal to it, or an object with that key | required |
| `greater_than` / `less_than` | is a number above / below the value | a number |

The path is keys separated by dots and array indexes in brackets: `status`, `data.items[0].state`,
`[0].id` for an answer that is an array. A key with a dot, a bracket or a space is written in double
quotes: `"build.number"`, `meta."a.b".c` (`\"` and `\\` are the only escapes). There are no filters,
wildcards or regular expressions.

All the expectations of a check must hold, and are judged in this order: status, text, JSON. The
first that fails is the reason, and it says what it found: "status is degraded, expected ok",
"queue.depth is 120, expected less than 100", "data.items[0] is not in the JSON answer", or "the
answer is not valid JSON". What was found is cut at 100 characters, so a reason never carries the
body. The same limit as the text match applies to the body (the first 1 MiB is read; a cut
document is not JSON), a document nested deeper than 64 levels is refused as not JSON, and a path
has at most 16 steps. The three fields are also in the exported configuration file
(`json_path`, `json_op`, `json_value` under `params`).

```sh
curl -X POST https://epiak.example.com:8443/api/v1/checks -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' -d '{"host": "web1", "name": "queue", "type": "http",
  "params": {"url": "https://web1.example.com/health", "json_path": "queue.depth",
  "json_op": "less_than", "json_value": "100"}}'
```

**Test** runs the check once, now, with the values in the form and without saving anything. The
button beside **Save** in the editor shows "Up in 42 ms", or "Down:" with the reason in words, and
"Value found: degraded" when there is a JSON expectation. No check, incident or series is written,
and a check being edited keeps its schedule and its last result. The values are validated exactly as
saving validates them, and one run takes at most the check's timeout, never more than 15 seconds.
When the check being edited has a stored password or token, the test uses it only while the address
is the stored one: change the address and the secret must be typed again. Testing needs the same
role as editing a check. A speed check cannot be tested (its measurement needs longer than a test
may run). A test sends a real request from the Epiak server, so it is limited to one at a time per
user and twelve a minute, and the audit log records who tested which address (without the query
string or any credential, and never the answer).

```sh
curl -X POST https://epiak.example.com:8443/api/v1/checks/test -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' -d '{"name": "queue", "type": "http",
  "params": {"url": "https://web1.example.com/health", "json_path": "queue.depth",
  "json_op": "less_than", "json_value": "100"}}'
```

Every check has:

- an **interval** (30 s by default, 10 s to 1 h) and a **timeout** (10 s, at most the interval). A
  `speed` check moves tens of megabytes per run, so its interval is 10 min to 24 h (6 h by default)
  and its timeout 20 s to 120 s (40 s by default);
- a **confirmation time** (60 s): a failure opens an incident only once it has lasted that long.
  After a first failure Epiak re-runs the check every 10 s (the `check_retry_s` setting), so an
  outage is known within about a minute whatever the interval;
- a **recovery time** ("Up for", `recover_s`, off by default): the mirror of the confirmation
  time. With 0 the first passing result closes the incident. With a value, the incident stays
  open until the check has passed for that long; a failure inside the window starts the count
  again and sends nothing, and the incident timeline says it was resolved after that many seconds
  of passing. "Resolved" is sent once, when the incident really closes. The window is not stored:
  after a restart of Epiak it starts again at the first passing result;
- a **severity**: `critical` (total outage), `high` (partial outage), `medium` (degraded) or `info`
  (recorded, never notified). A host's ping is critical; other checks are high;
- three switches, on by default: flapping detection, micro-outage detection and reminders.

When a check of a host starts failing, Epiak runs the host's ping at once, so it knows whether the
whole host is down before it says anything about the service.

A TLS check is down inside its alert period, or when the certificate is invalid. Inside its notice
period it also records an Info incident, which is only shown, never notified.

A speed check is down when the download is below `plan_down_mbps` x `min_percent`% or, when
`plan_up_mbps` is set, the upload is below `plan_up_mbps` x `min_percent`%. It measures by time:
each direction runs for 8 s over 4 connections that keep asking the server's `/__down` and `/__up`
endpoints for chunks, the first second is left out (TCP is still speeding up) and the rate is what
moved after it; upload bytes are counted as they are handed to the connection, so a slow upload
reads its true rate. A direction stops early at 250 MB down or 60 MB up, but never before 3 s have
been counted after the warm-up (so on a fast link it moves what the link carries in about 4 s), and
never later than twice those caps, 500 MB down and 120 MB up. The worst case of a run is therefore
about 620 MB (plus what is in flight), whatever the link. Two speed checks never test at once. A
server that answers with less than was asked, or an upload it does not read, is not a speed server:
the check fails instead of reporting a figure. Run it from the server on the link you pay for: it
measures that link, not the host it belongs to. It first runs within 5 minutes of starting or being
edited, and while it fails it re-tests past its confirmation time, 5 minutes after the first
failure and then 10, 20, 40 minutes and so on up to its interval (a pass starts over), so a server
that refuses the test is not asked all day. Every run, a retry too, writes the download and upload
series, so a passing retry replaces the bad figure on the chart.
Scheduling it at a quiet hour is not done.
When it fails by measuring less than the plan, its state reads **Below plan**, not **Down**: the
link is up, only slow. A test that cannot run at all (refused, no answer) reads **Down**. A speed
check's page has no response-time chart (a few dots a day); its speed chart takes the place.

## Checking from more than one place

A check runs from the server unless you say otherwise. It can also run from the **agent** of a host,
or from several at once: each place a check runs from is a **vantage**. That tells a dead service
from a dead path (the service is down, or only the way from the server to it is), checks an
internal service from inside the segment it lives in, and checks a public site from home and from a
small server elsewhere.

A host takes part only if **its owner allows it** with a file on that host (see
[the agent's guide](agent.md#letting-the-server-run-checks-from-this-host)). Nothing changes for
what exists: every check keeps running from the server alone, with the same series and incidents.

- **In the editor**, under the check's fields, *Run from* lists the Epiak server and every host with an
  agent, each with what its host allows (kinds, targets, ports, whether it takes secrets). A host
  that does not allow it is listed with why and cannot be chosen. A chosen agent that cannot run
  this check says so before you save: a kind, a secret, a custom request or a content match it does
  not allow is **refused when saving**; a target outside what it allows is a **warning** (a name is
  resolved on the agent, so Epiak cannot always tell), and the agent refuses those runs.
- **In the API and the configuration file**, `vantages` is a list of `"server"` and `"agent:<host>"`
  (at least one) and `vantage_rule` is `all` or `any`:

```yaml
checks:
  - name: shop
    type: http
    params: { url: https://shop.example.test/ }
    vantages: [server, "agent:edge"]
    vantage_rule: all
```

A speed test and a local check never run from an agent.

### The rule

With two or more vantages, the rule says when the check is down:

- **`all`** (the default): down only when **every** vantage that can tell says it is down. If the
  server cannot reach the shop but `edge` can, the check stays up and the server's row shows the
  failure: the path is broken, not the shop. When both fail, the shop is down.
- **`any`**: down as soon as **one** vantage says it is down. Use it when each place matters on its
  own, for example a service that must answer in every site.

### Unknown is not down

A vantage is **unknown**, not failing, when its agent is not connected, is too old, **refused** the
run (the target is outside what its host allows) or did not answer in time. The rule is applied to
the vantages that do know. When none knows, the check is unknown: nothing is counted for that round
and an incident that is open stays open, because silence never resolves anything. A vantage's row
says which of these it is.

### How the incident reads

There is **one incident on the check**, as before, not one per vantage. Its reason names the
vantages that fail: *down from Epiak, edge (2 of 3)*, where 3 counts the vantages that knew.
Confirmation time, recovery time, flapping, reminders, maintenance and availability follow the
check's combined state. A check that includes the server still waits for the network's own verdict
(`vantage_hosts`, see [incidents](incidents.md)); one that runs only from agents does not.

The check's page shows the state the rule makes ("Down when all fail: 1 of 3 failing") and a row per
vantage: its state, response time, the reason when it is down or unknown, and a strip of its last
results. Each vantage has its own series, `epiak_check_vantage_up` and
`epiak_check_vantage_latency_seconds`, with the label `vantage` (`server` or the agent's host name).

## A check that tests another host

When the address a tcp, http or tls check connects to is the address of another host, Epiak notices
and counts the check as depending on that host too: when that host goes down or restarts, the check
is part of its outage instead of alerting on its own. The check's page says which host it is. There is
nothing to configure. Epiak needs three runs in a row that reached the same address to be sure, keeps
it while the check fails, and follows the address if it moves to another host. An address that two
hosts claim, a loopback address, and a dependency that would make a cycle are left alone.

## Ping without root

Epiak never needs to run as root. Ping uses unprivileged ICMP sockets, or raw sockets as a
fallback. One of these is enough:

- **The sysctl:** allow the group Epiak runs as with
  `sysctl -w net.ipv4.ping_group_range="0 65534"` and persist it in `/etc/sysctl.d/`. In an
  LXC container, set it inside the container; an unprivileged one refuses ranges above 65535
  (`0 2147483647` fails there), and often starts at `65534 65534`, which allows nobody.
- **The capability:** `setcap cap_net_raw+ep /usr/local/bin/epiak`, or
  `AmbientCapabilities=CAP_NET_RAW` in the systemd unit.
- **In Docker:** the repository's `docker-compose.yaml` sets both (`sysctls` and
  `cap_add: NET_RAW`), and the image's binary raises NET_RAW when it needs it. If a platform ignores
  `sysctls`, `cap_add: NET_RAW` alone is enough. With `docker run`:
  `--sysctl net.ipv4.ping_group_range="0 65534"` or `--cap-add NET_RAW`.

Without any of them, the ping check fails with a reason that says this.

## Check results as metrics

Each scheduled run writes series you can query and graph like any metric:

- `epiak_check_up{host, check, type}`: 1 or 0;
- `epiak_check_latency_seconds{host, check, type}`;
- `epiak_check_seconds{host, check, type, state, maintenance}`: the interval, on the series of the
  current state; availability reports are made from it;
- speed checks also write `epiak_check_download_bits_per_second` and
  `epiak_check_upload_bits_per_second`. With one sample per interval, graph them with
  `last_over_time(...[<interval + timeout>s])`, as the check's page and its host's page do: a plain
  selector only looks back 5 minutes.

## Collection targets

A collection target (an exporter) can be attached to a host with `"host": "web1"`. A target that
cannot be collected for its confirmation time (`confirm_s`, 60 s) opens a High incident: without
its metrics, the thresholds on that host are blind. While its host is down, the target stays silent
and is not listed among the impacted objects.
