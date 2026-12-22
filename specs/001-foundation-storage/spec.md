# Feature Specification: Foundation and Storage

**Feature Branch**: `001-foundation-storage`

**Created**: 2026-10-14

**Status**: Draft

**Input**: User description: "Project foundation and storage: skeleton, CI rules, time-series storage
with the rollup ladder, SQLite configuration store, backup and restore, first start with the admin
user."

**Decisions this spec builds on**: ADR-0002 (single static binary), ADR-0003 (intervals, retention
ladder, rollup contents), ADR-0004 (time-series storage), ADR-0006 (license), ADR-0007
(configuration store, export/import, backup), ADR-0010 (query API), ADR-0011 (resource budget).
This spec does not restate their technical choices; it states what a user can do and observe.

## Clarifications

### Session 2026-10-14

- 2026-10-14: Collection from existing exporters and the Prometheus-compatible query API are part
  of this spec, so that Epiak is usable on its own once this spec is done, and the storage is
  exercised with real data early. The UI spec keeps only the screens and the REST API of objects.
- 2026-10-14: The automatic-backup password is shown once, at the first start, and never revealed
  again, as Principle VI requires; losing it is solved by setting a new one. ADR-0007 was corrected
  to match.
- Q: How does Epiak protect itself on the network at the first start? → A: HTTPS from the first
  start with a self-signed certificate generated on the spot; the administrator can install their
  own certificate; TLS can be turned off only by an explicit option, for use behind a reverse
  proxy, and Epiak then logs that it runs without TLS.
- Q: Can an administrator drop series from an exporter before they are stored? → A: Yes, with a
  simple keep or drop list per target, by metric name with wildcards; the target shows how many
  series it offers and how many remain after the filter. Monitoring packages (later spec) reuse the
  same mechanism. Full relabeling rules are out of scope.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Start Epiak securely (Priority: P1)

An administrator downloads one file, starts it, and has a running Epiak that nobody can use without
logging in. Either they log in with the default administrator account and are forced to choose a new
password before anything else, or, in an unattended install, they pass the password as a parameter
and no forced change applies. They can then create other users and API tokens.

**Why this priority**: nothing else is usable or safe without it, and it is the first impression of
"simple outside" (Principle V) and "secure by default" (Principle VI).

**Independent Test**: start the binary on an empty machine, try any operation without credentials
(refused), log in with the default account (only the password change is allowed), change the
password, then perform an operation (allowed).

**Acceptance Scenarios**:

1. **Given** a machine with no previous Epiak data, **When** the administrator starts Epiak with no
   parameters, **Then** it starts with default settings, creates its data directory, and accepts
   only a login.
2. **Given** a fresh start, **When** the administrator logs in with the default credentials,
   **Then** every operation except changing the password is refused until the password is changed,
   through the UI and the API alike.
3. **Given** a fresh start with the administrator password passed as a start parameter, **When** the
   administrator logs in with it, **Then** no password change is forced, and the default credentials
   do not work.
4. **Given** a logged-in administrator, **When** they create a user with a role, or an API token
   with a scope, **Then** that user or token can do exactly what the role or scope allows, and the
   token's value is shown only once.
5. **Given** any request without valid credentials, an expired token, or a read-only token
   attempting a change, **Then** it is refused and nothing changes.
6. **Given** a first start with no certificate configured, **When** the administrator opens Epiak,
   **Then** the connection is encrypted with a certificate Epiak generated, whose fingerprint is
   shown in the start log so it can be checked.
7. **Given** the administrator installs their own certificate, **When** Epiak reloads it, **Then**
   new connections use it, with no restart.

---

### User Story 2 - Collect and query metrics from existing exporters (Priority: P1)

An administrator registers an existing Prometheus-format exporter as a target (address, interval,
labels). Epiak collects from it at the chosen interval, stores what it collects, and answers queries
in the Prometheus query language through the Prometheus-compatible API. An existing dashboard tool
connects to Epiak with an API token, as if Epiak were Prometheus.

