---
status: accepted
date: 2026-10-13
decision-makers: maintainer
---

# Store configuration and history in embedded SQLite, with built-in backup

## Context and Problem Statement

ADR-0004 stores time series. Epiak also keeps data of another kind:

- **configuration**: users, targets, checks, thresholds, dependencies, maintenance windows,
  notification channels and message templates;
- **history**: incidents with their events, and the audit log (who changed what, who acknowledged,
  who started maintenance).

This data is small, relational, read and written in transactions, and it is the part that hurts to
lose: metrics come back by themselves once collection resumes, but configuration has to be redone
by hand.

The constitution requires one binary with no mandatory external service (Principle II), simple
operation (Principle V) and safe defaults (Principle VI). ADR-0002 builds without CGO.

## Decision Drivers

* No external service to install or run.
* No corruption on a power loss or a crash.
* Backup and migration to another machine without reading a manual.
* Configuration that can be kept in git by those who want to, without making files the main way to
  configure (Principle V).
* A way open to PostgreSQL later, without paying for it in v1.

## Considered Options

* Embedded SQLite only
* Embedded SQLite, or an external PostgreSQL chosen at install time
* External PostgreSQL only

## Decision Outcome

Chosen option: **embedded SQLite only** in v1.

### Database

- **One file**, `epiak.db`, in the data directory, next to the time-series storage of ADR-0004.
- **Pure-Go driver** (`modernc.org/sqlite`), as ADR-0002 forbids CGO.
- **Durability.** Write-ahead-log journal mode with `synchronous=FULL`: a power loss can lose
  nothing that was committed, and cannot corrupt the file. Configuration writes are rare, so the
  cost does not matter.
- **One writer.** Writes go through a single connection; reads use a pool. This matches how
  SQLite works and avoids "database is locked" errors.
- **Isolation.** Only the package `internal/db` imports the driver, the same boundary rule as
  ADR-0004, enforced in CI. SQL stays within what PostgreSQL also accepts where that costs nothing,
  but portability is not tested in v1.

### Schema changes between versions

- Migrations are numbered SQL files embedded in the binary, applied in order at start, each in a
  transaction. The applied version is recorded in the database.
- Before applying any migration, Epiak writes a copy of the database to the backup directory.
  There are no down-migrations: going back means restoring that copy.
- A binary refuses to start on a database newer than it knows, instead of damaging it.
- The runner is a small piece of Epiak's own code (ordered files and a version table), not a
  dependency.

### Retention of history

| Setting | Default | Allowed range |
|---|---|---|
| History retention (incidents and audit log) | follows `R` (ADR-0003), 5 years by default | 30 to 1825 days |

- While left at the default, it follows `R` when `R` changes. Set to a value, it stays at that
  value.
- A daily job deletes incidents that closed, and audit entries recorded, before the retention
  limit. An open incident is never deleted.

### Export and import as a file

The database is the source of truth. The UI and the API configure Epiak. A YAML file is an
optional snapshot of the configuration.

- **Export** writes targets, checks, thresholds, dependencies, maintenance windows, notification
  channels and message templates to one YAML file.
  - It does not include users, history or secrets (tokens, webhook secrets, passwords). Secrets
    appear as named placeholders.
- **Import** reads such a file and first shows the difference: what is added, changed and removed.
  Nothing is applied until the user confirms.
  - Objects are matched by name. Objects absent from the file are kept, unless the user ticks
    "remove what is not in the file".
  - The import is applied in one transaction: all of it or none of it.
  - A placeholder secret keeps the current value if the object exists, and must be filled in if it
    is new.
- Export and import are API endpoints; the UI uses them (Principle III).

### Backup

One **Backup** screen with two sections, both backed by the public API.

**Automatic backup** (configuration and history):

| Setting | Default |
|---|---|
| Enabled | yes |
| Frequency | daily |
| Copies kept | 7 |
| Directory | `backups/` in the data directory |

- It copies the whole SQLite database while Epiak runs, using SQLite's own consistent copy
  (`VACUUM INTO`). Configuration and history live in the same file and are small together, so they
  are not split.
- It never includes metrics, so it cannot fill the disk.
- A failed automatic backup is shown in the panel and raises an Epiak incident of severity Medium
  (ADR-0005).

**Manual backup** (for migration or before a risky change):

- The user ticks what to include: configuration, history, metrics. The estimated size is shown
  before starting.
- Epiak builds one `.tar` file while it keeps running. Metrics use a TSDB snapshot of the raw part
  plus a copy of the rollup blocks (ADR-0004); both are already compressed, so the file is not
  compressed again.
- The file is saved to the backup directory and can be downloaded from the screen. It is a
  background job with a status, because a backup with metrics can take minutes.

**Restore**:

- On a new installation, the first-run screen offers "Restore from backup" as an alternative to
  creating the admin user. This is the migration path.
- On an existing installation, restore requires explicit confirmation. Epiak first takes an
  automatic backup of the current database, then replaces the parts present in the file, and
  restarts.
