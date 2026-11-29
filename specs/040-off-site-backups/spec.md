# Feature Specification: Off-site Backups

**Feature Branch**: `backup-offsite`

**Created**: 2026-11-14

**Status**: Implemented

**Input**: GitHub issue #75. Backups are written on the same disk as Epiak (ADR-0007): they protect
against mistakes and corruption, not against losing the disk. Until now the guide said "copy a
backup elsewhere".

**Decisions this spec builds on**: ADR-0007 (backups: encrypted file, automatic schedule, local
directory, restore from a file), spec 006 (every write has a screen; secrets write-only),
spec 018 (Epiak watches itself; the backup signal). No new ADR: ADR-0007 already names off-site
targets as the next step.

## User Stories

### User Story 1 - S3-compatible copy (P1)

An administrator sets an S3-compatible target (AWS S3, MinIO, Backblaze B2, Cloudflare R2,
Garage): endpoint, region, bucket, key prefix, access key ID, secret access key, path-style.
After each automatic or manual backup is written locally, the same encrypted file is uploaded
there. **Test** writes a small object and removes it.

### User Story 2 - SFTP copy (P1)

An SFTP target names host, port, user name, a password or an unencrypted private key, a remote
directory, and the server's host key fingerprint. There is no trust on first use: **Test** without
a fingerprint only reads the host key and shows it; the administrator checks it and uses it. A
different host key later is refused with both fingerprints in the message.

### User Story 3 - A failure is seen, never harmful (P1)

A failed copy never fails or deletes the local backup. The last outcome (time, file, size, or the
error) shows on the Backups screen, and the backup signal of Epiak's self-monitoring is raised with
the reason "off-site copy", so an incident about Epiak opens and is notified.

## Requirements

- **FR-001** `GET /settings/backup-offsite`, `PUT /settings/backup-offsite`, `POST
  /settings/backup-offsite/test` (admin), as in `contracts/rest-api.yaml`. One target or none.
- **FR-002** The secret (S3 secret key, SFTP password or private key) is sealed at rest, never
  returned (`secret_set` only), left out of configuration exports; a new address, account or way of
  signing in needs it again.
- **FR-003** S3 through a small SigV4 signer on the standard library: PUT, LIST and DELETE; no SDK.
  One copy is one PUT, so a backup is limited to 5 GiB there (the service's single-PUT limit).
- **FR-004** SFTP through `golang.org/x/crypto/ssh` and `github.com/pkg/sftp` (BSD-2-Clause); the
  host key must match the saved fingerprint.
- **FR-005** Retention there: automatic copies are pruned to the local `backup_keep`; manual copies
  stay until a person removes them.
- **FR-006** A copy's failure is recorded and logged, never returned to the backup job; it raises
  the backup signal of spec 018 with its own reason.
- **FR-007** Settings › Backups gets **Off-site copy** (None, S3, SFTP) with its form, Test, the
  host-key confirmation and the last outcome, in both languages.
- **FR-008** Restore stays local: the guide says how to download the file from the target and
  restore it with the existing command.

## Assumptions

- **Same retention number as local**, not a separate setting: one number to think about; a
  person who wants more copies there sets the bucket's own lifecycle.
- **Manual backups are copied too**: someone who asked for a backup wants it safe; they are not
  pruned there.
- **No multipart upload**: Epiak's backups leave the metrics out and stay far below 5 GiB in a
  homelab; a larger one fails with a clear message instead of a partial upload.
- **pkg/sftp is a new dependency.** Writing SFTP by hand, or running `cat > file` over an SSH
  shell, would need a shell on the server and lose the protocol's errors; pkg/sftp is the standard
  Go implementation, BSD-2-Clause, allowed by the license check.
- **The copy runs after the backup is marked done**, so the file can be downloaded while it uploads;
  one copy is bounded by an hour.
