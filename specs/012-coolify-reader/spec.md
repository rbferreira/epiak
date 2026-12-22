# Feature Specification: Coolify Reader

**Feature Branch**: `012-coolify-reader`

**Created**: 2026-11-13

**Status**: Draft

**Input**: User description: "A native Coolify reader, built the way the Proxmox VE reader is:
connect a Coolify instance in the UI with a read-only API token; Epiak brings in the servers
Coolify deploys to and the applications, services and standalone databases on them, each with its
state and the server it runs on. The maintainer asked for it on 2026-11-13: 'the same way we have
one for Proxmox'."

**Decisions this spec builds on**: spec 005 (the Proxmox VE reader: `internal/proxmox`,
`internal/inventory/proxmox.go`, the package `proxmox.yaml`, `bench/pvesim`; research R9 and R10),
spec 006 (everything editable on a screen), ADR-0005 (alerting and notification model), ADR-0008 (no
agent change here). No new ADR. `docs/backlog.md` ("Discovery plugins") and the proposed, unmerged
ADR-0017 plan a WebAssembly plugin host with Coolify as its first plugin; this spec is the native
form instead (see Assumptions).

## The problem

Epiak sees a machine that runs Coolify through its agent, but not what Coolify runs on it: the
applications, services and databases, and whether each is up. When `n8n` stops, the host is
healthy and nothing tells anyone. Coolify knows the state of everything it deploys and exposes it
through an API; Epiak reads the Proxmox VE API the same way and turns what it finds into hosts,
dependencies, series and incidents. Coolify should work the same way.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Connect a Coolify instance (Priority: P1)

An administrator opens Settings, Coolify, and adds an instance: a name, its address and an API
token made in Coolify with the `read` permission. A "Test" button reads it once and says what it
found and what would be added and adopted, changing nothing; "Add" saves it. A certificate Epiak
does not trust is shown with its fingerprint to confirm, as for Proxmox VE. The token is kept
sealed and never shown again.

**Why this priority**: nothing else exists without a connected instance.

**Independent Test**: against `bench/coolifysim`, add an instance on the screen: the test
reports the servers and resources, "Add" saves it, the hosts appear within one read, and no API
answer contains the token.

**Acceptance Scenarios**:

1. **Given** an address and a token, **When** the administrator tests, **Then** Epiak reads the
   version, the servers and the resources, and answers how many of each, plus the names it would
   add and the existing hosts it would adopt; nothing is stored.
2. **Given** a token Coolify refuses (401), **When** tested or saved, **Then** it is refused with
   a message that says so, and nothing is stored.