- Every backup file carries a manifest: Epiak version, schema version, what is included, and a
  checksum per part. A restore checks the checksums first. A backup can be restored into the same
  or a newer version, never an older one. Migrations run after the restore.

**Security** (Principle VI). Every backup file is encrypted with a password; there is no
unencrypted backup. The goal is to protect the file once it leaves the server. Someone who can read
the live database already has everything, so the password does not need to be hidden from it.

- **Format.** Files are encrypted with the open `age` format in passphrase mode
  (`filippo.io/age`). A backup can be opened with the standard `age` tool, without Epiak
  (Principle IV).
- **Manual backup.** The password is a required field in the UI and a required parameter in the
  API. It is used for that file only and is not stored.
- **Automatic backup.** The password is stored, encrypted, in the database. The admin can change it
  on the Backup screen, but never reveal it: secrets do not appear in API responses
  (Principle VI).
  - On first start, Epiak generates a random password, so automatic backup works from day one
    with no setup. It is shown once, during the first start, with a warning that it is the only
    time: if the server and its database are lost, only a password saved elsewhere opens the
    backups. An automated install can pass its own password as a parameter instead.
  - An admin who lost it sets a new one. Later backups use the new password; earlier ones still
    need the old one.
  - The copy taken before a migration uses the same password.
- **Restore** asks for the file's password, and a wrong password changes nothing.
- Backup files are also written readable only by the Epiak user.
- Backup, download and restore require the admin role, and each one is recorded in the audit log.

### Non-goals and backlog

- **PostgreSQL** as an alternative database, behind the `internal/db` boundary.
- **Off-site backup** targets (S3-compatible storage, SFTP).
- **High availability** of the Epiak server.

### Consequences

* Good, because there is nothing to install besides Epiak, and a backup of the part that hurts to
  lose happens every day without anyone remembering to do it.
* Good, because migrating to another machine is one manual backup and one restore, through the UI
  or the API.
* Good, because users who want configuration in git can export and import it, with a preview of
  every change, while the UI stays the main way to configure.
* Good, because migrations always have a copy to go back to.
* Bad, because SQLite allows one writer at a time. With configuration writes being rare and
  incident writes being few per minute, this is not expected to matter at 500 hosts; the benchmark
  of the resource-budget ADR includes incident writes to confirm it.
* Bad, because the pure-Go driver adds a few megabytes to the binary, counted against the size
  trigger of ADR-0004 (40 MB then, 50 MB since 2026-11-16), and it is slower than the C library. Neither matters at this data size.
* Bad, because automatic backups live on the same disk as the database. They protect against
  mistakes and corruption, not against losing the disk. Off-site targets are on the backlog; until
  then, a manual backup downloaded elsewhere is the answer.
* Bad, because a forgotten password makes a backup unrecoverable, by design. For automatic
  backups, the password lives in the database being backed up, so it must also be saved elsewhere
  to survive the loss of the server. The Backup screen says so.

### Confirmation

- CI fails if any package outside `internal/db` imports the SQLite driver.
- A test kills the process during a stream of writes, reopens the database, and finds it intact
  with every committed transaction present.
- A migration test starts from the oldest supported schema, applies every migration, and checks
  that the pre-migration copy exists. A binary started on a newer schema refuses to start.
- An export followed by an import of the same file shows no difference.
- An import that fails halfway changes nothing.
- A test fills an installation with configuration, history and metrics, takes a manual backup with
  everything ticked, restores it on an empty installation, and compares all three.
- A restore of a file with a wrong checksum, or from a newer version, is refused before anything is
  changed.
- The automatic backup keeps exactly the configured number of copies.
- A manual backup request without a password is rejected by the API.
- No backup file, automatic, manual or pre-migration, is readable without its password. A backup
  decrypts with the standard `age` tool.
- A restore with a wrong password is refused before anything is changed.

## Pros and Cons of the Options

### Embedded SQLite only

* Good, because it needs no service, and a backup is one file.
* Good, because it is the most deployed database in the world, with a well-understood durability
  model.
* Bad, because there is one writer and no high availability.

### SQLite or PostgreSQL, chosen at install time

* Good, because larger installations could use a database they already run.
* Bad, because every query, migration and test would have to work on both from day one, for a
  need no v1 user has stated.

### External PostgreSQL only

* Good, because it has concurrent writers and mature replication.
* Bad, because it breaks the one-binary rule of Principle II: every installation would need a
  database server.

## More Information

- Decided in the design interview on 2026-10-13: SQLite only, YAML export and import with a preview,
  history retention following `R` but configurable, automatic configuration backup plus manual
  selectable backup through the UI and the API, every backup encrypted with a password (required
  per manual backup, stored in the database for automatic ones).
- Related: ADR-0002 (no CGO), ADR-0003 (`R`), ADR-0004 (time-series storage and the 40 MB trigger),
  ADR-0005 (incidents).
- Revisit if write contention appears in the benchmark, or if users need high availability.