**Why this priority**: it is the smallest slice that produces visible value, and the only way to
exercise the storage with real data before the agent and the UI exist.

**Independent Test**: point Epiak at an exporter, wait for two collection intervals, and query a
metric from it through the API and from an external dashboard tool.

**Acceptance Scenarios**:

1. **Given** a registered target, **When** two intervals have passed, **Then** a query for one of
   its metrics returns the collected values with their timestamps.
2. **Given** a target that becomes unreachable, **When** collection fails, **Then** the failure is
   visible in the target's status with the reason, and collection resumes by itself when the target
   returns.
3. **Given** an external dashboard tool configured with Epiak's address and an API token, **When**
   it tests the connection and draws a chart of a collected metric, **Then** both succeed with no
   plugin.
4. **Given** a query over the configured limits (time, amount of data), **When** it runs, **Then**
   it fails with a clear error and other queries keep working.
5. **Given** a target with a drop list containing `node_systemd_*`, **When** it is collected,
   **Then** no series with a matching metric name is stored, and the target shows the number of
   series offered and the number kept.
6. **Given** a target with a keep list, **When** it is collected, **Then** only series whose metric
   name matches the list are stored.

---

### User Story 3 - Keep years of history with fading detail (Priority: P2)

An administrator keeps metrics for years without the disk filling. Recent data is kept as collected;
older data is kept at progressively coarser resolution, following the ladder of ADR-0003. Peaks,
totals and availability stay exact at any age. The administrator configures only two numbers: how
long to keep raw data, and how long to keep anything.

**Why this priority**: it is the core promise of the storage, but it only matters once data exists
(Story 2) and takes days to become observable.

**Independent Test**: with a simulated clock or pre-generated data spanning several years, query
peaks, totals and averages over old ranges and compare them with the values computed from the
original raw data.

**Acceptance Scenarios**:

1. **Given** data older than the raw retention, **When** it is queried, **Then** the answer comes
   from the rolled-up data, and the response says which resolution was used.
2. **Given** a peak recorded three years ago, **When** the maximum over that period is queried,
   **Then** the exact peak value is returned.
3. **Given** raw retention and total retention set by the administrator within their allowed
   ranges, **When** data crosses the total retention, **Then** it is deleted; values outside the
   allowed ranges are refused with the allowed range in the message.
4. **Given** the background rollup is delayed or stopped, **When** data crosses a level boundary,
   **Then** nothing is deleted until its rolled-up version exists.
5. **Given** Epiak is stopped abruptly while a rollup is being written, **When** it starts again,
   **Then** no partial data is visible, and the rollup completes.

---

### User Story 4 - Back up, restore and migrate (Priority: P2)

An administrator never loses their configuration: Epiak backs it up every day by itself. Before a
risky change or a move to another machine, the administrator takes a manual backup of the parts
they choose (configuration, history, metrics), protected by a password, and restores it on a new
installation from the first-start step.

**Why this priority**: configuration is the part that hurts to lose, and migration is a real need
for a homelab moving between machines.

**Independent Test**: fill an installation with configuration and metrics, take a full manual
backup, restore it on a fresh installation, and compare configuration, history and metrics.

**Acceptance Scenarios**:

1. **Given** default settings, **When** a day passes, **Then** an automatic backup of configuration
   and history exists, encrypted, and only the configured number of copies is kept.
2. **Given** the administrator requests a manual backup with a password and selected parts, **When**
   it finishes, **Then** a single file exists containing exactly those parts, and its estimated size
   was shown before starting.
3. **Given** a manual backup request without a password, **Then** it is refused.
4. **Given** a fresh installation, **When** the administrator chooses "restore from backup" at the
   first start and provides the file and its password, **Then** the installation comes up with the
   restored parts, and the administrator logs in with the restored accounts.
5. **Given** a backup file with a wrong password, a damaged file, or a file from a newer Epiak
   version, **When** a restore is attempted, **Then** it is refused before anything changes.