3. **Given** an `https://` address whose certificate is not trusted, **When** tested, **Then** the
   fingerprint comes back to be confirmed; once confirmed it is pinned and the instance saved
   with it. An `http://` address (Coolify's default, `http://host:8000`) is accepted.
4. **Given** a saved instance, **When** the API answers, **Then** no field of the answer holds
   the token, and the configuration export carries a placeholder, as for Proxmox VE.

---

### User Story 2 - Servers and resources become hosts, once (Priority: P1)

Each Coolify server becomes a host, and each application, service and standalone database a host
that depends on its server. A server that is the same machine as a host Epiak already has (same
name or address; one with an agent, say) is that host: it is linked, not duplicated, and keeps its
checks, agent and history.

**Why this priority**: the dependency is what makes one outage one incident instead of thirty.

**Independent Test**: with a host `node-b` at the address of a Coolify server, a first read adopts
it and creates the rest; when the server goes down, its resources do not open incidents of their
own.

**Acceptance Scenarios**:

1. **Given** a host with the name or the address of a Coolify server, **When** the first read
   runs, **Then** that host is linked to the server (adopted) and no second object is created.
2. **Given** an application on a server, **When** it is read, **Then** a host exists for it that
   depends on its server's host, and its charts and thresholds are the Coolify package's.
3. **Given** a resource deleted in Coolify, **When** three reads in a row lack it, **Then** the host Epiak
   created for it is removed, its history kept; an adopted server only loses the link. A read that
   skipped entries it did not understand removes nothing.
4. **Given** a resource whose name is taken by a host Epiak does not read from this instance,
   **When** it is read, **Then** it is created under another name and the other host is untouched:
   resources are never adopted.

---

### User Story 3 - State and incidents (Priority: P1)

A resource that was running and stops or degrades opens an incident; one Epiak never saw running
stays quiet. A server Coolify marks unreachable or unusable is down. A Coolify that does not
answer is its own incident, and the series of that instance end ("no data") instead of repeating
stale values.

**Why this priority**: it is the point of reading Coolify.

**Independent Test**: in the simulator, an application exits: an incident opens; it recovers: the
incident closes. A resource that was `exited` from the first read never opens one.

**Acceptance Scenarios**:

1. **Given** `running:healthy` and `running:unknown`, **Then** the resource is up (no health check
   configured is healthy).
2. **Given** a resource seen running whose status becomes `exited`, `exited:unhealthy`,
   `degraded:unhealthy`, `running:unhealthy`, `restarting` or `starting`, **Then** it is down and
   an incident opens, saying the status Coolify reports.
3. **Given** a resource first read as `exited`, **Then** nothing opens; it is quiet until it is
   seen running.
4. **Given** a server with `is_reachable` or `is_usable` false, **Then** its host is down when no
   ping check decides it, and a threshold raises the same from its series.
5. **Given** the API answering 5xx, timing out or refusing the token, **Then** `coolify:<name>`
   opens one incident with the reason, the hosts it feeds are not reported one by one, and the
   instance's series receive a stale marker.

---

### User Story 4 - Series, package and screens (Priority: P2)

The reader writes `coolify_*` series; the package `coolify` gives a server's and a resource's host
pages their charts and default thresholds. The Settings screen lists instances with the state of
each read and lets an administrator edit, test and remove one. Configuration export, import and
backups carry instances like clusters.

**Acceptance Scenarios**:

1. **Given** a read, **Then** the series in plan.md are in storage, labelled with the instance
   and the host.
2. **Given** the configuration export, **Then** instances are in it with the token as a
   placeholder; importing a file with a placeholder keeps the stored token.
3. **Given** the Coolify guide, **Then** it names the token permission needed (`read`), says
   `read:sensitive` is not needed, and says the reader only issues GET.

### Edge Cases

- **Strictly read-only.** The client builds only `GET` requests; the simulator rejects and records
  anything else and a test fails if it recorded one.
- **Secrets in the answers.** `/api/v1/resources` carries fields such as git credentials,
  database passwords and webhook secrets when the token may see them. The reader decodes only the
  fields it needs, so those never reach storage, series, logs or errors; a test plants such fields
  and looks for them in everything written.
- **Types and nulls.** Fields can be null, absent or typed differently between resource types
  (`is_reachable` as `true`, `1` or `null`). A resource of a type the reader does not know is
  counted and skipped; one malformed entry never fails the read.
- **The instance's own host.** A server whose address is `host.docker.internal`, `localhost` or a
  loopback address (Coolify's own host) has no usable address: it is adopted by name only, and a
  host created for it has no ping check.
- **A server with no resources, or a resource with no server** are both read; the second has no
  dependency.
- **Two resources with one name** become `name-<short uuid>`, both, as Proxmox does with guests.
- **Services.** A service (compose stack) is one resource; its sub-applications and databases are
  not read separately in this version.
- **Large answers.** `/api/v1/resources` is large (2.4 MB for 30 resources, most of it
  configuration). It is decoded as a stream with a ceiling of 64 MiB.

## Requirements *(mandatory)*

### Functional Requirements

- **FR-001**: An administrator MUST be able to add, edit, test and remove Coolify instances on a
  Settings screen, each with a name, address (`https://` or `http://`), API token, read interval
  (30-600 s, 60 by default), enabled flag and optional certificate fingerprint or authority.
- **FR-002**: The token MUST be stored sealed, never returned by the API, exported as a
  placeholder, imported without replacing the stored token, and backed up with the database, as
  the Proxmox token is.
- **FR-003**: The client MUST issue only GET requests; the Coolify simulator MUST reject and
  record any other method and a test MUST fail on one.
- **FR-004**: The reader MUST read `/api/v1/version`, `/api/v1/servers` and `/api/v1/resources`
  every interval and bring in each server and each application, service and standalone database
  with its status and its server.
- **FR-005**: A resource MUST depend on its server's host. A server MUST adopt an existing host
  with the same name or the same usable address; no host Epiak had is ever duplicated; resources
  are never adopted.
- **FR-006**: Status strings MUST be read as state and health: `running` with `healthy` or
  `unknown` is up; any other state or `unhealthy` is down. A resource MUST open an incident only
  after it has been seen running (persisted, as `proxmox_ran` is).
- **FR-007**: A server with `is_reachable` or `is_usable` false MUST be down; the API not
  answering MUST be the incident of `coolify:<name>`, and MUST end the instance's series.
- **FR-008**: Decoding MUST read only the fields the reader uses, tolerate null, absent and
  retyped fields and unknown resource types, and never keep a secret field.
- **FR-009**: The reader MUST write `coolify_up`, `coolify_resource_info`, `coolify_server_info`,
  `coolify_server_resources`, `coolify_resources` and `coolify_version_info` (plan.md), and the
  package `coolify` MUST give charts and a default threshold for them.
- **FR-010**: Every API write MUST have a screen, the instances MUST round-trip through the
  configuration export and import, all text MUST exist in English and Brazilian Portuguese, and the
  guide (English and Brazilian Portuguese) MUST document the token permission.

### Key Entities

- **Coolify instance** (`coolify_instances`): name, URL, sealed token, optional pin, interval,
  enabled, version.
- **Linked host**: a host with `coolify_instance_id`, `coolify_id` (`server/<uuid>`,
  `application/<uuid>`, `service/<uuid>`, `database/<uuid>`), `coolify_created`, `coolify_parent`
  and `coolify_ran`.

## Success Criteria *(mandatory)*

- **SC-001**: Against the simulator, connecting an instance takes one form and one click on
  "Add"; its servers and resources are hosts within one read.
- **SC-002**: An application that exits opens exactly one incident and recovering closes it; the
  same exit with its server unreachable opens none for the application.
- **SC-003**: Zero non-GET requests in every test run, and no planted secret anywhere in storage.
- **SC-004**: A host Epiak already had for a Coolify server is still one host after the first
  read.

## Assumptions

Choices made without the maintainer, who could not be asked on 2026-11-13:

- **Native, not a plugin.** ADR-0017 (proposed, unmerged) plans a WebAssembly plugin host with
  Coolify as the first plugin; the maintainer asked for the native form instead. The reader is a
  built-in one behind the same seams as Proxmox (client, snapshot, series, store, manager hooks,
  inventory sync, package, simulator), so both can move behind the plugin contract together if the
  ADR is accepted. No ADR is written here and no plugin machinery is built.
- **Token permission.** Coolify tokens carry abilities `read`, `write`, `deploy`, `read:sensitive`
  and `*`. Epiak needs `read` only, and does not need `read:sensitive`. Coolify offers no way to
  ask a token what it may do, so unlike Proxmox's `token_not_read_only` Epiak cannot refuse a
  token that can write; the guide says what to create, and FR-003 makes the client harmless
  regardless.
- **Resources are hosts, as guests are.** Each resource is a host without address (its address
  field holds its name), without ping, whose state comes from Coolify.
- **A running-then-stopped resource is an incident even if stopped on purpose**, as for Proxmox
  guests; the message says to acknowledge or use maintenance.
- **`running:unhealthy`, `degraded`, `restarting` and `starting` count as down** once the
  resource has been seen running; the engine's confirmation time absorbs a deploy's restart.
- **"Seen running"** means a state of `running`, `degraded` or `restarting` was read.
- **`force_disabled` and `is_validating` servers are not down**; Coolify itself set them aside.
- **Series label `coolify`** carries the instance name (`instance` is reserved by Prometheus
  convention).
- **Defaults mirror Proxmox**: interval 60 s, range 30-600 s, names `^[a-z0-9][a-z0-9._-]{0,62}$`.
- **TLS**: without a pin or authority an `https://` certificate is verified against the system
  roots; one that fails is offered for confirmation by fingerprint and then pinned.
- **Out of scope**: a service's sub-applications, deployments, backups, per-resource CPU and
  memory (Coolify's API has none), Coolify's own notifications, and writing to Coolify in any way.
