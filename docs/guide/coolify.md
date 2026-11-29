# Coolify

Epiak can read a [Coolify](https://coolify.io) instance through its API: the servers Coolify deploys
to, and the applications, services (compose stacks) and standalone databases on them, each with its
state and the server it runs on. They become hosts, with their dependencies, charts and incidents,
as the nodes and guests of a Proxmox VE cluster do (see
[Monitoring packages and Proxmox VE](packages.md)).

The reader only ever sends `GET` requests. It never deploys, restarts, stops or changes anything in
Coolify.

## The token

In Coolify: **Keys & Tokens › API tokens**, name it `Epiak`, tick **read** and nothing else, and
create it. The token is shown once, as `1|abc…`.

- **`read` is the only permission Epiak needs.** `write`, `deploy` and `*` are not needed and must
  not be given.
- **`read:sensitive` is not needed.** Epiak never asks Coolify for secrets, and decodes only the
  few fields it uses (names, ids, status, server), so git credentials, database passwords and
  webhook secrets in an answer never reach Epiak's storage or logs.
- If the API is disabled, enable it in Coolify under **Settings › Advanced › API** first.

Coolify cannot tell a client what a token may do, so, unlike a Proxmox VE token, Epiak cannot refuse
a token that is too powerful. Give it the narrow one; the reader is read-only whatever the token
allows.

## Adding an instance

**Settings › Coolify › Add a Coolify instance**, with a name, the address you open Coolify at
(`http://192.0.2.10:8000`, `https://coolify.example.com`; an IP alone becomes `http` on port 8000)
and the token. **Test** reads it once and says how many servers and resources it found, which hosts
it would add and which existing hosts it would adopt; nothing is saved until **Add**.

A certificate your system does not trust is shown with its fingerprint: if it is yours, confirm it
and Epiak trusts only that certificate. Behind a proxy with a public certificate (Let's Encrypt)
there is nothing to confirm.

The token is kept sealed, never shown again, never in an API answer, exported as a placeholder
(`secret: coolify/<name>/token`) and backed up with the database. Changing the address to another
host asks for the token again, so the stored one is never sent somewhere new.

The address carries no user name or password. One saved with them by an older version is shown
without them, flagged `"url_has_credentials": true` with a warning on the instance's page; the
token fields are the place for credentials. Save the instance to store the address clean (a warning
is also logged at startup until then).

The read interval is 60 seconds by default (30 to 600).

## What becomes what

- **A server** is a host. If you already have a host with the same name, or the same address, it is
  that host: it keeps its checks, agent and history and gains Coolify's view, and removing the
  instance only unlinks it. Otherwise Epiak creates one, with a ping check when Coolify gives an
  address. The server Coolify runs on usually reports `host.docker.internal` or `localhost`: that
  is not an address anyone else can reach, so it is matched by name only.
- **An application, a service or a database** is a host that depends on its server. Epiak creates
  it and removes it when it is deleted in Coolify, keeping its history. A resource is never
  adopted: an application named `n8n` is not your host `n8n`; it becomes `n8n-application`.
  A service's own sub-applications and databases are not read separately.
- A type Epiak does not know is skipped and counted, never an error.

## States and incidents

Coolify writes a status such as `running:healthy`.

| Status | Epiak |
|---|---|
| `running:healthy`, `running:unknown` | up (no health check configured is healthy) |
| `running:unhealthy`, `degraded:*`, `restarting`, `starting`, `exited`, `exited:unhealthy` | down |

- A resource that **was running** and stops or degrades opens an incident, naming the status Coolify
  reports. If you stopped it on purpose, acknowledge the incident or put its host in maintenance.
  The failure must last a minute first, so a deploy's restart is not one.
- A resource Epiak **never saw running** stays quiet: an application that was `exited` when Epiak
  first met it is not an incident.
- A **server** Coolify marks unreachable or unusable is down (when no ping check decides its
  state, and a threshold, *Server unreachable in Coolify*, raises it from the series either way).
  The resources on it are not reported one by one: one outage, one incident.
- A Coolify that **does not answer** (down, wrong token, certificate changed) is its own incident,
  `coolify:<name>`, with the reason; its series end ("no data") instead of repeating old values.

## Series

Written by the reader, with the label `coolify="<name>"` and, for a server or resource, `id`
(`server/<uuid>`, `application/<uuid>`, `service/<uuid>`, `database/<uuid>`) and `host`:

`coolify_up`, `coolify_server_info`, `coolify_server_resources`, `coolify_resource_info` (name, type,
server, state, health), `coolify_resources` (count by type and state) and `coolify_version_info`.

## The configuration file

Instances are in the export under `coolify_instances`:

```yaml
coolify_instances:
  homelab:
    url: http://192.0.2.10:8000
    secret:
      secret: coolify/homelab/token
```

Importing it keeps the stored token; a new instance, or one moved to another host, needs the token
as `secret: 1|abc…` in the file.

## From the API

`POST /api/v1/coolify/test` (same body as `POST /api/v1/coolify/instances`: `name`, `url`, `secret`,
optionally `tls_fingerprint`) answers `422 coolify_tls_unknown` with the fingerprint to confirm,
`422 coolify_token_refused` or `422 coolify_unreachable`. `GET /api/v1/coolify/instances/homelab`
shows the reader's state. Every change is in the audit log, by `coolify:homelab`.

## Trying it without a Coolify

`go run ./bench/coolifysim -listen 127.0.0.1:18000 -control 127.0.0.1:18001` serves a simulated
Coolify (it prints its token). `POST /scenario?name=app-exits` on the control address changes what
it reports: `healthy`, `app-exits`, `server-unreachable`, `api-down`, `unauthorized`. It accepts
`GET` only and refuses anything else.