6. **Given** an automatic backup fails (for example, the disk is full), **Then** the failure is
   visible in Epiak's status.
7. **Given** a new Epiak version that changes how data is stored, **When** it starts for the first
   time, **Then** it keeps a copy of the previous database before changing anything.
8. **Given** a first start without a backup password parameter, **When** the administrator has set
   their password, **Then** Epiak shows the generated automatic-backup password once, with a
   warning to keep it elsewhere, and never shows it again.
9. **Given** an administrator who lost the automatic-backup password, **When** they set a new one,
   **Then** later backups use the new password, and earlier backups still need the old one.

---

### User Story 5 - Keep configuration in a file (Priority: P3)

An administrator who keeps their infrastructure in version control exports Epiak's configuration to
a file, stores it, and later imports it, here or on another installation, seeing exactly what will
change before anything is applied.

**Why this priority**: valuable for a subset of users and for provisioning, but not needed to run
Epiak.

**Independent Test**: export, import the same file (no differences), edit the file, import it
(the preview lists exactly the edits; applying them changes exactly those).

**Acceptance Scenarios**:

1. **Given** an installation with configuration, **When** it is exported, **Then** the file contains
   every configuration object in this spec's scope, no users, no history, and no secret values.
2. **Given** an exported file, **When** it is imported unchanged, **Then** the preview shows no
   differences.
3. **Given** an edited file, **When** it is imported, **Then** the preview lists additions, changes
   and removals, and nothing changes until the administrator confirms.
4. **Given** objects that exist in Epiak but not in the file, **When** the file is imported without
   the "remove what is not in the file" option, **Then** those objects are kept.
5. **Given** an import that fails midway, **Then** nothing has changed.

---

### Edge Cases

- The data directory is not writable, or the disk is full at start: Epiak refuses to start and says
  why, instead of starting half-working.
- The disk fills during operation: collection stops writing, the condition is visible in the status,
  and no stored data is corrupted. Collection resumes when space is freed.
- The machine loses power during writes: on the next start, all committed configuration is present,
  and stored metrics are intact up to the last durable write.
- A newer database is opened by an older Epiak: it refuses to start instead of damaging it.
- The clock of the machine jumps backwards or forwards: samples are not lost or duplicated, and
  rollups remain aligned to UTC.
- A target returns more series than the configured per-target limit: the excess is refused, and the
  target's status says so.
- The administrator lowers the raw retention: data already older than the new value is rolled up
  and the raw copy is deleted only after its rollup exists.
- The configured certificate is invalid, expired or does not match its key: Epiak keeps serving
  with the last valid one, and says why. At a start, a stored one that is out of date is served all
  the same and the log says so, since refusing it would stop all monitoring; the self-signed one is
  made again. One that cannot be read or does not match its key stops the start, and says why.
- Two administrators change the same object at the same time: the second change is refused with a
  conflict message, never silently overwriting the first.

## Requirements *(mandatory)*

### Functional Requirements

**Start and access**

- **FR-001**: Epiak MUST run as a single executable with no external service required, and MUST
  start with working defaults when given no configuration.
- **FR-001a**: Epiak MUST serve every connection encrypted from the first start. With no
  certificate configured, it MUST generate a self-signed one and show its fingerprint in the start
  log. Administrators MUST be able to install their own certificate without a restart.
- **FR-001b**: Unencrypted serving MUST require an explicit option, meant for use behind a reverse
  proxy, and Epiak MUST log a warning at every start while it is on.
- **FR-002**: Epiak MUST require authentication for every operation from the first start, with no
  anonymous access.
- **FR-003**: On a first start without an administrator password parameter, Epiak MUST create a
  default administrator account and MUST refuse every operation other than changing its password
  until the password is changed.
- **FR-004**: Epiak MUST accept the administrator password as a start parameter; when given, the
  default credentials MUST NOT exist and no password change is forced.
- **FR-005**: Epiak MUST support users with roles: administrator (everything), operator (acknowledge
  incidents and manage maintenance, in later specs) and viewer (read only).
