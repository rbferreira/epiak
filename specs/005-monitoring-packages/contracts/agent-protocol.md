# Agent protocol changes

The stream of spec 003 gains one request and the heartbeat one field. Both sides keep working with
an older peer: an agent that does not know `package` logs it and ignores it, as it does any unknown
request, and keeps sending its fixed set; the server sees no `package` result, and the host page
says the agent should be updated.

## Request `package` (server → agent)

Sent after the hello, and whenever the host's package or the package's version changes.

```json
{
  "type": "package",
  "package": {
    "id": "linux",
    "version": 1,
    "collectors": ["cpu", "meminfo", "filesystem", "diskstats", "netdev", "loadavg", "stat", "pressure", "systemd_failed"],
    "keep": [
      { "name": "node_cpu_seconds_total", "match": { "mode": "idle|user|system|iowait|steal" } }
    ]
  }
}
```

A host without a package gets `"package": { "id": "", "version": 0, "collectors": [], "keep": [] }`:
the agent sends only its heartbeat and its checks. Until its first package, an agent sends the fixed
Essential set of spec 003; it stores each package it applies in its state directory
(`package.json`) and applies it at the next start, before the server answers.

The agent answers in its next `results`:

```json
{ "package": { "id": "linux", "version": 1, "applied": true } }
```

or `"applied": false, "error": "…"` when a rule does not compile; it then keeps the package it had.

## Heartbeat

```json
{ "version": "0.5.0", "time": "…", "buffer": "…", "buffered_bytes": 0, "services": ["pveproxy"] }
```

`services` lists the known services found running, from a short fixed list (`pveproxy`, `docker`,
`postgresql`, `mysqld`): what the automatic choice and the host page's suggestions use (research
R6). It is sent once an hour and after a start.
