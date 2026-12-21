# Agent protocol

Between `epiak-agent` and the server, on the server's HTTPS port, over HTTP/2 (research R2). Not
part of the REST API: no sessions, no CSRF, no API tokens.

## Trust

- **Before enrollment** (install script, `enroll`, downloads): the agent and `curl` verify the
  server's normal certificate, pinned by `EPIAK_PIN` (`sha256//<base64 of the SPKI hash>`, the
  `public_key_pin` that spec 001 already prints), or by the system roots when no pin is given.
- **After enrollment**: the agent connects with server name `agents.epiak.invalid` and trusts only
  the agent CA it received (research R4). It presents its client certificate; the server accepts it
  only if its serial is the one recorded for its host.
- The host's identity is the certificate's subject, never a field of a request.

## Endpoints

Every agent request carries `Epiak-Agent-Version` and `Epiak-Agent-Arch` headers, which is how the
agent announces its version for the compatibility rule (FR-020).

| Method and path | Auth | Purpose |
|---|---|---|
| `GET /install.sh` | none | the install script (research R5) |
| `GET /agent/v1/download/linux-{amd64,arm64}` | none | the agent binary of the server's version |
| `GET /agent/v1/download/linux-{arch}.sha256` | none | its checksum, one hex line |
| `POST /agent/v1/enroll` | token | exchange the token and a CSR for a certificate |
| `POST /agent/v1/renew` | mTLS | a new certificate for a new CSR, before expiry |
| `GET /agent/v1/stream` | mTLS | server requests, one JSON object per line |
| `POST /agent/v1/heartbeat` | mTLS | every 15 s |
| `POST /agent/v1/write` | mTLS | metrics, remote-write 1.0 |
| `POST /agent/v1/results` | mTLS | check results, action results, files, gaps |

The download routes return 503 with code `agent_binaries_missing` when the server does not have
the file (research R6).

### enroll

```json
POST /agent/v1/enroll
{"token": "<from the install command>", "csr": "<PEM>", "version": "0.3.0", "arch": "arm64"}

200 {"certificate": "<PEM>", "ca": "<PEM>", "host": "web1", "renew_after": "2026-12-14T03:00:00Z"}
401 {"code": "enrollment_refused"}   # unknown, used or expired token: the same answer for all three
```

### stream

The first line the server writes is a hello; then requests, as they come:

```json
{"type": "hello", "server_version": "0.3.0", "accepted": true}
{"type": "run_action", "run_id": 41, "action": "restart-nginx"}
{"type": "update", "update_id": 7, "version": "0.3.1", "sha256": "<hex>"}
{"type": "reload"}
```

`accepted` is false, followed by the end of the stream, when the agent's version is neither the
server's nor the previous minor version (FR-020).

`run_action` carries only a run id and a name. An agent that receives anything else in it ignores
the extra fields.

### heartbeat

```json
{"version": "0.3.0", "time": "2026-10-15T03:00:00.123Z", "buffer": "ok", "buffered_bytes": 0}
```

Spec 116 adds one optional field, `leaving`, on the **last** heartbeat of an agent stopped because its
system is shutting down: `{"leaving": {"kind": "reboot"}}`. The kind is `reboot`, `poweroff`, `halt`,
`kexec` or `unknown` (a kind the server does not know reads as `unknown`). The agent waits at most 2
seconds for the answer. The server records a `shutdown` host event and tells the incident engine. An
older server ignores the field; an older agent never sends it; a stop of the service alone sends
nothing.

### write

Body: a Prometheus remote-write 1.0 `WriteRequest`, protobuf, snappy (`Content-Encoding: snappy`,
`Content-Type: application/x-protobuf`, `X-Prometheus-Remote-Write-Version: 0.1.0`). The server
replaces `job`, `instance` and `host` (research R9), applies the series limit, and answers:

| Status | Meaning | Agent does |
|---|---|---|
| 204 | stored | next batch |
| 400 | malformed | drops the batch, logs |
| 429 | over the series limit | drops the new series of the batch, keeps sending |
| 5xx or no answer | server problem | keeps the batch in the buffer and retries with backoff |

### results

```json
{"checks": [{"name": "mail-queue", "at": "…", "exit_code": 0, "duration_ms": 12,
             "output": "17", "value": 17}],
 "actions": [{"run_id": 41, "state": "done", "exit_code": 0, "output": "…"}],
 "files": [{"path": "/etc/epiak/actions.d/web.yaml", "state": "loaded",
            "checks": [{"name": "mail-queue", "run": "…", "every_s": 60, "timeout_s": 20}],
            "actions": [{"name": "restart-nginx", "timeout_s": 30}]},
           {"path": "/etc/epiak/actions.d/x.yaml", "state": "ignored", "reason": "writable by group"}],
 "gaps": [{"from": "…", "to": "…", "samples": 12000}],
 "update": {"update_id": 7, "state": "failed", "error": "new binary did not connect within 60s"}}
```

Every part is optional. `files` is the complete list each time it is sent (on connect and after a
change), so the server can remove what disappeared. `state` of an action is `running`, `done`,
`timed_out` or `refused`.

## Timing

| What | Value |
|---|---|
| Heartbeat | 15 s |
| Server marks the agent failing | no heartbeat or write for 60 s |
| Metrics batch | every collection, 60 s by default |
| Reconnect backoff | 1 s doubling to 60 s, with jitter |
| Certificate | 90 days, renewed after 60 |
| Enrollment token | 1 hour, single use |
| Update trial | 60 s |