- **FR-006**: Users MUST be able to create API tokens with a scope (read, or read-write) and an
  optional expiry; the token value MUST be shown only once, and Epiak MUST store only a value from
  which the token cannot be recovered.
- **FR-007**: Secrets MUST be stored encrypted and MUST NOT appear in logs, API responses, or exports.
- **FR-008**: Repeated failed logins MUST be slowed down and MUST be recorded.
- **FR-009**: Every configuration change, login, backup, download and restore MUST be recorded in
  the audit log with who, when and what.

**Collection and query**

- **FR-010**: Administrators MUST be able to add, change and remove collection targets: address,
  interval (10 s to 1 h, default 60 s), labels and an optional per-target series limit.
- **FR-010a**: Each target MUST accept either a keep list or a drop list of metric-name patterns,
  with `*` as a wildcard. Series filtered out MUST NOT be stored. Filtering on other labels, and
  rewriting labels, are out of scope.
- **FR-011**: Epiak MUST collect from each target at its interval, and MUST show per target the last
  collection time, its duration, the number of series offered, the number kept after filtering, and
  the last error.
- **FR-012**: Epiak MUST answer queries in the Prometheus query language through a
  Prometheus-compatible API, as decided in ADR-0010.
- **FR-013**: Queries MUST be bounded by a time limit, a data-volume limit and a concurrency limit,
  each configurable, and a query over a limit MUST fail with an explanatory error.

**History and retention**

- **FR-014**: Administrators MUST be able to set the raw retention (1 to 90 days, default 15) and the
  total retention (from the raw retention to 1825 days, default 1825).
- **FR-015**: Epiak MUST keep data older than the raw retention as rollups following the ladder,
  boundaries and contents of ADR-0003, and MUST delete data older than the total retention.
- **FR-016**: Epiak MUST never delete data whose rolled-up version does not yet exist.
- **FR-017**: Queries over rolled-up data MUST return exact minimums, maximums, sums, counts and
  increases, and MUST say which resolution answered each part of the range.
- **FR-018**: Administrators MUST be able to set the history retention (incidents and audit log):
  following the total retention by default, or a fixed value from 30 to 1825 days.
- **FR-019**: Epiak MUST show its own storage status: disk used, data age per resolution, rollup
  backlog, and last successful rollup.

**Backup and restore**

- **FR-020**: Epiak MUST take an automatic backup of configuration and history at a configurable
  frequency (default daily), keeping a configurable number of copies (default 7), in a configurable
  directory, enabled by default.
- **FR-021**: Administrators MUST be able to take a manual backup selecting configuration, history
  and metrics, seeing the estimated size before starting, while Epiak keeps running.
- **FR-022**: Every backup file MUST be encrypted with a password. A manual backup MUST require a
  password for that file. The automatic backup MUST use a password generated at first start or set
  by parameter, changeable by an administrator. A generated password MUST be shown once, during the
  first start, and never again; Epiak MUST NOT offer a way to reveal it later (Principle VI).
- **FR-023**: Backup files MUST be readable with a standard, openly available decryption tool,
  without Epiak.
- **FR-024**: Administrators MUST be able to restore a backup on a fresh installation, as an
  alternative to creating the administrator, and on an existing installation after explicit
  confirmation, in which case Epiak first backs up its current state.
- **FR-025**: A restore MUST verify the password, the file's integrity and its version before
  changing anything, and MUST refuse files from a newer Epiak version.
- **FR-026**: A failed automatic backup MUST be visible in Epiak's status.
- **FR-027**: Before changing how its data is stored after an upgrade, Epiak MUST keep a copy of the
  previous database.

**Export and import**

- **FR-028**: Administrators MUST be able to export the configuration to a single human-readable
  file without users, history or secret values; secrets appear as named placeholders.
- **FR-029**: Administrators MUST be able to import such a file, see additions, changes and removals
  before applying, and apply them all or none.
