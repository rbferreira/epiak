# Implementation Plan: Off-site Backups

**Branch**: `backup-offsite` | **Date**: 2026-11-14 | **Spec**: [spec.md](spec.md)

## Summary

A new package `internal/offsite` holds the target (one row, migration 0021), its two kinds (S3,
SFTP) behind one `Target` interface (put, list, delete), the copier the backup service calls after
each finished backup, and the test. The API exposes it under Settings; the Backups screen gets a
section.

## Constitution Check

| Principle | How this plan meets it |
|---|---|
| III. API first | Three routes under `/settings/backup-offsite`, contract in `contracts/` |
| V. Light | S3 on the standard library; one small dependency for SFTP |
| VI. Secure by default | Sealed secret, write-only; host key required, no trust on first use; the uploaded file is the encrypted backup |
| VIII. Written first | This spec, plan and tasks |
| IX. Global | Server and UI texts in en and pt-BR; guide in both languages |

## Decisions

- **One row, `id = 1`.** Kind, settings without the secret (JSON), sealed secret, version, and the
  last outcome (`last_at`, `last_ok`, `last_error`, `last_file`, `last_bytes`).
- **The backup service knows an interface** (`backup.Offsite.Copy`), so `internal/backup` does not
  import S3 or SSH; `cmd/epiak` wires the copier.
- **Self-monitoring shares the backup signal** (`backupFailure` in `cmd/epiak/monitoring.go`): a
  local failure comes first, then the off-site one, each with its own reason.
- **Screen logic apart from the screen** (`settings/offsite.ts`, tested by Vitest): the draft keeps
  both kinds' fields so switching loses nothing; `ready` decides when Save and Test are allowed.

## Files

- `internal/db/migrations/0021_backup_offsite.sql`
- `internal/offsite/` (new: `config.go`, `store.go`, `copy.go`, `s3.go`, `sigv4.go`, `sftp.go`, tests)
- `internal/backup/backup.go`, `cmd/epiak/main.go`, `cmd/epiak/monitoring.go`
- `internal/api/offsite.go` (new), `internal/api/api.go`, `internal/configio/offsite.go` (new), `configio.go`
- `go.mod`, `go.sum` (`github.com/pkg/sftp`)
- `locales/*.json`; `web/app/src/routes/settings/Offsite.tsx` (new), `offsite.ts` (new),
  `Backups.tsx`, `web/app/src/api/screens.json`, UI catalogs
- `docs/guide/backups.md`, `docs/guide/pt-BR/backups.md`, `docs/backlog.md`