- **FR-030**: Objects absent from an imported file MUST be kept unless the administrator selects
  "remove what is not in the file".

**Operation**

- **FR-031**: Epiak MUST stay within the resource budget of ADR-0011 for the small and standard
  profiles.
- **FR-032**: Epiak MUST stop cleanly on request, finishing in-flight writes, and MUST record whether
  its previous stop was clean.
- **FR-033**: Every operation in this spec MUST be available through the public, versioned API.
  Screens for them are delivered by the UI spec.
- **FR-034**: Every user-facing message in this spec MUST be translatable, with English and Brazilian
  Portuguese provided.

### Key Entities

- **User**: a person who logs in; has a role and a password; may own API tokens.
- **API token**: a credential for scripts and tools; has an owner, a scope, an optional expiry and a
  last-used time.
- **Collection target**: an exporter address with an interval, labels, an optional series limit, an
  optional keep or drop list of metric names, and a collection status.
- **Series and sample**: a named, labeled sequence of timestamped values collected from a target.
- **Rollup level**: one step of the ladder, with its resolution and age range, holding the summaries
  of the level before it.
- **Retention settings**: raw retention, total retention, history retention.
- **Backup**: a password-protected file with a manifest of its parts and version; automatic or
  manual.
- **Backup settings**: frequency, copies kept, directory, automatic backup password.
- **Configuration export**: a human-readable file of configuration objects, with secret placeholders.
- **Audit entry**: who did what, to which object, when, and from where.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: A first-time administrator goes from downloading Epiak to seeing collected metrics in
  under 10 minutes, without reading documentation beyond the start command.
- **SC-002**: With 500 hosts' worth of data (Essential package), Epiak runs on a machine with
  2 processors and 2 GB of memory, and with 50 hosts on 1 processor and 512 MB, within every limit of
  ADR-0011.
- **SC-003**: Five years of history for 500 hosts (Essential package) fit in 30 GB of disk,
  automatic backups included.
- **SC-004**: For every series, the maximum, minimum, total and count over any past period match
  the values computed from the original data in 100% of checks.
- **SC-005**: A full backup restored on a fresh installation reproduces 100% of configuration
  objects, history entries and stored metrics.
- **SC-006**: In repeated power-loss tests, no committed configuration is lost and no stored data is
  corrupted.
- **SC-007**: An export followed by an import of the same file reports zero differences.
- **SC-008**: An existing dashboard tool shows Epiak's metrics after entering only an address and a
  token.
- **SC-009**: No operation is possible without valid credentials, and no default credential remains
  usable after the first login, in 100% of the security tests.

## Assumptions

- This spec covers the server only. The agent (ADR-0008), checks and incidents (ADR-0005), monitoring
  packages and the UI screens (ADR-0009) are separate specs. Until the UI spec is done, every
  operation here is available through the API, and the first-start and login steps through a
  minimal page.
- The default administrator account is `admin` with the password `admin`, usable only to set a new
  password (Principle VI allows this).
- Roles are fixed in v1 (administrator, operator, viewer). Custom roles are out of scope.
- Collection targets are configured individually. Service discovery and monitoring packages come in
  later specs.
- The project-level quality gates decided in the ADRs (formatting, static checks, dependency
  isolation, license checks, binary size, vulnerability scan, benchmark) are set up with this spec,
  because every later spec relies on them.
- The automatic backup lives on the same disk as Epiak. Off-site backup is on the backlog.
- Defaults chosen without a clarification question, each changeable by an administrator:
  - Passwords have at least 12 characters.
  - A login session ends after 12 hours without activity, and after 7 days in any case.
  - Each target accepts at most 10,000 series unless its own limit says otherwise.
  - Targets can be reached over HTTP or HTTPS, with optional basic or bearer authentication, a
    custom certificate authority, or, explicitly, no certificate verification.
  - Each user picks their language; the default is the browser's language, and English when it is
    neither English nor Brazilian Portuguese.
  - Epiak collects its own metrics as a built-in target, so its health is visible like any other.
